// setup.go renders the serving machine's peer setup script from the peer record and tracks the revision last run.

package peerengine

import (
	"crypto/ed25519"
	"fmt"
	"os"
	"path"
	"path/filepath"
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

	// setupScriptMode keeps the script, which holds the policy and the peers' keys, to its owner.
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

// SetupPort returns the sshd port this machine's offers name, and false when the record names no usable destination.
// A usable port is a number from 1 to 65535, since the setup script takes nothing else of the destination.
func (r Record) SetupPort() (string, bool) {
	endpoint, ok := sshdest.Parse(r.SSH)
	if !ok {
		return "", false
	}
	port, err := strconv.Atoi(endpoint.Port)
	if err != nil || port < 1 || port > highestPort {
		return "", false
	}
	return strconv.Itoa(port), true
}

// storeSetupDestination records destination as the one this machine's offers name and rewrites the setup script.
// It changes nothing when the record names that destination already.
// It refuses a destination that logs in as another user than the farm user, and one without a usable port.
func storeSetupDestination(dirs Dirs, destination string) error {
	const wayForward = "way forward: pass --ssh ssh://" + netdirs.FarmUserName + "@<host>:<port> with a port from 1 to 65535"
	endpoint, ok := sshdest.Parse(destination)
	if !ok || endpoint.User != netdirs.FarmUserName {
		return fmt.Errorf("the destination %q does not log in as the farm user %s; %s", destination, netdirs.FarmUserName, wayForward)
	}
	if _, usable := (Record{SSH: destination}).SetupPort(); !usable {
		return fmt.Errorf("the destination %q names no port from 1 to 65535; %s", destination, wayForward)
	}
	return records.UpdateJSON(dirs.RecordPath(), dirs.recordLockPath(), func(current Record, _ bool) (Record, error) {
		if current.SSH == destination {
			return current, nil
		}
		next := dropAppliedRevokes(dirs, current)
		next.SSH = destination
		next.Setup++
		if err := writeSetupScript(dirs, next, true); err != nil {
			return Record{}, err
		}
		return next, nil
	})
}

// dropAppliedRevokes returns record without the revoked entries whose revision the applied setup script has reached.
// A missing or unreadable applied file frees nothing.
func dropAppliedRevokes(dirs Dirs, record Record) Record {
	content, err := os.ReadFile(dirs.appliedPath())
	if err != nil {
		return record
	}
	applied, err := strconv.Atoi(strings.TrimSpace(string(content)))
	if err != nil {
		return record
	}
	var kept []RevokedPeer
	for _, entry := range record.Revoked {
		if entry.Setup > applied {
			kept = append(kept, entry)
		}
	}
	record.Revoked = kept
	return record
}

// writeSetupScript writes the peer setup script for record beside the record, through a temporary file and a rename.
// It writes nothing without the farm user, without Dirs.Lym, or while the record names no usable sshd port.
func writeSetupScript(dirs Dirs, record Record, farmUser bool) error {
	if !farmUser || dirs.Lym == "" {
		return nil
	}
	port, ok := record.SetupPort()
	if !ok {
		return nil
	}
	script, err := renderSetupScript(dirs, record, port)
	if err != nil {
		return err
	}
	scriptPath := dirs.SetupScriptPath()
	if err := os.MkdirAll(filepath.Dir(scriptPath), 0o700); err != nil {
		return fmt.Errorf("make the directory of the peer setup script: %w", err)
	}
	if err := records.WriteFile(scriptPath, []byte(script), setupScriptMode); err != nil {
		return fmt.Errorf("write the peer setup script %s: %w", scriptPath, err)
	}
	return nil
}

// shellQuote returns s as one word of a POSIX shell: wrapped in single quotes, with each quote in it escaped.
// It quotes the words of a script or an authorized keys command, never a command line typed into a terminal pane.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// authorizedKey returns the type and base64 data of publicKey, parsed and marshaled again.
// No option, comment or second line of an offer's key reaches the line the script writes.
func authorizedKey(publicKey string) (string, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		return "", fmt.Errorf("parse public key: %w", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))), nil
}

// authorizedKeysText returns the farm user's authorized keys, one forced-command line for each peer of record.
// The forced command is the farm user's login, given the peer's machine name.
func authorizedKeysText(record Record) (string, error) {
	var text strings.Builder
	for _, peer := range record.Peers {
		if err := validateMachineName(peer.Name); err != nil {
			return "", err
		}
		key, err := authorizedKey(peer.PublicKey)
		if err != nil {
			return "", fmt.Errorf("peer %s: %w", peer.Name, err)
		}
		options := []string{"restrict"}
		// port-forwarding with no permitlisten would let the peer listen on every port.
		if len(peer.Hubs) > 0 {
			options = append(options, "port-forwarding")
			for _, hub := range peer.Hubs {
				options = append(options, fmt.Sprintf(`permitlisten="localhost:%d"`, hub.Port))
			}
		}
		options = append(options, fmt.Sprintf(`command="%s %s"`, loginPath(), peer.Name))
		text.WriteString(strings.Join(options, ",") + " " + key + " " + peerKeyCommentPrefix + peer.Name + "\n")
	}
	return text.String(), nil
}

// sshdDropInText returns the sshd drop-in the script owns whole.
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
		"",
	}, "\n")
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

// renderSetupScript returns the peer setup script for record, which sets sshd to listen on port.
func renderSetupScript(dirs Dirs, record Record, port string) (string, error) {
	policy, err := policyText(record)
	if err != nil {
		return "", err
	}
	keys, err := authorizedKeysText(record)
	if err != nil {
		return "", err
	}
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
	operator := uid + ":" + gid
	policyFile := path.Join(netdirs.FarmPolicyDir, netdirs.FarmPolicyFileName)
	sshDir := `"$home/.ssh"`

	var b scriptBuilder
	b.add("# Peer setup script written by lym peer; run it as root inside the distribution that serves:")
	b.add("#   sudo sh " + scriptPath)
	b.add("set -eu")
	b.add("revision=" + strconv.Itoa(record.Setup))

	b.refuseWhen(`[ "$(id -u)" -ne 0 ]`, "this script must run as root; way forward: sudo sh "+scriptPath)
	b.refuseWhen("! command -v runuser >/dev/null 2>&1",
		"runuser, which util-linux ships, is missing; way forward: install util-linux, then run this script again")
	b.refuseWhen("! id "+netdirs.FarmUserName+" >/dev/null 2>&1",
		"the farm user "+netdirs.FarmUserName+" does not exist on this machine; "+
			"way forward: run the farm setup script that `lym gate farm pair` writes on a sender, then run this script again")
	b.refuseWhen("[ ! -f "+shellQuote(dirs.Lym)+" ]",
		"the lym at "+dirs.Lym+" is missing; way forward: run a lym peer verb from the lym to install, which writes this script again")

	b.add("install -d -m 0755 -o " + uid + " -g " + gid + " " + netdirs.FarmPolicyDir)
	b.writeFile(policyFile, string(policy), "0644", operator)

	b.add("[ -d " + netdirs.FarmInstallDir + " ] || install -d -o " + netdirs.FarmUserName + " -g " + netdirs.FarmUserName +
		" -m 0700 " + netdirs.FarmInstallDir)
	// Ahead of the server's install, so a server that starts next finds the directory its status record goes to.
	b.add("install -d -m 0755 -o " + netdirs.FarmUserName + " -g " + netdirs.FarmUserName + " " + netdirs.FarmStatusDir)
	b.add("runuser -u " + netdirs.FarmUserName + " -- sh -c " + shellQuote(installServerScript()) + " < " + shellQuote(dirs.Lym))
	// Ahead of the authorized keys, whose forced command it is.
	b.add("install -d -o root -g root -m 0755 " + netdirs.FarmLoginDir)
	b.writeFile(loginPath(), LoginScript(netdirs.FarmInstallDir, trusted, lymrelease.ThisPlatform()), "0755", "root:root")

	b.add("home=$(getent passwd " + netdirs.FarmUserName + " | cut -d: -f6)")
	b.refuseWhen("[ -L "+sshDir+" ]", "the farm user's .ssh is a link; way forward: remove it, then run this script again")
	b.add("install -d -o root -g root -m 0755 " + sshDir)
	b.add(`file=$(mktemp ` + sshDir + `/.tmp-XXXXXX)`)
	b.add(`printf '%s' ` + shellQuote(keys) + ` >"$file"`)
	b.add(`chown root:root "$file"`)
	b.add(`chmod 0644 "$file"`)
	b.add(`mv -f "$file" ` + sshDir + `/authorized_keys`)
	b.add("if [ -f /root/.ssh/authorized_keys ]; then sed -i '/ " + netdirs.FarmUserName + "$/d' /root/.ssh/authorized_keys; fi")

	b.add("mkdir -p " + sshdDropInDir)
	b.add(`printf '%s' ` + shellQuote(sshdDropInText(port)) + " >" + sshdDropInDir + "/" + sshdDropInName)
	b.add("sshd -t || { printf '%s\\n' " + shellQuote("sshd rejects its configuration; way forward: fix the setting it names, then run this script again") +
		" >&2; exit 1; }")
	b.add("systemctl daemon-reload")
	b.add("if systemctl is-enabled --quiet ssh.socket; then systemctl stop ssh && systemctl restart ssh.socket; fi")
	b.add("systemctl enable --now ssh")
	b.add("systemctl restart ssh")
	b.add("ss -ltn | grep -q ':" + port + " ' || { printf '%s\\n' " + shellQuote("sshd does not listen on port "+port) + " >&2; exit 1; }")

	b.add(`file=$(mktemp ` + netdirs.FarmPolicyDir + `/.tmp-XXXXXX)`)
	b.add(`printf '%s\n' "$revision" >"$file"`)
	b.add(`chown ` + operator + ` "$file"`)
	b.add(`chmod 0644 "$file"`)
	b.add(`mv -f "$file" ` + path.Join(netdirs.FarmPolicyDir, netdirs.PeerSetupAppliedName))
	b.add("echo Ready")
	return b.text.String(), nil
}
