// peerengine_test.go covers the key lines, the root step scripts and the policy file's upkeep.

package peerengine_test

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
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
// It has no root step recorded.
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
	}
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

// decodeHostScript returns the PowerShell script the Windows script puts on the host, and the command that puts it there.
func decodeHostScript(t *testing.T, windows string) (script, install string) {
	t.Helper()
	decode := func(pattern string) []byte {
		t.Helper()
		matches := regexp.MustCompile(pattern).FindAllStringSubmatch(windows, -1)
		if len(matches) != 1 {
			t.Fatalf("the Windows script matches %q %d times; want once", pattern, len(matches))
		}
		raw, err := base64.StdEncoding.DecodeString(strings.Join(matches[0][1:], ""))
		if err != nil {
			t.Fatalf("decode the match of %q: %v", pattern, err)
		}
		return raw
	}
	script = string(decode(`set "lymscript1=([A-Za-z0-9+/=]+)"\r\nset "lymscript2=([A-Za-z0-9+/=]+)"\r\nset "lymscript3=([A-Za-z0-9+/=]+)"\r\nset "lymscript4=([A-Za-z0-9+/=]+)"`))
	raw := decode(`-EncodedCommand ([A-Za-z0-9+/=]+)`)
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return script, string(utf16.Decode(units))
}

// checkHostStartsNoWSLUnasked fails the test when what the Windows script leaves on the host can start WSL unasked.
// It also fails when the script keeps a task of an earlier setup, or a wsl.exe call runs as another user than operator.
// The one call allowed as root sets which CPUs the farm user's processes run on.
func checkHostStartsNoWSLUnasked(t *testing.T, windows, script, install, distro, operator string) {
	t.Helper()
	for _, trigger := range []string{"-AtLogOn", "-AtStartup"} {
		if strings.Contains(windows+script+install, trigger) {
			t.Errorf("the Windows script registers a task with the trigger %s; want none", trigger)
		}
	}
	removal := strings.Index(windows, "Get-ScheduledTask -TaskName 'lym farm logon','lym tailnet feed'")
	if put := strings.Index(windows, "-EncodedCommand"); removal < 0 || removal > put {
		t.Errorf("the earlier tasks are removed at %d and the host script put in place at %d; want the removal first", removal, put)
	}
	if want := "if(-not (Test-Running)){return}\r\n$feed=Start-Process cmd.exe"; !strings.Contains(script, want) {
		t.Errorf("the host script lacks %q, which keeps the feed from starting a stopped distribution", want)
	}
	if want := "if(-not (Test-Running)){return}\r\n$packet=wsl.exe"; !strings.Contains(script, want) {
		t.Errorf("the host script lacks %q, which keeps an announcement from starting a stopped distribution", want)
	}
	holdsCPUs := " -d " + distro + " -u root -e sh -c ('systemctl set-property --runtime user-$(id -u lymfarm).slice AllowedCPUs='+$allowed)\r\n"
	follows := "'\r\n$start.Arguments='-d " + distro + " -u " + operator + " "
	for _, call := range strings.Split(script, "wsl.exe")[1:] {
		if !strings.HasPrefix(call, " -d "+distro+" -u "+operator+" ") && !strings.HasPrefix(call, holdsCPUs) && !strings.HasPrefix(call, follows) &&
			!strings.HasPrefix(call, " --list --running --quiet") && !strings.HasPrefix(call, " --shutdown") {
			t.Errorf("a wsl.exe call of the host script continues %q; want it to run as the operator's user %s", call[:min(len(call), 40)], operator)
		}
	}
	fed := `tailscale status --json | wsl.exe -d ` + distro + ` -u ` + operator + ` --exec "/opt/operator''s/lym" farm tailnet-feed`
	if !strings.Contains(script, fed) {
		t.Errorf("the host script lacks %q", fed)
	}
	// Every placeholder has three letters or more, and a variable of the shell steps, such as ${s}, has one.
	// {return} is a PowerShell block of that shape.
	filled := strings.ReplaceAll(windows+script+install, "{return}", "")
	if match := regexp.MustCompile(`\{[a-z]{3,}[0-9]?\}`).FindString(filled); match != "" {
		t.Errorf("the Windows script or what it puts on the host still holds the placeholder %s", match)
	}
}

// checkOnlyRealFailuresFailTheSetup fails the test when a step of the Windows script can fail over an error it hides.
// It also fails when a step that fails goes unnamed at the script's end.
// powershell -Command exits 1 over a hidden error of its last command, such as a lookup that found nothing.
func checkOnlyRealFailuresFailTheSetup(t *testing.T, windows string) {
	t.Helper()
	hiding := 0
	lines := strings.Split(windows, "\r\n")
	for i, line := range lines {
		// A line that goes on with " && (" runs only on a condition, so it names its failure itself.
		step := strings.HasPrefix(line, "powershell ") || strings.HasPrefix(line, "powercfg ") || strings.HasPrefix(line, "wsl -d ")
		if step && strings.Contains(line, " && (") {
			if !strings.Contains(line, ` || set "failed=%failed% [`) {
				t.Errorf("the conditional step %q names no failure of its own; want it named", line)
			}
		} else if step && !strings.HasPrefix(lines[i+1], "if %errorlevel% neq 0 ") {
			t.Errorf("the step %q is followed by no errorlevel line; want its failure named", line)
		}
		if strings.HasPrefix(line, "powershell ") && strings.Contains(line, "-ErrorAction SilentlyContinue") {
			hiding++
			if !strings.Contains(line, `-Command "$ErrorActionPreference='Stop'; `) || !strings.HasSuffix(line, `; exit 0"`) {
				t.Errorf("the step %q hides errors; want it to stop at any other error and end on exit 0", line)
			}
		}
		if strings.HasPrefix(line, "if %errorlevel% neq 0 ") && !regexp.MustCompile(`set "failed=%failed% \[[^\]()"]+\]"$`).MatchString(line) {
			t.Errorf("the line %q does not add the step's name to those that failed", line)
		}
		if strings.Contains(line, "windows-setup.json") && !strings.HasSuffix(line, `" || set "failed= [record this run]"`) {
			t.Errorf("the line that writes the setup record is %q; want its failure named", line)
		}
	}
	if hiding == 0 {
		t.Error("no step of the Windows script hides errors, so the check of those steps proves nothing")
	}
	if want := "if defined failed (echo Setup failed at%failed%;"; !strings.Contains(windows, want) {
		t.Errorf("the Windows script lacks %q, which names the steps that failed", want)
	}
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
			if got := policy.Pool(time.Time{}); got != tt.want {
				t.Errorf("Policy.Pool() of %d peers and %d slots = %d; want %d", tt.peers, tt.slots, got, tt.want)
			}
			if got := record.Pool(time.Time{}); got != tt.want {
				t.Errorf("Record.Pool() of %d peers and %d slots = %d; want %d", tt.peers, tt.slots, got, tt.want)
			}
		})
	}
}

func TestKeyLinesHoldTheMachinesOwnLoginKeyAlone(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	dirs := machineDirs(t, trustedSeed, true)
	joinFarm(t, dirs)
	farmkit.LinkPeer(t, dirs, true, naming(peerWord(t, "alpha"), hubOne, hubTwo))
	linked, err := peerengine.ReadPolicy(dirs.PolicyFile)
	if err != nil {
		t.Fatal(err)
	}
	public, err := os.ReadFile(dirs.FarmLoginKeyPath() + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(public))
	line := `restrict,from="127.0.0.1,::1",command="/usr/local/lib/lymfarm/login" ` + key + " lym-farm-login\n"

	tests := []struct {
		name    string
		policy  peerengine.Policy
		want    string
		refused bool
	}{
		{"ALinkedPeersKeyHasNoLine", linked, line, false},
		{"NoOptionOrSecondLineOfTheKeyPasses",
			peerengine.Policy{LoginKey: key + ` evil" command="/bin/sh -c x"` + "\nssh-ed25519 AAAAsecond"}, line, false},
		{"NoLoginKeyGivesNoLine", peerengine.Policy{Peers: linked.Peers}, "", false},
		{"AKeyThatDoesNotParseIsRefused", peerengine.Policy{LoginKey: "ssh-ed25519 broken"}, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := peerengine.KeyLines(tt.policy)

			if got != tt.want || (err != nil) != tt.refused {
				t.Errorf("KeyLines() = %q, %v; want %q and refused %v", got, err, tt.want, tt.refused)
			}
		})
	}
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
			`"serving_off"`, `"login_key"`, "example.com"} {
			if strings.Contains(script, unwanted) {
				t.Errorf("the peer setup script holds %q; want no peer, key or policy text", unwanted)
			}
		}
		for _, want := range []string{
			"revision=5\n",
			`"$revision" 2222 '` + releaseKeyText(trustedSeed) + `' >"$file"`,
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
		script, install := decodeHostScript(t, windows)
		checkHostStartsNoWSLUnasked(t, windows, script, install, distro, operator)
		checkOnlyRealFailuresFailTheSetup(t, windows)
		if strings.Contains(windows+script+install, "Register-ScheduledTask ") {
			t.Error("the script of a farm registers a scheduled task; want none")
		}
		if want := `Join-Path ([Environment]::GetFolderPath('Desktop')) 'Farm on-off.lnk'`; !strings.Contains(install, want) {
			t.Errorf("the command that puts the farm's script in place lacks %q, the desktop shortcut", want)
		}
		for _, want := range []string{
			"Unregister-ScheduledTask", "lymfarm-setup.cmd", "lymfarm SSH", `"%ProgramFiles%\lym-farm\farm.ps1" on`,
			// A RAM root of the least 16384 MB beside 4 slots of 2048 MB and 4096 MB for the distribution: 28 GB.
			// Windows keeps 8192 MB of the host's memory.
			"$gb=[Math]::Max([int64]28,[int64][Math]::Floor(($hostmb-8192)/1024))", "'vmIdleTimeout=-1','swap=0'",
			// A memory line the operator wrote stays,
			// and only its absence sets one.
			"if ($line.Success) { if (-not $m.Success -or $have -lt $gb*1024) { Write-Host ('Kept memory=' + $set + ' of .wslconfig; " +
				"the farm would like memory=' + $gb + 'GB') } } elseif ($have -lt $gb*1024) { $keys+=('memory='+$gb+'GB') };",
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
			"try{Send-Status}finally{Update-DiscoveryPort}",
			// A report of gaming mode never starts a stopped distribution.
			"if(-not (Test-Running)){return}\r\n$gaming.settings=Send-Playing $gaming.program",
			`--exec '/opt/operator''s/lym' farm gaming -report (`,
			// Neither do the report of the CPUs the farm has and the process that follows the farm window's keys.
			"if(-not (Test-Running)){return}\r\n$gaming.settings=Send-Playing $gaming.told",
			"if($gaming.follower -or -not (Test-Running)){return}\r\n$start=", `--exec "/opt/operator''s/lym" farm gaming-follow'`,
			// Gaming mode holds Linux to as many CPUs as Windows, gives them back, and starts no stopped distribution for it.
			"if(-not (Test-Running)){return}\r\n$allowed=if($count){'0-'+($count-1)}else{'$(cat /sys/devices/system/cpu/online)'}\r\nwsl.exe ",
			"{Update-LinuxCpus $minutely}", "if($gaming.linux){Invoke-Logged 'Give Linux every CPU back' {Set-LinuxCpus 0}}",
			// The port the host points at WSL is the one it lets WSL announce.
			`--exec '/opt/operator''s/lym' farm local-network 2222 $heard`, "{Update-LocalNetwork}",
			// The socket on the local network is kept from every process the script starts, which would hold its port.
			"$socket=New-Object Net.Sockets.UdpClient(42100)\r\nif(-not [LocalNetwork.Handles]::SetHandleInformation($socket.Client.Handle,1,0)){",
			"if(-not $lan.socket){$lan.socket=New-LocalNetworkSocket}",
			// A question on the local network is answered between the minutely rounds.
			`.Contains('"lym-peer-lan-ask-1"')`, "\r\nInvoke-Logged 'Answer on the local network' {Receive-LocalNetwork}\r\n",
			`('/c title lym farm - keep open & powershell.exe -NoProfile -ExecutionPolicy Bypass -File "'+$PSCommandPath+'" window')`,
			// A click in the farm window starts no selection, which would hold its output.
			// The window's script runs also when that setting failed, since it holds WSL up.
			"SetConsoleMode($console,[uint32](($flags -bor 0xC0) -bxor 0x40))",
			"}catch{Write-Fault 'Turn QuickEdit off in the farm window' $_}\r\nwsl.exe -d " + distro + " -u " + operator +
				" -e sh '" + dirs.FarmWindowScriptPath() + "'\r\n",
		} {
			if !strings.Contains(script, want) {
				t.Errorf("the farm's host script lacks %q", want)
			}
		}
		// Right after a start of Windows neither address may be there yet,
		// and a window opened before the SSH port is set would pass an unreachable farm for a running one.
		// The discovery port does not hold the window back, so the gate is read before that port's step.
		from := 0
		for _, step := range []string{
			"AddSeconds(30)", "Wait-Address 'WSL' {Get-Address}", "listenport=2222 listenaddress=0.0.0.0 connectport=2222",
			"$ready=-not $global:failed", "Wait-Address 'tailscale' {Get-TailnetAddress}", "Set-DiscoveryPort $tail $global:ip",
			"if($ready){", "Start-Process cmd.exe -ArgumentList ('/c title lym farm - keep open",
		} {
			at := strings.Index(script[from:], step)
			if at < 0 {
				t.Fatalf("the farm's host script lacks %q after the steps before it", step)
			}
			from += at + len(step)
		}
		// The windows an earlier script opened are closed,
		// and the one window that replaces them is not.
		earlier := "-d " + distro + " -u " + operator + " -e sleep infinity|-d " + distro + " -u lymfarm -e /var/lib/lymfarm/lym farm watch"
		if !strings.Contains(windows, "$_.CommandLine -match '"+earlier+"'") {
			t.Errorf("the Windows script closes no window by %q", earlier)
		}
		if match := regexp.MustCompile(earlier).FindString(script); match != "" {
			t.Errorf("the farm's host script holds %q, by which the Windows script closes earlier windows; want its own window kept", match)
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

		script, install := decodeHostScript(t, windows)
		checkHostStartsNoWSLUnasked(t, windows, script, install, distro, operator)
		checkOnlyRealFailuresFailTheSetup(t, windows)
		if want := "Register-ScheduledTask -TaskName 'lym tailnet feed' -Action $action -Trigger $minutely "; !strings.Contains(install, want) ||
			!strings.Contains(install, "-LogonType Interactive -RunLevel Highest") {
			t.Errorf("the command that puts the feed's script in place = %q; want the elevated task by %q", install, want)
		}
		if want := "if($tail -and (Test-Running)){\r\n$ip=Get-Address"; !strings.Contains(script, want) ||
			!strings.Contains(script, "listenport=42099 listenaddress=$tail") || !strings.Contains(script, "try{Update-DiscoveryPort}") {
			t.Errorf("the host script of no farm = %q; want the discovery port pointed behind %q", script, want)
		}
		if want := "farm local-network 0 $heard"; !strings.Contains(script, want) || !strings.Contains(script, "try{Update-LocalNetwork}") {
			t.Errorf("the host script of no farm = %q; want it to listen for WSL and point no SSH port, by %q", script, want)
		}
		for _, unwanted := range []string{"useradd", ".wslconfig", "powercfg", "listenport=2222", "farm window", "AllowedCPUs"} {
			if strings.Contains(windows+script+install, unwanted) {
				t.Errorf("the script of no farm holds %q; want no farm user, memory, SSH port, window or CPU step", unwanted)
			}
		}
		wantLast := `wsl.exe -d ` + distro + ` -u ` + operator + ` -e "` + lym + `" peer start & pause`
		if !strings.HasSuffix(windows, "\r\n"+wantLast+"\r\n") {
			t.Errorf("the script of no farm = %q; want it to end with %q", windows, wantLast)
		}
		if _, err := os.Stat(feedDirs.FarmWindowScriptPath()); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("stat of the farm window's script = %v; want none written", err)
		}
	})
}

func TestAThreadCountMeansWholeCoresOfOneCacheAfterAnother(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	const siblingsApart = "0:0:0,1:1:0,2:2:0,3:3:0,4:0:0,5:1:0,6:2:0,7:3:0"
	tests := []struct {
		name, cpus, order string
		count             int
		want              string
	}{
		{"AQuarterIsHalfACache", farmkit.TwoCacheHost(), "", 8, "24-31"},
		{"AHalfIsOneCache", farmkit.TwoCacheHost(), "", 16, "16-31"},
		{"ThreeQuartersTakeFromTheNextCache", farmkit.TwoCacheHost(), "", 24, "8-31"},
		{"EveryThreadIsNoLimit", farmkit.TwoCacheHost(), "", 32, ""},
		{"AThreadThatSplitsACoreIsLeftOut", farmkit.TwoCacheHost(), "", 5, "28-31"},
		{"OneThreadIsOneCore", farmkit.TwoCacheHost(), "", 1, "30-31"},
		{"SiblingsNumberedApartStayTogether", siblingsApart, "", 4, "2-3,6-7"},
		{"ASetOrderGoesFirst", farmkit.TwoCacheHost(), "0-15,16-31", 24, "0-15,24-31"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs, now := machineDirs(t, 0, false), time.Now()
			report := farmkit.HostReport(t, "", tt.cpus, "0")
			if _, err := peerengine.ReportGaming(dirs, report, now, false); err != nil {
				t.Fatal(err)
			}
			if _, _, err := peerengine.SetGaming(dirs, peerengine.GamingChange{Threads: &tt.count, Order: &tt.order}, now, false); err != nil {
				t.Fatal(err)
			}
			watch, err := peerengine.ReportGaming(dirs, report, now, false)
			if got := peerengine.FormatCPUs(watch.CPUs); err != nil || got != tt.want {
				t.Errorf("the CPUs of %d threads = %q, %v; want %q", tt.count, got, err, tt.want)
			}
		})
	}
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
	t.Run("FarmUserMachineKeepsPolicyThroughLinkSlotsJoinAndBlock", func(t *testing.T) {
		t.Parallel()
		dirs := machineDirs(t, trustedSeed, true)
		joinFarm(t, dirs)
		// No verb may write a setup script, even with a lym in place.
		dirs.Lym = "/unused/lym"

		link(t, dirs, "alpha", true, hubOne, hubTwo)
		public, err := os.ReadFile(dirs.FarmLoginKeyPath() + ".pub")
		if err != nil {
			t.Fatal(err)
		}
		want := peerengine.Policy{
			FarmAll: true,
			Peers: []peerengine.PolicyPeer{{
				Name: "alpha", Hubs: []peerengine.AcceptedHub{{Origin: hubOne}, {Origin: hubTwo}},
			}},
			LoginKey: strings.TrimSpace(string(public)), ReleaseKey: releaseKeyText(trustedSeed),
		}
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
		if !accepted || len(beta.Hubs) != 1 || beta.Hubs[0].Origin != hubThree {
			t.Errorf("Accepts(beta) = %v, %v; want hub three", beta, accepted)
		}
		if _, replaced, write, err := peerengine.SetSlots(dirs, 3, true); err != nil || write != peerengine.PolicyWritten || replaced != 0 {
			t.Fatalf("SetSlots(3) = replaced %d, %v, %v; want replaced 0, PolicyWritten", replaced, write, err)
		}
		policy = readPolicy(t, dirs.PolicyFile)
		if beta, _ := policy.Accepts("beta"); policy.Slots != 3 || len(beta.Hubs) != 1 || beta.Hubs[0].Origin != hubThree {
			t.Errorf("policy after SetSlots = %+v; want a pool of 3 with beta's hub three kept", policy)
		}
		disk := peerengine.DiskRootSettings{Off: true, SetBoundMB: 50000}
		setDisk := func(peerengine.DiskRootSettings) peerengine.DiskRootSettings { return disk }
		if _, write, err := peerengine.SetDiskRoot(dirs, setDisk, true); err != nil || write != peerengine.PolicyWritten {
			t.Fatalf("SetDiskRoot() = %v, %v; want PolicyWritten", write, err)
		}
		if policy = readPolicy(t, dirs.PolicyFile); policy.DiskRoot != disk || policy.Slots != 3 {
			t.Errorf("policy after SetDiskRoot = %+v; want the disk root %+v beside a pool of 3", policy, disk)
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

		// A peer that names fewer hubs is no longer accepted for the dropped one.
		link(t, dirs, "iota", true, hub("seven"), hub("eight"))
		link(t, dirs, "iota", true, hub("seven"))
		iota, accepted := readPolicy(t, dirs.PolicyFile).Accepts("iota")
		if diff := cmp.Diff([]peerengine.AcceptedHub{{Origin: hub("seven")}}, iota.Hubs); !accepted || diff != "" {
			t.Errorf("hubs accepted from iota, accepted %v, mismatch (-want +got):\n%s", accepted, diff)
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
