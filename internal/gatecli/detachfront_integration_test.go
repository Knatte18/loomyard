// detachfront_integration_test.go drives the capped front of `lym gate test` over hubforge hubs.
// Each call runs in a process of its own, against a stand-in tier command and the runners the front starts.
// One flow test shares one hub across a sequence of subtests.
// They cover the life cycle of a run, the slots, a runner that never starts, the card lines and the pair's runner.
// One more test drives a worktree outside every hub.
// The decisions behind each answer are table rows in gatecore.
// A call that must not end is held on a release file, so no test races a timer;
// the periods are a few tens of milliseconds.

package gatecli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// capStrandEntry is the strand-name entry of a capped call: a name that parses as an agent's.
const capStrandEntry = agentname.StrandNameEnv + "=lym:implementer"

// holdEnv makes the stand-in hold its tier until it is killed.
var holdEnv = []string{helperHoldEnv + "=1"}

// The test periods replace the production seconds:
// a capped call's front polls at one, its runner reads the lease at one and a slot acquire pauses for one.
const (
	testPollPeriod      = 20 * time.Millisecond
	testLeaseReadPeriod = 50 * time.Millisecond
	testSlotPollPeriod  = 20 * time.Millisecond
)

// pollEnv gives a capped call's front and runner the test periods.
var pollEnv = []string{
	helperPollEnv + "=" + testPollPeriod.String(),
	helperLeaseReadEnv + "=" + testLeaseReadPeriod.String(),
	helperSlotPollEnv + "=" + testSlotPollPeriod.String(),
}

// The caps of the capped calls a flow makes.
const (
	// shortCap is the cap of a call whose run is held, so the call answers that its run goes on.
	shortCap = "200ms"
	// longCap is the cap of a call that waits for its run to end; no run of a flow outlasts it.
	longCap = "1m"
)

// The graces of the runs a flow starts.
const (
	// joinGrace is the grace of the call that first lets a run outlast the lease of the call that started it.
	// It outlasts the runner's start on a loaded machine, since the run's stand-in records nothing before its release.
	joinGrace = "3s"
	// keptGrace is the grace of a call whose run must outlive the whole flow.
	keptGrace = "10m"
	// abandonGrace is the grace of the call whose lease the test passes by hand.
	// It outlasts any start of the runner on a loaded machine.
	abandonGrace = "1m"
)

// joinMargin is how long a joining call outlasts the lease of the call that started the run:
// several of the runner's lease reads, so a runner the join did not renew would have ended by the time the call ends.
const joinMargin = 10 * testLeaseReadPeriod

// graceEnv is the entry that sets the grace of a call's front.
func graceEnv(grace string) string {
	return helperGraceEnv + "=" + grace
}

// claimBoundEnv is the entry that sets how long a call's front waits for its runner to claim the run.
func claimBoundEnv(bound string) string {
	return helperClaimBoundEnv + "=" + bound
}

// newRelease returns the path of a release file and the function that creates it.
// A stand-in or a card line that waits for the file at path ends once release ran.
// The test runs release when it ends too, so a failed test leaves nothing waiting.
func newRelease(t *testing.T) (path string, release func()) {
	t.Helper()

	path = filepath.Join(t.TempDir(), "release")
	var once sync.Once
	release = func() {
		once.Do(func() {
			if err := os.WriteFile(path, nil, 0o644); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(release)
	return path, release
}

// releaseEnv is the entry that holds the stand-ins of a call until the file at path exists.
func releaseEnv(path string) string {
	return helperReleaseEnv + "=" + path
}

// waitPhaseOf waits until the phase file of run names state.
func waitPhaseOf(t *testing.T, run detachRun, state string) {
	t.Helper()

	eventually(t, "the run's phase "+state, func() bool {
		phase, found := readRunFile[runPhase](run.path(phaseFile))
		return found && phase.State == state
	})
}

// goingAnswer is the envelope of a capped call whose run goes on.
type goingAnswer struct {
	OK          bool                `json:"ok"`
	Done        *bool               `json:"done"`
	Phase       string              `json:"phase"`
	SlotFree    *bool               `json:"slot_free"`
	Holders     []map[string]string `json:"holders"`
	TreeChanged bool                `json:"tree_changed"`
	Message     string              `json:"message"`
}

// startCappedGate starts a capped call from cwd, with the gate helper given a strand.
// The stand-in record is at record, the keep-warm cap is capWait, and env follows them in the environment.
func startCappedGate(t *testing.T, cwd, record, capWait string, env []string, args ...string) *runningGate {
	t.Helper()

	all := slices.Concat([]string{capStrandEntry, helperRecordEnv + "=" + record, helperCapEnv + "=" + capWait}, pollEnv, env)
	return startGate(t, gateRun{cwd: cwd, args: append([]string{"test"}, args...), env: all})
}

// requireGoing waits for g and fails unless it answered that its run goes on.
// The answer is SlotBusyExit, ok true, done false and the re-run message.
// A non-empty phase must be the phase the answer names.
func requireGoing(t *testing.T, g *runningGate, phase string) goingAnswer {
	t.Helper()

	code := g.wait(t)
	var answer goingAnswer
	if err := json.Unmarshal(g.stdout.Bytes(), &answer); err != nil {
		t.Fatalf("exit %d, stdout %q is not a JSON envelope: %v", code, g.stdout.String(), err)
	}
	if code != SlotBusyExit || !answer.OK || answer.Done == nil || *answer.Done || !strings.Contains(answer.Message, "run the same command again in a turn that does nothing else") {
		t.Fatalf("gate = exit %d, %+v; want exit %d, ok true, done false and a re-run message", code, answer, SlotBusyExit)
	}
	if phase != "" && answer.Phase != phase {
		t.Errorf("answered phase = %q; want %q", answer.Phase, phase)
	}
	return answer
}

// requireBothHolders fails unless answer says no slot is free and names the two holders acquireAll took.
func requireBothHolders(t *testing.T, answer goingAnswer) {
	t.Helper()

	var sites []string
	for _, holder := range answer.Holders {
		sites = append(sites, holder["site"])
	}
	slices.Sort(sites)
	if answer.SlotFree == nil || *answer.SlotFree || !slices.Equal(sites, []string{"holder one", "holder two"}) {
		t.Errorf("answer = %+v; want slot_free false naming both holders", answer)
	}
}

// currentRunOf returns the run the key of a call from cwd with words names as current, once there is one.
func currentRunOf(t *testing.T, anchor, cwd string, words ...string) detachRun {
	t.Helper()

	return currentRunIn(t, detachKeyDir(anchor, verbTest, cwd, words))
}

// currentRunIn returns the run the key directory keyDir names as current, once there is one.
func currentRunIn(t *testing.T, keyDir string) detachRun {
	t.Helper()

	path := filepath.Join(keyDir, currentFile)
	var current currentRecord
	eventually(t, "the key's current run", func() bool {
		var found bool
		current, found = readRunFile[currentRecord](path)
		return found
	})
	return detachRun{dir: filepath.Join(filepath.Dir(path), current.RunID)}
}

// runnerPIDOf returns the pid in the process file of run, once run holds one.
func runnerPIDOf(t *testing.T, run detachRun) int {
	t.Helper()

	var process processRecord
	eventually(t, "the run's process file", func() bool {
		var found bool
		process, found = readRunFile[processRecord](run.path(processFile))
		return found
	})
	return process.PID
}

// waitExitOf returns the exit file of run, once it holds one.
func waitExitOf(t *testing.T, run detachRun) detachExit {
	t.Helper()

	var exit detachExit
	eventually(t, "the run's exit file", func() bool {
		var found bool
		exit, found = readRunFile[detachExit](run.path(exitFile))
		return found
	})
	return exit
}

// requireLive fails unless the runner pid is alive and run has no exit file.
func requireLive(t *testing.T, run detachRun, runner int, when string) {
	t.Helper()

	if _, ended := readRunFile[detachExit](run.path(exitFile)); ended || !proc.IsAlive(runner) {
		t.Errorf("runner alive = %v, exit file present = %v %s; want it live", proc.IsAlive(runner), ended, when)
	}
}

// signalPID sends sig to pid, or kills it where the platform has no such signal.
func signalPID(t *testing.T, pid int, sig syscall.Signal) {
	t.Helper()

	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		err = process.Kill()
	} else {
		err = process.Signal(sig)
	}
	if err != nil {
		t.Fatalf("signal %d: %v", pid, err)
	}
}

// killTier kills the stand-in invocation record and its sleeper.
func killTier(record standInRecord) {
	for _, pid := range []int{record.PID, record.Grandchild} {
		if pid != 0 {
			_ = (&os.Process{Pid: pid}).Kill()
		}
	}
}

// settleRunners ends every runner whose run directory lies under anchor's gate directory.
// It then settles the stand-ins that observed recorded, and waits for them.
// A runner ends at its next lease read once the lease is expired, killing its tier's tree as a passed lease does.
func settleRunners(t *testing.T, anchor string, observed *runningGate) {
	t.Helper()

	runs, _ := filepath.Glob(filepath.Join(gateslot.WaitDir(anchor), detachDirName, "*", "*"))
	var runners []int
	for _, dir := range runs {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue
		}
		run := detachRun{dir: dir}
		if err := run.expireLease(time.Now()); err != nil {
			t.Errorf("expire the lease of %s: %v", dir, err)
		}
		if process, found := readRunFile[processRecord](run.path(processFile)); found {
			runners = append(runners, process.PID)
		}
	}
	for _, pid := range runners {
		eventually(t, "a runner to end", func() bool { return processGone(pid) })
	}
	for _, record := range observed.tierRecords(t) {
		killTier(record)
	}
	for _, record := range observed.tierRecords(t) {
		eventually(t, "a stand-in to end", func() bool {
			return processGone(record.PID) && (record.Grandchild == 0 || processGone(record.Grandchild))
		})
	}
}

// detachRig is one hubforge hub holding the gate.yaml every call shares, and the stand-in record each call appends to.
type detachRig struct {
	t        *testing.T
	h        *hubforge.Hub
	prime    string
	anchor   string
	pool     *gateslot.Pool
	observed *runningGate
}

// newDetachRig builds a hub whose gate.yaml declares the scenario tiers and a `finalize` key over tier0.
// Its tier0 is never carried, so a step's call over a tree an earlier step passed on still starts a runner.
// It settles every runner its calls started when the test ends.
func newDetachRig(t *testing.T) *detachRig {
	t.Helper()

	// The flow's steps start gate calls of a stand-in tier one after another, so the flow holds their light units throughout.
	holdHeavyTree(t, lightTreeUnits)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	config := scenarioConfig(t, func(cfg map[string]any) {
		cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0}, "scope": "all"}}
		cfg["tiers"].(map[string]any)["tier0"].(map[string]any)["carry"] = false
	})
	if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), config, 0o644); err != nil {
		t.Fatal(err)
	}
	rig := &detachRig{
		t: t, h: h, prime: h.PrimeWorktree(), anchor: h.Location.AnchorPath(), pool: hubgeom.GateSlots(h.Location),
		observed: &runningGate{record: filepath.Join(t.TempDir(), "standin.json")},
	}
	t.Cleanup(func() { settleRunners(t, rig.anchor, rig.observed) })
	return rig
}

// step runs fn as a subtest of the rig's test, one after the other with the steps before it.
// The rig's helpers report to the subtest while fn runs.
func (r *detachRig) step(name string, fn func(t *testing.T)) {
	r.t.Helper()

	parent := r.t
	parent.Run(name, func(t *testing.T) {
		r.t = t
		defer func() { r.t = parent }()
		fn(t)
	})
}

// call starts a capped call from the prime over the targets args name.
func (r *detachRig) call(capWait string, env []string, args ...string) *runningGate {
	r.t.Helper()

	return startCappedGate(r.t, r.prime, r.observed.record, capWait, env, args...)
}

// currentRun returns the run the prime's key for the targets names as current.
func (r *detachRig) currentRun(targets ...string) detachRun {
	r.t.Helper()

	return currentRunOf(r.t, r.anchor, r.prime, targets...)
}

// invocations returns the tier invocations the stand-in recorded over every call of the rig.
func (r *detachRig) invocations() []standInRecord {
	r.t.Helper()

	return r.observed.tierRecords(r.t)
}

// waitInvocations waits for the stand-in to have recorded count tier invocations and returns the latest.
func (r *detachRig) waitInvocations(count int) standInRecord {
	r.t.Helper()

	eventually(r.t, "the stand-in's tier invocations", func() bool { return len(r.invocations()) >= count })
	records := r.invocations()
	return records[count-1]
}

// holdRun starts a capped call over targets whose stand-in holds its tier, and waits for its going answer.
// env follows the hold in the call's environment.
// It returns the run the call started or joined and the stand-in's record of it.
// Every earlier stand-in of the rig has recorded by the time of the call, so the next record is this run's.
func (r *detachRig) holdRun(capWait string, env []string, targets ...string) (detachRun, standInRecord) {
	r.t.Helper()

	before := len(r.invocations())
	requireGoing(r.t, r.call(capWait, slices.Concat(holdEnv, env), targets...), "")
	held := r.waitInvocations(before + 1)
	return r.currentRun(targets...), held
}

// requireFree fails unless every gate slot is free and no wait record is left.
func (r *detachRig) requireFree() {
	r.t.Helper()

	eventually(r.t, "the slots to be free", func() bool {
		holders, err := r.pool.Holders()
		return err == nil && len(holders) == 0
	})
	if waits, err := gateslot.ReadWaits(gateslot.WaitDir(r.anchor)); err != nil || len(waits) != 0 {
		r.t.Errorf("ReadWaits = (%+v, %v); want no wait record left", waits, err)
	}
}

// requireEnded fails unless the stand-in invocation record and its sleeper end.
func requireEnded(t *testing.T, record standInRecord) {
	t.Helper()

	eventually(t, "the tier's command and its sleeper to end", func() bool {
		return processGone(record.PID) && (record.Grandchild == 0 || processGone(record.Grandchild))
	})
}

// writePlan replaces the plan of the rig's prime with one of cards.
func (r *detachRig) writePlan(cards ...plankit.Card) {
	r.t.Helper()

	planDir := planparser.PlanDir(r.anchor)
	if err := os.RemoveAll(planDir); err != nil {
		r.t.Fatal(err)
	}
	plankit.Write(r.t, planDir, plankit.Plan{Approved: true, Cards: cards})
}

// cardCall starts a capped `card-verify` call for the card id from the prime.
func (r *detachRig) cardCall(capWait string, env []string, id string) *runningGate {
	r.t.Helper()

	all := slices.Concat([]string{capStrandEntry, helperRecordEnv + "=" + r.observed.record, helperCapEnv + "=" + capWait}, pollEnv, env)
	return startGate(r.t, gateRun{cwd: r.prime, args: []string{"card-verify", id}, env: all})
}

// cardRun returns the current run of the key of a `card-verify` call that names the card id, once there is one.
func (r *detachRig) cardRun(id string) detachRun {
	r.t.Helper()

	location, inHub, err := resolveHub(r.prime)
	if err != nil || !inHub {
		r.t.Fatalf("resolveHub(%s) = (%v, %v); want a hub", r.prime, inHub, err)
	}
	return currentRunIn(r.t, detachKeyDir(r.anchor, verbCardVerify, location.WorktreePath(), []string{id}))
}

// requireFailedStart fails unless g, a call over target whose runner never started, ended as one:
// exit 1 with the lines that tell the caller what to do, the lease passed and the process file naming the front.
// It returns the run the call made.
func (r *detachRig) requireFailedStart(g *runningGate, target string, wantLines ...string) detachRun {
	r.t.Helper()

	if code := g.wait(r.t); code != 1 {
		r.t.Fatalf("call = exit %d, stdout %q; want 1", code, g.stdout.String())
	}
	for _, want := range append(wantLines, "--wait", "run the same command again") {
		if !strings.Contains(g.stdout.String(), want) {
			r.t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
		}
	}
	run := r.currentRun(target)
	if run.leaseHolds(time.Now()) {
		r.t.Error("the lease of the run that never started still holds; want it passed")
	}
	if process, found := readRunFile[processRecord](run.path(processFile)); !found || process.PID != g.cmd.Process.Pid {
		r.t.Errorf("process file = %+v, %v; want it to name the front %d", process, found, g.cmd.Process.Pid)
	}
	return run
}

// readPIDFile returns the pid the file at path holds, once it holds one.
func readPIDFile(t *testing.T, path string) int {
	t.Helper()

	var pid int
	eventually(t, "the pid file", func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	})
	return pid
}

// TestGateTest_DetachedRun_FrontLifeCycle drives the live parts of a capped front over one hub.
// It runs one subtest after another.
// The steps share the hub's slots, stand-in record and key directories, so none runs in parallel.
func TestGateTest_DetachedRun_FrontLifeCycle(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	rig := newDetachRig(t)
	posixOnly := func(t *testing.T) {
		t.Helper()
		if runtime.GOOS == "windows" {
			t.Skip("the step sends POSIX signals or runs a shell line")
		}
	}

	rig.step("a held run is joined and its lease renewed, then its exit is replayed once it is released", func(t *testing.T) {
		path, release := newRelease(t)
		releasable := []string{releaseEnv(path), helperDelayEnv + "=0s", helperExitEnv + "=7"}
		requireGoing(t, rig.call(shortCap, slices.Concat(releasable, []string{graceEnv(joinGrace)}), "./pkg"), "")
		run := rig.currentRun("./pkg")
		runner := runnerPIDOf(t, run)
		waitPhaseOf(t, run, phaseRunning)
		holders, err := rig.pool.Holders()
		if err != nil {
			t.Fatal(err)
		}
		if len(holders) != 1 || holders[0].Marker != "LYM_GATE_TEST_PID="+strconv.Itoa(holders[0].PID) {
			t.Errorf("Holders() = %+v; want the one tier holder, marked with its own pid", holders)
		}
		first, ok := readRunFile[leaseRecord](run.path(leaseFile))
		if !ok {
			t.Fatal("the run holds no lease after the first call")
		}
		// The joining call's cap ends past the first call's lease, so the run outlives that lease only through the join.
		joinCap := (time.Until(first.Deadline) + joinMargin).Round(time.Millisecond)
		requireGoing(t, rig.call(joinCap.String(), []string{graceEnv(keptGrace)}, "./pkg"), "running tier0")
		if joined := rig.currentRun("./pkg"); joined.dir != run.dir {
			t.Fatalf("second call ran %s; want it to join %s", joined.dir, run.dir)
		}
		if second, _ := readRunFile[leaseRecord](run.path(leaseFile)); !second.Deadline.After(first.Deadline) {
			t.Errorf("lease deadline = %s after the joining call; want it later than the first call's %s", second.Deadline, first.Deadline)
		}
		requireLive(t, run, runner, "after the first call's deadline plus grace")

		release()
		if exit := waitExitOf(t, run); exit != (detachExit{Code: 7}) {
			t.Errorf("exit file = %+v; want code 7, not abandoned", exit)
		}
		replay := rig.call(longCap, nil, "./pkg")
		if code := replay.wait(t); code != 7 {
			t.Fatalf("replaying call = exit %d, stdout %q; want the stand-in's 7", code, replay.stdout.String())
		}
		for _, want := range []string{"standin ran", "gate test: tier0 "} {
			if !strings.Contains(replay.stdout.String(), want) {
				t.Errorf("replaying call stdout = %q; want the run's output holding %q", replay.stdout.String(), want)
			}
		}
		if again, _ := rig.holdRun(shortCap, nil, "./pkg"); again.dir == run.dir {
			t.Errorf("the call after the replay joined run %s, whose result it printed; want a fresh run", run.dir)
		}
	})

	rig.step("a changed tree joins the run and says so, and --restart supersedes it and ends its runner and tier", func(t *testing.T) {
		// The step before left a held run over the unchanged tree, which this step joins and then supersedes.
		superseded := rig.currentRun("./pkg")
		held := rig.invocations()[len(rig.invocations())-1]
		supersededRunner := runnerPIDOf(t, superseded)
		untracked := filepath.Join(rig.prime, "row-dirty.txt")
		if err := os.WriteFile(untracked, []byte("dirty\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(untracked) })
		joined := requireGoing(t, rig.call(shortCap, nil, "./pkg"), "")
		if !joined.TreeChanged || !strings.Contains(joined.Message, "--restart") {
			t.Errorf("call over the changed dirty paths = %+v; want tree_changed true and a message naming --restart", joined)
		}
		if rig.currentRun("./pkg").dir != superseded.dir {
			t.Fatalf("the call over the changed dirty paths started a fresh run; want it to join %s", superseded.dir)
		}
		requireLive(t, superseded, supersededRunner, "after a call over the changed dirty paths")

		fresh := rig.call(longCap, []string{helperExitEnv + "=5"}, "--restart", "./pkg")
		if code := fresh.wait(t); code != 5 {
			t.Errorf("call with --restart = exit %d, stdout %q; want the new run's 5", code, fresh.stdout.String())
		}
		if rig.currentRun("./pkg").dir == superseded.dir {
			t.Errorf("the call with --restart joined run %s; want a fresh run over the changed dirty paths", superseded.dir)
		}
		eventually(t, "the superseded runner to end", func() bool { return processGone(supersededRunner) })
		requireEnded(t, held)
		rig.requireFree()
	})

	rig.step("a runner killed without an exit file leaves a run no call joins", func(t *testing.T) {
		killed, held := rig.holdRun(shortCap, nil, "./pkg")
		killedRunner := runnerPIDOf(t, killed)
		signalPID(t, killedRunner, syscall.SIGKILL)
		eventually(t, "the killed runner to end", func() bool { return processGone(killedRunner) })
		killTier(held)
		requireEnded(t, held)
		fresh := rig.call(longCap, nil, "./pkg")
		if code := fresh.wait(t); code != 0 {
			t.Errorf("call after the killed runner = exit %d, stdout %q; want the fresh run's 0", code, fresh.stdout.String())
		}
		if rig.currentRun("./pkg").dir == killed.dir {
			t.Errorf("the call joined the killed run %s; want a fresh run", killed.dir)
		}
	})

	rig.step("a SIGTERM to a waiting front ends the front alone and the next call replays the run", func(t *testing.T) {
		posixOnly(t)
		path, release := newRelease(t)
		releasable := []string{releaseEnv(path), helperDelayEnv + "=0s", helperExitEnv + "=9"}
		// The key's current run is the ended one of the step above until the call starts its own.
		previous := rig.currentRun("./pkg").dir
		waiting := rig.call(longCap, releasable, "./pkg")
		eventually(t, "the call's fresh run", func() bool { return rig.currentRun("./pkg").dir != previous })
		run := rig.currentRun("./pkg")
		runner := runnerPIDOf(t, run)
		waitPhaseOf(t, run, phaseRunning)
		signalPID(t, waiting.cmd.Process.Pid, syscall.SIGTERM)
		if code := waiting.wait(t); code != 128+int(syscall.SIGTERM) {
			t.Errorf("front = exit %d, stdout %q; want 143", code, waiting.stdout.String())
		}
		if !proc.IsAlive(runner) {
			t.Error("the runner ended with its front; want it to go on")
		}
		release()
		if exit := waitExitOf(t, run); exit != (detachExit{Code: 9}) {
			t.Errorf("exit file = %+v; want code 9, not abandoned", exit)
		}
		replayed := rig.call(longCap, nil, "./pkg")
		if code := replayed.wait(t); code != 9 {
			t.Errorf("call after the front's SIGTERM = exit %d, stdout %q; want the run's 9 replayed", code, replayed.stdout.String())
		}
	})

	rig.step("a SIGTERM to the runner ends a waiting call with done false and the tier tree and slot are freed", func(t *testing.T) {
		posixOnly(t)
		before := len(rig.invocations())
		waiting := rig.call(longCap, holdEnv, "./pkg")
		held := rig.waitInvocations(before + 1)
		run := rig.currentRun("./pkg")
		signalPID(t, runnerPIDOf(t, run), syscall.SIGTERM)
		requireGoing(t, waiting, "")
		if exit := waitExitOf(t, run); exit != (detachExit{Code: 128 + int(syscall.SIGTERM), Abandoned: true}) {
			t.Errorf("exit file = %+v; want 143, abandoned", exit)
		}
		requireEnded(t, held)
		rig.requireFree()
	})

	rig.step("a passed lease ends the tier, frees its slot and abandons the run, which no later call replays", func(t *testing.T) {
		// The grace outlasts any start of the runner on a loaded machine, and the test passes the lease once the tier runs:
		// a lease that passed first would abandon the run before its tier ever ran.
		abandoned, held := rig.holdRun(shortCap, []string{graceEnv(abandonGrace)}, "./pkg")
		if err := abandoned.expireLease(time.Now()); err != nil {
			t.Fatal(err)
		}
		if exit := waitExitOf(t, abandoned); exit != (detachExit{Code: 1, Abandoned: true}) {
			t.Errorf("exit file = %+v; want code 1, abandoned", exit)
		}
		requireEnded(t, held)
		rig.requireFree()
		fresh := rig.call(longCap, nil, "./pkg")
		if code := fresh.wait(t); code != 0 {
			t.Errorf("call after the abandoned run = exit %d, stdout %q; want a fresh run's 0, not the abandoned run's 1", code, fresh.stdout.String())
		}
		if rig.currentRun("./pkg").dir == abandoned.dir {
			t.Errorf("the call joined the abandoned run %s; want a fresh run", abandoned.dir)
		}
	})

	rig.step("a call with every slot held answers in the phase slots naming the holders, and a second call joins the run", func(t *testing.T) {
		before := len(rig.invocations())
		first, second := acquireAll(t, rig.pool)
		requireGoing(t, rig.call(shortCap, nil, "./slots"), "")
		run := rig.currentRun("./slots")
		waitPhaseOf(t, run, phaseSlots)
		requireBothHolders(t, requireGoing(t, rig.call(shortCap, nil, "./slots"), "slots tier0"))
		if joined := rig.currentRun("./slots"); joined.dir != run.dir {
			t.Errorf("second call ran %s; want it to join %s", joined.dir, run.dir)
		}
		if err := first.Release(); err != nil {
			t.Fatal(err)
		}
		if err := second.Release(); err != nil {
			t.Fatal(err)
		}
		if exit := waitExitOf(t, run); exit != (detachExit{}) {
			t.Errorf("exit file = %+v; want code 0, not abandoned", exit)
		}
		if got := len(rig.invocations()) - before; got != 1 {
			t.Errorf("tier invocations = %d; want the joined run's one", got)
		}
	})

	rig.step("a runner that never starts fails the call and the run is refused to a hand call", func(t *testing.T) {
		never := rig.requireFailedStart(
			rig.call(longCap, []string{helperLaunchEnv + "=none", claimBoundEnv("100ms")}, "./never"), "./never", runnerNeverStartedLine)
		code, output := runGate(t, gateRun{cwd: rig.prime, args: []string{"run-detached", never.dir}})
		if code != 1 || !strings.Contains(output, "no live lease") {
			t.Errorf("run-detached on the run = exit %d, stdout %q; want 1 refusing a run with no live lease", code, output)
		}
	})

	rig.step("a plan edited between the front's read and the runner's makes the runner record the refusal and the call replays it", func(t *testing.T) {
		// The card line is a shell script.
		posixOnly(t)
		rig.writePlan(verifyCard(4, "alpha", "true"))
		edited := rig.cardCall(longCap, []string{helperLaunchEnv + "=late", helperLateEnv + "=300ms", claimBoundEnv("1m")}, "4")
		run := rig.cardRun("4-alpha")
		rig.writePlan(verifyCard(9, "other", "true"))
		if code := edited.wait(t); code != 1 {
			t.Fatalf("call = exit %d, stdout %q; want 1", code, edited.stdout.String())
		}
		for _, want := range []string{"names no card", "9-other", "way forward"} {
			if !strings.Contains(edited.stdout.String(), want) {
				t.Errorf("stdout = %q; want the replayed refusal holding %q", edited.stdout.String(), want)
			}
		}
		if exit := waitExitOf(t, run); exit != (detachExit{Code: 1}) {
			t.Errorf("exit file = %+v; want code 1, not abandoned", exit)
		}
	})

	rig.step("a passed lease ends a --wait gate line through its child, and the next call ends the line group of a killed runner", func(t *testing.T) {
		// The card lines are shell scripts, and the runner ties them to itself with the parent-death signal.
		// Windows has no counterpart to that signal.
		posixOnly(t)
		groupPIDs := filepath.Join(t.TempDir(), "group-pid")
		stubDir := t.TempDir()
		// The stub stands for `lym`: it drops the `gate` word and runs the test binary in the gate role.
		stub := "#!/bin/sh\nshift\nexec env " + helperEnv + "=" + helperRoleGate + " " + os.Args[0] + " \"$@\"\n"
		if err := os.WriteFile(filepath.Join(stubDir, "lym"), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
		rig.writePlan(
			verifyCard(6, "charlie", "lym gate test --wait ./pkg"),
			verifyCard(7, "delta", "sleep 60 & echo $! > "+groupPIDs+"; wait"),
		)

		// The grace outlasts any start of the line's child, and the test passes the lease once the tier runs:
		// a lease that passed first would end the line before its child ever ran the tier.
		before := len(rig.invocations())
		env := append([]string{graceEnv("1m"), "PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH")}, holdEnv...)
		requireGoing(t, rig.cardCall(shortCap, env, "6"), "")
		held := rig.waitInvocations(before + 1)
		chained := rig.cardRun("6-charlie")
		eventually(t, "the chained line's process tree record", func() bool {
			_, found := readRunFile[proc.TreeRecord](chained.path(lineFile))
			return found
		})
		if err := chained.expireLease(time.Now()); err != nil {
			t.Fatal(err)
		}
		if exit := waitExitOf(t, chained); exit != (detachExit{Code: 1, Abandoned: true}) {
			t.Errorf("exit file = %+v; want code 1, abandoned", exit)
		}
		if _, found := readRunFile[proc.TreeRecord](chained.path(lineFile)); found {
			t.Error("the ended line's process tree record is still on disk; want it removed once the line ended")
		}
		requireEnded(t, held)
		rig.requireFree()

		requireGoing(t, rig.cardCall(shortCap, nil, "7"), "")
		backgrounded := readPIDFile(t, groupPIDs)
		killed := rig.cardRun("7-delta")
		eventually(t, "the line's process tree record", func() bool {
			_, found := readRunFile[proc.TreeRecord](killed.path(lineFile))
			return found
		})
		runner := runnerPIDOf(t, killed)
		signalPID(t, runner, syscall.SIGKILL)
		eventually(t, "the killed runner to end", func() bool { return processGone(runner) })
		if !proc.IsAlive(backgrounded) {
			t.Fatal("the backgrounded sleep ended with its runner; want it to outlive the parent-death signal")
		}
		requireGoing(t, rig.cardCall(shortCap, nil, "7"), "")
		eventually(t, "the backgrounded sleep to end", func() bool { return processGone(backgrounded) })
		if rig.cardRun("7-delta").dir == killed.dir {
			t.Errorf("the second call joined the killed run %s; want a fresh run", killed.dir)
		}
	})

	rig.step("a pair's runner is registered under its slug with the gate role and the sparing teardown ends it", func(t *testing.T) {
		runProcDir := fabriclayout.RunProcDir(rig.h.Location.HubPath)
		// A call from the prime registers nothing.
		if entries, err := os.ReadDir(runProcDir); err == nil && len(entries) != 0 {
			t.Errorf("run-process directory holds %d entries after the prime's calls; want none", len(entries))
		}
		hubforge.AddPair(t, rig.h, "gate-pair")
		pair := rig.h.PairCodeWorktree("gate-pair")
		location, err := lymcwd.ResolveWorktree(pair)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { settleRunners(t, location.AnchorPath(), rig.observed) })
		requireGoing(t, startCappedGate(t, pair, rig.observed.record, shortCap, holdEnv, "./pair"), "")
		pairRunner := runnerPIDOf(t, currentRunOf(t, location.AnchorPath(), pair, "./pair"))
		records, err := runproc.List(runProcDir, location.WorktreeName)
		if err != nil || len(records) != 1 || records[0].PID != pairRunner || records[0].Role != runproc.RoleGate {
			t.Fatalf("registered processes of %s = (%+v, %v); want the runner %d with the gate role", location.WorktreeName, records, err, pairRunner)
		}
		if entries, err := os.ReadDir(runProcDir); err != nil || len(entries) != 1 {
			t.Errorf("run-process directory = (%v, %v); want the pair's owner alone", entries, err)
		}
		if _, err := runproc.EndSparing(runProcDir, location.WorktreeName, os.Getpid(), runproc.RoleDobby); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the pair's runner to end", func() bool { return processGone(pairRunner) })
	})
}

// TestGateTest_DetachedRun_OutsideAHub drives a capped call from a worktree outside every hub:
// it runs unslotted in a runner and registers nothing.
func TestGateTest_DetachedRun_OutsideAHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	// The call's tier is a stand-in, so its processes build nothing.
	holdHeavyTree(t, lightTreeUnits)

	worktree := standaloneWorktree(t, true)
	gitkit.CommitFile(t, worktree, "README.md", "standalone\n", "init")
	location, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		t.Fatal(err)
	}
	observed := &runningGate{record: filepath.Join(t.TempDir(), "standin.json")}
	t.Cleanup(func() { settleRunners(t, location.AnchorPath(), observed) })
	path, release := newRelease(t)
	env := []string{releaseEnv(path), helperDelayEnv + "=0s", helperExitEnv + "=4"}

	requireGoing(t, startCappedGate(t, worktree, observed.record, shortCap, env, "./pkg"), "")
	release()
	waitExitOf(t, currentRunOf(t, location.AnchorPath(), worktree, "./pkg"))
	replay := startCappedGate(t, worktree, observed.record, longCap, env, "./pkg")
	if code := replay.wait(t); code != 4 {
		t.Errorf("second call = exit %d, stdout %q; want the stand-in's 4", code, replay.stdout.String())
	}
	if record := observed.tierRecords(t)[0]; record.Slot != "" {
		t.Errorf("stand-in slot = %q; want an unslotted run", record.Slot)
	}
	if _, err := os.Stat(fabriclayout.RunProcDir(location.HubPath)); !os.IsNotExist(err) {
		t.Errorf("run-process directory stat error = %v; want nothing registered", err)
	}
}
