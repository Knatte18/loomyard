// detachfront_integration_test.go drives the capped front of `lym gate test` over hubforge hubs.
// Each call runs in a process of its own, against a stand-in tier command and the runners the front starts.
// One flow test shares one hub across a sequence of subtests.
// They cover the life cycle of a run, the slots, the card lines and the pair's runner.
// Its last subtest drives a worktree outside every hub instead.
// The decisions behind each answer are table rows in gatecore.
// A call that must not end is held on a release file, so no test races a timer;
// the periods are a few tens of milliseconds.
// One further test runs a front in the test process, to measure the heap it holds while it waits.

package gatecli

import (
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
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

	eventuallyAt(t, "the run's phase "+state, run.path(phaseFile), func() bool {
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

// requireBothHolders fails unless answer says no slot is free
// and names the two holders, at the sites "holder one" and "holder two".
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
	eventuallyAt(t, "the key's current run", path, func() bool {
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
	eventuallyAt(t, "the run's process file", run.path(processFile), func() bool {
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
	eventuallyAt(t, "the run's exit file", run.path(exitFile), func() bool {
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
		pollkit.WaitFor(t, eventualBound, eventualInterval, "a runner to end", func() bool { return processGone(pid) })
	}
	for _, record := range observed.tierRecords(t) {
		killTier(record)
	}
	for _, record := range observed.tierRecords(t) {
		pollkit.WaitFor(t, eventualBound, eventualInterval, "a stand-in to end", func() bool {
			return processGone(record.PID) && (record.Grandchild == 0 || processGone(record.Grandchild))
		})

	}
}

// requireEnded fails unless the stand-in invocation record and its sleeper end.
func requireEnded(t *testing.T, record standInRecord) {
	t.Helper()

	pollkit.WaitFor(t, eventualBound, eventualInterval, "the tier's command and its sleeper to end", func() bool {
		return processGone(record.PID) && (record.Grandchild == 0 || processGone(record.Grandchild))
	})

}

// readPIDFile returns the pid the file at path holds, once it holds one.
func readPIDFile(t *testing.T, path string) int {
	t.Helper()

	var pid int
	eventuallyAt(t, "the pid file", path, func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	})
	return pid
}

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

	// The steps share the hub's slots, stand-in record and key directories, so none runs in parallel.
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
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the superseded runner to end", func() bool { return processGone(supersededRunner) })
		requireEnded(t, held)
		rig.requireFree()
	})

	rig.step("a runner killed without an exit file leaves a run no call joins", func(t *testing.T) {
		killed, held := rig.holdRun(shortCap, nil, "./pkg")
		killedRunner := runnerPIDOf(t, killed)
		signalPID(t, killedRunner, syscall.SIGKILL)
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the killed runner to end", func() bool { return processGone(killedRunner) })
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
		currentPath := filepath.Join(detachKeyDir(rig.anchor, verbTest, rig.prime, []string{"./pkg"}), currentFile)
		eventuallyAt(t, "the call's fresh run", currentPath, func() bool { return rig.currentRun("./pkg").dir != previous })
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
		eventuallyAt(t, "the chained line's process tree record", chained.path(lineFile), func() bool {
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
		eventuallyAt(t, "the line's process tree record", killed.path(lineFile), func() bool {
			_, found := readRunFile[proc.TreeRecord](killed.path(lineFile))
			return found
		})
		runner := runnerPIDOf(t, killed)
		signalPID(t, runner, syscall.SIGKILL)
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the killed runner to end", func() bool { return processGone(runner) })
		if !proc.IsAlive(backgrounded) {
			t.Fatal("the backgrounded sleep ended with its runner; want it to outlive the parent-death signal")
		}
		requireGoing(t, rig.cardCall(shortCap, nil, "7"), "")
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the backgrounded sleep to end", func() bool { return processGone(backgrounded) })
		if rig.cardRun("7-delta").dir == killed.dir {
			t.Errorf("the second call joined the killed run %s; want a fresh run", killed.dir)
		}
	})

	rig.step("a run agent's call of a whole tier3 that is not billed or a whole tmux tier is refused and runs no tier, and a tmux-tier call naming a package is still capped", func(t *testing.T) {
		before := len(rig.invocations())
		for _, call := range []struct {
			args []string
			want string
		}{
			{[]string{"--tier", "3", "./pkg"}, "lym gate test --tier 3"},
			{[]string{"--tier", "6"}, "lym gate test --tier 6"},
			{[]string{"--gate", "weave", "./..."}, "lym gate test --tier 6"},
		} {
			refused := rig.call(longCap, nil, call.args...)
			if code := refused.wait(t); code != 1 || !strings.Contains(refused.stdout.String(), call.want) {
				t.Errorf("call %q = exit %d, stdout %q; want 1 and a refusal naming %q", call.args, code, refused.stdout.String(), call.want)
			}
		}
		if got := len(rig.invocations()) - before; got != 0 {
			t.Errorf("tier invocations = %d; want none", got)
		}

		run, held := rig.holdRun(shortCap, []string{graceEnv(keptGrace)}, "--tier=6", "./pkg")
		if err := run.expireLease(time.Now()); err != nil {
			t.Fatal(err)
		}
		waitExitOf(t, run)
		requireEnded(t, held)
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
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the pair's runner to end", func() bool { return processGone(pairRunner) })
	})

	t.Run("a capped call from a worktree outside every hub runs unslotted in a runner and registers nothing", func(t *testing.T) {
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
	})
}

// heapAllocBytes returns the bytes of the heap objects allocated and not yet collected, without collecting.
func heapAllocBytes() uint64 {
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}

func TestFrontRun_HoldsNoPackIndexWhileItWaits(t *testing.T) {
	// The test measures the whole process's heap, so it calls no t.Parallel.
	tiergate.Require(t, 1)

	const (
		blobs = 100_000
		// indexBytes is less than the pack index of the blobs holds, and slack less than that.
		indexBytes = 4 << 20
		slack      = 2 << 20
		// fallBound is shorter than the idle period after which an object store drops its index on its own.
		fallBound = 10 * time.Second
	)
	dir := t.TempDir()
	gitkit.MustRun(t, dir, "git", "init", "-b", "main")
	gitkit.CommitFile(t, dir, "a.txt", "hello", "init")
	var stream strings.Builder
	for i := range blobs {
		content := fmt.Sprintf("blob %d\n", i)
		fmt.Fprintf(&stream, "blob\ndata %d\n%s\n", len(content), content)
	}
	stream.WriteString("commit refs/heads/main\ncommitter t <t@example.com> 0 +0000\ndata 7\npacked\n\nfrom refs/heads/main^0\n\n")
	if _, err := gitexec.RunStdin([]string{"fast-import", "--quiet"}, dir, stream.String()); err != nil {
		t.Fatalf("git fast-import of %d blobs error = %v", blobs, err)
	}
	head := gitkit.RevParse(t, dir, "HEAD")

	gitrepo.ReleaseObjectMemory()
	before := heapAllocBytes()
	launched := make(chan string, 1)
	// The stand-in runner reads a packed commit, as a call's reads before its wait do.
	f, stdout, _ := newFrontOver(t, detachSeams{claimBound: time.Minute, launch: func(spawn runnerSpawn) (int, error) {
		if _, err := gitrepo.New(dir).CommitParents(head); err != nil {
			return 0, err
		}
		if held := heapAllocBytes(); held < before+indexBytes {
			return 0, fmt.Errorf("heap after the read = %d bytes; want at least %d", held, before+indexBytes)
		}
		launched <- spawn.runDir
		return os.Getpid(), detachRun{dir: spawn.runDir}.claim(os.Getpid(), "runner-start")
	}})
	f.call.plainRoot = dir

	ended := make(chan int, 1)
	go func() { ended <- f.run(context.Background()) }()
	var run detachRun
	select {
	case runDir := <-launched:
		run = detachRun{dir: runDir}
	case code := <-ended:
		t.Fatalf("front ended with %d before its wait, stdout %q", code, stdout.String())
	}

	waiting := heapAllocBytes()
	for deadline := time.Now().Add(fallBound); waiting > before+slack && time.Now().Before(deadline); waiting = heapAllocBytes() {
		time.Sleep(testPollPeriod)
	}
	if waiting > before+slack {
		t.Errorf("heap while the front waits = %d bytes; want at most %d (the front drops the pack index before its wait)", waiting, before+slack)
	}

	if err := fsx.AtomicWriteBytes(run.path(exitFile), []byte(`{"code":0}`)); err != nil {
		t.Fatal(err)
	}
	if code := <-ended; code != 0 {
		t.Errorf("front = %d, stdout %q; want 0", code, stdout.String())
	}
}
