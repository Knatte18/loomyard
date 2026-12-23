// pair_integration_linux_test.go runs `lym gate farm pair` and the start sent by `lym gate farm start` to a farm.

package gatecli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/sshkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// requireMode checks that path has the permission bits want.
func requireMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("mode of %s = %o; want %o", path, got, want)
	}
}

// writeExecutable writes data to path as an executable file.
// No process forks while the file is open for writing:
// a child forked then holds the write until it execs, and a start of the file fails with "text file busy".
func writeExecutable(t *testing.T, path string, data []byte) {
	t.Helper()
	syscall.ForkLock.RLock()
	err := os.WriteFile(path, data, 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
}

// isolatedSSH writes an ssh program that reads an empty config file and reaches no agent.
// It returns the program's path and the environment entry that makes a started process find it as ssh.
// ssh finds the running user's own config through the password database, whatever HOME says.
func isolatedSSH(t *testing.T) (program, pathEntry string) {
	t.Helper()
	installed, err := exec.LookPath(sshProgram)
	if err != nil {
		t.Fatal(err)
	}
	return sshkit.Isolated(t, installed)
}

// answeringSSH writes an ssh program that stands in for a farm machine that trusts this machine's key.
// It answers a command line that holds the word packages with the content of the file answer, the names it lacks.
// It refuses every other connection as unreachable.
// It resolves a destination as isolatedSSH's program does.
// It returns the environment entry that makes a started process find it as ssh.
func answeringSSH(t *testing.T, answer string) (pathEntry string) {
	t.Helper()
	resolver, _ := isolatedSSH(t)
	dir := t.TempDir()
	quote := shell.Posix().Quote
	writeExecutable(t, filepath.Join(dir, sshProgram), []byte("#!/bin/sh\n"+
		"[ \"$1\" = -G ] && exec "+quote(resolver)+" \"$@\"\n"+
		"for word; do [ \"$word\" = "+peerengine.EntryPackages+" ] && exec cat "+quote(answer)+"; done\n"+
		"echo 'ssh: connect to host 127.0.0.1: Connection refused' >&2\n"+
		"exit 255\n"))
	return "PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// sshHome returns the environment entries of a process that pairs over SSH: an empty home directory and an isolated ssh.
// They keep the operator's ssh config out.
func sshHome(t *testing.T) []string {
	t.Helper()
	_, pathEntry := isolatedSSH(t)
	return []string{"HOME=" + t.TempDir(), pathEntry}
}

func TestFarmPair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// No farm server answers the pairings, so no run builds anything.
	holdHeavyTree(t, lightTreeUnits)
	// The pairing sends the running lym as the farm server, so the installed copy is both.
	farm := lymbin.InstallFarm(t, lymbin.Build(t))
	lym := farm

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	testmain.KillPushersOnCleanup(t, h.Path)
	prime := h.PrimeWorktree()
	tokenPath := farmTokenPath(h.Location)
	t.Cleanup(func() {
		if _, err := runproc.EndRole(fabriclayout.RunProcDir(h.Location.HubPath), runproc.HubOwner, runproc.RoleFarmListener, os.Getpid()); err != nil {
			t.Errorf("EndRole() error = %v", err)
		}
	})

	requireRefusal(t, lym, t.TempDir(), "pair", "from a directory inside the hub's worktrees")
	requireRefusal(t, lym, prime, "pair", "lym config gate --set farm.enabled=true")
	setGateKey(t, h, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
	// An empty state directory holds no farm machine record, so a hub that names no farm machine has no destination to take.
	// Other tests' pairings write records into the shared one.
	emptyHome := t.TempDir()
	writeSenderRecord(t, emptyHome)
	emptyState := []string{standalonestate.StateHomeEnv + "=" + emptyHome}
	// A joined machine that may not send is refused before any destination is looked at.
	quietHome := t.TempDir()
	writeSenderRecord(t, quietHome)
	stopSending(t, quietHome)
	quietState := []string{standalonestate.StateHomeEnv + "=" + quietHome}
	quietOut, quietCode, quietErr := lymbin.RunWithEnv(lym, prime, quietState, time.Minute, "gate", "farm", "pair", "--ssh", "ssh://root@127.0.0.1:1")
	if quietErr != nil {
		t.Fatal(quietErr)
	}
	if quietCode == 0 || !strings.Contains(quietOut, "`lym peer join --send` on this machine") {
		t.Errorf("gate farm pair on a machine that may not send = exit %d, %s; want a refusal naming `lym peer join --send`", quietCode, quietOut)
	}
	unnamedOut, unnamedCode, err := lymbin.RunWithEnv(lym, prime, emptyState, time.Minute, "gate", "farm", "pair")
	if err != nil {
		t.Fatal(err)
	}
	// The envelope escapes the angle brackets of the destination's placeholder, so the text before it is matched.
	unnamed := "gate.farm.ssh is empty, and no farm machine this machine is paired with records its SSH destination; " +
		"way forward: run `lym gate farm pair --ssh ssh://lymfarm@"
	if unnamedCode == 0 || !strings.Contains(unnamedOut, unnamed) {
		t.Errorf("gate farm pair with no destination = exit %d, %s; want a refusal naming %q", unnamedCode, unnamedOut, unnamed)
	}
	// A destination that logs in as root is refused before pair writes anything, whatever the operator's ssh config says.
	_, rootPathEntry := isolatedSSH(t)
	rootOut, rootCode, rootErr := lymbin.RunWithEnv(lym, prime, []string{rootPathEntry, emptyState[0]}, time.Minute, "gate", "farm", "pair", "--ssh", "ssh://root@127.0.0.1:1")
	if rootErr != nil {
		t.Fatal(rootErr)
	}
	if rootCode == 0 || !strings.Contains(rootOut, "logs in as \\\"root\\\", and the farm's server runs as the farm user lymfarm, never as root") {
		t.Errorf("gate farm pair --ssh ssh://root@... = exit %d, %s; want a refusal that the farm's server never runs as root", rootCode, rootOut)
	}
	// A destination that logs in as any other user than the farm user is refused too.
	aliceOut, aliceCode, aliceErr := lymbin.RunWithEnv(lym, prime, []string{rootPathEntry, emptyState[0]}, time.Minute, "gate", "farm", "pair", "--ssh", "ssh://alice@127.0.0.1:1")
	if aliceErr != nil {
		t.Fatal(aliceErr)
	}
	if aliceCode == 0 || !strings.Contains(aliceOut, "logs in as \\\"alice\\\", and the farm's server runs as the farm user lymfarm") {
		t.Errorf("gate farm pair --ssh ssh://alice@... = exit %d, %s; want a refusal naming the farm user", aliceCode, aliceOut)
	}
	if _, err := os.Stat(tokenPath); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat of the token after a refusal = %v; want no token file", err)
	}
	// Nothing answers on the destination's port, so each pair's start over SSH finds the farm machine unreachable.
	sshPort := strconv.Itoa(freePort(t))
	destination := "ssh://lymfarm@127.0.0.1:" + sshPort
	env := sshHome(t)
	// The hub's peer is the farm machine at destination, which this machine's own record holds.
	stateHome := t.TempDir()
	writeSenderRecord(t, stateHome, peerengine.Peer{Name: "farm-peer", SSH: destination, Mode: peerengine.ModeFarmUser})
	stateEntry := standalonestate.StateHomeEnv + "=" + stateHome
	env = append(env, stateEntry)

	// pair runs the verb and waits for a live listener on the address it leaves written.
	// It returns that address, the listener's record and the verb's output.
	pair := func() (string, farmlisten.State, string) {
		out, code, err := lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair", "--ssh", destination)
		if err != nil || code != 0 {
			t.Fatalf("gate farm pair = exit %d, %v, %s", code, err, out)
		}
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location))
		if err != nil {
			t.Fatal(err)
		}
		var listen string
		for line := range strings.Lines(out) {
			var envelope struct {
				Listen string `json:"listen"`
			}
			if json.Unmarshal([]byte(line), &envelope) == nil && envelope.Listen != "" {
				listen = envelope.Listen
			}
		}
		if listen != cfg.Farm.Listen {
			t.Errorf("gate farm pair answered listen %q; the config holds %q", listen, cfg.Farm.Listen)
		}
		waitFarmStatus(t, lym, prime, farmPaths(h.Location), func(s farmStatusDoc) bool { return s.Live && s.Address == cfg.Farm.Listen })
		record, _, err := farmlisten.ReadState(farmPaths(h.Location))
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Farm.Listen, record, out
	}

	address, first, printed := pair()
	if host, _, err := net.SplitHostPort(address); err != nil || host != "0.0.0.0" {
		t.Errorf("written address = %q; want 0.0.0.0 with a port", address)
	}
	machineFile, _ := configengine.LayerFile(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), configengine.LayerMachine)
	if data, err := os.ReadFile(machineFile); err != nil || !strings.Contains(string(data), address) {
		t.Errorf("machine file = %q, %v; want it to hold %s", data, err, address)
	}
	requireMode(t, tokenPath, 0o600)
	token, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := gaterun.FileSHA256(farm)
	if err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(filepath.Dir(tokenPath), lymdirs.FarmServerBinDirName, digest)
	if keptDigest, err := gaterun.FileSHA256(kept); err != nil || keptDigest != digest {
		t.Errorf("kept farm server %s = %q, %v; want digest %s", kept, keptDigest, err, digest)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != destination {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want %s", cfg.Farm.SSH, err, destination)
	}
	machineDir := filepath.Join(stateHome, "lym", lymdirs.FarmMachinesDirName, "127.0.0.1-"+sshPort)
	if _, err := os.Stat(filepath.Join(machineDir, lymdirs.FarmMachineRecordName)); err != nil {
		t.Errorf("farm machine record: %v; want the pairing recorded", err)
	}
	if scripts, err := filepath.Glob(filepath.Join(machineDir, "*.cmd")); err != nil || len(scripts) != 0 {
		t.Errorf("batch scripts in %s = %q, %v; want none", machineDir, scripts, err)
	}
	if !strings.Contains(printed, "Run `lym peer start` in the farm machine's distribution") ||
		!strings.Contains(printed, "the farm machine does not answer over SSH at "+destination) {
		t.Errorf("gate farm pair printed %q; want `lym peer start` named and the farm machine found unreachable", printed)
	}

	again, second, _ := pair()
	secondToken, err := os.ReadFile(tokenPath)
	if err != nil || !bytes.Equal(secondToken, token) {
		t.Errorf("token after a second pair = %q, %v; want it unchanged", secondToken, err)
	}
	if again != address || second.PID != first.PID {
		t.Errorf("second pair: address %s pid %d; want %s pid %d", again, second.PID, address, first.PID)
	}

	moved := "0.0.0.0:" + strconv.Itoa(freePort(t))
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmListenKey, moved)
	third, listener, _ := pair()
	if third != moved || listener.PID == first.PID {
		t.Errorf("third pair: address %s pid %d; want %s and a new listener", third, listener.PID, moved)
	}
	if proc.IsRunning(first.PID) {
		t.Errorf("the listener on %s, pid %d, still runs", address, first.PID)
	}

	// A new token on the same address needs a new listener.
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	fourth, renewed, _ := pair()
	if fourth != moved || renewed.PID == listener.PID {
		t.Errorf("pair after the token was removed: address %s pid %d; want %s and a new listener", fourth, renewed.PID, moved)
	}

	// A farm machine that answers over SSH already trusts this machine's key.
	// pair then names the root step only for a lacking package.
	answer := filepath.Join(t.TempDir(), "answer")
	if err := os.WriteFile(answer, []byte("tmux\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env = []string{env[0], answeringSSH(t, answer), stateEntry}
	if _, _, lacking := pair(); !strings.Contains(lacking, "already trusts this machine's key, but lacks tmux") || !strings.Contains(lacking, "run `lym peer start` on the farm machine") {
		t.Errorf("gate farm pair with tmux lacking printed %q; want the lacking tmux and `lym peer start` named", lacking)
	}
	// The hub's gate calls warn of the lacking package until a pairing finds it held.
	notice := farmLackingPath(h.Location)
	if warning := farmLackingWarning(notice, destination); !strings.Contains(warning, "lacks tmux,") || !strings.Contains(warning, "run `lym peer start` on the farm machine") {
		t.Errorf("farmLackingWarning() after a pairing with tmux lacking = %q; want the lacking tmux and `lym peer start` named", warning)
	}
	if err := os.WriteFile(answer, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, held := pair(); !strings.Contains(held, "holds this hub's packages, so this hub needs no setup step there") {
		t.Errorf("gate farm pair with every package held printed %q; want no setup step asked for", held)
	}
	if warning := farmLackingWarning(notice, destination); warning != "" {
		t.Errorf("farmLackingWarning() after a pairing with every package held = %q; want \"\"", warning)
	}

	// A hub that names no farm machine and no peer takes the farm machine this machine is paired with.
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmSSHKey, "")
	if out, code, err := lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair"); err != nil || code != 0 {
		t.Errorf("gate farm pair of a hub naming no farm machine = exit %d, %v, %s; want it paired", code, err, out)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != destination {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want the paired machine's %s", cfg.Farm.SSH, err, destination)
	}

	// A hub that lists only a peer no record holds is not paired with the farm machine this machine is paired with.
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmSSHKey, "")
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmPeersKey, "[rig-absent]")
	out, code, err := lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair")
	if err != nil || code == 0 || !strings.Contains(out, "is not linked with") {
		t.Errorf("gate farm pair with only an unlinked peer listed = exit %d, %v, %s; want a refusal naming that", code, err, out)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != "" {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want it left empty", cfg.Farm.SSH, err)
	}

	// An --ssh destination other than the chosen peer's is the one pair writes, and no server is started.
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmPeersKey, "[farm-peer]")
	other := "ssh://lymfarm@127.0.0.1:" + strconv.Itoa(freePort(t))
	out, code, err = lymbin.RunWithEnv(lym, prime, env, time.Minute, "gate", "farm", "pair", "--ssh", other)
	if err != nil || code != 0 || !strings.Contains(out, "while the hub's chosen peer is farm-peer") {
		t.Errorf("gate farm pair --ssh of another machine = exit %d, %v, %s; want no start, naming the chosen peer", code, err, out)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != other {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want %s", cfg.Farm.SSH, err, other)
	}

	// A start logs in with the word start and hands the farm machine's entry the hub's pairing and no slot count.
	// The stand-in for sshd runs a program that records the command word and the stdin of that login.
	listen := "127.0.0.1:" + strconv.Itoa(freePort(t))
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmListenKey, listen)
	pair()
	recorded := t.TempDir()
	wordFile, handoffFile := filepath.Join(recorded, "word"), filepath.Join(recorded, "handoff")
	quote := shell.Posix().Quote
	entry := filepath.Join(recorded, "entry")
	writeExecutable(t, entry, []byte("#!/bin/sh\nprintf '%s' \"$SSH_ORIGINAL_COMMAND\" >"+quote(wordFile)+"\ncat >"+quote(handoffFile)+"\n"))
	installedSSH, err := exec.LookPath(sshProgram)
	if err != nil {
		t.Fatal(err)
	}
	startEnv := []string{env[0], sshkit.ForcedCommand(t, installedSSH, entry), stateEntry}
	startOut, startCode, startErr := lymbin.RunWithEnv(lym, prime, startEnv, time.Minute, "gate", "farm", "start")
	if startErr != nil || startCode != 0 {
		t.Fatalf("gate farm start = exit %d, %v, %s", startCode, startErr, startOut)
	}
	word, err := os.ReadFile(wordFile)
	if err != nil || string(word) != peerengine.EntryStart {
		t.Errorf("command word of the start = %q, %v; want %q", word, err, peerengine.EntryStart)
	}
	sent, err := os.Open(handoffFile)
	if err != nil {
		t.Fatal(err)
	}
	defer sent.Close()
	handoff, err := farmwire.DecodeHandoff(sent)
	if err != nil {
		t.Fatalf("DecodeHandoff() of the start's stdin error = %v; want a handoff", err)
	}
	origin, err := fabricengine.HubOriginURL(h.Location.HubPath)
	if err != nil {
		t.Fatal(err)
	}
	if handoff.Pairing.Farm != "farm-peer" || handoff.Pairing.Origin != origin || len(handoff.Pairing.Candidates) != 1 || handoff.Pairing.Candidates[0] != listen || handoff.Slots != 0 {
		t.Errorf("handoff of the start = %+v; want the chosen peer farm-peer, origin %s, the one candidate %s and no slot count", handoff, origin, listen)
	}

	// Under the SSH transport the listener asks the farm machine's entry for the port it pins for the hub, and forwards it.
	// The stand-in for sshd runs the installed lym as the entry of this machine's name, over a policy that covers the hub.
	// The entry serves the words port and forward and starts no server.
	machine, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}
	policyFile := farmkit.PolicyFile(t, peerengine.Policy{Slots: 2, Peers: []peerengine.PolicyPeer{{
		Name: machine, Hubs: []peerengine.AcceptedHub{{Origin: peerengine.StripOriginCredentials(origin)}},
	}}})
	policy, err := peerengine.ReadPolicy(policyFile)
	if err != nil || len(policy.Peers) != 1 || len(policy.Peers[0].Hubs) != 1 {
		t.Fatalf("ReadPolicy() = %+v, %v; want the one hub the policy covers", policy, err)
	}
	pinned := policy.Peers[0].Hubs[0].Port
	flags := append([]string{"-test-root", farmkit.ShortDir(t)}, farmkit.ProbeFlags(t)...)
	flags = append(flags, "-test-policy", policyFile)
	entryCommand := append([]string{lym, farmwire.FarmCommand, peerengine.FarmEntryMode, machine}, flags...)
	entryEnv := []string{env[0], sshkit.ForcedCommand(t, installedSSH, entryCommand...), stateEntry}
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmTransportKey, gateslot.FarmTransportSSH)
	replaceOut, replaceCode, replaceErr := lymbin.RunWithEnv(lym, prime, entryEnv, time.Minute, "gate", "farm", "replace-listener")
	if replaceErr != nil || replaceCode != 0 {
		t.Fatalf("gate farm replace-listener = exit %d, %v, %s", replaceCode, replaceErr, replaceOut)
	}
	record := farmkit.WaitState(t, farmPaths(h.Location), func(s farmlisten.State) bool {
		return s.Forward != nil && s.Forward.Up && s.Forward.Port == pinned
	})
	if record.Forward.Destination != destination {
		t.Errorf("forward destination = %q; want the chosen peer's %s", record.Forward.Destination, destination)
	}

	// A chosen peer that serves as its own user dials this machine itself, so pair readies the listener alone.
	// The listener then holds that peer first and the farm-user peer after it, whose forward still holds.
	writeSenderRecord(t, stateHome,
		peerengine.Peer{Name: "own-peer", SSH: destination, Mode: peerengine.ModeOwnUser},
		peerengine.Peer{Name: "farm-peer", SSH: destination, Mode: peerengine.ModeFarmUser})
	setGateKey(t, h, configengine.LayerMachine, gateslot.FarmPeersKey, "[own-peer,farm-peer]")
	dialingOut, dialingCode, dialingErr := lymbin.RunWithEnv(lym, prime, entryEnv, time.Minute, "gate", "farm", "pair")
	if dialingErr != nil || dialingCode != 0 || !strings.Contains(dialingOut, "own-peer serves as its own user") ||
		!strings.Contains(dialingOut, "connects to this machine by itself") {
		t.Errorf("gate farm pair of a hub whose chosen peer serves as its own user = exit %d, %v, %s; want it readied for a peer that dials in",
			dialingCode, dialingErr, dialingOut)
	}
	if cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(h.Location)); err != nil || cfg.Farm.SSH != destination {
		t.Errorf("LoadConfig().Farm.SSH = %q, %v; want %s left as it was", cfg.Farm.SSH, err, destination)
	}
	farmkit.WaitState(t, farmPaths(h.Location), func(s farmlisten.State) bool {
		return s.Peer == "own-peer" && len(s.Others) == 1 && s.Others[0].Peer == "farm-peer" &&
			s.Others[0].Forward != nil && s.Others[0].Forward.Up
	})
}
