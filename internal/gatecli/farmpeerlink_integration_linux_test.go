// farmpeerlink_integration_linux_test.go checks, on one live farm, which gate runs reach it under the peer link.
// The sender's approvals, the hub's farm keys and the server's policy decide where each call's tier run goes.

package gatecli

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// peerLinkFarmSSH is the destination the sender's record gives the peer the hub's gate.farm.ssh names.
	peerLinkFarmSSH = "ssh://" + lymdirs.FarmUserName + "@127.0.0.1:41001"
	// peerLinkOtherSSH is a destination no entry of the sender's record has.
	peerLinkOtherSSH = "ssh://" + lymdirs.FarmUserName + "@127.0.0.1:41002"
	// peerLinkOtherOrigin is a hub origin the server's policy accepts in place of the hub's own.
	peerLinkOtherOrigin = "https://example.invalid/other.git"
	// peerLinkTwin is the machine name of a second entry that shares the first one's destination.
	peerLinkTwin = "rig-twin"
	// peerLinkOtherPeer is the machine name of an approved peer whose farm never connects.
	peerLinkOtherPeer = "rig-other"
	// peerLinkAbsent is a machine name of gate.farm.peers that no record approves.
	peerLinkAbsent = "rig-absent"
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

// TestPeerLinkDecidesWhichRunsReachAFarm drives one hub's gate calls through the peer link.
// The calls that need no farm run first, since a changed gate.farm.ssh would drain a live listener.
// Then one farm is started, and each step rewrites the sender's record or the server's policy in place.
// A step names where its call's tier run went and, for a server refusal, what the listener recorded of it.
//
//lym:only finalize
func TestPeerLinkDecidesWhichRunsReachAFarm(t *testing.T) {
	tiergate.Require(t, 1)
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
}

// approve rewrites the sender's record to approve peers.
func (l *peerLink) approve(t *testing.T, peers ...peerengine.Peer) {
	t.Helper()
	writeSenderRecord(t, l.rig.stateHome, peers...)
}

// farmPeer returns the record entry of the farm machine at destination.
func farmPeer(name, destination string) peerengine.Peer {
	return peerengine.Peer{Name: name, SSH: destination, Mode: peerengine.ModeFarmUser}
}

// setKeys sets the hub's gate.farm.enabled, gate.farm.ssh and gate.farm.peers.
// An empty ssh leaves gate.farm.ssh as it is, and peers is a YAML list.
func (l *peerLink) setKeys(t *testing.T, enabled, ssh, peers string) {
	t.Helper()
	setGateKey(t, l.rig.hub, configengine.LayerDefault, gateslot.FarmEnabledKey, enabled)
	if ssh != "" {
		setGateKey(t, l.rig.hub, configengine.LayerMachine, gateslot.FarmSSHKey, ssh)
	}
	setGateKey(t, l.rig.hub, configengine.LayerMachine, gateslot.FarmPeersKey, peers)
}

// callOn runs a gate call of tier with args and returns its output and the machine its one run went to.
// The machine is empty for a run on this machine.
func (l *peerLink) callOn(t *testing.T, tier string, args ...string) (output, machine string) {
	t.Helper()
	before := len(l.rig.records(t))
	output = l.rig.mustGate(t, 0, append([]string{"--tier", tier, "--no-carry"}, args...)...)
	records := l.rig.records(t)
	if len(records) != before+1 {
		t.Fatalf("gate call = %d run records; want one more than %d, output %s", len(records), before, output)
	}
	return output, records[before].Host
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

// stayWithNoFarm checks the calls that stay here for what the sender's own record and keys say, before any farm runs.
func (l *peerLink) stayWithNoFarm(t *testing.T) {
	t.Helper()
	farm := farmPeer(rigPeerName, peerLinkFarmSSH)
	twin := farmPeer(peerLinkTwin, peerLinkFarmSSH)
	absent := "[" + peerLinkAbsent + "]"

	t.Run("TheHubsSwitchOffKeepsEveryRunHere", func(t *testing.T) {
		l.approve(t, farm)
		l.setKeys(t, "false", peerLinkFarmSSH, "[]")
		l.stays(t, "gate.farm.enabled is false")
	})
	t.Run("PeersNoRecordApprovesAreNamed", func(t *testing.T) {
		l.approve(t, farm)
		l.setKeys(t, "true", peerLinkOtherSSH, absent)
		l.stays(t, peerLinkAbsent, "approves no peer of")
	})
	t.Run("NoApprovalNamesTheApprovalsAndTheSetupScript", func(t *testing.T) {
		l.approve(t)
		l.setKeys(t, "true", peerLinkFarmSSH, "[]")
		l.stays(t, "lym peer approve", "peer setup script")
	})
	t.Run("AnSSHDestinationMatchedByNoEntryNamesGateFarmPeers", func(t *testing.T) {
		l.approve(t, farm)
		l.setKeys(t, "true", peerLinkOtherSSH, "[]")
		l.stays(t, "matches 0 of the peers", "gate.farm.peers")
	})
	t.Run("AnSSHDestinationMatchedByTwoEntriesNamesGateFarmPeers", func(t *testing.T) {
		l.approve(t, farm, twin)
		l.setKeys(t, "true", peerLinkFarmSSH, "[]")
		l.stays(t, "matches 2 of the peers", "gate.farm.peers")
	})
}

// writeHoldingFixture writes the package hold, whose one test holds a run on a farm until the release file exists.
// A run on this machine passes at once.
// The tier that runs it counts nothing from a cache, so every call runs the test.
func (l *peerLink) writeHoldingFixture(t *testing.T) {
	t.Helper()
	marks := t.TempDir()
	l.holdMarker, l.holdRelease = filepath.Join(marks, "running"), filepath.Join(marks, "release")
	l.rig.write(t, "hold/hold_test.go", `package hold

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestHoldsOnTheFarm(t *testing.T) {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dir, `+"`"+l.rig.testRoot+"`"+`) {
		return
	}
	if err := os.WriteFile(`+"`"+l.holdMarker+"`"+`, []byte("running"), 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(`+"`"+l.holdRelease+"`"+`); err == nil {
			return
		}
	}
	t.Fatal("the run was never released")
}
`)
	l.rig.declareTier(t, "tier1", `command: "go test -count=1 -json {targets}", all_targets: ./hold`)
}

// startFarm pairs the hub and starts the farm server on a policy that accepts the kit's peer for one slot.
// It then waits for the server's report.
// The server has two slots, so the peer's cap of one is the slot count the listener records.
func (l *peerLink) startFarm(t *testing.T) {
	t.Helper()
	l.policyPath = farmkit.PolicyFile(t, peerPolicy(farmkit.Origin, 1))
	l.serverFlags = []string{farmwire.SlotsFlag, "2", "-test-policy", l.policyPath, "-test-policy-recheck", "1s"}
	l.setKeys(t, "true", "", "[]")
	l.rig.startFarm(t, l.serverFlags...)
	l.awaitAdmitted(t)
}

// peerPolicy returns the policy that accepts the kit's peer for origin with a cap of slots.
func peerPolicy(origin string, slots int) peerengine.Policy {
	return peerengine.Policy{Peers: []peerengine.PolicyPeer{{
		Name: farmkit.Peer, Hubs: []peerengine.AcceptedHub{{Origin: origin}}, Slots: slots,
	}}}
}

// setPolicy rewrites the policy the running server reads.
func (l *peerLink) setPolicy(t *testing.T, policy peerengine.Policy) {
	t.Helper()
	farmkit.WritePolicy(t, l.policyPath, policy)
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
		t.Errorf("listener queue = %+v, %v; want the peer's one slot of the two", state.Queue, err)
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
	for _, want := range []string{"lym peer approve", "peer setup script"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("server log = %s; want it to name %q", log, want)
		}
	}
	l.awaitAdmitted(t)
	l.reaches(t)
}
