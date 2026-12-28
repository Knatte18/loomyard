// releases.go builds the keys, machines, plugin tars and signed releases of tests.

package netkit

import (
	"bytes"
	"context"
	"crypto/ed25519"
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
)

//go:embed installed_plugins.json
var installedPlugins []byte

// probeBound bounds one probe of a lym.
const probeBound = 2 * time.Minute

// Signer returns the release key of a fixed seed, the same key for the same seed.
func Signer(seed byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
}

// Machine returns a production machine with empty state, credential, home and temp directories.
// Its installed binary is lym.
// Its probe runs the lym it is given.
// It trusts no key until one is written for it.
func Machine(tb testing.TB, lym string) lymrelease.Machine {
	tb.Helper()
	state, temp := tb.TempDir(), tb.TempDir()
	return lymrelease.Machine{
		Dirs:       lymrelease.Dirs{State: state, Credential: filepath.Join(state, netdirs.CredentialDirName)},
		Lym:        lym,
		Home:       tb.TempDir(),
		Production: true,
		ProbeBound: probeBound,
		Probe: func(ctx context.Context, lym string) (string, error) {
			return lymrelease.RunProbe(ctx, lym, probeBound)
		},
		TempDir: func() (string, error) { return temp, nil },
	}
}

// OwnKey writes signer as machine's own release key, so the machine signs releases.
func OwnKey(tb testing.TB, machine lymrelease.Machine, signer ed25519.PrivateKey) {
	tb.Helper()
	if err := os.MkdirAll(machine.Dirs.Credential, 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := lymrelease.StoreKey(machine.Dirs, signer); err != nil {
		tb.Fatal(err)
	}
}

// Pin makes machine accept the releases of signer.
func Pin(tb testing.TB, machine lymrelease.Machine, signer ed25519.PrivateKey) {
	tb.Helper()
	pin := lymrelease.Pin{Machine: "signer", PublicKey: signer.Public().(ed25519.PublicKey)}
	if err := lymrelease.WritePin(machine.Dirs, pin); err != nil {
		tb.Fatal(err)
	}
}

// Plugin returns the ref of the plugin the installed-plugins recording names and a plugin tar.
// The tar's plugin is one file holding content.
func Plugin(tb testing.TB, content string) (lymrelease.PluginRef, []byte) {
	tb.Helper()
	var record struct {
		Plugins map[string][]struct {
			Version string `json:"version"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(installedPlugins, &record); err != nil {
		tb.Fatal(err)
	}
	var ref lymrelease.PluginRef
	for key, installs := range record.Plugins {
		ref.Name, ref.Marketplace, _ = strings.Cut(key, "@")
		ref.Version = installs[0].Version
	}
	root := tb.TempDir()
	writeFile(tb, filepath.Join(root, "plugin", "content"), []byte(content))
	var tar bytes.Buffer
	files := []lymrelease.PluginFile{{Path: "plugin/content", Mode: lymrelease.ModeRegular}}
	if _, err := lymrelease.WritePluginTar(&tar, root, "plugin", files); err != nil {
		tb.Fatal(err)
	}
	return ref, tar.Bytes()
}

// Release returns a release of this platform signed by signer.
// It holds the binary at path lym and the plugin ref whose tar is pluginTar.
func Release(
	tb testing.TB, signer ed25519.PrivateKey, serial uint64, commit, lym string, ref lymrelease.PluginRef, pluginTar []byte,
) lymrelease.Signed {
	tb.Helper()
	sum, err := lymrelease.FileSHA256(lym)
	if err != nil {
		tb.Fatal(err)
	}
	dir := tb.TempDir()
	if _, err := lymrelease.ExtractPluginTar(bytes.NewReader(pluginTar), dir); err != nil {
		tb.Fatal(err)
	}
	files, err := lymrelease.DiskTree(dir)
	if err != nil {
		tb.Fatal(err)
	}
	signed, err := lymrelease.Sign(lymrelease.Manifest{
		Commit: commit, Serial: serial, Platform: lymrelease.ThisPlatform(), Plugin: ref,
		LymSHA256: sum, PluginTreeHash: lymrelease.TreeHash(files),
	}, signer)
	if err != nil {
		tb.Fatal(err)
	}
	return signed
}

// Hold writes signed and its plugin tar into machine's release directory.
func Hold(tb testing.TB, machine lymrelease.Machine, signed lymrelease.Signed, pluginTar []byte) {
	tb.Helper()
	dir := machine.Dirs.ReleaseDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := lymrelease.WriteRelease(dir, signed, bytes.NewReader(pluginTar)); err != nil {
		tb.Fatal(err)
	}
}

// HoldOnFarm writes a release with serial of the binary at lym into installDir, a farm server's install directory.
// Signer(1) signs it.
func HoldOnFarm(tb testing.TB, installDir, lym string, serial uint64) {
	tb.Helper()
	ref, pluginTar := Plugin(tb, "the plugin of the release")
	farm := lymrelease.Machine{Dirs: lymrelease.Dirs{State: installDir}}
	Hold(tb, farm, Release(tb, Signer(1), serial, "c0ffee", lym, ref, pluginTar), pluginTar)
}

// RecordPlugin puts the installed-plugins recording under the home directory home, as Claude Code keeps its record.
func RecordPlugin(tb testing.TB, home string) {
	tb.Helper()
	writeFile(tb, filepath.Join(home, lymrelease.InstalledPluginsPath), installedPlugins)
}

// ProbedCommit returns the commit the probe of the built lym at path lym names.
func ProbedCommit(tb testing.TB, lym string) string {
	tb.Helper()
	commit, err := lymrelease.RunProbe(context.Background(), lym, probeBound)
	if err != nil {
		tb.Fatal(err)
	}
	return commit
}

// writeFile writes content to path, readable by its owner alone, making the directories above it.
func writeFile(tb testing.TB, path string, content []byte) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		tb.Fatal(err)
	}
}
