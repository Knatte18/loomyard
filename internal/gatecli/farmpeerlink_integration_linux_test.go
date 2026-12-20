// farmpeerlink_integration_linux_test.go checks, on one live farm, which gate runs reach it under the peer link.
// The sender's approvals, the hub's farm keys and the server's policy decide where each call's tier run goes.
// It also checks the relay an own-user runner, a built farm server in own-user mode, reaches a sender's hub through.

package gatecli

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/sshkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

const (
	// peerLinkFarmSSH is the destination the sender's record gives the peer the hub's gate.farm.ssh names.
	peerLinkFarmSSH = "ssh://" + lymdirs.FarmUserName + "@127.0.0.1:41001"
	// peerLinkOtherSSH is a destination no entry of the sender's record has.
	peerLinkOtherSSH = "ssh://" + lymdirs.FarmUserName + "@127.0.0.1:41002"
	// peerLinkOtherOrigin is a hub origin the server's policy accepts in place of the hub's own.
	peerLinkOtherOrigin = "https://example.invalid/other.git"
	// peerLinkOtherPeer is the machine name of an approved peer whose farm never connects.
	peerLinkOtherPeer = "rig-other"
	// peerLinkHoldTier is the tier whose one test holds its farm run until the test releases it.
	peerLinkHoldTier = 1
)

// peerLink is the farm rig of the acceptance test with the files it rewrites between gate calls.
type peerLink struct {
	rig *farmRig
	// policyPath is the policy file the farm server rereads at every lease and recheck.
	policyPath string
	// holdMarker is the file the holding fixture writes once its run holds the farm.
	holdMarker string
	// holdRelease is the file whose presence ends that run.
	holdRelease string
	// serverFlags are the flags every farm server of the test starts with.
	serverFlags []string
}

const (
	// linkRunnerName is the machine name the sender's record gives the own-user runner.
	linkRunnerName = "osl46"
	// linkSenderSSH is the destination the runner's record gives the sender, which the stand-in for sshd ignores.
	linkSenderSSH = "ssh://operator@127.0.0.1:2222"
	// linkHubsRecheck is the wait between the runner's asks of the sender for its hubs.
	linkHubsRecheck = "1s"
)

// requireSubordinateIDs skips the test, naming what the host lacks, where this process can map no subordinate id.
func requireSubordinateIDs(t *testing.T) {
	t.Helper()
	account, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (farmserve.IDFiles{}).Read(account.Username, os.Getuid()); err != nil {
		t.Skipf("the test's user has no subordinate ids: %v", err)
	}
	for _, program := range []string{"newuidmap", "newgidmap"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("the host lacks %s of the uidmap package", program)
		}
	}
	if bound, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0); err != nil || bound != 0 {
		t.Skip("the test runs with no_new_privs set, under which newuidmap maps no subordinate id")
	}
}

// TestPeerLinkFlows drives the peer link over two farm rigs, one per subtest.
//
// PeerLinkDecidesWhichRunsReachAFarm drives one hub's gate calls through the peer link.
// The call that needs no farm runs first, since a changed gate.farm.ssh would drain a live listener.
// Then one farm is started, and each step rewrites the sender's record or the server's policy in place.
// A step names where its call's tier run went and, for a server refusal, what the listener recorded of it.
//
// AnOwnUserRunnerTakesRunsOverThePeerLink drives a sender's hub and an own-user runner through the peer link.
// The sender refuses the hub until its gate.farm.peers names the runner.
// The runner starts before any hub names it, so only a later ask for the sender's hubs finds the hub.
// A pairing with no --ssh readies the sender's listener alone, and the runner connects to it over the sender's relay.
// A tier run sent to the runner passes there.
// Once the sender revokes the runner, its key line is gone and the relay refuses a new session.
//
//lym:only finalize
func TestPeerLinkFlows(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("PeerLinkDecidesWhichRunsReachAFarm", func(t *testing.T) {
		t.Parallel()
		rig := newFarmRig(t)
		link := &peerLink{rig: rig}
		link.writeHoldingFixture(t)

		link.stayWithNoFarm(t)
		link.startFarm(t)
		link.reachFarmThroughMatchingSSH(t)
		link.stayWhenPeerIsAtItsCap(t)
		link.stayUnderOriginAndPeerRefusals(t)
		link.stayWhileServingIsOff(t)
		link.stayWithNoPolicy(t)
		link.stayAfterEitherSideRevokes(t)
		link.stayWhenAnotherPeerIsChosen(t)
		link.dropAnEarlierBuildsPairing(t)
	})

	t.Run("AnOwnUserRunnerTakesRunsOverThePeerLink", func(t *testing.T) {
		farmkit.SkipInsideFarmRun(t, "a farm run may map no subordinate id")
		t.Parallel()
		requireSubordinateIDs(t)
		rig := newFarmRig(t)
		senderHome := t.TempDir()
		senderState := filepath.Join(rig.stateHome, "lym")
		senderCall := callEnv("HOME="+senderHome, rig.stateHomeEntry())

		// The sender's hub is on the machine's record of hubs, and its record approves the runner as an own-user server.
		rig.listen(t)
		registry, err := hubregistry.Open(senderState)
		if err != nil {
			t.Fatal(err)
		}
		entry := hubregistry.Entry{HubPath: rig.hub.Location.HubPath, Shortname: hubforge.TestShortname, RecordedAt: time.Now()}
		if err := registry.Record(entry); err != nil {
			t.Fatal(err)
		}
		writeSenderRecord(t, rig.stateHome, peerengine.Peer{Name: linkRunnerName, Mode: peerengine.ModeOwnUser, Slots: 1})
		asked := func(command string) (string, int) {
			t.Helper()
			env := slices.Concat(senderCall, []string{
				peerengine.OriginalCommandEnv + "=" + command, peerengine.ConnectionEnv + "=127.0.0.1 1 127.0.0.1 22",
			})
			out, code, err := lymbin.RunWithEnv(rig.lym, rig.prime, env, time.Minute, "peer", "link", linkRunnerName)
			if err != nil {
				t.Fatalf("peer link: %v", err)
			}
			return out, code
		}
		hubCommand := peerengine.LinkHub + " " + hubforge.TestShortname
		if out, code := asked(hubCommand); code == 0 || !strings.Contains(out, gateslot.FarmPeersKeyName()) {
			t.Errorf("peer link %q while gate.farm.peers names no peer = exit %d, %s; want a refusal naming %s",
				hubCommand, code, out, gateslot.FarmPeersKeyName())
		}

		// The runner reaches the sender through a stand-in for sshd that runs the sender's forced command.
		installedSSH, err := exec.LookPath(sshProgram)
		if err != nil {
			t.Fatal(err)
		}
		// The stand-in starts the forced command inside the runner's user namespace, as sshd never does.
		// A listener the relay started there could not read the gate call's namespaces and would take it for a tented one,
		// so a hub's session waits for the listener the pairing starts.
		relayGate := filepath.Join(t.TempDir(), "relay-go")
		const holdHubSession = `case "$SSH_ORIGINAL_COMMAND" in hub\ *) until [ -e "$1" ]; do sleep 1; done;; esac; shift; exec "$@"`
		forced := sshkit.ForcedCommand(t, installedSSH, slices.Concat(
			[]string{"sh", "-c", holdHubSession, "hold", relayGate, "env"}, senderCall, []string{rig.lym, "peer", "link", linkRunnerName})...)
		origin, err := fabricengine.HubOriginURL(rig.hub.Location.HubPath)
		if err != nil {
			t.Fatal(err)
		}
		runnerHome, runnerStateHome := t.TempDir(), t.TempDir()
		runnerState := filepath.Join(runnerStateHome, "lym")
		farmkit.WriteSenderRecord(t, runnerState, peerengine.Peer{
			Name: rig.machine, SSH: linkSenderSSH, Mode: peerengine.ModeNone, Slots: 1,
			Hubs: []peerengine.AcceptedHub{{Origin: peerengine.StripOriginCredentials(origin)}},
		})
		installDir := filepath.Join(runnerState, lymdirs.OwnFarmInstallDirName)
		stores := filepath.Join(installDir, lymdirs.OwnFarmStoresDirName)
		// The caches belong to a subordinate id, so a test that fails before the server removes them leaves them to this.
		t.Cleanup(func() {
			if out, err := execkit.Command("unshare", "--map-auto", "--map-root-user", "rm", "-rf", stores).CombinedOutput(); err != nil {
				t.Errorf("remove the peers' caches: %v: %s", err, out)
			}
		})
		stderr, readStderr := captureStderr(t)
		t.Cleanup(func() {
			if t.Failed() {
				log, _ := os.ReadFile(filepath.Join(installDir, lymdirs.FarmLogName))
				t.Logf("own-user runner stderr:\n%s\nlog:\n%s", readStderr(), log)
			}
		})
		argv := slices.Concat(
			[]string{
				"env", "HOME=" + runnerHome, standalonestate.StateHomeEnv + "=" + runnerStateHome, forced,
				lymbin.InstallFarm(t, lymbin.Build(t)),
			},
			farmserve.OwnUserServeArgs(),
			[]string{
				"-test-root", newFarmTestRoot(t), "-test-bound", "1",
				"-test-backoff", farmTestWait, "-test-hubs-recheck", linkHubsRecheck,
			},
			farmkit.ProbeFlagsWithPolicy(t, farmkit.PolicyFile(t, farmkit.PeerPolicy(1))),
		)
		lymbin.StartUnprivilegedFarm(t, argv, nil, stderr)
		pidFile := filepath.Join(installDir, lymdirs.FarmServerPidName)
		eventuallyAt(t, "the runner serves", pidFile, func() bool {
			_, err := os.Stat(pidFile)
			return err == nil
		})

		// The hub names the runner only now, and a pairing that names no --ssh asks nothing of a farm machine's sshd.
		setGateKey(t, rig.hub, configengine.LayerMachine, gateslot.FarmPeersKey, "["+linkRunnerName+"]")
		pairEnv := []string{"HOME=" + senderHome, farmWaitEnv, rig.stateHomeEntry()}
		out, code, err := lymbin.RunWithEnv(rig.lym, rig.prime, pairEnv, farmCallBound, "gate", "farm", "pair")
		if err != nil || code != 0 || strings.Contains(out, "setup script") {
			t.Fatalf("gate farm pair = exit %d, %v, %s; want a listener readied and no setup script named", code, err, out)
		}
		if err := os.WriteFile(relayGate, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		rig.awaitState(t, "the runner connects over the relay", func(s farmlisten.State) bool { return len(s.Farms) == 1 })

		before := len(rig.records(t))
		output := rig.mustGate(t, 0, "--tier", "0", "--no-carry", "--"+hostFlag, beamsetting.GateHostFarm)
		records := rig.records(t)
		if len(records) != before+1 || records[before].Host != rig.machine {
			t.Errorf("gate call = %d run records, the last on %q; want one more than %d, on the runner %q, output %s",
				len(records), records[len(records)-1].Host, before, rig.machine, output)
		}

		// The relay's key line is the sender's way of letting the runner in, and a revoke takes it away with the approval.
		dirs := peerengine.Dirs{
			State: senderState, PolicyFile: filepath.Join(t.TempDir(), "policy"), Lym: rig.lym,
			AuthorizedKeys: filepath.Join(senderHome, ".ssh", "authorized_keys"), Path: os.Getenv("PATH"),
		}
		if err := peerengine.SyncLinkLine(dirs, linkRunnerName); err != nil {
			t.Fatal(err)
		}
		if held, err := peerengine.HasLinkLine(dirs, linkRunnerName); err != nil || !held {
			t.Fatalf("HasLinkLine() = %v, %v after SyncLinkLine; want the runner's line", held, err)
		}
		out, code, err = lymbin.RunWithEnv(rig.lym, rig.prime, senderCall, time.Minute, "peer", "revoke", linkRunnerName)
		if err != nil || code != 0 {
			t.Fatalf("peer revoke = exit %d, %v, %s", code, err, out)
		}
		if held, err := peerengine.HasLinkLine(dirs, linkRunnerName); err != nil || held {
			t.Errorf("HasLinkLine() = %v, %v after the revoke; want no line", held, err)
		}
		if out, code := asked(peerengine.LinkHubs); code == 0 || !strings.Contains(out, "does not approve") {
			t.Errorf("peer link %q after the revoke = exit %d, %s; want a refusal that the record does not approve the runner",
				peerengine.LinkHubs, code, out)
		}
	})
}

// farmPeer returns the record entry of the farm machine at destination.
func farmPeer(name, destination string) peerengine.Peer {
	return peerengine.Peer{Name: name, SSH: destination, Mode: peerengine.ModeFarmUser}
}

// stays asks for the farm and requires the run to stay on this machine with each of causes in the call's output.
func (l *peerLink) stays(t *testing.T, causes ...string) {
	t.Helper()
	output, machine := l.callOn(t, "0", "--"+hostFlag, beamsetting.GateHostFarm)
	l.requireStayed(t, output, machine, causes)
}

// staysAuto runs a call that names no host and requires the run to stay on this machine.
// Each of causes must appear in the call's output.
func (l *peerLink) staysAuto(t *testing.T, causes ...string) {
	t.Helper()
	output, machine := l.callOn(t, "0")
	l.requireStayed(t, output, machine, causes)
}

// requireStayed requires a run that went to machine to have stayed here, naming each of causes in output.
func (l *peerLink) requireStayed(t *testing.T, output, machine string, causes []string) {
	t.Helper()
	if machine != "" {
		t.Errorf("run went to %q; want it to stay on this machine, output %s", machine, output)
	}
	for _, cause := range causes {
		if !strings.Contains(output, cause) {
			t.Errorf("gate call output = %s; want it to name %q", output, cause)
		}
	}
}

// reaches asks for the farm and requires the run to go to the rig's farm.
func (l *peerLink) reaches(t *testing.T) {
	t.Helper()
	l.rig.awaitIdleFarm(t)
	output, machine := l.callOn(t, "0", "--"+hostFlag, beamsetting.GateHostFarm)
	if machine != l.rig.machine {
		t.Errorf("run went to %q; want the farm %q, output %s", machine, l.rig.machine, output)
	}
}

// stayWithNoFarm checks that a call stays here while the hub's farm switch is off, before any farm runs.
func (l *peerLink) stayWithNoFarm(t *testing.T) {
	t.Helper()
	t.Run("TheHubsSwitchOffKeepsEveryRunHere", func(t *testing.T) {
		l.approve(t, farmPeer(rigPeerName, peerLinkFarmSSH))
		l.setKeys(t, "false", peerLinkFarmSSH, "[]")
		l.stays(t, "gate.farm.enabled is false")
	})
}

// peerPolicy returns the policy that accepts the kit's peer for origin with a cap of slots.
func peerPolicy(origin string, slots int) peerengine.Policy {
	return peerengine.Policy{Peers: []peerengine.PolicyPeer{{
		Name: farmkit.Peer, Hubs: []peerengine.AcceptedHub{{Origin: origin}}, Slots: slots,
	}}}
}

// awaitAdmitted waits until the listener records the peer's cap of one slot and no refusal.
func (l *peerLink) awaitAdmitted(t *testing.T) {
	t.Helper()
	l.rig.awaitState(t, "the farm reports the peer's one slot and no refusal", func(s farmlisten.State) bool {
		return s.Queue != nil && s.Queue.Slots == 1 && s.Queue.Refusal == "" && s.RefusedSince.IsZero()
	})
}

// awaitRefusal waits until the listener records a refusal naming cause, and returns the listener's record.
func (l *peerLink) awaitRefusal(t *testing.T, cause string) farmlisten.State {
	t.Helper()
	l.rig.awaitState(t, "the farm reports a refusal naming "+cause, func(s farmlisten.State) bool {
		return s.Queue != nil && strings.Contains(s.Queue.Refusal, cause)
	})
	record, _, err := farmlisten.ReadState(l.rig.paths)
	if err != nil {
		t.Fatal(err)
	}
	return record
}

// reachFarmThroughMatchingSSH checks that a run goes to the entry whose destination is the hub's gate.farm.ssh.
func (l *peerLink) reachFarmThroughMatchingSSH(t *testing.T) {
	t.Helper()
	record, err := peerengine.ReadRecord(peerengine.Dirs{State: filepath.Join(l.rig.stateHome, "lym")})
	if err != nil || len(record.Peers) != 1 {
		t.Fatalf("ReadRecord() = %+v, %v; want the pairing's one approved farm", record, err)
	}
	cfg, err := gateslot.LoadConfig(configDirs(l.rig.hub.Location, true))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Farm.SSH != record.Peers[0].SSH {
		t.Errorf("gate.farm.ssh = %q; want the record's destination %q", cfg.Farm.SSH, record.Peers[0].SSH)
	}
	l.reaches(t)
	state, _, err := farmlisten.ReadState(l.rig.paths)
	if err != nil || state.Queue == nil || state.Queue.Slots != 1 {
		t.Errorf("listener queue = %+v, %v; want the peer's one slot", state.Queue, err)
	}
}

// startHeldRun starts a call whose run holds the farm's slot of the peer, and returns once the run holds it.
func (l *peerLink) startHeldRun(t *testing.T) <-chan gateCall {
	t.Helper()
	for _, path := range []string{l.holdMarker, l.holdRelease} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	l.rig.awaitIdleFarm(t)
	called := make(chan gateCall, 1)
	go func() {
		out, code, err := l.rig.gate(callEnv(), "--tier", "1", "--no-carry", "--"+hostFlag, beamsetting.GateHostFarm)
		called <- gateCall{out, code, err}
	}()
	awaitFile(t, l.holdMarker)
	return called
}

// endHeldRun releases the run startHeldRun started and requires it to have finished on the farm.
func (l *peerLink) endHeldRun(t *testing.T, called <-chan gateCall) {
	t.Helper()
	if err := os.WriteFile(l.holdRelease, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	got := <-called
	if got.err != nil || got.code != 0 {
		t.Fatalf("held gate call = exit %d, %v, %s; want it to finish", got.code, got.err, got.out)
	}
	records := l.rig.records(t)
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Tier == peerLinkHoldTier {
			if records[i].Host != l.rig.machine {
				t.Errorf("held run went to %q; want the farm %q, output %s", records[i].Host, l.rig.machine, got.out)
			}
			return
		}
	}
	t.Errorf("run records = %+v; want one of tier%d", records, peerLinkHoldTier)
}

// stayWhenPeerIsAtItsCap checks that a call stays here while the peer's one slot is held,
// and that a call pinned to the farm queues there though the farm has a second slot.
// It also checks that both runs finish on the farm.
// An earlier hour-long run of the holding tier on the farm makes the machine choice expect the farm's slot to stay held.
func (l *peerLink) stayWhenPeerIsAtItsCap(t *testing.T) {
	t.Helper()
	earlier := gateslot.RunRecord{
		Tier: peerLinkHoldTier, WallSec: 3600, Host: l.rig.machine,
		Command: "true", Outcome: "passed", Start: time.Now().Add(-2 * time.Hour),
	}
	earlier.End = earlier.Start.Add(time.Hour)
	if _, err := gateslot.WriteRunRecord(runLogDirOf(l.rig.hub.Location, true), earlier, nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	called := l.startHeldRun(t)
	l.staysAuto(t)

	pinned := make(chan gateCall, 1)
	go func() {
		out, code, err := l.rig.gate(callEnv(), "--tier", "0", "--no-carry", "--"+hostFlag, beamsetting.GateHostFarm)
		pinned <- gateCall{out, code, err}
	}()
	l.rig.awaitState(t, "the peer's second run queues behind its one slot", func(s farmlisten.State) bool {
		return s.Queue != nil && len(s.Queue.Holders) == 1 && len(s.Queue.Queued) == 1
	})
	l.endHeldRun(t, called)
	got := <-pinned
	if got.err != nil || got.code != 0 {
		t.Fatalf("pinned gate call = exit %d, %v, %s; want it to finish", got.code, got.err, got.out)
	}
	if records := l.rig.records(t); records[len(records)-1].Host != l.rig.machine {
		t.Errorf("last run record = %+v; want the pinned run on the farm %q", records[len(records)-1], l.rig.machine)
	}
}

// stayWhenAnotherPeerIsChosen checks that the connected farm takes no run once another approved peer is chosen:
// the replaced listener turns it away, and takes it again once its peer is the chosen one.
func (l *peerLink) stayWhenAnotherPeerIsChosen(t *testing.T) {
	t.Helper()
	record, err := peerengine.ReadRecord(peerengine.Dirs{State: filepath.Join(l.rig.stateHome, "lym")})
	if err != nil || len(record.Peers) != 1 {
		t.Fatalf("ReadRecord() = %+v, %v; want one approved farm", record, err)
	}
	approved := record.Peers[0]

	l.approve(t, approved, farmPeer(peerLinkOtherPeer, peerLinkOtherSSH))
	l.setKeys(t, "true", peerLinkOtherSSH, "[]")
	l.rig.replaceListener(t)
	l.rig.awaitState(t, "the listener turns away the farm of the peer no longer chosen", func(s farmlisten.State) bool {
		return s.Unchosen != nil && len(s.Farms) == 0
	})
	l.staysAuto(t)

	l.approve(t, approved)
	l.setKeys(t, "true", approved.SSH, "[]")
	l.rig.replaceListener(t)
	l.awaitAdmitted(t)
	l.reaches(t)
}

// stayUnderOriginAndPeerRefusals checks the refusals that two policies give:
// one that accepts another origin and one that names no peer.
// Two calls under the origin refusal read the same time of its first report.
func (l *peerLink) stayUnderOriginAndPeerRefusals(t *testing.T) {
	t.Helper()
	l.setPolicy(t, peerPolicy(peerLinkOtherOrigin, 1))
	first := l.awaitRefusal(t, "accepts no work for hub "+farmkit.Origin)
	if first.RefusedSince.IsZero() {
		t.Fatalf("listener record = %+v; want the time the refusal was first reported", first)
	}
	since := first.RefusedSince.Format(time.RFC3339)
	l.staysAuto(t, "accepts no work for hub "+farmkit.Origin, since)
	l.staysAuto(t, since)
	second, _, err := farmlisten.ReadState(l.rig.paths)
	if err != nil || !second.RefusedSince.Equal(first.RefusedSince) {
		t.Errorf("RefusedSince = %v, %v; want the first report's %v", second.RefusedSince, err, first.RefusedSince)
	}

	l.setPolicy(t, peerlessPolicy())
	l.awaitRefusal(t, "does not approve peer "+farmkit.Peer)
	l.staysAuto(t, "does not approve peer "+farmkit.Peer)
	l.setPolicy(t, peerPolicy(farmkit.Origin, 1))
	l.awaitAdmitted(t)
}

// peerlessPolicy returns a policy that approves no peer.
func peerlessPolicy() peerengine.Policy {
	return peerengine.Policy{Peers: []peerengine.PolicyPeer{}}
}

// stayWhileServingIsOff checks that serving off turns a call away while a run already on the farm finishes.
// Serving on again sends the next run to the farm once the listener's refusal has cleared.
func (l *peerLink) stayWhileServingIsOff(t *testing.T) {
	t.Helper()
	called := l.startHeldRun(t)
	off := peerPolicy(farmkit.Origin, 1)
	off.ServingOff = true
	l.setPolicy(t, off)
	l.awaitRefusal(t, "lym peer serve on")
	l.staysAuto(t, "lym peer serve on")
	l.endHeldRun(t, called)

	l.setPolicy(t, peerPolicy(farmkit.Origin, 1))
	l.awaitAdmitted(t)
	l.reaches(t)
}

// stayWithNoPolicy checks that a policy file that is gone approves no peer.
func (l *peerLink) stayWithNoPolicy(t *testing.T) {
	t.Helper()
	if err := os.Remove(l.policyPath); err != nil {
		t.Fatal(err)
	}
	l.awaitRefusal(t, "does not approve peer "+farmkit.Peer)
	l.staysAuto(t, "does not approve peer "+farmkit.Peer)
	l.setPolicy(t, peerPolicy(farmkit.Origin, 1))
	l.awaitAdmitted(t)
}

// stayAfterEitherSideRevokes checks that a revoke on the sender and one on the server each keep the next run here.
func (l *peerLink) stayAfterEitherSideRevokes(t *testing.T) {
	t.Helper()
	record, err := peerengine.ReadRecord(peerengine.Dirs{State: filepath.Join(l.rig.stateHome, "lym")})
	if err != nil || len(record.Peers) != 1 {
		t.Fatalf("ReadRecord() = %+v, %v; want one approved farm", record, err)
	}
	approved := record.Peers[0]

	l.approve(t)
	l.stays(t, "lym peer approve")
	l.approve(t, approved)
	l.reaches(t)

	l.setPolicy(t, peerlessPolicy())
	l.awaitRefusal(t, "does not approve peer "+farmkit.Peer)
	l.staysAuto(t, "does not approve peer "+farmkit.Peer)
	l.setPolicy(t, peerPolicy(farmkit.Origin, 1))
	l.awaitAdmitted(t)
}

// dropAnEarlierBuildsPairing checks that a restarted server removes a pairing an earlier build stored,
// and that it serves this build's.
func (l *peerLink) dropAnEarlierBuildsPairing(t *testing.T) {
	t.Helper()
	pairings := filepath.Join(filepath.Dir(l.rig.farm), lymdirs.FarmPairingsDirName)
	earlier := filepath.Join(pairings, "hub.json")
	if err := os.WriteFile(earlier, []byte(`{"hub":"hub"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	killServer(t, l.rig.server)
	l.rig.reconnect(t, l.serverFlags...)

	if _, err := os.Stat(earlier); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat %s = %v; want the earlier build's pairing removed at the start", earlier, err)
	}
	stored := filepath.Join(pairings, farmkit.Peer, "hub.json")
	if _, err := os.Stat(stored); err != nil {
		t.Errorf("stat %s = %v; want this build's pairing stored", stored, err)
	}
	// The RAM root is mounted in the server's own namespace, which its root directory in /proc reaches.
	logPath := filepath.Join("/proc", strconv.Itoa(l.rig.server.Process.Pid), "root", l.rig.ramRoot, lymdirs.FarmLogName)
	log, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lym peer approve", "lym peer start"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("server log = %s; want it to name %q", log, want)
		}
	}
	l.awaitAdmitted(t)
	l.reaches(t)
}
