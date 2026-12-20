// setup.go writes the root-step scripts and renders the serving machine's peer setup script.

package peerengine

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/sshdest"
)

const (
	// SSHAliveSeconds is the sshd ClientAliveInterval the farm machine sets, in seconds.
	SSHAliveSeconds = 15
	// SSHAliveCount is the sshd ClientAliveCountMax the farm machine sets.
	SSHAliveCount = 3

	// setupScriptMode keeps the peer setup script to its owner.
	// Root runs the script, so it must stay the operator's own: a script another user could write would run as root.
	setupScriptMode = 0o600
	// sshdDropInDir is the directory of the sshd drop-in files.
	sshdDropInDir = "/etc/ssh/sshd_config.d"
	// sshdDropInName is the drop-in file the script owns whole.
	sshdDropInName = "10-lymfarm.conf"
	// farmVerb is the word of the lym command line that opens a farm mode, as in `lym farm entry <peer>`.
	farmVerb = "farm"
	// peerKeyCommentPrefix opens the comment of a peer's line in the farm user's authorized keys.
	peerKeyCommentPrefix = "lym-peer-"
	// highestPort is the highest TCP port number.
	highestPort = 65535
)

// farmBasePackages are the OS packages every farm machine needs.
// The peer setup script installs each one dpkg lacks.
var farmBasePackages = []string{"openssh-server", "git", "tmux"}

// RootSteps states what a machine's root steps are written for.
// The root steps are the peer setup script of a machine with the farm user and the Windows script of a WSL farm.
type RootSteps struct {
	// Port is the SSH port sshd listens on and the Windows port proxy points at WSL, a number from 1 to 65535.
	Port string
	// FarmUser writes the peer setup script, on a machine that serves under the farm user.
	FarmUser bool
	// WSL writes the Windows script, on a machine that runs in a WSL distribution.
	WSL bool
	// Distro is the name of the WSL distribution the Windows script is written for, required with WSL.
	Distro string
	// User is the operator's login name in the distribution, required with WSL.
	User string
	// Packages are the OS packages beyond farmBasePackages that the peer setup script installs.
	Packages []string
	// HubRecords is the shell pattern of the hub machine records in the distribution.
	// The Windows script's window of the farm's runs opens only on a machine whose records name no hub.
	// Empty skips that check and keeps the window open.
	HubRecords string
	// HubPathKey is the key a hub's path has in those records, which the Windows script looks for there.
	// Empty skips the hub check like an empty HubRecords.
	HubPathKey string
	// Slots are the run slots the Windows script leaves WSL's memory for beside the RAM root.
	Slots int
	// RAMRootMB is the RAM root size in MB the operator set, 0 to have the Windows script size it from WSL's memory.
	RAMRootMB int64
}

// RootStepScripts holds the paths WriteRootSteps wrote its scripts to.
type RootStepScripts struct {
	// Peer is the peer setup script, empty when none was written.
	Peer string
	// Windows is the Windows script, empty when none was written.
	Windows string
	// WindowsHost is the path at which the Windows host reaches the Windows script, empty when none was written.
	WindowsHost string
}

// WriteRootSteps writes the root-step scripts that steps names, into the peers directory beside the record.
// Each script carries no peer and no hub: the policy and the peers' keys reach sshd through the policy file alone.
// It refuses a call without Dirs.Lym or with a port outside 1 to 65535, as a wiring fault of its caller.
// It writes each script through a temporary file and a rename, and returns the paths of those it wrote.
func WriteRootSteps(dirs Dirs, steps RootSteps) (RootStepScripts, error) {
	if dirs.Lym == "" {
		return RootStepScripts{}, errors.New("write the root steps: Dirs.Lym is empty, a wiring fault: pass the path of the operator's lym")
	}
	if port, err := strconv.Atoi(steps.Port); err != nil || port < 1 || port > highestPort {
		return RootStepScripts{}, fmt.Errorf("write the root steps: RootSteps.Port %q is no port from 1 to %d, a wiring fault", steps.Port, highestPort)
	}
	var scripts RootStepScripts
	if steps.FarmUser {
		script, err := renderSetupScript(dirs, steps)
		if err != nil {
			return RootStepScripts{}, err
		}
		scripts.Peer = dirs.SetupScriptPath()
		if err := writeRootScript(scripts.Peer, script, setupScriptMode); err != nil {
			return RootStepScripts{}, fmt.Errorf("write the peer setup script: %w", err)
		}
	}
	if steps.WSL {
		if err := checkWindowsSteps(dirs, steps); err != nil {
			return RootStepScripts{}, err
		}
		scripts.Windows = dirs.WindowsSetupScriptPath()
		if err := writeRootScript(scripts.Windows, renderWindowsSetupScript(dirs, steps), windowsScriptMode); err != nil {
			return RootStepScripts{}, fmt.Errorf("write the Windows script: %w", err)
		}
		scripts.WindowsHost = windowsHostPath(steps.Distro, scripts.Windows)
	}
	return scripts, nil
}

// writeRootScript writes content to target with mode, through a temporary file and a rename.
func writeRootScript(target, content string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return fmt.Errorf("make the peers directory: %w", err)
	}
	if err := records.WriteFile(target, []byte(content), mode); err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}
	return nil
}

// SetupPort returns the sshd port this machine's offers name, and false while the record holds none.
func (r Record) SetupPort() (string, bool) {
	return r.SSHPort, r.SSHPort != ""
}

// normalizePort returns text as a port number without leading zeros, and false when it is no number from 1 to 65535.
func normalizePort(text string) (string, bool) {
	port, err := strconv.Atoi(text)
	if err != nil || port < 1 || port > highestPort {
		return "", false
	}
	return strconv.Itoa(port), true
}

// destinationPort returns the usable port of an ssh destination, and false when it names none.
func destinationPort(destination string) (string, bool) {
	endpoint, ok := sshdest.Parse(destination)
	if !ok {
		return "", false
	}
	return normalizePort(endpoint.Port)
}

// storeSetupDestination records destination as the one this machine's offers name.
// It also records a port when the record holds none.
// That port is the one of the destination the record held before, else this destination's.
// It changes nothing when the record names that destination and holds a port.
// It refuses a destination that logs in as another user than the farm user, and one without a usable port.
func storeSetupDestination(dirs Dirs, destination string) error {
	const wayForward = "way forward: pass --ssh ssh://" + netdirs.FarmUserName + "@<host>:<port> with a port from 1 to 65535"
	endpoint, ok := sshdest.Parse(destination)
	if !ok || endpoint.User != netdirs.FarmUserName {
		return fmt.Errorf("the destination %q does not log in as the farm user %s; %s", destination, netdirs.FarmUserName, wayForward)
	}
	port, usable := destinationPort(destination)
	if !usable {
		return fmt.Errorf("the destination %q names no port from 1 to 65535; %s", destination, wayForward)
	}
	return records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		if current.SSH == destination && current.SSHPort != "" {
			return current, nil
		}
		next := dropFreedParks(dirs, current)
		next.SSH = destination
		if next.SSHPort == "" {
			next.SSHPort = port
			if earlier, held := destinationPort(current.SSH); held {
				next.SSHPort = earlier
			}
		}
		return next, nil
	})
}

// shellQuote returns s as one word of a POSIX shell: wrapped in single quotes, with each quote in it escaped.
// It quotes the words of a script or an authorized keys command, never a command line typed into a terminal pane.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// authorizedKey returns the type and base64 data of publicKey, parsed and marshaled again.
// No option, comment or second line of an offer's key reaches the line the keys mode prints.
func authorizedKey(publicKey string) (string, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		return "", fmt.Errorf("parse public key: %w", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
}

// keysCommandPath returns the keys wrapper sshd runs for the farm user's authorized keys.
func keysCommandPath() string {
	return path.Join(netdirs.FarmLoginDir, netdirs.FarmKeysName)
}

// sshdDropInText returns the sshd drop-in the script owns whole.
// It ends in the Match block, so no setting after it applies to the farm user alone.
func sshdDropInText(port string) string {
	return strings.Join([]string{
		"Port " + port,
		"PermitRootLogin no",
		"GatewayPorts no",
		"AllowTcpForwarding remote",
		// A setting apart from AllowTcpForwarding that defaults to yes: no peer's key may reach a unix-socket forward.
		"AllowStreamLocalForwarding no",
		"ClientAliveInterval " + strconv.Itoa(SSHAliveSeconds),
		"ClientAliveCountMax " + strconv.Itoa(SSHAliveCount),
		"Match User " + netdirs.FarmUserName,
		"AuthorizedKeysCommand " + keysCommandPath() + " %u",
		"AuthorizedKeysCommandUser " + netdirs.FarmUserName,
		"",
	}, "\n")
}

// keysWrapperScript returns the program sshd runs as the farm user to ask for the authorized keys of a user who logs in.
// It prints nothing unless the user is the farm user, and then runs the farm user's lym in its keys mode.
// The farm user's lym thereby never runs as root.
func keysWrapperScript(installDir string) string {
	var b scriptBuilder
	b.add("#!/bin/sh")
	b.add("# The farm user's authorized keys command, which the peer setup script writes owned by root.")
	b.add("# sshd runs it as the farm user, given the user who logs in, and reads the key lines it prints.")
	b.add(`[ "$1" = ` + netdirs.FarmUserName + " ] || exit 0")
	b.add("exec " + shellQuote(path.Join(installDir, netdirs.FarmServerName)) + " " + farmVerb + " " + FarmKeysMode + ` "$1"`)
	return b.text.String()
}

// serverLockLines returns the shell lines that take the farm server's lock in the install directory, the working one.
// They end a server that holds it first, and wait a bounded time for it to let go.
// The lock stays held on descriptor 9 until the shell ends.
// retry is the step that the refusal of a server that does not let go names after ending it.
func serverLockLines(retry string) []string {
	lock := netdirs.FarmServerLockName
	return []string{
		"exec 9>>" + lock,
		"if ! flock -n 9; then",
		"  pid=$(cat " + netdirs.FarmServerPidName + " 2>/dev/null || true)",
		`  case "$pid" in *[!0-9]*) pid= ;; esac`,
		`  if [ -n "$pid" ]; then kill -TERM "$pid" 2>/dev/null || true; fi`,
		"  if ! flock -w 60 9; then",
		`    if [ -n "$pid" ]; then`,
		`      echo "the farm server with pid $pid still holds ` + lock + `; way forward: end that process, then ` + retry + `" >&2`,
		"    else",
		`      echo "the farm server holds ` + lock + ` and has written no pid yet; way forward: end its process, then ` + retry + `" >&2`,
		"    fi",
		"    exit 1",
		"  fi",
		"fi",
	}
}

// installServerScript returns the program the farm user runs to install the lym piped to its stdin as the farm server.
// It holds the server's lock from its first step to the rename, ending a server that holds it first.
func installServerScript() string {
	lines := append([]string{"set -eu", "cd " + netdirs.FarmInstallDir}, serverLockLines("run this script again")...)
	return strings.Join(append(lines,
		"tmp=$(mktemp "+netdirs.FarmServerName+".XXXXXX)",
		`cat >"$tmp"`,
		`chmod 0700 "$tmp"`,
		"if [ -f "+netdirs.FarmServerName+` ] && cmp -s "$tmp" `+netdirs.FarmServerName+"; then",
		`  rm -f "$tmp"`,
		"else",
		`  mv -f "$tmp" `+netdirs.FarmServerName,
		"fi",
		"",
	), "\n")
}

// scriptBuilder collects the lines of the setup script.
type scriptBuilder struct {
	text strings.Builder
}

// add appends one line.
func (b *scriptBuilder) add(line string) {
	b.text.WriteString(line + "\n")
}

// refuseWhen appends a check that prints message to stderr and ends the script when condition holds.
func (b *scriptBuilder) refuseWhen(condition, message string) {
	b.add("if " + condition + "; then")
	b.add("  printf '%s\\n' " + shellQuote(message) + " >&2")
	b.add("  exit 1")
	b.add("fi")
}

// writeFile appends the steps that write content to target, owned by owner with mode.
// The steps write through a temporary file in the target's directory.
// owner is empty to leave the file to the user running the script.
func (b *scriptBuilder) writeFile(target, content, mode, owner string) {
	b.add(`file=$(mktemp ` + path.Dir(target) + `/.tmp-XXXXXX)`)
	b.add(`printf '%s' ` + shellQuote(content) + ` >"$file"`)
	if owner != "" {
		b.add(`chown ` + owner + ` "$file"`)
	}
	b.add(`chmod ` + mode + ` "$file"`)
	b.add(`mv -f "$file" ` + target)
}

// renderSetupScript returns the peer setup script.
// The script sets sshd to listen on steps.Port and to ask for the farm user's keys.
// The script holds no policy and no peer key, and runs nothing the farm user can write as root:
// each command in the install directory runs behind runuser, and the installed lym is only read as root.
func renderSetupScript(dirs Dirs, steps RootSteps) (string, error) {
	trust, linked, err := lymrelease.Trusted(dirs.Release)
	if err != nil {
		return "", fmt.Errorf("read the release key this machine trusts: %w", err)
	}
	var trusted ed25519.PublicKey
	if linked {
		trusted = trust.Key
	}
	scriptPath := dirs.SetupScriptPath()
	uid, gid := strconv.Itoa(os.Getuid()), strconv.Itoa(os.Getgid())
	sshDir := `"$home/.ssh"`
	runAsFarmUser := "runuser -u " + netdirs.FarmUserName + " -- "

	farmUserWayForward := "run `useradd --create-home --shell /bin/bash " + netdirs.FarmUserName + "` as root, then run this script again"
	if steps.WSL {
		farmUserWayForward = "run the Windows script " + windowsHostPath(steps.Distro, dirs.WindowsSetupScriptPath()) +
			" from Windows, which creates it, then run this script again"
	}

	packages := slices.Clone(farmBasePackages)
	for _, name := range steps.Packages {
		if !slices.Contains(packages, name) {
			packages = append(packages, name)
		}
	}
	quotedPackages := make([]string, len(packages))
	for i, name := range packages {
		quotedPackages[i] = shellQuote(name)
	}

	var b scriptBuilder
	b.add("# Peer setup script written by `lym peer start`; run it as root inside the distribution that serves:")
	b.add("#   sudo sh " + scriptPath)
	b.add("set -eu")
	b.add("revision=" + strconv.Itoa(PeerSetupRevision))

	b.refuseWhen(`[ "$(id -u)" -ne 0 ]`, "this script must run as root; way forward: sudo sh "+scriptPath)
	b.refuseWhen("! command -v runuser >/dev/null 2>&1",
		"runuser, which util-linux ships, is missing; way forward: install util-linux, then run this script again")
	b.refuseWhen("! id "+netdirs.FarmUserName+" >/dev/null 2>&1",
		"the farm user "+netdirs.FarmUserName+" does not exist on this machine; way forward: "+farmUserWayForward)
	b.refuseWhen("[ ! -f "+shellQuote(dirs.Lym)+" ]",
		"the lym at "+dirs.Lym+" is missing; way forward: run `lym peer start` from the lym to install, which writes this script again")

	b.add("missing=")
	b.add("for package in " + strings.Join(quotedPackages, " ") + "; do")
	b.add(`  dpkg-query -W -f='${db:Status-Status}' "$package" 2>/dev/null | grep -qx installed || missing="$missing $package"`)
	b.add("done")
	b.add(`if [ -n "$missing" ]; then apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends $missing; fi`)

	b.add("install -d -m 0755 -o " + uid + " -g " + gid + " " + netdirs.FarmPolicyDir)
	b.add("install -d -m 0755 -o " + uid + " -g " + gid + " " + netdirs.FarmReleaseShareDir)
	b.add("[ -d " + netdirs.FarmInstallDir + " ] || install -d -o " + netdirs.FarmUserName + " -g " + netdirs.FarmUserName +
		" -m 0700 " + netdirs.FarmInstallDir)
	// Ahead of the server's install, so a server that starts next finds the directory its status record goes to.
	b.add("install -d -m 0755 -o " + netdirs.FarmUserName + " -g " + netdirs.FarmUserName + " " + netdirs.FarmStatusDir)
	b.add(runAsFarmUser + "sh -c " + shellQuote(installServerScript()) + " < " + shellQuote(dirs.Lym))
	// Ahead of the drop-in, whose keys command it is.
	b.add("install -d -o root -g root -m 0755 " + netdirs.FarmLoginDir)
	b.writeFile(loginPath(), LoginScript(netdirs.FarmInstallDir, trusted, lymrelease.ThisPlatform()), "0755", "root:root")
	b.writeFile(keysCommandPath(), keysWrapperScript(netdirs.FarmInstallDir), "0755", "root:root")
	// Before sshd's settings change, so a farm user's lym without the keys mode never locks the peers out.
	b.refuseWhen("! "+runAsFarmUser+keysCommandPath()+" "+netdirs.FarmUserName+" >/dev/null 2>&1",
		"the farm user's lym at "+path.Join(netdirs.FarmInstallDir, netdirs.FarmServerName)+" does not answer its keys mode, "+
			"so sshd could not ask it for the peers' keys; "+
			"way forward: run `lym peer start` on this machine with a lym of this build, which writes the policy anew, then run this script again")

	b.add("home=$(getent passwd " + netdirs.FarmUserName + " | cut -d: -f6)")
	b.refuseWhen("[ -L "+sshDir+" ]", "the farm user's .ssh is a link; way forward: remove it, then run this script again")
	b.add("install -d -o root -g root -m 0755 " + sshDir)
	b.writeFile(sshDir+"/authorized_keys", "", "0644", "root:root")
	b.add("if [ -f /root/.ssh/authorized_keys ]; then sed -i '/ " + netdirs.FarmUserName + "$/d' /root/.ssh/authorized_keys; fi")

	b.add("mkdir -p " + sshdDropInDir)
	b.add(`printf '%s' ` + shellQuote(sshdDropInText(steps.Port)) + " >" + sshdDropInDir + "/" + sshdDropInName)
	b.add("sshd -t || { printf '%s\\n' " + shellQuote("sshd rejects its configuration; way forward: fix the setting it names, then run this script again") +
		" >&2; exit 1; }")
	b.add("systemctl daemon-reload")
	b.add("if systemctl is-enabled --quiet ssh.socket; then systemctl stop ssh && systemctl restart ssh.socket; fi")
	b.add("systemctl enable --now ssh")
	b.add("systemctl restart ssh")
	b.add("ss -ltn | grep -q ':" + steps.Port + " ' || { printf '%s\\n' " + shellQuote("sshd does not listen on port "+steps.Port) + " >&2; exit 1; }")

	b.add("install -d -o root -g root -m 0755 " + netdirs.FarmSetupRecordDir)
	b.add("boot=$(cat " + netdirs.BootIDFile + " 2>/dev/null || true)")
	b.add(`file=$(mktemp ` + netdirs.FarmSetupRecordDir + `/.tmp-XXXXXX)`)
	b.add(`printf '{"revision":%s,"boot":"%s","port":"%s"}\n' "$revision" "$boot" ` + steps.Port + ` >"$file"`)
	b.add(`chown root:root "$file"`)
	b.add(`chmod 0644 "$file"`)
	b.add(`mv -f "$file" ` + path.Join(netdirs.FarmSetupRecordDir, netdirs.PeerSetupRecordName))
	b.add("echo Ready")
	return b.text.String(), nil
}
