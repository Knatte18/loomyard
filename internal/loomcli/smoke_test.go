// smoke_test.go holds the smoke suite's live-hub flow over one providerless hub copy, and the helpers its files share.
// The flow covers what the hermetic tests cannot reach.
// It needs a real tmux server, a real detached driver process, and real advisory-lock interaction.
// It wires one hub copy with a pair per scenario.
// Every scenario runs as a parallel subtest on the hub's one tmux server.
// A pair has a session, run locks, a status file and driver processes of its own.
// Scenarios on distinct pairs therefore do not see one another's state.
// Only the hub-level state is shared: the watchdog daemon, the board sync and the reconcile stamp.
//
// Every verb here runs the built cmd/lym binary as a genuine subprocess, never clihelp.Execute in-process.
// "lym loom start" spawns its detached driver via os.Executable(), which resolves to the running binary,
// so an in-process call would resolve it to the test binary, not a binary "loom drive" knows how to dispatch.
//
// The lifecycle scenario guards two regressions.
// The first is the cleanliness ordering: loom's own seed dirtied the records worktree.
// That failed loom's first precondition row, which TestLoomVerbsOverABadReedPair pins.
// The second is the double-spawn window: the child took the run lock long after the spawn call returned.
// The lifecycle's concurrent-bootstrap step pins it.
//
// Driver liveness is timing-dependent.
// Tapestry's expanded producer table backs every row with a real producer,
// so no row reports Done unconditionally.
// A freshly bootstrapped driver against a pair with no discussion or plan artifacts bounces at Discussion-Write's gate.
// It does so a bounded number of times, set by the attempts budget of its "gates" entry.
// It then blocks well before any later row, so the lifecycle completes in well under a second.
// Tests that assert a driver process exists treat that as a best-effort observation:
// they log it rather than fail when the driver has already run to completion by check time.
// Assertions that must always hold read the status file's history instead.
// That history stays durable whether or not the driver process is still alive.

package loomcli

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// The pairs of the flow hub, one per scenario.
// A run's seed cannot be rewritten, and a session's strands are one scenario's own evidence.
// Scenarios that differ in either get a pair each.
const (
	flowStepSlug            = "flow-step"
	flowBlockedSlug         = "flow-blocked"
	flowLLMSlug             = "flow-llm"
	flowRunsSlug            = "flow-runs"
	flowRecordSeedSlug      = "flow-record-seed"
	flowRecordSeedArrasSlug = "flow-record-seed-arras"
	flowBurlerSlug          = "flow-burler"
	flowHarvestSlug         = "flow-harvest"
	flowRerunSlug           = "flow-rerun"
	flowGateSlug            = "flow-gate"
)

// providerlessHubRegistration is the template of the providerless hub with reed's shipped config.
// It holds wiredPairSlug, the pair the lifecycle scenario and the wired fixtures run on.
var providerlessHubRegistration = providerlessPairsRegistration("loomcli-providerless-hub", func(testing.TB) string {
	return reedengine.ConfigTemplate()
}, wiredPairSlug)

// flowScenarioSlugs are the pairs the flow scenarios other than the lifecycle add to their copy of the providerless hub.
// The hub's other users run on wiredPairSlug alone, so the template builds none of them.
var flowScenarioSlugs = []string{flowStepSlug, flowBlockedSlug, flowLLMSlug, flowRunsSlug, flowRecordSeedSlug,
	flowRecordSeedArrasSlug, flowBurlerSlug, flowHarvestSlug, flowRerunSlug, flowGateSlug}

// resolveFlowPair returns the location and the worktree path of the pair slug in h.
func resolveFlowPair(t *testing.T, h *hubforge.Hub, slug string) (*lymcwd.Location, string) {
	t.Helper()
	worktree := h.PairCodeWorktree(slug)
	loc, err := lymcwd.Resolve(worktree)
	if err != nil {
		t.Fatalf("lymcwd.Resolve(%s): %v", worktree, err)
	}
	return loc, worktree
}

// flowVerbEnv returns the environment of a scenario's verbs: no board push, and a home that holds one logged-in account.
// Under the package's shared state directory, other tests' failed launches leave reservations open.
// Those reservations filled the account's fallback cap, and a verb waited for account room past its timeout.
func flowVerbEnv(t *testing.T) []string {
	t.Helper()
	return append(append([]string{}, skipWalkPush...), loggedInAccountEnv(t)...)
}

// TestSmokeProviderlessHubFlows runs every live-hub scenario that needs no provider on one hub copy and one tmux server.
// Each scenario runs on a pair of its own, in parallel with the others.
// The scenarios cover the bootstrap lifecycle, the step and resume verbs and the llm-seeded starts.
// They also cover the way forward of a run stuck at Record-Seed and the live-pane producers over a stand-in provider.
func TestSmokeProviderlessHubFlows(t *testing.T) {
	tiergate.Require(t, 2)
	tmuxBinaryPath(t)
	t.Parallel()
	exe := lymbin.Build(t)
	h := copyHubTemplate(t, providerlessHubRegistration)
	for _, slug := range flowScenarioSlugs {
		hubforge.AddPair(t, h, slug)
	}
	hubLoc, _ := resolveFlowPair(t, h, wiredPairSlug)
	registerHubTeardown(t, hubLoc)

	scenarios := []struct {
		name string
		slug string
		run  func(t *testing.T, exe string, loc *lymcwd.Location, worktree string)
	}{
		{"bootstrap lifecycle", wiredPairSlug, runBootstrapLifecycle},
		{"step verbs then resume", flowStepSlug, runStepVerbsThenResume},
		{"resume names a status strand it cannot replace", flowBlockedSlug, runResumeNamesUnreplaceableStrand},
		{"llm-seeded start", flowLLMSlug, runLLMSeededStart},
		{"start beside a runs strand", flowRunsSlug, runStartBesideRunsStrand},
		{"record-seed resume", flowRecordSeedSlug, runRecordSeedResume},
		{"record-seed resume of a re-seeded arras run", flowRecordSeedArrasSlug, runReseededArrasResume},
		{"burler review attaches to a live reviewer", flowBurlerSlug, runBurlerReviewAttach},
		{"lead seat harvests a finished run with reed state gone", flowHarvestSlug, runLeadSeatHarvest},
		{"lead seat rerun removes the superseded strand", flowRerunSlug, runLeadSeatRerun},
		{"gate re-prompts through a real pane", flowGateSlug, runGateReprompt},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			t.Parallel()
			loc, worktree := resolveFlowPair(t, h, scenario.slug)
			scenario.run(t, exe, loc, worktree)
		})
	}
}

// tmuxBinaryPath returns the tmux binary path from LYM_LOOM_TMUX or from PATH.
// It skips the calling test when tmux is absent,
// so a run on a machine without the tool does not fail.
func tmuxBinaryPath(t *testing.T) string {
	t.Helper()
	if path := os.Getenv("LYM_LOOM_TMUX"); path != "" {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	path, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not found on PATH; set LYM_LOOM_TMUX to override")
	}
	return path
}

// registerHubServerTeardown registers the cleanup of the hub's tmux server for loc's hub.
// The kit kills the server and removes its socket file once every earlier cleanup has run,
// and the last cleanup ends every process still running under the test's temp dirs, such as a detached board sync.
func registerHubServerTeardown(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	reedGeom, err := hubgeom.ReedGeometry(loc)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	// Registered before the kills below, so it runs after them:
	// a git child of a killed process can still be writing into the hub when the temp dir is removed.
	waitForFixtureProcessesToExit(t, fixtureProcessPatience)
	// Registered before the first boot, so reed's boot finds the kit's hermetic server on the hub's key.
	tmuxkit.KillOnCleanup(t, tmuxBinaryPath(t), reedGeom.SocketKey)
}

// killHubWatchdogs kills the per-hub watchdog daemon of hubPath.
// The reap is unconditional, not a branch.
// The smoke tier builds and runs a real binary, so testing.Testing() is false there,
// and the spawn fires against this fixture's own hub, which the test then tears down.
// LYM_REED_WATCHDOG does not suppress the spawn:
// that key reaches the worktree-level watch goroutine, never the process start.
func killHubWatchdogs(hubPath string) {
	for _, pid := range findWatchdogPIDs(hubPath) {
		_ = proc.KillPID(pid)
	}
}

// registerHubTeardown registers the cleanups a test owns for a hub shared by several pairs.
// They end the hub's watchdog daemon, kill its tmux server and end the processes left under the test's temp dirs.
// A failed assertion then never leaves a live tmux server or a watchdog daemon behind.
// Each pair's own driver and session are the business of registerPairTeardown.
func registerHubTeardown(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	registerHubServerTeardown(t, loc)
	t.Cleanup(func() { killHubWatchdogs(loc.HubPath) })
}

// registerPairTeardown registers a cleanup that kills any surviving driver process for worktree.
// The cleanup then tears the pair's reed session down.
// The session's removal ends the hub's server only when it was the server's last session.
func registerPairTeardown(t *testing.T, loc *lymcwd.Location, worktree string) {
	t.Helper()
	t.Cleanup(func() {
		killGoDriver(worktree)
		eng := probeReedEngine(t, loc)
		_, _ = eng.Down()
	})
}

// registerBootstrapTeardown registers a cleanup that kills any surviving driver process for worktree
// and the per-hub watchdog daemon, then tears the reed substrate down.
// It serves a test that owns its hub and one pair.
func registerBootstrapTeardown(t *testing.T, loc *lymcwd.Location, worktree string) {
	t.Helper()
	registerHubServerTeardown(t, loc)
	t.Cleanup(func() {
		killGoDriver(worktree)
		killHubWatchdogs(loc.HubPath)
		eng := probeReedEngine(t, loc)
		_, _ = eng.Down()
	})
}

// killGoDriver kills the Go driver of worktree first, so it steps no more.
// It then kills the loop and step processes the driver spawned, which outlive it.
func killGoDriver(worktree string) {
	for _, pid := range findDriverPIDs(worktree) {
		_ = proc.KillPID(pid)
	}
	for _, pid := range findStepPIDs(worktree) {
		_ = proc.KillPID(pid)
	}
}

// findStepPIDs returns the pids of every live process whose current working directory is worktree.
// Such a process has an adjacent "loom" followed by "step" pair in its argv:
// the detached loop, or the step child the Go driver's --until-stop waiter spawns.
// Linux only; returns nil on any other GOOS.
func findStepPIDs(worktree string) []int {
	if runtime.GOOS != "linux" {
		return nil
	}
	var pids []int
	for _, pid := range testmain.Pids() {
		cwd, ok := testmain.ProcCwd(pid)
		if !ok || cwd != worktree {
			continue
		}
		argv, ok := testmain.ProcArgv(pid)
		if !ok {
			continue
		}
		for i := 0; i+1 < len(argv); i++ {
			if argv[i] == "loom" && argv[i+1] == "step" {
				pids = append(pids, pid)
				break
			}
		}
	}
	return pids
}

// probeReedEngine builds a standalone *reedengine.Engine for loc,
// so a test can query reed's own Status and Down without going through the loom CLI.
func probeReedEngine(t *testing.T, loc *lymcwd.Location) *reedengine.Engine {
	t.Helper()
	reedCfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: loc.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("load reed config: %v", err)
	}
	reedGeom, err := hubgeom.ReedGeometry(loc)
	if err != nil {
		t.Fatalf("reed geometry: %v", err)
	}
	return reedengine.New(reedCfg, reedGeom, shuttleengines.EnvScrub())
}

// waitRunLockFree polls until loc's run and driver locks are both observably free, or fails the test after timeout.
// A lock is released once its driver has run to completion, or once this test has killed it.
func waitRunLockFree(t *testing.T, loc *lymcwd.Location, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		runFree := lockFree(t, shedrun.RunLock(loc, shedrun.SelfRunID))
		driverFree := lockFree(t, shedrun.DriverLock(loc, shedrun.SelfRunID))
		if runFree && driverFree {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run lock free = %v and driver lock free = %v after %s", runFree, driverFree, timeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitRecordsIndexLockGone polls until the records worktree's git index.lock is absent, or fails the test after timeout.
// A killed driver can leave a git child it started holding the lock for a moment after the driver's own locks are free.
func waitRecordsIndexLockGone(t *testing.T, loc *lymcwd.Location, timeout time.Duration) {
	t.Helper()
	recordsDir := fabricengine.RecordsWorktree(loc)
	out, err := exec.Command("git", "-C", recordsDir, "rev-parse", "--git-path", "index.lock").Output()
	if err != nil {
		t.Fatalf("git -C %s rev-parse --git-path index.lock: %v", recordsDir, err)
	}
	lockPath := strings.TrimSpace(string(out))
	if !filepath.IsAbs(lockPath) {
		lockPath = filepath.Join(recordsDir, lockPath)
	}
	deadline := time.Now().Add(timeout)
	for {
		_, err := os.Stat(lockPath)
		if os.IsNotExist(err) {
			return
		}
		if err != nil {
			t.Fatalf("stat %s: %v", lockPath, err)
		}
		if time.Now().After(deadline) {
			t.Fatalf("records index lock %s still present after %s", lockPath, timeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// lockFree reports whether the lock at path is free, probing it without keeping it.
// A lock whose directory does not exist yet has never been taken, so it reads free.
func lockFree(t *testing.T, path string) bool {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the lock directory for %s: %v", path, err)
	}
	fl, free, err := lock.TryAcquireWriteLock(path)
	if err != nil {
		t.Fatalf("probe lock %s: %v", path, err)
	}
	if free {
		_ = fl.Release()
	}
	return free
}

// waitForCurrentProducer polls loc's status file until it records want as the current producer with
// the machine still running, or fails the test after timeout.
//
// A test that kills the detached driver must first wait until the row it means to kill is established.
// A driver killed at an arbitrary moment lands on whichever row it happened to reach,
// so an assertion about the row it was on races.
//
// The poll interval is short relative to that window.
// The fixture's shuttle.startup_timeout_s is 2 unless a test raises it.
// Discussion-Write is the current producer for roughly two seconds before its providerless launch is classified.
// A 25ms poll cannot miss that window.
func waitForCurrentProducer(t *testing.T, loc *lymcwd.Location, want string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last string
	for {
		st, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
		if err == nil && found {
			last = string(st.CurrentProducer)
			if st.CurrentProducer == want && st.State == shedengine.StateRunning {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("status file never recorded current_producer %q while running within %s (last seen %q)", want, timeout, last)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// readDriverLogContaining polls loc's driver log until its lowercased content contains want or 20 seconds pass.
// It returns the content of the last read.
// The bootstrap can return while the driver is still between taking the run lock and writing its failure,
// so a single read can see an empty log.
func readDriverLogContaining(loc *lymcwd.Location, want string) []byte {
	logPath := loomengine.LoomDriverLog(loc)
	deadline := time.Now().Add(20 * time.Second)
	for {
		content, _ := os.ReadFile(logPath)
		if strings.Contains(strings.ToLower(string(content)), want) || time.Now().After(deadline) {
			return content
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// poisonStatusFile rewrites the state of loc's already-seeded status file to an unrecognised value.
// It then commits the change records-side, and the driver-failure regression cases rely on this poisoned state.
// The file still decodes, so loomshed.Seed's UpdateJSON takes its found branch.
// Ordinary re-entrant seeding stays unaffected.
// Shed.Run's read gate refuses the unrecognised state before the loop calls a producer or persists.
// The rig changes no production code: production already refuses this state.
func poisonStatusFile(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	statusPath := shedrun.StatusFile(loc, shedrun.SelfRunID)

	raw, err := os.ReadFile(statusPath)
	if err != nil {
		t.Fatalf("read status file: %v", err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("unmarshal status file: %v", err)
	}
	fields["state"] = "poisoned"
	poisoned, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		t.Fatalf("marshal poisoned status: %v", err)
	}
	if err := os.WriteFile(statusPath, poisoned, 0o644); err != nil {
		t.Fatalf("write poisoned status: %v", err)
	}

	rec := fabricengine.NewMutations("")
	if _, _, err := fabricengine.CommitRecordsPaths(rec, fabricengine.RecordsWorktree(loc), loc.AnchorRel, []string{smokeStatusRel(loc)}, "smoke: poison status file for driver-failure rig", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit poisoned status: %v", err)
	}
}

// poisonStatusFileMalformed overwrites loc's already-seeded status file with malformed JSON and commits it records-side.
// Unlike the unrecognised state poisonStatusFile writes, malformed JSON does not decode at all.
// loomshed.Seed maps a decode failure to ErrSeedExists, so both poison shapes take the same bootstrap path.
// On that path a driver that died is a run that finished.
func poisonStatusFileMalformed(t *testing.T, loc *lymcwd.Location) {
	t.Helper()
	statusPath := shedrun.StatusFile(loc, shedrun.SelfRunID)
	if err := os.WriteFile(statusPath, []byte(`{ "current_producer": "Discussion-Write", "state": "run`), 0o644); err != nil {
		t.Fatalf("write malformed status: %v", err)
	}
	rec := fabricengine.NewMutations("")
	if _, _, err := fabricengine.CommitRecordsPaths(rec, fabricengine.RecordsWorktree(loc), loc.AnchorRel, []string{smokeStatusRel(loc)}, "smoke: malformed status file for driver-failure rig", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit malformed status: %v", err)
	}
}

// statusStrandCount returns how many of eng's tracked strands agentname.Matches accepts for name.
// It uses the matcher production finds a strand by, since production records a strand under a full agent name.
func statusStrandCount(t *testing.T, eng *reedengine.Engine, name string) int {
	t.Helper()
	return countStrands(t, eng, func(strandName string) bool { return agentname.Matches(strandName, name) })
}

// driverStrandCount returns how many of eng's tracked strands loomengine.IsDriverStrand accepts.
// It uses the matcher production finds the driver by, so a driver under the legacy literal counts too.
func driverStrandCount(t *testing.T, eng *reedengine.Engine) int {
	t.Helper()
	return countStrands(t, eng, loomengine.IsDriverStrand)
}

// countStrands returns how many of eng's tracked strands accept admits by name.
func countStrands(t *testing.T, eng *reedengine.Engine, accept func(strandName string) bool) int {
	t.Helper()
	status, err := eng.Status()
	if err != nil {
		t.Fatalf("reed status: %v", err)
	}
	count := 0
	for _, s := range status.Strands {
		if accept(s.Name) {
			count++
		}
	}
	return count
}

// runBootstrapLifecycle drives "lym loom start" over one wired, go-seeded pair.
// The steps run in order, each building on the state the one before left:
// two concurrent first bootstraps, which leave a strand, a driver and a status file;
// a second bootstrap; then the two rigged died-driver bootstraps.
// The steps that rig a died driver kill any surviving driver first and clear the driver log,
// so each asserts on its own driver's log.
func runBootstrapLifecycle(t *testing.T, exe string, loc *lymcwd.Location, worktree string) {
	registerPairTeardown(t, loc, worktree)
	seedGoDriverRun(t, loc)

	killDriversAndClearLog := func(t *testing.T) {
		t.Helper()
		killGoDriver(worktree)
		waitRunLockFree(t, loc, 20*time.Second)
		waitRecordsIndexLockGone(t, loc, 5*time.Second)
		// A loop killed mid-step leaves its pid file behind, and the next loop then refuses to step.
		// The killed loop's record is cleared so the rigged run starts a loop of its own.
		for _, stale := range []string{shedrun.LoopPIDFile(loc, shedrun.SelfRunID), shedrun.LoopEnvelope(loc, shedrun.SelfRunID)} {
			if err := os.Remove(stale); err != nil && !os.IsNotExist(err) {
				t.Fatalf("clear stale loop record %s: %v", stale, err)
			}
		}
		if err := os.Remove(loomengine.LoomDriverLog(loc)); err != nil && !os.IsNotExist(err) {
			t.Fatalf("clear driver log: %v", err)
		}
	}

	// Two bootstrap invocations started concurrently produce exactly one driver process,
	// and the driver log holds no already-running refusal.
	// This guards against the run lock being taken by the child long after the spawn call returns.
	// That race lets two concurrent "lym loom start" invocations each decide to spawn their own driver.
	t.Run("concurrent first bootstraps yield one driver", func(t *testing.T) {
		// A background sampler tracks the maximum live driver-pid count.
		// It polls that count for the whole time both "loom start" invocations are in flight.
		// A single check after both return cannot prove that no double-spawn happened transiently.
		// Either driver may already have finished its bounded bounce loop by then.
		stopSampling := make(chan struct{})
		var sampleWG sync.WaitGroup
		var maxConcurrentDrivers int
		sampleWG.Add(1)
		go func() {
			defer sampleWG.Done()
			for {
				select {
				case <-stopSampling:
					return
				default:
				}
				if n := len(findDriverPIDs(worktree)); n > maxConcurrentDrivers {
					maxConcurrentDrivers = n
				}
				time.Sleep(2 * time.Millisecond)
			}
		}()

		const runners = 2
		outputs := make([]string, runners)
		runErrs := make([]error, runners)
		var wg sync.WaitGroup
		for i := 0; i < runners; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				outputs[i], _, runErrs[i] = runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 30*time.Second, "loom", "start")
			}(i)
		}
		wg.Wait()
		close(stopSampling)
		sampleWG.Wait()

		for i, err := range runErrs {
			if err != nil {
				t.Fatalf("concurrent run #%d: %v; output: %s", i, err, outputs[i])
			}
		}

		if maxConcurrentDrivers > 1 {
			t.Errorf("observed %d driver processes alive at once during the concurrent bootstrap; want at most 1 -- the bootstrap lock must serialize the spawn decision", maxConcurrentDrivers)
		}

		logContent, _ := os.ReadFile(loomengine.LoomDriverLog(loc))
		if lowered := strings.ToLower(string(logContent)); strings.Contains(lowered, "already running") || strings.Contains(lowered, "already drives") {
			t.Errorf("driver log names an already-running or already-driven refusal: %s", logContent)
		}
	})

	// The bootstrap in a real wired hub brings the tmux session up.
	// It leaves exactly one status strand under its fixed name and a live detached driver process.
	// It also leaves the status file seeded and the hub's watchdog daemon running, which every start spawns.
	// This step asserts on what the concurrent bootstraps above left, not on an overall envelope.
	// A fast-finishing driver can make the handshake itself report a refusal even though every assertion here succeeds.
	t.Run("bootstrap leaves one status strand, a driver, a watchdog and a seeded status file", func(t *testing.T) {
		eng := probeReedEngine(t, loc)
		if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
			t.Errorf("status strands named %q = %d; want exactly 1", statusStrandDisplayName, count)
		}
		if pids := findWatchdogPIDs(loc.HubPath); len(pids) == 0 {
			t.Errorf("no watchdog daemon found for hub %s after start; want the watchdog spawn to fire on every start", loc.HubPath)
		}

		if pids := findDriverPIDs(worktree); len(pids) == 0 {
			// loom's bounded bounce loop can finish before this check runs, so a missing driver is logged rather than failed.
			// The durable status-file assertion below is what pins that the driver ran.
			t.Logf("no detached driver process observed for %s; loom's bounded bounce loop may already have finished", worktree)
		} else if !proc.IsAlive(pids[0]) {
			t.Errorf("driver pid %d found but not alive", pids[0])
		}

		st, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
		if err != nil || !found {
			t.Fatalf("read status file after bootstrap: found=%v err=%v", found, err)
		}
		// current_producer is empty until the driver's first step; after it, the field names a row.
		// The seed is therefore pinned by its state alone.
		if st.State == "" {
			t.Errorf("seeded status file has an empty state")
		}
	})

	// A second bootstrap invocation made while the first driver holds the run lock spawns nothing new.
	// It leaves exactly one strand and one driver process, and it does not surface the seed-exists refusal as a failure.
	// The envelope is not asserted ok:true, since a fast-finishing driver can make the handshake report a refusal.
	// What this step guards is that the seed-exists sentinel never surfaces as a failure;
	// the error text below asserts it.
	t.Run("second invocation does not spawn a second driver", func(t *testing.T) {
		firstPIDs := findDriverPIDs(worktree)

		stdout, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 30*time.Second, "loom", "start")
		if err != nil {
			t.Fatalf("second loom start: %v; output: %s", err, stdout)
		}
		if strings.Contains(stdout, `"ok":false`) && strings.Contains(strings.ToLower(stdout), "already exists") {
			t.Errorf("second bootstrap surfaced the seed-exists sentinel as a failure (must be tolerated, not surfaced): %s", stdout)
		}

		secondPIDs := findDriverPIDs(worktree)
		if len(firstPIDs) == 1 && len(secondPIDs) == 1 {
			if secondPIDs[0] != firstPIDs[0] {
				t.Errorf("driver pid after the second bootstrap = %d; want the same pid %d the first bootstrap spawned (no second driver)", secondPIDs[0], firstPIDs[0])
			}
		} else if len(secondPIDs) > 1 {
			t.Errorf("driver pids after two bootstraps = %v; want at most 1 alive at once", secondPIDs)
		} else {
			t.Logf("driver pid observation was inconclusive (first=%v second=%v); loom's bounded bounce loop may already have finished -- see the file-level doc comment", firstPIDs, secondPIDs)
		}

		eng := probeReedEngine(t, loc)
		if count := statusStrandCount(t, eng, statusStrandDisplayName); count != 1 {
			t.Errorf("status strands named %q after two bootstraps = %d; want exactly 1", statusStrandDisplayName, count)
		}
	})

	// bootstrapUnlessSeeded runs a genuine "loom start" when no earlier step has seeded the run,
	// so a rigged step selected alone with -run still finds the seeded status file and run directory its rig builds on.
	bootstrapUnlessSeeded := func(t *testing.T) {
		t.Helper()
		_, err := os.Stat(shedrun.StatusFile(loc, shedrun.SelfRunID))
		if err == nil {
			return
		}
		if !os.IsNotExist(err) {
			t.Fatalf("stat status file: %v", err)
		}
		if stdout, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 30*time.Second, "loom", "start"); err != nil {
			t.Fatalf("seeding loom start: %v; output: %s", err, stdout)
		}
	}

	// A driver that dies immediately does not make the bootstrap refuse.
	// dispositionForHandshake maps awaitRunLockChildDied onto proceed.
	// A child already gone at the handshake's first poll means the driver ran and finished.
	// Refusing there would tell an operator the bootstrap broke, though their task had halted,
	// and it would withhold the success envelope.
	// Only awaitRunLockDeadline is a genuine refusal:
	// a child still alive after the whole attempt budget, never having taken the lock.
	// A dying driver cannot produce that.
	//
	// The test pins the shipped disposition and its two safety properties:
	// the driver log carries the real reason the run halted, and the bootstrap lock is released rather than stranded.
	//
	// The rig is the poisoned-status-file mechanism that poisonStatusFile documents.
	// It applies after the earlier steps' genuine bootstraps.
	// The pair then has a live reed substrate, and the run lock has been observed free again.
	// The bootstrap's steps 1-4 (ReadOrigin, Seed, CommitRecordsPaths) tolerate the unrecognised state,
	// and the spawned child's read gate alone sees the failure.
	t.Run("died driver proceeds to the success envelope and logs why", func(t *testing.T) {
		bootstrapUnlessSeeded(t)
		killDriversAndClearLog(t)
		poisonStatusFile(t, loc)

		stdout, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 30*time.Second, "loom", "start")
		if err != nil {
			t.Fatalf("rigged bootstrap: %v; output: %s", err, stdout)
		}

		// Proceeded to step 7 rather than refusing: the success envelope is the evidence.
		if !strings.Contains(stdout, `"ok":true`) {
			t.Errorf("rigged bootstrap output = %q; want the ok envelope, not a refusal before it", stdout)
		}
		if strings.Contains(stdout, `"ok":false`) {
			t.Errorf("rigged bootstrap emitted a refusal envelope: %s -- a driver that died is a run that finished, not a broken bootstrap", stdout)
		}

		// The rig is confirmed by the driver log's own content:
		// the read gate's invalid-state refusal, not an ordinary completed run.
		// Without this the step would pass against any fast-exiting driver and prove nothing about the rig.
		// The poisoned state is not running, so the handshake reports halted on its first poll,
		// and the bootstrap can return while the driver is still starting; the log is polled for rather than read once.
		driverLog := readDriverLogContaining(loc, "invalid state")
		if !strings.Contains(strings.ToLower(string(driverLog)), "invalid state") {
			t.Errorf("driver log = %q; want it to name the poisoned status file's invalid state -- the reason the run halted must survive in the log even though the bootstrap proceeded", driverLog)
		}

		// A refused read gate must never persist over the run's status record.
		poisoned, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
		if err != nil {
			t.Fatalf("read status file after the refused run: %v", err)
		}
		if !found || poisoned.State != "poisoned" {
			t.Errorf("status file after the refused run = %+v (found %v); want it left in the poisoned state", poisoned, found)
		}

		fl, free, err := lock.TryAcquireWriteLock(loomengine.LoomBootstrapLock(loc))
		if err != nil {
			t.Fatalf("probe bootstrap lock: %v", err)
		}
		if !free {
			t.Errorf("bootstrap lock still held after the bootstrap; want it released")
		} else {
			_ = fl.Release()
		}
	})

	// `lym loom start` against a malformed-JSON status file proceeds to the success envelope.
	// It does so as the unrecognised-state shape does, rather than refusing at the Seed step.
	// The unit tests cannot see the composed CLI-verb path.
	// They cover loomshed.TestSeed_RefusesUndecodableFileAsExists and state.TestCorruptFile.
	// Only the real `lym loom start` binary runs the Seed -> VerifySeedOwnership -> commit -> spawn -> handshake chain.
	// It must run that chain against a poisoned records-committed status file.
	//
	// Seed must map a malformed-JSON decode failure to ErrSeedExists.
	// Otherwise step 2 of `lym loom start` refuses on the envelope before it spawns a driver.
	// A poisoned status file must not look like the bootstrap's own gate, which the crash-recovery design forbids.
	// Once it does, the bootstrap tolerates the error,
	// and the spawned driver's Shed.Run step-1 read gate diagnoses the decode failure in the driver log.
	// The died-driver step pins that for the unrecognised-state shape.
	t.Run("malformed status proceeds to the success envelope and logs why", func(t *testing.T) {
		bootstrapUnlessSeeded(t)
		killDriversAndClearLog(t)
		poisonStatusFileMalformed(t, loc)

		stdout, _, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 30*time.Second, "loom", "start")
		if err != nil {
			t.Fatalf("malformed-status bootstrap: %v; output: %s", err, stdout)
		}

		// The bootstrap got past the Seed step rather than refusing there, so the success envelope is the evidence.
		if !strings.Contains(stdout, `"ok":true`) {
			t.Errorf("malformed-status bootstrap output = %q; want the ok envelope, not a Seed refusal before it", stdout)
		}
		if strings.Contains(stdout, `"ok":false`) {
			t.Errorf("malformed-status bootstrap emitted a refusal envelope: %s -- a malformed status file must defer to the driver's own read gate, not refuse at the Seed step", stdout)
		}

		// The driver log carries the decode failure from Shed.Run's read gate.
		driverLog := readDriverLogContaining(loc, "decode")
		if !strings.Contains(strings.ToLower(string(driverLog)), "decode") {
			t.Errorf("driver log = %q; want it to name the malformed status file's decode failure", driverLog)
		}
	})
}
