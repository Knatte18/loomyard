// peerengine_test.go covers the key lines, the root step scripts and the policy file's upkeep.

package peerengine_test

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"unicode/utf16"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

const (
	trustedSeed = 1
	otherSeed   = 2
	hubOne      = "git@example.com:org/one.git"
	hubTwo      = "git@example.com:org/two.git"
	hubThree    = "git@example.com:org/three.git"
	hubFour     = "git@example.com:org/four.git"
)

// machineDirs returns the directories of a machine whose own release key is the key of seed, or of no key when seed is 0.
// Its policy directory exists only when withPolicyDir is set.
// It starts in boot "boot-1" with no root step recorded.
func machineDirs(t *testing.T, seed byte, withPolicyDir bool) peerengine.Dirs {
	t.Helper()
	state := t.TempDir()
	policyDir := filepath.Join(t.TempDir(), "policy")
	if withPolicyDir {
		if err := os.Mkdir(policyDir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	dirs := peerengine.Dirs{
		Release:        lymrelease.Dirs{State: state, Credential: filepath.Join(state, netdirs.CredentialDirName)},
		State:          state,
		PolicyFile:     filepath.Join(policyDir, netdirs.FarmPolicyFileName),
		SetupRecordDir: filepath.Join(t.TempDir(), "setup"),
		BootIDFile:     filepath.Join(t.TempDir(), "boot_id"),
	}
	setBoot(t, dirs, "boot-1")
	if seed != 0 {
		if err := os.MkdirAll(dirs.Release.Credential, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := lymrelease.StoreKey(dirs.Release, netkit.Signer(seed)); err != nil {
			t.Fatal(err)
		}
	}
	return dirs
}

// setBoot makes the machine of dirs run in the boot with the given id.
func setBoot(t *testing.T, dirs peerengine.Dirs, boot string) {
	t.Helper()
	if err := os.WriteFile(dirs.BootIDFile, []byte(boot+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writePeerSetupRecord writes the peer setup record that the script of the given revision leaves after a run in boot.
// It writes the JSON the script prints, with the port 22.
func writePeerSetupRecord(t *testing.T, dirs peerengine.Dirs, revision int, boot string) {
	t.Helper()
	if err := os.MkdirAll(dirs.SetupRecordDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf("{\"revision\":%d,\"boot\":%q,\"port\":\"22\"}\n", revision, boot)
	if err := os.WriteFile(filepath.Join(dirs.SetupRecordDir, netdirs.PeerSetupRecordName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// peerWord returns what the machine called name, which serves under a farm user, says of itself to the machine "home".
func peerWord(t *testing.T, name string) peerengine.Offer {
	t.Helper()
	word, err := peerengine.BuildOffer(machineDirs(t, 0, false), peerengine.OfferRequest{
		Machine: name, Peer: "home", SSH: "lymfarm@" + name + ".example", Mode: peerengine.ModeFarmUser,
	})
	if err != nil {
		t.Fatalf("BuildOffer(%s) failed: %v", name, err)
	}
	return word
}

// naming returns word with origins as the hubs it names.
func naming(word peerengine.Offer, origins ...string) peerengine.Offer {
	word.Hubs = nil
	for _, origin := range origins {
		word.Hubs = append(word.Hubs, peerengine.OfferHub{Origin: origin})
	}
	return word
}

// join joins the machine of dirs, or changes its join, as request names, and returns what it recorded.
func join(t *testing.T, dirs peerengine.Dirs, request peerengine.JoinRequest) peerengine.JoinResult {
	t.Helper()
	result, err := peerengine.Join(dirs, request)
	if err != nil {
		t.Fatalf("Join() failed: %v", err)
	}
	return result
}

// joinFarm joins a farm-user machine of dirs to run tier runs for every linked sender.
func joinFarm(t *testing.T, dirs peerengine.Dirs) {
	t.Helper()
	join(t, dirs, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{All: true}, FarmUser: true})
}

// decodeCommands returns the PowerShell commands the Windows script hands -EncodedCommand, in order:
// the logon command and then the registration of the status feed.
func decodeCommands(t *testing.T, windows string) (logon, feed string) {
	t.Helper()
	matches := regexp.MustCompile(`-EncodedCommand ([A-Za-z0-9+/=]+)`).FindAllStringSubmatch(windows, -1)
	if len(matches) != 2 {
		t.Fatalf("the Windows script holds %d encoded commands; want the logon steps and the feed's registration", len(matches))
	}
	var commands [2]string
	for at, match := range matches {
		raw, err := base64.StdEncoding.DecodeString(match[1])
		if err != nil {
			t.Fatalf("decode an encoded command: %v", err)
		}
		units := make([]uint16, len(raw)/2)
		for i := range units {
			units[i] = binary.LittleEndian.Uint16(raw[2*i:])
		}
		commands[at] = string(utf16.Decode(units))
	}
	return commands[0], commands[1]
}

func TestSeveralSendersShareTheMachinesOnePool(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name         string
		peers, slots int
		want         int
	}{
		{"NoPeer", 0, 3, 0},
		{"TwoSendersUnderOnePoolOfThree", 2, 3, 3},
		{"APoolOfZero", 2, 0, 1},
		{"ANegativePool", 1, -2, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			policy := peerengine.Policy{Slots: tt.slots, Peers: make([]peerengine.PolicyPeer, tt.peers)}
			record := peerengine.Record{Joined: true, FarmAll: true, Slots: tt.slots, Peers: make([]peerengine.Peer, tt.peers)}
			if got := policy.Pool(); got != tt.want {
				t.Errorf("Policy.Pool() of %d peers and %d slots = %d; want %d", tt.peers, tt.slots, got, tt.want)
			}
			if got := record.Pool(); got != tt.want {
				t.Errorf("Record.Pool() of %d peers and %d slots = %d; want %d", tt.peers, tt.slots, got, tt.want)
			}
		})
	}
}

func TestKeyLinesHoldEachLinkedPeerToItsForcedCommandAndPorts(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	t.Run("EachCoveredPeerHasOneLine", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		joinFarm(t, dirs)
		alpha, beta, gamma := peerWord(t, "alpha"), peerWord(t, "beta"), peerWord(t, "gamma")
		alphaKey, betaKey, gammaKey := alpha.PublicKey, beta.PublicKey, gamma.PublicKey
		// Gamma's key carries an option and a second key line after it.
		gamma.PublicKey += ` evil" command="/bin/sh -c x"` + "\nssh-ed25519 AAAAsecond"
		farmkit.LinkPeer(t, dirs, true, naming(alpha, hubOne, hubTwo))
		farmkit.LinkPeer(t, dirs, true, beta)
		farmkit.LinkPeer(t, dirs, true, naming(gamma, hubThree))
		// The record, which an own-user machine reads as its policy, holds each key as the peer gave it.
		policy, err := peerengine.ReadRecordPolicy(dirs.RecordPath())
		if err != nil {
			t.Fatalf("ReadRecordPolicy() failed: %v", err)
		}

		got, err := peerengine.KeyLines(policy)

		if err != nil {
			t.Fatalf("KeyLines() failed: %v", err)
		}
		want := `restrict,port-forwarding,permitlisten="localhost:42100",permitlisten="localhost:42101",` +
			`command="/usr/local/lib/lymfarm/login alpha" ` + alphaKey + " lym-peer-alpha\n" +
			`restrict,command="/usr/local/lib/lymfarm/login beta" ` + betaKey + " lym-peer-beta\n" +
			`restrict,port-forwarding,permitlisten="localhost:42102",` +
			`command="/usr/local/lib/lymfarm/login gamma" ` + gammaKey + " lym-peer-gamma\n"
		if got != want {
			t.Errorf("KeyLines() = %q; want %q", got, want)
		}
	})

	t.Run("PeerOfAnEarlierBuildsPolicyWithoutAKeyIsRefused", func(t *testing.T) {
		t.Parallel()
		const earlierPolicy = `{"serving_off":false,"peers":[{"name":"alpha","hubs":[],"slots":1}]}`
		var policy peerengine.Policy
		if err := json.Unmarshal([]byte(earlierPolicy), &policy); err != nil {
			t.Fatal(err)
		}

		lines, err := peerengine.KeyLines(policy)

		if err == nil || lines != "" || !strings.Contains(err.Error(), "lym peer start") {
			t.Errorf("KeyLines() = %q, %v; want no line and a refusal naming `lym peer start`", lines, err)
		}
	})
}

func TestRootStepScriptsCarryNoPeerDataAndRunNoFarmUserFileAsRoot(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	dirs := machineDirs(t, trustedSeed, true)
	// The quote in the path pins the quoting of a word the peer setup script runs as root.
	const lym = "/opt/operator's/lym"
	dirs.Lym = lym
	alpha, beta := peerWord(t, "alpha"), peerWord(t, "beta")
	farmkit.LinkPeer(t, dirs, true, naming(alpha, hubOne, hubTwo))
	farmkit.LinkPeer(t, dirs, true, naming(beta, hubThree))
	alphaKey, betaKey := alpha.PublicKey, beta.PublicKey
	const distro, operator = "Ubuntu-24.04", "operator"
	scripts, err := peerengine.WriteRootSteps(dirs, peerengine.RootSteps{
		Port: "2222", FarmUser: true, WSL: true, Farm: true, Distro: distro, User: operator, Slots: 4,
	})
	if err != nil {
		t.Fatalf("WriteRootSteps() failed: %v", err)
	}
	if scripts.Peer != dirs.SetupScriptPath() || scripts.Windows != dirs.WindowsSetupScriptPath() {
		t.Fatalf("WriteRootSteps() = %+v; want the paths %s and %s", scripts, dirs.SetupScriptPath(), dirs.WindowsSetupScriptPath())
	}
	readScript := func(t *testing.T, path string) string {
		t.Helper()
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}

	t.Run("PeerSetupScript", func(t *testing.T) {
		t.Parallel()
		info, err := os.Stat(scripts.Peer)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("peer setup script mode = %v; want 0600", info.Mode().Perm())
		}
		script := readScript(t, scripts.Peer)

		for _, unwanted := range []string{"alpha", "beta", strings.Fields(alphaKey)[1], strings.Fields(betaKey)[1],
			`"serving_off"`, `"public_key"`, "example.com"} {
			if strings.Contains(script, unwanted) {
				t.Errorf("the peer setup script holds %q; want no peer, key or policy text", unwanted)
			}
		}
		for _, want := range []string{
			"revision=3\n",
			`"$revision" "$boot" 2222 '` + releaseKeyText(trustedSeed) + `' >"$file"`,
			"Match User lymfarm\nAuthorizedKeysCommand /usr/local/lib/lymfarm/keys %u\nAuthorizedKeysCommandUser lymfarm\n",
			"printf '%s' '' >\"$file\"\nchown root:root \"$file\"\nchmod 0644 \"$file\"\nmv -f \"$file\" \"$home/.ssh\"/authorized_keys\n",
			"runuser -u lymfarm -- sh -c '",
			"' < '/opt/operator'\\''s/lym'\n",
		} {
			if !strings.Contains(script, want) {
				t.Errorf("the peer setup script lacks %q", want)
			}
		}
		check := strings.Index(script, "runuser -u lymfarm -- /usr/local/lib/lymfarm/keys lymfarm >/dev/null")
		dropIn := strings.Index(script, "Match User lymfarm")
		if check < 0 || dropIn < 0 || check > dropIn {
			t.Errorf("the keys check stands at %d and the drop-in at %d; want the check first", check, dropIn)
		}

		if !strings.Contains(script, "/var/lib/lymfarm/") {
			t.Fatal("the peer setup script names nothing under /var/lib/lymfarm/, so the check below proves nothing")
		}
		quoted := regexp.MustCompile(`'(?:[^']|'\\'')*'`)
		for line := range strings.Lines(quoted.ReplaceAllString(script, "''")) {
			if strings.HasPrefix(line, "runuser -u lymfarm") {
				continue
			}
			words := strings.Fields(line)
			for i, word := range words {
				if strings.HasPrefix(word, "/var/lib/lymfarm/") && (i == 0 || slices.Contains([]string{"exec", "sh", ";", "&&", "||", "|"}, words[i-1])) {
					t.Errorf("root runs %s in the line %q; want the farm user's files run behind runuser", word, strings.TrimSpace(line))
				}
			}
		}
	})

	t.Run("WindowsScript", func(t *testing.T) {
		t.Parallel()
		windows := readScript(t, scripts.Windows)

		if strings.Contains(strings.ReplaceAll(windows, "\r\n", ""), "\n") {
			t.Error("the Windows script holds a line ending that is no CRLF")
		}
		for _, line := range strings.Split(windows, "\r\n") {
			if len(line) > 8191 {
				t.Errorf("a Windows script line is %d characters; want at most 8191, which cmd reads", len(line))
			}
		}
		for _, unwanted := range []string{"example.com", "openssh-server", "tmux", "apt-get",
			"authorized_keys", "sshd_config", "PermitRootLogin"} {
			if strings.Contains(windows, unwanted) {
				t.Errorf("the Windows script holds %q; want no hub origin, package, SSH key or sshd setting", unwanted)
			}
		}
		if regexp.MustCompile(`\bgit\b`).MatchString(windows) {
			t.Error("the Windows script names the package git; want no package")
		}
		logon, feed := decodeCommands(t, windows)
		if got := strings.Count(windows+feed, "Register-ScheduledTask"); got != 2 ||
			!strings.Contains(windows, "-TaskName 'lym farm logon'") || !strings.Contains(feed, "-TaskName 'lym tailnet feed'") {
			t.Errorf("the Windows script registers %d tasks; want 'lym farm logon' and 'lym tailnet feed'", got)
		}
		fed := `tailscale status --json | wsl.exe -d ` + distro + ` -u ` + operator + ` --exec "/opt/operator''s/lym" farm tailnet-feed`
		if !strings.Contains(feed, fed) {
			t.Errorf("the feed's registration %q lacks %q", feed, fed)
		}
		for _, want := range []string{
			"Unregister-ScheduledTask", "lymfarm-setup.cmd", "lymfarm SSH", "-LogonType Interactive", "-RunLevel Highest",
			// A RAM root of the least 16384 MB beside 4 slots of 2048 MB and 4096 MB for the distribution: 28 GB.
			// Windows keeps 8192 MB of the host's memory.
			"$gb=[Math]::Max([int64]28,[int64][Math]::Floor(($hostmb-8192)/1024))", "elseif ($have -lt $gb*1024)",
			"'vmIdleTimeout=-1','swap=0'", "$keys+=('memory='+$gb+'GB')",
			"case $r in ''|*[!0-9]*) echo cannot read the size of /srv/lf >&2; exit 1;; esac;",
			"s=0; [ $s -gt 0 ] || s=$(( $(awk '/^MemTotal:/ {print $2}' /proc/meminfo) / 1024 - 12288 )); [ $s -ge 16384 ] || s=16384;",
			"[ $s -le 16384 ] || [ $s -le $m ] || {",
			"if mountpoint -q /srv/lf; then mount -o remount,size=${s}m /srv/lf; else mount /srv/lf; fi",
			`\042ram_root_mb\042:%%s\175\n' $r >$f`,
		} {
			if !strings.Contains(windows, want) {
				t.Errorf("the Windows script lacks %q", want)
			}
		}
		for line := range strings.Lines(windows) {
			if strings.Contains(line, "windows-setup.json") && !strings.HasPrefix(line, "if not defined failed wsl ") {
				t.Errorf("the line that writes the setup record is %q; want it behind the no-failure check", line)
			}
		}
		lines := strings.Split(strings.TrimSpace(windows), "\r\n")
		wantLast := `wsl.exe -d ` + distro + ` -u ` + operator + ` -e "` + lym + `" peer start & pause`
		if got := lines[len(lines)-1]; got != wantLast {
			t.Errorf("the Windows script's last line = %q; want %q", got, wantLast)
		}

		for _, want := range []string{
			"tailscale ip -4", "listenport=42099 listenaddress=$tail", "listenport=2222 listenaddress=0.0.0.0",
			"'/c title lym farm - keep open & wsl.exe -d " + distro + " -u " + operator + ` -e sh "` + dirs.FarmWindowScriptPath() + `"'`,
		} {
			if !strings.Contains(logon, want) {
				t.Errorf("the logon command lacks %q", want)
			}
		}
		// The windows an earlier script opened are closed, and the one window that replaces them is not.
		earlier := "-d " + distro + " -u " + operator + " -e sleep infinity|-d " + distro + " -u lymfarm -e /var/lib/lymfarm/lym farm watch"
		if !strings.Contains(windows, "$_.CommandLine -match '"+earlier+"'") {
			t.Errorf("the Windows script closes no window by %q", earlier)
		}
		if match := regexp.MustCompile(earlier).FindString(logon); match != "" {
			t.Errorf("the logon command holds %q, by which the Windows script closes earlier windows; want its own window kept", match)
		}
		for _, name := range []string{"distro", "user", "farmuser", "port", "disc", "task", "log", "window", "windowscript",
			"minutes", "earlier", "keeper", "keeperhold", "logon", "earlierwindows", "install", "toolchains",
			"ramroot", "ramsize", "override", "least", "runsmb", "rootmb", "slots", "wslgb", "windowsreservemb", "meminfo",
			"recorddir", "recordfile", "revision", "lym", "feedtask", "feedregister", "logonpurpose", "mode"} {
			if placeholder := "{" + name + "}"; strings.Contains(windows, placeholder) || strings.Contains(logon, placeholder) {
				t.Errorf("the Windows script or its logon command still holds the placeholder %s", placeholder)
			}
		}
		calls := strings.Split(logon, "wsl.exe")[1:]
		if len(calls) == 0 {
			t.Error("the logon command calls no wsl.exe")
		}
		for _, call := range calls {
			if !strings.HasPrefix(call, " -d "+distro+" -u "+operator+" ") {
				t.Errorf("a wsl.exe call of the logon command continues %q; want it to run as the operator's user %s", call[:min(len(call), 40)], operator)
			}
		}
	})

	t.Run("WindowsScriptOfNoFarm", func(t *testing.T) {
		t.Parallel()
		feedDirs := machineDirs(t, trustedSeed, true)
		feedDirs.Lym = lym
		written, err := peerengine.WriteRootSteps(feedDirs, peerengine.RootSteps{
			Port: "2222", WSL: true, Distro: distro, User: operator,
		})
		if err != nil {
			t.Fatalf("WriteRootSteps() failed: %v", err)
		}
		windows := readScript(t, written.Windows)

		logon, feed := decodeCommands(t, windows)
		if got := strings.Count(windows+feed, "Register-ScheduledTask"); got != 2 {
			t.Errorf("the script of no farm registers %d tasks; want both", got)
		}
		if !strings.Contains(logon, "listenport=42099 listenaddress=$tail") {
			t.Error("the logon command of no farm points no discovery port")
		}
		for _, unwanted := range []string{"useradd", ".wslconfig", "powercfg", "listenport=2222", "farm window"} {
			if strings.Contains(windows+logon, unwanted) {
				t.Errorf("the script of no farm holds %q; want no farm user, memory, SSH port or window step", unwanted)
			}
		}
		if _, err := os.Stat(feedDirs.FarmWindowScriptPath()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat of the farm window's script = %v; want none written", err)
		}
	})
}

func TestPolicyFileFollowsEveryChange(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	// One word per peer name, so a second link of a peer keeps its key.
	var wordsLock sync.Mutex
	words := map[string]peerengine.Offer{}
	wordOf := func(t *testing.T, peer string) peerengine.Offer {
		t.Helper()
		wordsLock.Lock()
		defer wordsLock.Unlock()
		if _, made := words[peer]; !made {
			words[peer] = peerWord(t, peer)
		}
		return words[peer]
	}
	link := func(t *testing.T, dirs peerengine.Dirs, peer string, farmUser bool, hubs ...string) {
		t.Helper()
		farmkit.LinkPeer(t, dirs, farmUser, naming(wordOf(t, peer), hubs...))
	}
	readPolicy := func(t *testing.T, path string) peerengine.Policy {
		t.Helper()
		policy, err := peerengine.ReadPolicy(path)
		if err != nil {
			t.Fatalf("ReadPolicy(%s) failed: %v", path, err)
		}
		return policy
	}
	hub := func(name string) string { return "git@example.com:org/" + name + ".git" }
	portOf := func(t *testing.T, dirs peerengine.Dirs, peer string) int {
		t.Helper()
		entry, accepted := readPolicy(t, dirs.PolicyFile).Accepts(peer)
		if !accepted || len(entry.Hubs) == 0 {
			t.Fatalf("Accepts(%s) = %v, %v; want a peer with a hub", peer, entry, accepted)
		}
		return entry.Hubs[0].Port
	}

	t.Run("FarmUserMachineKeepsPolicyThroughLinkSlotsJoinAndBlock", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		joinFarm(t, dirs)
		// A lym is in place, which once made every verb write a setup script.
		dirs.Lym = "/unused/lym"

		link(t, dirs, "alpha", true, hubOne, hubTwo)
		want := peerengine.Policy{FarmAll: true, Peers: []peerengine.PolicyPeer{{
			Name:      "alpha",
			PublicKey: wordOf(t, "alpha").PublicKey,
			Hubs:      []peerengine.AcceptedHub{{Origin: hubOne, Port: 42100}, {Origin: hubTwo, Port: 42101}},
		}}}
		if diff := cmp.Diff(want, readPolicy(t, dirs.PolicyFile)); diff != "" {
			t.Errorf("policy after linking alpha mismatch (-want +got):\n%s", diff)
		}
		info, err := os.Stat(dirs.PolicyFile)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o644 {
			t.Errorf("policy file mode = %v; want 0644", info.Mode().Perm())
		}

		link(t, dirs, "beta", true, hubThree)
		policy := readPolicy(t, dirs.PolicyFile)
		beta, accepted := policy.Accepts("beta")
		if !accepted || len(beta.Hubs) != 1 || beta.Hubs[0].Port != 42102 {
			t.Errorf("Accepts(beta) = %v, %v; want hub three pinned to 42102", beta, accepted)
		}
		if _, replaced, write, err := peerengine.SetSlots(dirs, 3, true); err != nil || write != peerengine.PolicyWritten || replaced != 0 {
			t.Fatalf("SetSlots(3) = replaced %d, %v, %v; want replaced 0, PolicyWritten", replaced, write, err)
		}
		policy = readPolicy(t, dirs.PolicyFile)
		if beta, _ := policy.Accepts("beta"); policy.Slots != 3 || len(beta.Hubs) != 1 || beta.Hubs[0].Port != 42102 {
			t.Errorf("policy after SetSlots = %+v; want a pool of 3 with beta's hub three kept at 42102", policy)
		}

		dropped := join(t, dirs, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{Machines: []string{"beta"}}, FarmUser: true})
		if dropped.Policy != peerengine.PolicyWritten {
			t.Fatalf("Join(farm for beta) policy write = %v; want PolicyWritten", dropped.Policy)
		}
		narrowed := readPolicy(t, dirs.PolicyFile)
		if _, accepted := narrowed.Accepts("alpha"); accepted || narrowed.ServingOff {
			t.Errorf("policy of a farm role for beta = %+v; want serving on and beta alone", narrowed)
		}
		join(t, dirs, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{}, FarmUser: true})
		if !readPolicy(t, dirs.PolicyFile).ServingOff {
			t.Error("policy of a machine with no farm role has ServingOff false; want true")
		}
		joinFarm(t, dirs)

		// Alpha is blocked in boot-1, which holds ports 42100 and 42101.
		if _, _, err := peerengine.BlockPeer(dirs, "alpha", true); err != nil {
			t.Fatalf("BlockPeer(alpha) failed: %v", err)
		}
		policy = readPolicy(t, dirs.PolicyFile)
		if _, accepted := policy.Accepts("alpha"); accepted || cmp.Diff([]string{"alpha"}, policy.Blocked) != "" {
			t.Errorf("policy after blocking alpha = %+v; want alpha blocked and not accepted", policy)
		}
		if _, err := peerengine.UnblockPeer(dirs, "alpha", true); err != nil {
			t.Fatalf("UnblockPeer(alpha) failed: %v", err)
		}
		if blocked := readPolicy(t, dirs.PolicyFile).Blocked; len(blocked) != 0 {
			t.Errorf("policy blocks %q after the block was lifted; want none", blocked)
		}
		if _, err := os.Stat(dirs.KeyPath("alpha")); err != nil {
			t.Errorf("Stat(alpha's key) = %v after the block; want it kept", err)
		}
		for _, untouched := range []string{dirs.SetupScriptPath(), dirs.SetupRecordDir} {
			if _, err := os.Stat(untouched); !os.IsNotExist(err) {
				t.Errorf("stat %s error = %v; want it absent, since no verb writes a root step or its record", untouched, err)
			}
		}

		parkedRows := []struct {
			name string
			// prepare moves the machine to the row's boot and root step record.
			prepare func(t *testing.T)
			peer    string
			want    int
		}{
			{"NoPeerSetupRecord", func(t *testing.T) {}, "gamma", 42103},
			{"BootEqualToTheBlocksBootAfterTheDropInRan", func(t *testing.T) {
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-0")
			}, "delta", 42104},
			{"BootEqualToTheRootStepsBoot", func(t *testing.T) {
				setBoot(t, dirs, "boot-2")
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-2")
			}, "epsilon", 42105},
			{"RootStepBelowTheDropInAfterABootChange", func(t *testing.T) {
				setBoot(t, dirs, "boot-3")
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision-1, "boot-2")
			}, "zeta", 42106},
			{"NoPeerSetupRecordAfterABootChange", func(t *testing.T) {
				if err := os.Remove(filepath.Join(dirs.SetupRecordDir, netdirs.PeerSetupRecordName)); err != nil {
					t.Fatal(err)
				}
			}, "eta", 42107},
			{"BootDiffersFromTheBlocksAndTheRootStepsAfterTheDropIn", func(t *testing.T) {
				writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-2")
			}, "theta", 42100},
		}
		for _, row := range parkedRows {
			row.prepare(t)
			link(t, dirs, row.peer, true, hub(row.peer))
			if got := portOf(t, dirs, row.peer); got != row.want {
				t.Errorf("%s: %s's port = %d; want %d", row.name, row.peer, got, row.want)
			}
		}
		link(t, dirs, "alpha-again", true, hub("again"))
		if got := portOf(t, dirs, "alpha-again"); got != 42101 {
			t.Errorf("alpha-again's port = %d; want alpha's second port 42101, freed with the first", got)
		}

		// Narrowing iota to one hub parks the dropped hub's port in the boot the narrowing ran in.
		link(t, dirs, "iota", true, hub("seven"), hub("eight"))
		link(t, dirs, "iota", true, hub("seven"))
		link(t, dirs, "kappa", true, hub("nine"))
		if got := portOf(t, dirs, "kappa"); got != 42110 {
			t.Errorf("kappa's port = %d; want 42110, since iota's dropped port 42109 stays parked in the boot of its narrowing", got)
		}
		setBoot(t, dirs, "boot-4")
		link(t, dirs, "lambda", true, hub("ten"))
		if got := portOf(t, dirs, "lambda"); got != 42109 {
			t.Errorf("lambda's port = %d; want iota's dropped port 42109 once a boot freed it", got)
		}
	})

	t.Run("EntryOfAnEarlierBuildIsFreedByTheRootStepsBootChange", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		const earlierRecord = `{"serving_off":false,"peers":[],"revoked":[{"name":"old","ports":[42100],"setup":3}],"setup":3}`
		if err := os.MkdirAll(filepath.Dir(dirs.RecordPath()), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dirs.RecordPath(), []byte(earlierRecord), 0o644); err != nil {
			t.Fatal(err)
		}
		joinFarm(t, dirs)

		link(t, dirs, "alpha", true, hubOne)
		if got := portOf(t, dirs, "alpha"); got != 42101 {
			t.Errorf("alpha's port = %d; want 42101, since the earlier entry's port 42100 stays parked with no peer setup record", got)
		}
		writePeerSetupRecord(t, dirs, peerengine.KeysDropInRevision, "boot-1")
		setBoot(t, dirs, "boot-2")
		link(t, dirs, "beta", true, hubTwo)
		if got := portOf(t, dirs, "beta"); got != 42100 {
			t.Errorf("beta's port = %d; want the earlier entry's port 42100 once the boot changed since the root step", got)
		}
	})

	t.Run("MissingPolicyFileCoversNoPeer", func(t *testing.T) {
		t.Parallel()
		policy := readPolicy(t, filepath.Join(t.TempDir(), netdirs.FarmPolicyFileName))
		if _, accepted := policy.Accepts("alpha"); accepted {
			t.Error("a missing policy file accepts alpha; want no peer covered")
		}
	})

	t.Run("MissingPolicyDirectoryAwaitsSetupAndLaterVerbWritesWholePolicy", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, false)
		joinFarm(t, dirs)
		link(t, dirs, "alpha", true, hubOne)
		if write, err := peerengine.SyncPolicy(dirs, true); err != nil || write != peerengine.PolicyAwaitsSetup {
			t.Fatalf("SyncPolicy() = %v, %v; want PolicyAwaitsSetup", write, err)
		}
		record, err := peerengine.ReadRecord(dirs)
		if err != nil || len(record.Peers) != 1 {
			t.Fatalf("ReadRecord() = %v, %v; want the linked peer alpha", record, err)
		}

		if err := os.Mkdir(filepath.Dir(dirs.PolicyFile), 0o755); err != nil {
			t.Fatal(err)
		}
		sync := func() os.FileInfo {
			t.Helper()
			if write, err := peerengine.SyncPolicy(dirs, true); err != nil || write != peerengine.PolicyWritten {
				t.Fatalf("SyncPolicy() = %v, %v; want PolicyWritten", write, err)
			}
			info, err := os.Stat(dirs.PolicyFile)
			if err != nil {
				t.Fatal(err)
			}
			return info
		}
		written := sync()
		alpha, accepted := readPolicy(t, dirs.PolicyFile).Accepts("alpha")
		if !accepted || len(alpha.Hubs) != 1 || alpha.Hubs[0].Origin != hubOne {
			t.Errorf("Accepts(alpha) = %v, %v; want the earlier link's hub one", alpha, accepted)
		}
		// A rewrite renames a new file over the old one.
		if unchanged := sync(); !os.SameFile(written, unchanged) || !unchanged.ModTime().Equal(written.ModTime()) {
			t.Error("SyncPolicy() rewrote a policy file that already matched the record")
		}
	})

	t.Run("OwnUserMachineReadsTheRecordAsItsPolicy", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, false)
		ownUser := peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{All: true}, OwnUser: true}
		if write := join(t, dirs, ownUser).Policy; write != peerengine.PolicyInRecord {
			t.Fatalf("Join(own-user) policy write = %v; want PolicyInRecord", write)
		}
		link(t, dirs, "alpha", false, hubOne)
		policy, err := peerengine.ReadRecordPolicy(dirs.RecordPath())
		if err != nil {
			t.Fatalf("ReadRecordPolicy() failed: %v", err)
		}
		alpha, accepted := policy.Accepts("alpha")
		if !accepted || len(alpha.Hubs) != 1 || alpha.Hubs[0].Origin != hubOne {
			t.Errorf("Accepts(alpha) from the record = %v, %v; want hub one", alpha, accepted)
		}
	})

	t.Run("FarmUserMachineThatChoseOwnUserModeStillWritesThePolicyFile", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		ownUser := peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{All: true}, OwnUser: true, FarmUser: true}
		if write := join(t, dirs, ownUser).Policy; write != peerengine.PolicyWritten {
			t.Fatalf("Join(own-user) policy write = %v; want PolicyWritten", write)
		}
		link(t, dirs, "alpha", true, hubOne)
		if _, _, err := peerengine.ForgetPeer(dirs, "alpha", true); err != nil {
			t.Fatalf("ForgetPeer(alpha) failed: %v", err)
		}
		if _, err := os.Stat(dirs.KeyPath("alpha")); err != nil {
			t.Errorf("Stat(alpha's key) = %v after the forget; want it kept", err)
		}
		join(t, dirs, peerengine.JoinRequest{FarmFor: &peerengine.FarmFor{}, FarmUser: true})

		policy := readPolicy(t, dirs.PolicyFile)
		if _, accepted := policy.Accepts("alpha"); accepted || !policy.ServingOff {
			t.Errorf("policy = %+v; want serving off and alpha no longer accepted", policy)
		}
	})

	t.Run("KeepOffLandsInRecordAndPolicyAndRemovalTakesItOut", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		keepOff := func(row string, remove bool) peerengine.Record {
			t.Helper()
			record, write, err := peerengine.SetKeptOff(dirs, row, remove, true)
			if err != nil || write != peerengine.PolicyWritten {
				t.Fatalf("SetKeptOff(%s, remove=%v) = %v, %v; want PolicyWritten", row, remove, write, err)
			}
			return record
		}

		keepOff("go", false)
		keepOff("all", false)
		record := keepOff("go", false)
		if diff := cmp.Diff([]string{"go", "all"}, record.KeptOff); diff != "" {
			t.Errorf("record KeptOff after keeping go and all off mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"go", "all"}, readPolicy(t, dirs.PolicyFile).KeptOff); diff != "" {
			t.Errorf("policy KeptOff mismatch (-want +got):\n%s", diff)
		}

		keepOff("go", true)
		if diff := cmp.Diff([]string{"all"}, readPolicy(t, dirs.PolicyFile).KeptOff); diff != "" {
			t.Errorf("policy KeptOff after removing go mismatch (-want +got):\n%s", diff)
		}
		if _, _, err := peerengine.SetKeptOff(dirs, "go", true, true); err == nil || !strings.Contains(err.Error(), "lym peer list") {
			t.Errorf("SetKeptOff(go, remove) of a row not kept off error = %v; want one naming `lym peer list`", err)
		}
	})

	t.Run("MachineThatOnlySendsWritesNoPolicy", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		link(t, dirs, "alpha", false, hubOne)
		if _, err := os.Stat(dirs.PolicyFile); !os.IsNotExist(err) {
			t.Errorf("stat policy file error = %v; want it absent", err)
		}
	})
}
