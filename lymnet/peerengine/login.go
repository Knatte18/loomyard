// login.go renders the farm user's login, the forced command of the machine's own key for that user.
// It also writes the release payload that login installs a release from.

package peerengine

import (
	"archive/tar"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"path"
	"strconv"
	"strings"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
)

// ReleaseInstallWord is the command that has the farm user's login install the release payload on its stdin.
// The login serves it itself, so a lym of the farm user that cannot serve or take a release never stands in its way.
const ReleaseInstallWord = "release-install"

// installRetry is the step by which the operator has a refused install tried again.
const installRetry = "run `lym peer start` on this machine, after which its peer service installs the release again"

// The members of a release payload, a tar stream.
const (
	payloadManifest  = "manifest"
	payloadSignature = "signature"
	payloadPlugin    = "plugin"
	payloadLym       = "lym"
)

// maxPayloadBytes bounds the release payload the login reads, so a broken caller cannot fill the farm machine's disk.
const maxPayloadBytes = 1 << 30

// stagePrefix opens the name of the directory a release payload is unpacked into, in the install directory.
// It is the farm's update prefix, so a farm server's start removes a directory a killed login left.
const stagePrefix = netdirs.FarmUpdatePrefix + "release."

// ed25519KeyDERPrefix opens the DER encoding of an ed25519 public key, as a PEM public key holds it.
// The key's bytes follow it.
var ed25519KeyDERPrefix = []byte{0x30, 0x2a, 0x30, 0x05, 0x06, 0x03, 0x2b, 0x65, 0x70, 0x03, 0x21, 0x00}

// loginPath returns the farm user's login on a farm-user machine.
func loginPath() string {
	return path.Join(netdirs.FarmLoginDir, netdirs.FarmLoginName)
}

// LoginScript returns the farm user's login, the program the machine's own key for that user runs.
// It takes no argument.
// A login that asks for ReleaseInstallWord installs the release payload on its stdin and runs no lym.
// The release must be signed by trusted and built for platform, and its lym must hash to the value its manifest names.
// The login leaves the plugin tar unchecked, since its tree hash is out of reach of a shell.
// The farm server checks it at its start, and reports no running release for one that differs from the manifest.
// The install stops the running farm server and keeps the installed lym and release as the previous ones.
// It then puts the new ones in place, the lym last.
// It compares no serial, so whether the release is newer is for the caller to know.
// Any other login runs the farm entry of the farm server in installDir.
// A nil trusted refuses every install, for a machine that trusts no release key.
func LoginScript(installDir string, trusted ed25519.PublicKey, platform string) string {
	server := path.Join(installDir, netdirs.FarmServerName)
	var b scriptBuilder
	b.add("#!/bin/sh")
	b.add("# The farm user's login, which the peer setup script writes owned by root.")
	b.add("# It installs a release without running lym, and hands every other command to the farm entry.")
	b.add("set -eu")
	b.add(`if [ "${` + OriginalCommandEnv + `:-}" != ` + ReleaseInstallWord + ` ]; then`)
	b.add("  exec " + shellQuote(server) + " " + farmVerb + " " + FarmEntryMode)
	b.add("fi")
	b.add("refuse() {")
	b.add(`  printf '%s\n' "$1" >&2`)
	b.add("  exit 1")
	b.add("}")
	if trusted == nil {
		b.add("refuse " + shellQuote("this farm machine trusts no release key, so its login installs no release; "+
			"way forward: trust the signing machine's key with `lym machine release trust` on this machine, "+
			"then run `lym peer start` on this machine and the peer setup script it prints, "+
			"since only `lym peer start` writes the script anew with the trusted key"))
		return b.text.String()
	}
	encoded := lymrelease.EncodeKey(trusted)
	der := base64.StdEncoding.EncodeToString(append(bytes.Clone(ed25519KeyDERPrefix), trusted...))
	b.add("command -v openssl >/dev/null 2>&1 || refuse " +
		shellQuote("openssl is missing on this machine, so the farm user's login checks no release signature; "+
			"way forward: install openssl, then "+installRetry))
	b.add("umask 077")
	b.add("cd " + shellQuote(installDir))
	b.add(`stage=$(mktemp -d ` + shellQuote(stagePrefix+"XXXXXX") + ")")
	b.add(`trap 'rm -rf "$stage"' EXIT`)
	members := strings.Join([]string{payloadManifest, payloadSignature, payloadPlugin, payloadLym}, " ")
	b.add("head -c " + strconv.Itoa(maxPayloadBytes) + ` | tar -x -f - -C "$stage" ` + members + " || refuse " +
		shellQuote("the release payload is no tar of "+members+"; way forward: "+installRetry))
	b.add("for part in " + members + "; do")
	b.add(`  if [ -L "$stage/$part" ] || [ ! -f "$stage/$part" ]; then`)
	b.add(`    refuse "the release payload holds no file $part; way forward: "` + shellQuote(installRetry))
	b.add("  fi")
	b.add("done")
	b.add(`printf '%s\n' '-----BEGIN PUBLIC KEY-----' ` + shellQuote(der) + ` '-----END PUBLIC KEY-----' >"$stage/key.pem"`)
	b.add(`openssl pkeyutl -verify -pubin -inkey "$stage/key.pem" -rawin -in "$stage/` + payloadManifest +
		`" -sigfile "$stage/` + payloadSignature + `" >/dev/null 2>&1 || refuse ` +
		shellQuote("the release is not signed by the release key this farm machine trusts, "+encoded+
			"; way forward: deploy a release that key signs"))
	b.add(`manifest=$(cat "$stage/` + payloadManifest + `")`)
	// The manifest's JSON has no spaces, and each key the login reads is unique in it.
	b.add(`field() { printf '%s' "$manifest" | sed -n "s|.*\"$1\":\"\\{0,1\\}\\([0-9a-z/]*\\).*|\\1|p"; }`)
	b.add(`if [ "$(field platform)" != ` + shellQuote(platform) + " ]; then")
	b.add(`  refuse "the release is built for platform $(field platform), not ` + platform + `; way forward: deploy a release built for ` + platform + `"`)
	b.add("fi")
	b.add(`if [ "$(sha256sum "$stage/` + payloadLym + `" | cut -d ' ' -f 1)" != "$(field lym_sha256)" ]; then`)
	b.add("  refuse " + shellQuote("the lym of the release does not hash to the SHA-256 its manifest names; way forward: "+installRetry))
	b.add("fi")
	for _, line := range serverLockLines("have the operator run lym peer start on this machine") {
		b.add(line)
	}
	b.add("exec 8>>" + netdirs.ReleaseInstallLockName)
	b.add("flock -w 60 8 || refuse " + shellQuote("another change of the farm's release records holds "+
		netdirs.ReleaseInstallLockName+"; way forward: "+installRetry))
	b.add(`mkdir "$stage/release"`)
	b.add(`mv "$stage/` + payloadManifest + `" "$stage/release/` + netdirs.ReleaseManifestFileName + `"`)
	b.add(`mv "$stage/` + payloadSignature + `" "$stage/release/` + netdirs.ReleaseSignatureFileName + `"`)
	b.add(`mv "$stage/` + payloadPlugin + `" "$stage/release/` + netdirs.ReleasePluginTarFileName + `"`)
	b.add(`chmod 0700 "$stage/` + payloadLym + `"`)
	b.add("if [ -f " + netdirs.FarmServerName + " ]; then ln -f " + netdirs.FarmServerName + " " + netdirs.FarmPreviousServerName + "; fi")
	b.add("rm -rf " + netdirs.FarmPreviousReleaseDirName)
	b.add("if [ -d " + netdirs.ReleaseDirName + " ]; then mv " + netdirs.ReleaseDirName + " " + netdirs.FarmPreviousReleaseDirName + "; fi")
	b.add(`mv "$stage/release" ` + netdirs.ReleaseDirName)
	b.add(`mv -f "$stage/` + payloadLym + `" ` + netdirs.FarmServerName)
	b.add(`printf 'installed release %s\n' "$(field serial)"`)
	return b.text.String()
}

// WriteReleasePayload writes w the release payload of signed, which a login that asks for ReleaseInstallWord reads.
// It holds the manifest, the signature, the plugin tar at pluginTar and the lym at lym.
func WriteReleasePayload(w io.Writer, signed lymrelease.Signed, pluginTar, lym string) error {
	archive := tar.NewWriter(w)
	add := func(name string, size int64, content io.Reader) error {
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: size, Typeflag: tar.TypeReg}); err != nil {
			return fmt.Errorf("write the release payload's %s: %w", name, err)
		}
		if _, err := io.CopyN(archive, content, size); err != nil {
			return fmt.Errorf("write the release payload's %s: %w", name, err)
		}
		return nil
	}
	if err := add(payloadManifest, int64(len(signed.Manifest)), bytes.NewReader(signed.Manifest)); err != nil {
		return err
	}
	if err := add(payloadSignature, int64(len(signed.Signature)), bytes.NewReader(signed.Signature)); err != nil {
		return err
	}
	for _, part := range []struct{ name, path string }{{payloadPlugin, pluginTar}, {payloadLym, lym}} {
		file, err := os.Open(part.path)
		if err != nil {
			return fmt.Errorf("read the release payload's %s: %w", part.name, err)
		}
		info, err := file.Stat()
		if err == nil {
			err = add(part.name, info.Size(), file)
		}
		file.Close()
		if err != nil {
			return err
		}
	}
	return archive.Close()
}
