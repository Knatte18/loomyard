// test_integration_test.go drives `lym gate test` over one hubforge hub and a stand-in tier command.
// Each run is a process of its own, so a test can signal the gate it started.
// The tests are broad live flows over a shared rig, which show what only a live hub shows:
// slots, processes, signals, records on disk and the real go test tier.
// The decisions behind a flow, such as whether a tier carries or how a run's exit is forced, are table rows in gatecore.
// Further flows cover `lym gate card-verify`, the detached runner and real exit codes.
// They also cover the failure report's repository reads, stray files, covered-tier shares and BuildWorktree.
// It is Tier 1: it builds a real hub and spawns git, the stand-in, a shell and a few real go test runs.
// A flow's steps run one after another, since they share a hub, its slots and its green record.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/tierlint"
	"github.com/Knatte18/lymnet/farmwire"
)

const (
	// helperRoleGate runs `lym gate test` over helperCwdEnv and the process arguments;
	// the stand-in is its go binary unless helperGoEnv is empty.
	helperRoleGate = "gate"
	// helperRoleStandIn records its invocation, then exits with helperExitEnv or, under helperHoldEnv, sleeps until killed.
	// Under helperOrphanEnv, the invocation first starts a sleeper child that holds its stdout and exits without waiting.
	// helperOrphanEnv holds helperOrphanTier for a tier invocation or helperOrphanBuild for the shared build.
	// A build invocation writes helperBuildContentEnv to its `-o` file on success and exits with helperBuildExitEnv.
	// Of the build invocations, only a `sharedbuild` one holds under helperHoldEnv,
	// and it prints helperBuildFailureLine when it fails.
	helperRoleStandIn = "standin"
	// helperRoleSleeper sleeps until killed.
	helperRoleSleeper = "sleeper"

	helperCwdEnv    = "GATECLI_TEST_CWD"
	helperGoEnv     = "GATECLI_TEST_GO"
	helperRecordEnv = "GATECLI_TEST_RECORD"
	helperExitEnv   = "GATECLI_TEST_EXIT"
	// helperGuardExitEnv is the exit code of an invocation whose arguments hold a guard group's -run filter.
	// It replaces helperExitEnv for that invocation.
	helperGuardExitEnv    = "GATECLI_TEST_GUARD_EXIT"
	helperBuildExitEnv    = "GATECLI_TEST_BUILD_EXIT"
	helperBuildContentEnv = "GATECLI_TEST_BUILD_CONTENT"
	// helperBuildFailureLine is the line the shared build step prints before it exits non-zero.
	helperBuildFailureLine = "sharedbuild: compile failed"
	helperHoldEnv          = "GATECLI_TEST_HOLD"
	// helperDescendantEnv names a record file.
	// A holding tier invocation under it first starts `test ./nested` in the gate role as its own child.
	// That child gets the gate environment the invocation received, records to the file and holds nothing.
	helperDescendantEnv = "GATECLI_TEST_DESCENDANT"
	helperOrphanEnv     = "GATECLI_TEST_ORPHAN"
	// helperOrphanTier and helperOrphanBuild are the helperOrphanEnv values that name the invocation leaving the orphan.
	helperOrphanTier  = "tier"
	helperOrphanBuild = "build"
	// helperCeilingEnv, helperUnitEnv, helperPipeDelayEnv and helperSampleEnv are durations.
	// They replace the gate helper's pre-tier ceiling, timeout unit, pipe wait delay
	// and one-second watchdog sample period.
	// The gate helper's shortage-rerun delay is always 0.
	helperCeilingEnv   = "GATECLI_TEST_CEILING"
	helperUnitEnv      = "GATECLI_TEST_UNIT"
	helperPipeDelayEnv = "GATECLI_TEST_PIPE_DELAY"
	helperSampleEnv    = "GATECLI_TEST_SAMPLE"
	// helperLateEnv is how long the launch mode `late` waits before it starts the runner; unset, two seconds.
	helperLateEnv = "GATECLI_TEST_LATE"
	// helperDelayEnv is how long a tier invocation sleeps, after printing a line, before it exits with its code.
	helperDelayEnv = "GATECLI_TEST_DELAY"
	// helperCapEnv is the keep-warm cap the gate helper's resolver answers: a duration, `0` for a zero cap, or `fallback`.
	// `fallback` stands for an unloadable claude.yaml: it answers DefaultAwaitCap with a fallback cause.
	// Unset, the helper uses the real resolver.
	helperCapEnv = "GATECLI_TEST_CAP"
	// helperLongCapEnv and helperMaxRerunsEnv set the long cap and the break-even.
	// A numeric helperCapEnv adds them to the resolver's answer; the long cap defaults to the cap, and the break-even to 0.
	helperLongCapEnv   = "GATECLI_TEST_LONG_CAP"
	helperMaxRerunsEnv = "GATECLI_TEST_MAX_RERUNS"
	// helperLockMarginEnv, helperClaimBoundEnv and helperGraceEnv are durations that replace the front's production bounds.
	helperLockMarginEnv = "GATECLI_TEST_LOCK_MARGIN"
	helperClaimBoundEnv = "GATECLI_TEST_CLAIM_BOUND"
	helperGraceEnv      = "GATECLI_TEST_GRACE"
	// helperLaunchEnv picks how the gate helper's front launches its runner.
	// `late` starts it helperLateEnv late, and `error` fails the launch.
	// Any other value, or none, starts it at once.
	helperLaunchEnv = "GATECLI_TEST_LAUNCH"
	// helperRoleRunGate calls RunGate over helperCwdEnv with the gate key as its first argument.
	helperRoleRunGate = "rungate"
)

// init registers this file's helper roles.
func init() {
	helperRoles[helperRoleGate] = runGateHelper
	helperRoles[helperRoleStandIn] = runStandIn
	helperRoles[helperRoleSleeper] = func() int { select {} }
	helperRoles[helperRoleRunGate] = runGateRoleHelper
}

// standInRecord is what the stand-in appends to helperRecordEnv, one line of JSON per invocation.
type standInRecord struct {
	// Args are the arguments the stand-in was invoked with, without the program name.
	Args []string `json:"args"`
	// Build is set for a `go build` invocation and for a `sharedbuild` one.
	Build   bool   `json:"build"`
	Cwd     string `json:"cwd"`
	GoFlags string `json:"goflags"`
	// BuildMark is the BUILD_MARK variable the stand-in saw, which the scenarios set in the shared build's env.
	BuildMark string `json:"build_mark"`
	// ConfigDir is the CLAUDE_CONFIG_DIR variable the stand-in saw, which names the account it runs on.
	ConfigDir string `json:"config_dir"`
	// Slot is the inherited-slot variable the stand-in saw.
	Slot string `json:"slot"`
	// Strand is the strand-name variable the stand-in saw; empty when the gate dropped it.
	Strand string `json:"strand"`
	// Prebuilt is the prebuilt-lym variable the stand-in saw.
	Prebuilt string `json:"prebuilt"`
	// Enclosing is the enclosing-gate pid variable the stand-in saw.
	Enclosing string `json:"enclosing"`
	// Trace is the trace-id variable the stand-in saw; empty when the gate dropped it.
	Trace string `json:"trace"`
	// NodeReuse and MSBuildServer are the MSBuild node-reuse and build-server variables the stand-in saw.
	NodeReuse     string `json:"node_reuse"`
	MSBuildServer string `json:"msbuild_server"`
	PID           int    `json:"pid"`
	// Grandchild is the pid of the sleeper the invocation started, 0 when it started none.
	Grandchild int `json:"grandchild"`
}

// runGateHelper runs the gate role: `lym gate` over the directory in helperCwdEnv, with the process arguments.
// It returns the exit code.
func runGateHelper() int {
	// The helper stands for `lym`'s main, whose logs reach the real stderr.
	// Under go test the logger defaults to discarding them.
	logger.SetOutput(os.Stderr)
	logger.SetVerbosity(1)
	// The tier commands and the prebuild run this same binary, in the stand-in role.
	os.Setenv(helperEnv, helperRoleStandIn)
	goBinary := defaultGoBinary
	if standIn := os.Getenv(helperGoEnv); standIn != "" {
		goBinary = standIn
	}
	durations := map[string]time.Duration{helperCeilingEnv: 2 * time.Minute, helperUnitEnv: time.Minute, helperPipeDelayEnv: defaultPipeWaitDelay, helperSampleEnv: time.Second}
	for name := range durations {
		if value := os.Getenv(name); value != "" {
			parsed, err := time.ParseDuration(value)
			if err != nil {
				return 1
			}
			durations[name] = parsed
		}
	}
	seams, ok := helperSeams()
	if !ok {
		return 1
	}
	code := clihelp.ExecuteIn(newCommand(goBinary, durations[helperSampleEnv], durations[helperCeilingEnv], durations[helperUnitEnv], 0, durations[helperPipeDelayEnv], seams), os.Getenv(helperCwdEnv), os.Stdout, os.Args[1:])
	// The helper stands for `lym`'s main, which removes the process run directory on exit.
	_ = lymtemp.Remove()
	return code
}

// helperSeams returns the front seams the gate helper runs with.
// They are the production values, except that helperLaunch replaces the launcher and no host load is read,
// and the helper's environment replaces the bounds and cap.
// Its bool reports whether every value it reads from the environment parsed.
func helperSeams() (detachSeams, bool) {
	seams := defaultDetachSeams()
	seams.launch = helperLaunch
	// The machine running the tests is often loaded, which would turn a budget finding into a notice.
	seams.hostLoad = nil
	durationSeams := map[string]*time.Duration{
		helperLockMarginEnv: &seams.lockMargin,
		helperClaimBoundEnv: &seams.claimBound,
		helperGraceEnv:      &seams.grace,
		helperPollEnv:       &seams.pollPeriod,
		helperLeaseReadEnv:  &seams.leaseReadPeriod,
		helperSlotPollEnv:   &seams.slotPoll,
	}
	for name, target := range durationSeams {
		if value := os.Getenv(name); value != "" {
			parsed, err := time.ParseDuration(value)
			if err != nil {
				return seams, false
			}
			*target = parsed
		}
	}
	switch value := os.Getenv(helperCapEnv); value {
	case "":
	case "0":
		seams.keepWarm = func(configengine.Dirs, string) shuttleengines.KeepWarmAnswer { return shuttleengines.KeepWarmAnswer{} }
	case "fallback":
		seams.keepWarm = func(configengine.Dirs, string) shuttleengines.KeepWarmAnswer {
			return shuttleengines.KeepWarmAnswer{Cap: shuttleengine.DefaultAwaitCap, LongCap: shuttleengine.DefaultAwaitCap, Fallback: errors.New("gate helper: no engine answered")}
		}
	default:
		answer := shuttleengines.KeepWarmAnswer{}
		var err error
		if answer.Cap, err = time.ParseDuration(value); err != nil {
			return seams, false
		}
		answer.LongCap = answer.Cap
		if long := os.Getenv(helperLongCapEnv); long != "" {
			if answer.LongCap, err = time.ParseDuration(long); err != nil {
				return seams, false
			}
		}
		if reruns := os.Getenv(helperMaxRerunsEnv); reruns != "" {
			if answer.MaxReruns, err = strconv.Atoi(reruns); err != nil {
				return seams, false
			}
		}
		seams.keepWarm = func(configengine.Dirs, string) shuttleengines.KeepWarmAnswer { return answer }
	}
	return seams, true
}

// helperLaunch starts the gate helper's runner, detached, over `run-detached <run dir>`, and returns its pid.
// Its output goes to the run's runner log.
// Under helperLaunchEnv `late` it starts the runner helperLateEnv after it returns, two seconds when unset;
// meanwhile it returns the calling process's pid.
// Under helperLaunchEnv `error` it fails.
func helperLaunch(spawn runnerSpawn) (int, error) {
	late := 2 * time.Second
	if value := os.Getenv(helperLateEnv); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil {
			return 0, err
		}
		late = parsed
	}
	switch os.Getenv(helperLaunchEnv) {
	case "error":
		return 0, errors.New("gate helper: the launch failed")
	case "late":
		go func() {
			time.Sleep(late)
			if _, err := startHelperRunner(spawn); err != nil {
				logger.Warn("gate helper: the late runner did not start", "cause", err)
			}
		}()
		return os.Getpid(), nil
	}
	return startHelperRunner(spawn)
}

// startHelperRunner starts the gate helper role over `run-detached <run dir>`, detached, and returns its pid.
// The runner's environment has no strand name.
func startHelperRunner(spawn runnerSpawn) (int, error) {
	logFile, err := os.OpenFile(filepath.Join(spawn.runDir, runnerLogFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, err
	}
	defer logFile.Close()
	cmd := execkit.Command(os.Args[0], "run-detached", spawn.runDir)
	cmd.Dir = spawn.runDir
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, agentname.StrandNameEnv+"=") || strings.HasPrefix(entry, helperEnv+"=")
	}), helperEnv+"="+helperRoleGate)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go func() { _ = cmd.Wait() }()
	return cmd.Process.Pid, nil
}

// runGateRoleHelper runs the RunGate role: RunGate over the directory in helperCwdEnv,
// with the gate key in its first argument.
// It returns the exit code.
func runGateRoleHelper() int {
	logger.SetOutput(os.Stderr)
	logger.SetVerbosity(1)
	os.Setenv(helperEnv, helperRoleStandIn)
	code := RunGate(context.Background(), os.Getenv(helperCwdEnv), os.Args[1], os.Stdout, os.Stderr, TierObserver{})
	_ = lymtemp.Remove()
	return code
}

// runStandIn runs the stand-in role and returns its exit code; an invocation that holds never returns.
func runStandIn() int {
	cwd, _ := os.Getwd()
	// A listing is no tier command: the real go command answers it, and it is not recorded.
	if len(os.Args) > 1 && os.Args[1] == "list" {
		list := execkit.Command(defaultGoBinary, os.Args[1:]...)
		list.Stdout, list.Stderr = os.Stdout, os.Stderr
		if err := list.Run(); err != nil {
			return 1
		}
		return 0
	}
	sharedBuild := len(os.Args) > 1 && os.Args[1] == "sharedbuild"
	isBuild := sharedBuild || (len(os.Args) > 1 && os.Args[1] == "build")
	record := standInRecord{Args: os.Args[1:], Build: isBuild, Cwd: cwd, GoFlags: os.Getenv("GOFLAGS"), BuildMark: os.Getenv("BUILD_MARK"), ConfigDir: os.Getenv("CLAUDE_CONFIG_DIR"), Slot: os.Getenv(gateslot.InheritEnv), Strand: os.Getenv(agentname.StrandNameEnv), Prebuilt: os.Getenv(gateslot.PrebuiltLymEnv), Enclosing: os.Getenv(enclosingGateEnv), Trace: os.Getenv(logger.TraceIDEnv), NodeReuse: os.Getenv("MSBUILDDISABLENODEREUSE"), MSBuildServer: os.Getenv("DOTNET_CLI_USE_MSBUILD_SERVER"), PID: os.Getpid()}
	hold := (!isBuild || sharedBuild) && os.Getenv(helperHoldEnv) != ""
	orphanTarget := os.Getenv(helperOrphanEnv)
	orphan := (!isBuild && orphanTarget == helperOrphanTier) || (sharedBuild && orphanTarget == helperOrphanBuild)
	if hold || orphan {
		sleeper := execkit.Command(os.Args[0])
		sleeper.Env = append(os.Environ(), helperEnv+"="+helperRoleSleeper)
		if orphan {
			// The sleeper keeps the tier's output pipe open past the stand-in's exit, as an MSBuild node outlives a crashed dotnet.
			sleeper.Stdout = os.Stdout
		}
		if err := sleeper.Start(); err != nil {
			return 1
		}
		record.Grandchild = sleeper.Process.Pid
	}
	data, err := json.Marshal(record)
	if err != nil {
		return 1
	}
	// One write of one whole line to an append-mode file, so a poller never reads half a record.
	file, err := os.OpenFile(os.Getenv(helperRecordEnv), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 1
	}
	_, writeErr := file.Write(append(data, '\n'))
	if closeErr := file.Close(); writeErr != nil || closeErr != nil {
		return 1
	}
	if descendantRecord := os.Getenv(helperDescendantEnv); hold && !isBuild && descendantRecord != "" {
		if err := startDescendantGate(descendantRecord); err != nil {
			return 1
		}
	}
	if hold {
		select {}
	}
	if isBuild {
		code, _ := strconv.Atoi(os.Getenv(helperBuildExitEnv))
		if sharedBuild && code != 0 {
			fmt.Println(helperBuildFailureLine)
		}
		if output := slices.Index(os.Args, "-o"); code == 0 && output >= 0 && output+1 < len(os.Args) {
			if err := os.WriteFile(os.Args[output+1], []byte(os.Getenv(helperBuildContentEnv)), 0o755); err != nil {
				return 1
			}
		}
		return code
	}
	exitEnv := helperExitEnv
	if slices.ContainsFunc(os.Args, func(arg string) bool { return strings.HasPrefix(arg, "^(TestGuard") }) && os.Getenv(helperGuardExitEnv) != "" {
		exitEnv = helperGuardExitEnv
	}
	if delay, err := time.ParseDuration(os.Getenv(helperDelayEnv)); err == nil {
		fmt.Println("standin ran")
		time.Sleep(delay)
	}
	code, _ := strconv.Atoi(os.Getenv(exitEnv))
	return code
}

// startDescendantGate starts `test ./nested` in the gate role as a child of this process, without waiting for it.
// Its stand-in records to record and holds nothing.
// Its GOFLAGS is dropped, as for every gate a test starts.
func startDescendantGate(record string) error {
	descendant := execkit.Command(os.Args[0], "test", "./nested")
	descendant.Env = append(slices.DeleteFunc(os.Environ(), func(entry string) bool {
		for _, name := range []string{helperEnv, helperRecordEnv, helperHoldEnv, helperDescendantEnv, "GOFLAGS"} {
			if strings.HasPrefix(entry, name+"=") {
				return true
			}
		}
		return false
	}), helperEnv+"="+helperRoleGate, helperRecordEnv+"="+record)
	return descendant.Start()
}

// strandEnvEntry is the strand-name entry a gate run is started with, which the gate must not hand to its tier commands.
var strandEnvEntry = agentname.StrandNameEnv + "=gate-test-strand"

const (
	// eventualBound is how long a test waits for what it awaits before it fails.
	eventualBound = 30 * time.Second
	// eventualInterval is how often a wait checks a state no file change shows, such as a process's end.
	eventualInterval = 10 * time.Millisecond
	// fileWaitBackstop is how often a wait on files reads them again with no event.
	// It covers a change no file event shows, such as a lock its holder's exit released.
	fileWaitBackstop = time.Second
)

// eventuallyAt waits until ok holds, and fails the test after a generous bound.
// path names the file whose changes can make ok hold.
func eventuallyAt(t *testing.T, what, path string, ok func() bool) {
	t.Helper()

	if !awaitChange(filepath.Dir(path), []string{filepath.Base(path)}, eventualBound, ok) {
		t.Fatalf("timed out waiting for %s", what)
	}
}

// awaitChange reports whether holds reports true within bound.
// The changes that can make holds true are those to the entries of dir whose base name is in names,
// or to any entry when names is empty; dir need not exist yet.
// A change that no file event shows is still seen, at most fileWaitBackstop later.
func awaitChange(dir string, names []string, bound time.Duration, holds func() bool) bool {
	backstop := time.NewTicker(fileWaitBackstop)
	defer backstop.Stop()
	expired := time.After(bound)
	var watcher *fswatch.Watcher
	watching := ""
	defer func() {
		if watcher != nil {
			watcher.Close()
		}
	}()
	for {
		if watching != dir {
			if watcher != nil {
				watcher.Close()
			}
			watcher, watching = watchNearest(dir, names)
		}
		if holds() {
			return true
		}
		var changes <-chan fswatch.Event
		var fallbackPoll <-chan time.Time
		if watcher != nil {
			changes = watcher.Events()
		} else {
			fallbackPoll = time.After(10 * time.Millisecond)
		}
		select {
		case <-changes:
		case <-fallbackPoll:
		case <-backstop.C:
		case <-expired:
			return false
		}
	}
}

// watchNearest watches dir for the entries names.
// While dir does not exist, it watches dir's nearest existing ancestor for the entry on the way to dir.
// It returns the watcher and the directory it watches.
// The watcher is nil and the directory "" when no watch can be set.
func watchNearest(dir string, names []string) (*fswatch.Watcher, string) {
	watched, entries := dir, names
	for {
		watcher, err := fswatch.Watch(watched, entries...)
		if err == nil {
			// The entry may have appeared before the watch began, so no event would tell of it.
			if watched == dir {
				return watcher, watched
			}
			if _, err := os.Stat(filepath.Join(watched, entries[0])); err != nil {
				return watcher, watched
			}
			watcher.Close()
			watched, entries = dir, names
			continue
		}
		parent := filepath.Dir(watched)
		if !errors.Is(err, fs.ErrNotExist) || parent == watched {
			return nil, ""
		}
		watched, entries = parent, []string{filepath.Base(watched)}
	}
}

// processGone reports whether pid has ended; a zombie nobody reaped counts as ended.
func processGone(pid int) bool {
	state, ok := testmain.ProcState(pid)
	if !ok {
		return !proc.IsAlive(pid)
	}
	return state == "Z"
}

// summaryLogPath returns the log path the last summary line of tier in output names, guard and vet lines apart.
// output is the gate's stdout, which also carries its error stream and so the summary lines.
func summaryLogPath(t *testing.T, output string, tier int) string {
	t.Helper()

	return summaryLogPathOf(t, output, tier, summaryTier)
}

// summaryKind is one of the kinds of summary line a tier has.
type summaryKind int

const (
	// summaryTier is a tier's own summary line, a guard group's and a vet run's apart.
	summaryTier summaryKind = iota
	// summaryGuard is a guard group's summary line.
	summaryGuard
	// summaryBuild is the `build before tier<N>` line of the shared build step that ran before the tier.
	summaryBuild
)

// summaryLogPathOf returns the log path the last summary line of tier in output names, of the kind kind says.
func summaryLogPathOf(t *testing.T, output string, tier int, kind summaryKind) string {
	t.Helper()

	prefix := "gate test: tier" + strconv.Itoa(tier) + " "
	if kind == summaryBuild {
		prefix = "gate test: build before tier" + strconv.Itoa(tier) + " "
	}
	var summary string
	for _, line := range strings.Split(output, "\n") {
		// A tier's `-trimpath` line shares the prefix but names no log.
		if !strings.HasPrefix(line, prefix) || !strings.Contains(line, " log ") {
			continue
		}
		if kind != summaryBuild && strings.HasPrefix(line[len(prefix):], "guard ") != (kind == summaryGuard) {
			continue
		}
		if kind == summaryTier && strings.HasPrefix(line[len(prefix):], "vet ") {
			continue
		}
		summary = line
	}
	_, logPath, found := strings.Cut(summary, " log ")
	if !found {
		t.Fatalf("output %q holds no summary line of tier%d (kind %d)", output, tier, kind)
	}
	return logPath
}

// buildRunRecordOf reads the run record and log that the build summary line before tier in output names.
func buildRunRecordOf(t *testing.T, output string, tier int) (record gateslot.RunRecord, log string) {
	t.Helper()

	return runRecordAt(t, summaryLogPathOf(t, output, tier, summaryBuild), tier)
}

// runRecordOf reads the run record and log that the last summary line of tier in output names.
// It skips a guard group's line and a vet run's.
func runRecordOf(t *testing.T, output string, tier int) (record gateslot.RunRecord, log string) {
	t.Helper()

	return runRecordAt(t, summaryLogPath(t, output, tier), tier)
}

// guardRunRecordOf reads the run record and log that the last guard group summary line of tier in output names.
func guardRunRecordOf(t *testing.T, output string, tier int) (record gateslot.RunRecord, log string) {
	t.Helper()

	return runRecordAt(t, summaryLogPathOf(t, output, tier, summaryGuard), tier)
}

// runRecordAt reads the run record and log that logPath names; tier names the run in a failure.
func runRecordAt(t *testing.T, logPath string, tier int) (record gateslot.RunRecord, log string) {
	t.Helper()

	data, err := os.ReadFile(strings.TrimSuffix(logPath, ".log") + ".json")
	if err != nil {
		t.Fatalf("read the run record of tier%d: %v", tier, err)
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("run record %s: %v", data, err)
	}
	logData, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read the run log of tier%d: %v", tier, err)
	}
	return record, string(logData)
}

// buildRecords returns the stand-in records of the build steps the gate g ran, in invocation order.
func buildRecords(t *testing.T, g *runningGate) []standInRecord {
	t.Helper()

	return slices.DeleteFunc(g.records(t), func(record standInRecord) bool { return !record.Build })
}

// lastEnvelope returns the ok flag and the error text of the JSON envelope the last line of output holds.
// A line before it, such as a config refusal line or a notice, is left out.
func lastEnvelope(t *testing.T, output string) (ok bool, message string) {
	t.Helper()

	lines := strings.Split(strings.TrimSpace(output), "\n")
	var envelope struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &envelope); err != nil {
		t.Fatalf("stdout %q does not end in a JSON envelope: %v", output, err)
	}
	return envelope.OK, envelope.Error
}

// requireNoRecord fails the test when the stand-in of g ran at all.
func requireNoRecord(t *testing.T, g *runningGate, why string) {
	t.Helper()

	if _, err := os.Stat(g.record); err == nil {
		t.Errorf("the stand-in ran although %s", why)
	}
}

func TestGateTest_LiveFlowsOverOneHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The flows run one after another over this hub.
	// Each flow over it starts from its own gate config and leaves the slots free.
	// A flow that needs a hub of another shape, or a repository outside every hub, builds its own.
	f := newScenarioHub(t)

	t.Run("a second --gate run over the same clean tree carries every tier, taking no slot and running no command", func(t *testing.T) {
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0, 2}, "scope": "all"}}
		}))
		t.Cleanup(func() { f.makeDirty(t) })
		// A repository with no Go file would leave tier0 nothing to run.
		gitkit.CommitFile(t, f.prime, "code/code.go", "package code\n", "add a package")
		f.clean(t)
		pass := func(t *testing.T) *runningGate {
			t.Helper()
			return passGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "finalize"}})
		}

		first := pass(t)
		if !reflect.DeepEqual(first.tierArgs(t), [][]string{{"./pkg"}, {"whole"}}) {
			t.Fatalf("first run tier invocations = %q; want both tiers run", first.tierArgs(t))
		}

		// Both slots held: a carried tier takes none, so a call that took one would block here.
		firstLease, secondLease := f.acquire(t, "holder one"), f.acquire(t, "holder two")
		second := pass(t)
		if len(second.tierArgs(t)) != 0 {
			t.Fatalf("second run tier invocations = %q, stdout %q; want no command run", second.tierArgs(t), second.stdout.String())
		}
		for _, tier := range []int{0, 2} {
			run, _ := runRecordOf(t, second.stdout.String(), tier)
			if !run.Carried || run.ExitCode != 0 || run.Outcome != "passed" || run.GateKey != "finalize" {
				t.Errorf("tier%d run record = %+v; want a carried pass of gate key finalize", tier, run)
			}
			firstLog := summaryLogPath(t, first.stdout.String(), tier)
			if !slices.Equal(run.ReusedFrom, []string{firstLog}) {
				t.Errorf("tier%d carried record reused_from = %q; want the first call's run %q", tier, run.ReusedFrom, firstLog)
			}
			if !strings.Contains(second.stdout.String(), "gate test: tier"+strconv.Itoa(tier)+" all carried wait 0.0s discovered 0 passed 0 failed 0 skipped 0") {
				t.Errorf("stdout = %q; want tier%d's summary line marked carried", second.stdout.String(), tier)
			}
		}
		_ = firstLease.Release()
		_ = secondLease.Release()

		// Only a call that computes its own scope settles the tests of the tree, and only of the tree it ran on.
		requireJudged := func(want bool, after string) {
			t.Helper()
			if got, _, err := TestsJudgedHead(f.hub.Location); err != nil || got != want {
				t.Errorf("TestsJudgedHead() after %s = %t, %v; want %t", after, got, err, want)
			}
			if g, code := callGate(t, gateRun{cwd: f.prime, args: []string{"tests-judged"}}); (code == 0) != want {
				t.Errorf("gate tests-judged after %s = exit %d, %s; want ok %t", after, code, g.stdout.String(), want)
			}
		}
		requireJudged(false, "a --gate call")
		// The fixture is no Go module, so a computed scope needs a language that derives none.
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) { cfg["scoper"] = "none" }))
		passGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}})
		requireJudged(false, "a call over a target")
		passGate(t, gateRun{cwd: f.prime, args: []string{"test"}})
		requireJudged(true, "a call with no words")
		gitkit.CommitFile(t, f.prime, "code/more.go", "package code\n", "add a file")
		requireJudged(false, "a new commit")
		stray := filepath.Join(f.prime, "stray.txt")
		if err := os.WriteFile(stray, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, uncommitted, err := TestsJudgedHead(f.hub.Location); err != nil || !slices.Contains(uncommitted, "stray.txt") {
			t.Errorf("TestsJudgedHead() with a stray file = %q, %v; want it to name stray.txt", uncommitted, err)
		}
		if err := os.Remove(stray); err != nil {
			t.Fatal(err)
		}
		f.writeConfig(t, []byte("tiers: ["))
		if _, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test"}}); code == 0 {
			t.Error("a call under a broken gate config exits 0; want it refused")
		}
		requireJudged(false, "a refused call")
		f.writeConfig(t, []byte("slots: 2\n"))
		requireJudged(true, "the hub dropped its tiers")
	})

	t.Run("a free slot runs the tier under its env, exits with its code and records the run", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		g, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg", "--", "-run", "X"}, env: []string{helperExitEnv + "=7", strandEnvEntry, helperCapEnv + "=0", logger.TraceIDEnv + "=0123456789abcdef", "MSBUILDDISABLENODEREUSE=0", "DOTNET_CLI_USE_MSBUILD_SERVER=1"}})
		if code != 7 {
			t.Errorf("exit code = %d; want the stand-in's 7", code)
		}
		record := g.standIn(t)
		if record.Strand != "" {
			t.Errorf("tier environment %s = %q; want it dropped", agentname.StrandNameEnv, record.Strand)
		}
		if record.Trace != "" {
			t.Errorf("tier environment %s = %q; want it dropped", logger.TraceIDEnv, record.Trace)
		}
		if record.NodeReuse != "1" || record.MSBuildServer != "0" {
			t.Errorf("tier environment MSBUILDDISABLENODEREUSE = %q, DOTNET_CLI_USE_MSBUILD_SERVER = %q; want 1 and 0 over the inherited values", record.NodeReuse, record.MSBuildServer)
		}
		if want := strconv.Itoa(g.cmd.Process.Pid); record.Enclosing != want {
			t.Errorf("tier environment %s = %q; want the gate's pid %s", enclosingGateEnv, record.Enclosing, want)
		}
		if want := []string{"./pkg", "-run", "X"}; !slices.Equal(record.Args, want) {
			t.Errorf("tier args = %q; want %q", record.Args, want)
		}
		if record.GoFlags != "-count=1 -trimpath -p=3" || filepath.Dir(record.Slot) != f.pool.Dir {
			t.Errorf("tier environment GOFLAGS = %q, %s = %q; want the cache-off flag before the tier's own GOFLAGS and a slot of %s", record.GoFlags, gateslot.InheritEnv, record.Slot, f.pool.Dir)
		}
		if record.Cwd != f.prime {
			t.Errorf("tier cwd = %q; want the tier's dir under the worktree root %q", record.Cwd, f.prime)
		}

		run, log := runRecordOf(t, g.stdout.String(), 0)
		if run.Worktree != f.prime || run.Slug != "" || run.Tier != 0 || !slices.Equal(run.TierList, []int{0}) || run.ScopeForm != "targets" || run.ExitCode != 7 || run.Outcome != "failed" || run.TimedOut || run.Discovered != 0 {
			t.Errorf("run record = %+v; want the prime's failed tier0 run over targets, exit 7, nothing discovered", run)
		}
		if got, want := filepath.Dir(summaryLogPath(t, g.stdout.String(), 0)), gateslot.RunLogDir(gateslot.Dir(f.hub.BoardDir())); got != want {
			t.Errorf("run record directory = %s; want the board's %s", got, want)
		}
		trimpath := trimpathLine("tier0", []string{"GOFLAGS=-trimpath -p=3"})
		if want := trimpath + "\n"; log != want {
			t.Errorf("run log = %q; want the -trimpath line and the stand-in's empty output, %q", log, want)
		}
		if !slices.Contains(strings.Split(g.stdout.String(), "\n"), trimpath) {
			t.Errorf("gate output = %q; want the -trimpath line %q", g.stdout.String(), trimpath)
		}
		f.requireFree(t)
	})

	// awk stands for every language with no row: the host has it, and its tests write their own JUnit XML file.
	t.Run("a project in a language with no row passes and fails through a junit tier and an exit-code tier", func(t *testing.T) {
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			delete(cfg, "scoper")
			cfg["tiers"] = map[string]any{
				"tier0": map[string]any{"command": "awk -v file={results_file} -f awk/src/halve.awk -f awk/tests/halve_test.awk", "timeout_min": 1, "counter": "junit", "results": "junit"},
				"tier1": map[string]any{"command": "! grep -n TODO awk/src/halve.awk", "timeout_min": 1, "counter": "exit-code"},
			}
		}))
		t.Cleanup(func() {
			f.writeConfig(t, f.defaultConfig)
			if err := os.RemoveAll(filepath.Join(f.prime, "awk")); err != nil {
				t.Error(err)
			}
		})
		plankit.WriteTree(t, f.prime, map[string]string{
			"awk/src/halve.awk": "function halve(n) { return n / 2 }\n",
			"awk/tests/halve_test.awk": `function check(name, got, want) {
	cases = cases "<testcase classname=\"halve\" name=\"" name "\">"
	if (got != want) {
		failed = 1
		cases = cases "<failure message=\"got " got ", want " want "\"/>"
	}
	cases = cases "</testcase>"
}
BEGIN {
	check("zero", halve(0), 0)
	check("four", halve(4), 2)
	print "<testsuite name=\"halve\">" cases "</testsuite>" > file
	exit failed
}
`,
		})
		tiers := []string{"test", "--tier", "0", "--tier", "1"}

		green := passGate(t, gateRun{cwd: f.prime, args: tiers})
		if run, _ := runRecordOf(t, green.stdout.String(), 0); run.Discovered != 2 || run.Passed != 2 || run.Uncounted {
			t.Errorf("tier0 run record = %+v; want its two tests counted as passed", run)
		}
		if run, _ := runRecordOf(t, green.stdout.String(), 1); !run.Uncounted || run.Outcome != "passed" {
			t.Errorf("tier1 run record = %+v; want an uncounted pass", run)
		}
		if !strings.Contains(green.stdout.String(), "no tests counted") {
			t.Errorf("stdout = %q; want tier1's line to say no tests were counted", green.stdout.String())
		}

		plankit.WriteTree(t, f.prime, map[string]string{"awk/src/halve.awk": "function halve(n) { return n / 3 } # TODO\n"})
		red, code := callGate(t, gateRun{cwd: f.prime, args: tiers})
		if code == 0 {
			t.Errorf("exit code over the broken project = 0, stdout %q; want a failure", red.stdout.String())
		}
		if run, _ := runRecordOf(t, red.stdout.String(), 0); run.Passed != 1 || len(run.Failures) != 1 || run.Failures[0].Test != "halve.four" {
			t.Errorf("tier0 run record = %+v; want halve.four named as its one failed test", run)
		}
		if run, _ := runRecordOf(t, red.stdout.String(), 1); run.Outcome != "failed" {
			t.Errorf("tier1 run record = %+v; want a failure", run)
		}
		if want := "1:function halve(n) { return n / 3 } # TODO"; !strings.Contains(red.stdout.String(), want) {
			t.Errorf("stdout = %q; want the failure report to hold tier1's output %q", red.stdout.String(), want)
		}
		f.requireFree(t)
	})

	t.Run("the shared build runs once before the first opted-in tier and a failing one blocks the tiers that opt in", func(t *testing.T) {
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))
		t.Cleanup(func() { f.writeConfig(t, f.defaultConfig) })

		g := passGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "6", "./pkg", "--", "-count=1"}, env: []string{"MSBUILDDISABLENODEREUSE=0", "DOTNET_CLI_USE_MSBUILD_SERVER=1"}})
		builds := buildRecords(t, g)
		if len(builds) != 1 {
			t.Fatalf("build invocations = %+v; want the build once for both tiers", builds)
		}
		if build := builds[0]; !slices.Equal(build.Args, []string{"sharedbuild"}) || build.Cwd != f.buildDir || build.BuildMark != "1" || filepath.Dir(build.Slot) != f.pool.Dir {
			t.Errorf("build invocation = %+v; want only `sharedbuild`, run in %s with BUILD_MARK and a slot of %s", build, f.buildDir, f.pool.Dir)
		}
		if build := builds[0]; build.NodeReuse != "1" || build.MSBuildServer != "0" {
			t.Errorf("build environment MSBUILDDISABLENODEREUSE = %q, DOTNET_CLI_USE_MSBUILD_SERVER = %q; want 1 and 0 over the inherited values", build.NodeReuse, build.MSBuildServer)
		}
		if records := g.records(t); len(records) != 3 || !records[0].Build || records[1].Build || records[2].Build || records[1].BuildMark != "" || records[1].Slot != builds[0].Slot {
			t.Errorf("stand-in records = %+v; want the build first, then both tiers in the build's slot without its env", records)
		}
		if got, want := g.tierArgs(t), [][]string{{"./pkg", "-count=1"}, {"./pkg", "-count=1"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("tier invocations = %q; want %q", got, want)
		}

		logPath := summaryLogPathOf(t, g.stdout.String(), 0, summaryBuild)
		build, _ := buildRunRecordOf(t, g.stdout.String(), 0)
		tier0, _ := runRecordOf(t, g.stdout.String(), 0)
		tier6, _ := runRecordOf(t, g.stdout.String(), 6)
		if !build.Build || build.ScopeForm != "build" || build.Tier != 0 || build.ExitCode != 0 || !strings.Contains(logPath, "-build-") {
			t.Errorf("build run record = %+v at %s; want a passed build record before tier0 named with -build-", build, logPath)
		}
		if tier0.Start.Before(build.End) {
			t.Errorf("tier0 started at %s, before the build ended at %s; want its timeout_min counted after the build", tier0.Start, build.End)
		}
		if tier0.CallID == "" || tier0.CallID != tier6.CallID || !slices.Equal(tier6.TierList, []int{0, 6}) || tier6.Abandoned {
			t.Errorf("tier0 record %+v, tier6 record %+v; want one call id and the tier list [0 6] on both, from a finished call", tier0, tier6)
		}
		f.requireFree(t)

		failing, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "2", "--tier", "6", "./pkg"}, env: []string{helperBuildExitEnv + "=3"}})
		if code != 3 {
			t.Errorf("exit code = %d, stdout %q; want the build's 3", code, failing.stdout.String())
		}
		if got, want := failing.tierArgs(t), [][]string{{"whole"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("tier invocations = %q; want tier2 alone, since it does not opt into the build", got)
		}
		output := failing.stdout.String()
		buildLog := summaryLogPathOf(t, output, 0, summaryBuild)
		for _, tier := range []string{"tier0", "tier6"} {
			if want := "gate test: " + tier + " did not run, since the build of go failed; see " + buildLog; !strings.Contains(output, want+"\n") {
				t.Errorf("stdout = %q; want the line %q", output, want)
			}
		}
		records, err := gateslot.ReadRunRecords(filepath.Dir(buildLog))
		if err != nil {
			t.Fatal(err)
		}
		var blocked []int
		for _, record := range records {
			if record.BlockedBy == buildLog {
				blocked = append(blocked, record.Tier)
				if record.Outcome != "failed" || record.ExitCode != 3 {
					t.Errorf("blocked run record = %+v; want outcome failed and the build's exit 3", record)
				}
			}
		}
		slices.Sort(blocked)
		if !slices.Equal(blocked, []int{0, 6}) {
			t.Errorf("run records blocked by %s = tiers %v; want [0 6]", buildLog, blocked)
		}
		want := "gate test: failed runs: build of go (exit 3), tier0 (blocked by the build of go), tier6 (blocked by the build of go); the exit code is build of go's"
		if !strings.Contains(output, want+"\n") {
			t.Errorf("stdout = %q; want the closing line %q", output, want)
		}
		wantReport := "build of go (exit 3), log " + buildLog + ":\n  its output:\n    " + helperBuildFailureLine + "\n"
		report, closing := strings.Index(output, failureReportHeader), strings.Index(output, want)
		if at := strings.Index(output, wantReport); report < 0 || at < report || closing < at {
			t.Errorf("stdout = %q; want the failure report listing %q between its header and the closing line", output, wantReport)
		}

		// tier6 is of another language and declares a build of its own: Go's command in the dir of Go's build, then in another.
		// The target names no existing path, so it stands for the whole worktree.
		// The call runs both tiers only when that worktree holds code of both languages.
		plankit.WriteTree(t, f.prime, map[string]string{"tool.py": ""})
		t.Cleanup(func() {
			if err := os.Remove(filepath.Join(f.prime, "tool.py")); err != nil {
				t.Error(err)
			}
		})
		for dir, wantDirs := range map[string][]string{"sub": {f.buildDir}, ".": {f.buildDir, f.prime}} {
			f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
				withSharedBuild("sub")(cfg)
				own := maps.Clone(cfg["build"].(map[string]any))
				own["dir"] = dir
				tier6 := cfg["tiers"].(map[string]any)["tier6"].(map[string]any)
				tier6["scoper"], tier6["build"] = "python", own
			}))
			g := passGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "6", "./pkg", "--no-carry"}})
			var dirs []string
			for _, build := range buildRecords(t, g) {
				dirs = append(dirs, build.Cwd)
			}
			if !slices.Equal(dirs, wantDirs) {
				t.Errorf("with tier6's own build in %q the builds ran in %q; want each distinct command and directory once, %q", dir, dirs, wantDirs)
			}
		}

		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			withSharedBuild("sub")(cfg)
			cfg["build"].(map[string]any)["command"] = "no-such-builder --all"
			cfg["tiers"].(map[string]any)["tier2"].(map[string]any)["command"] = "MODE=test no-such-runner whole"
		}))
		lacking, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "2", "./pkg"}})
		if code != 127 {
			t.Errorf("exit code = %d, stdout %q; want the shell's 127", code, lacking.stdout.String())
		}
		wantLacking := "lym gate test: missing toolchain: build of go (exit 127, no-such-builder not found), tier2 (exit 127, no-such-runner not found);"
		if !strings.Contains(lacking.stdout.String(), wantLacking) {
			t.Errorf("stdout = %q; want the closing line opening %q", lacking.stdout.String(), wantLacking)
		}
		f.requireFree(t)
	})

	t.Run("a build that outlives its timeout_min is killed with the build timeout line and exits 1", func(t *testing.T) {
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))
		t.Cleanup(func() { f.writeConfig(t, f.defaultConfig) })

		g, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "./pkg"}, env: []string{helperHoldEnv + "=1", helperUnitEnv + "=500ms"}})
		// tierRecords leaves out a build, so the held sleeper is read from the build's own record.
		for _, record := range buildRecords(t, g) {
			t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
		}
		if tier, ok := gateslot.FindTierTimeout(g.stdout.String()); code != 1 || !ok || tier != "build of go" {
			t.Errorf("gate = exit %d, FindTierTimeout = (%q, %v), stdout %q; want exit 1 and the build timeout line", code, tier, ok, g.stdout.String())
		}
		if build, log := buildRunRecordOf(t, g.stdout.String(), 0); !build.TimedOut || build.ExitCode != 1 || !strings.Contains(log, "build timeout") {
			t.Errorf("build run record = %+v, log %q; want a timed-out build with the timeout line in its log", build, log)
		}
		if len(g.tierRecords(t)) != 0 {
			t.Errorf("tier invocations = %q; want none after the build timed out", g.tierArgs(t))
		}
		f.requireFree(t)
	})

	t.Run("a shared build whose shell exits while an orphan holds its output ends with the shell's code and kills the orphan", func(t *testing.T) {
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))
		t.Cleanup(func() { f.writeConfig(t, f.defaultConfig) })

		g, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "./pkg"}, env: []string{helperOrphanEnv + "=" + helperOrphanBuild, helperBuildExitEnv + "=1", helperPipeDelayEnv + "=100ms"}})
		builds := buildRecords(t, g)
		if len(builds) != 1 {
			t.Fatalf("build invocations = %+v; want the build once", builds)
		}
		orphan := builds[0].Grandchild
		t.Cleanup(func() { _ = (&os.Process{Pid: orphan}).Kill() })
		if code != 1 {
			t.Errorf("exit code = %d, stdout %q; want the build's 1", code, g.stdout.String())
		}
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the orphan holding the build's output to end", func() bool { return processGone(orphan) })
		if build, _ := buildRunRecordOf(t, g.stdout.String(), 0); build.ExitCode != 1 || build.Outcome != "failed" || build.TimedOut {
			t.Errorf("build run record = %+v; want a failed run with the build's exit code 1 and no timeout", build)
		}
		f.requireFree(t)
	})

	t.Run("a tier that outlives timeout_min is killed with the timeout line", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		// The unit leaves the stand-in time to start and record itself under a loaded machine before the timeout kills it.
		g, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}, env: []string{helperHoldEnv + "=1", helperUnitEnv + "=3s"}})
		record := g.standIn(t)
		t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
		if tier, ok := gateslot.FindTierTimeout(g.stdout.String()); code != 1 || !ok || tier != "tier0" {
			t.Errorf("gate = exit %d, FindTierTimeout = (%q, %v), stdout %q; want exit 1 and the tier0 timeout line", code, tier, ok, g.stdout.String())
		}
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
		run, log := runRecordOf(t, g.stdout.String(), 0)
		if !run.TimedOut || run.ExitCode != 1 || !strings.Contains(log, "tier timeout") {
			t.Errorf("run record = %+v, log %q; want a timed-out run with the timeout line in its log", run, log)
		}
		f.requireFree(t)
	})

	t.Run("a tier whose shell exits while an orphan holds its output ends with the shell's code and kills the orphan", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		g, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}, env: []string{helperOrphanEnv + "=" + helperOrphanTier, helperExitEnv + "=134", helperPipeDelayEnv + "=100ms"}})
		record := g.standIn(t)
		t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
		if code != 134 {
			t.Errorf("exit code = %d, stdout %q; want the shell's 134", code, g.stdout.String())
		}
		pollkit.WaitFor(t, eventualBound, eventualInterval, "the orphan holding the tier's output to end", func() bool { return processGone(record.Grandchild) })
		if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ExitCode != 134 || run.Outcome != "failed" || run.TimedOut {
			t.Errorf("run record = %+v; want a failed run with the shell's exit code 134 and no timeout", run)
		}
		f.requireFree(t)
	})

	if runtime.GOOS != "windows" {
		t.Run("a catchable signal kills the tier's whole group and frees the slot", func(t *testing.T) {
			f.writeConfig(t, f.defaultConfig)
			g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./held"}, env: []string{helperHoldEnv + "=1"}})
			record := g.standIn(t)
			if err := g.cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if code := g.wait(t); code != 128+int(syscall.SIGTERM) {
				t.Errorf("exit code = %d; want 128 plus SIGTERM", code)
			}
			pollkit.WaitFor(t, eventualBound, eventualInterval, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
			if run, _ := runRecordOf(t, g.stdout.String(), 0); !run.Abandoned {
				t.Errorf("run record of the signalled tier = %+v; want it marked abandoned", run)
			}
			f.requireFree(t)
		})
	}

	if runtime.GOOS == "linux" {
		t.Run("a SIGKILL of the gate ends the tier's command", func(t *testing.T) {
			f.writeConfig(t, f.defaultConfig)
			// Only the shell the gate started carries the parent-death signal,
			// so the tier's command is the one `exec` replaces it with.
			g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "7", "./held"}, env: []string{helperHoldEnv + "=1"}})
			record := g.standIn(t)
			t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
			if err := g.cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			g.wait(t)
			pollkit.WaitFor(t, eventualBound, eventualInterval, "the tier's command to end with its killed parent", func() bool { return processGone(record.PID) })
			f.requireFree(t)
		})
	}

	t.Run("a real go test tier passes one package, fails a test and breaks a package, and a busy test binary is quit", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		const testMain = "package %s\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n"
		module := f.writeModule(t, "real", map[string]string{
			"ok/ok.go":              "package ok\n\nfunc Add(a, b int) int { return a + b }\n",
			"ok/main_test.go":       fmt.Sprintf(testMain, "ok"),
			"p/p.go":                "package p\n",
			"p/p_test.go":           "package p\n\nimport \"testing\"\n\nfunc TestFails(t *testing.T) {\n\tt.Errorf(\"got %d; want %d\", 1, 2)\n}\n",
			"broken/broken.go":      "package broken\n\nvar x = undefinedThing\n",
			"broken/broken_test.go": "package broken\n\nimport \"testing\"\n\nfunc TestBuilds(t *testing.T) {}\n",
			"spin/spin_test.go":     "package spin\n\nimport (\n\t\"sync/atomic\"\n\t\"testing\"\n)\n\nvar sink atomic.Uint64\n\nfunc spinForever() {\n\tfor {\n\t\tsink.Add(1)\n\t}\n}\n\nfunc TestSpin(t *testing.T) {\n\tfor i := 0; i < 4; i++ {\n\t\tgo spinForever()\n\t}\n\tspinForever()\n}\n",
		})
		realTier := func(targets ...string) gateRun {
			return gateRun{cwd: t.TempDir(), realGo: true, args: slices.Concat([]string{"test", "--tier", "5", "-C", module}, targets)}
		}

		code, stdout := runGate(t, realTier("./ok/...", "./p/...", "./broken/..."))
		if code != 1 {
			t.Errorf("exit code = %d, stdout %q; want 1", code, stdout)
		}
		logPath := summaryLogPath(t, stdout, 5)
		for _, want := range []string{
			"ok  \texample.com/real/ok",
			failureReportHeader,
			"tier5 (exit 1), log " + logPath + ":",
			"  example.com/real/p TestFails:",
			"    real/p/p_test.go:6: got 1; want 2",
			"  example.com/real/broken, failed outside any test:",
			"undefined: undefinedThing",
			"gate test: the change touches ",
			"real/p/p_test.go",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout %q lacks %q", stdout, want)
			}
		}
		if report, closing := strings.Index(stdout, failureReportHeader), strings.Index(stdout, gateslot.FailedRunsPrefix); report < 0 || closing < report {
			t.Errorf("stdout %q; want the failure report before the closing line", stdout)
		}
		if run, log := runRecordAt(t, logPath, 5); run.Outcome != "failed" || run.ExitCode != 1 || !strings.Contains(log, "undefined: undefinedThing") {
			t.Errorf("run record = %+v, log %q; want a failure whose log holds the build error", run, log)
		}
		f.requireFree(t)

		if runtime.GOOS != "linux" {
			return
		}
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) { cfg["busy_quit_sec"] = 1 }))
		spin := realTier("./spin/...")
		// The watchdog samples faster than its production second; its quit window stays the run's own config.
		spin.env = []string{helperSampleEnv + "=200ms"}
		g, code := callGate(t, spin)

		spinOut := g.stdout.String()
		if code == 0 || !strings.Contains(spinOut, "SIGQUIT: quit") || !strings.Contains(spinOut, "goroutine ") {
			t.Errorf("spin run = exit %d, stdout %q; want a non-zero exit and the Go runtime's SIGQUIT stacks", code, spinOut)
		}
		// The watchdog's own quit line, not the tier's timeout, proves what ended the run.
		if window, ok := gateslot.FindWatchdogQuit(spinOut); !ok || window != "1s" {
			t.Errorf("FindWatchdogQuit(stdout) = %q, %v; want the run's own 1s window, which the template's 120s cannot produce", window, ok)
		}
		f.requireFree(t)
	})

	t.Run("--wait blocks until a slot frees and leaves no wait record", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		// The slot poll replaces the pause between acquire attempts, which is two seconds in production.
		slotPoll := helperSlotPollEnv + "=50ms"
		first, second := f.acquire(t, "holder one"), f.acquire(t, "holder two")
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--wait", "./pkg"}, env: []string{slotPoll}})
		waitRecorded := func() bool {
			waits, err := gateslot.ReadWaits(f.waitDir)
			return err == nil && len(waits) == 1
		}
		if !awaitChange(f.waitDir, nil, eventualBound, waitRecorded) {
			t.Fatal("timed out waiting for the gate's wait record")
		}
		ended := make(chan error, 1)
		go func() { ended <- g.cmd.Wait() }()
		select {
		case err := <-ended:
			t.Fatalf("gate ended with %v while every slot was held; want it to keep waiting", err)
		case <-time.After(300 * time.Millisecond):
		}
		if err := first.Release(); err != nil {
			t.Fatal(err)
		}
		if err := <-ended; err != nil {
			t.Fatalf("gate after a slot freed: %v, stdout %q; want exit 0", err, g.stdout.String())
		}
		if err := second.Release(); err != nil {
			t.Fatal(err)
		}
		if got := g.tierArgs(t); !reflect.DeepEqual(got, [][]string{{"./pkg"}}) {
			t.Errorf("tier invocations = %q; want the one run once the slot freed", got)
		}
		f.requireFree(t)
	})

	t.Run("a tier with slots all needs every slot and holds them", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		held := f.acquire(t, "holder")
		// A call with no strand takes no cap: one that took the 50ms cap would have answered SlotBusyExit by now.
		waiting := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "1", "./pkg"}, env: []string{helperCapEnv + "=50ms", helperSlotPollEnv + "=50ms"}})
		ended := make(chan error, 1)
		go func() { ended <- waiting.cmd.Wait() }()
		select {
		case err := <-ended:
			t.Fatalf("gate ended with %v, stdout %q, while one of two slots was held; want it to keep waiting for every slot", err, waiting.stdout.String())
		case <-time.After(300 * time.Millisecond):
		}
		if runtime.GOOS == "windows" {
			_ = waiting.cmd.Process.Kill()
		} else if err := waiting.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		<-ended
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "1", "./pkg"}, env: []string{helperHoldEnv + "=1"}})
		record := g.standIn(t)
		t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
		holders, err := f.pool.Holders()
		if err != nil || len(holders) != 2 || holders[0].Tier != "tier1" || holders[1].Tier != "tier1" {
			t.Errorf("Holders = (%+v, %v); want both slots held by tier1", holders, err)
		}
		g.stop(t)
		f.requireFree(t)
	})

	t.Run("a held slot is inherited by a descendant of its holder and by no other call", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		descendant := &runningGate{record: filepath.Join(t.TempDir(), "descendant.json")}
		holder := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./held"}, env: []string{helperHoldEnv + "=1", helperDescendantEnv + "=" + descendant.record}})
		held := holder.standIn(t)
		// The holding tier's own child is a nested gate call, which runs inside the held slot and acquires none.
		if descendantRecord := descendant.standIn(t); descendantRecord.Slot != held.Slot {
			t.Errorf("descendant %s = %q; want the held slot %q", gateslot.InheritEnv, descendantRecord.Slot, held.Slot)
		}
		holders, err := f.pool.Holders()
		if err != nil || len(holders) != 1 || holders[0].Worktree != f.prime || holders[0].Tier != "tier0" || holders[0].Site != "lym gate test tier0 ./held" {
			t.Errorf("Holders = (%+v, %v); want the holding gate's worktree, tier and site", holders, err)
		}

		// The call is the holder's sibling, as a process is that outlived the run which set the variable.
		nested, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "./nested"}, env: []string{gateslot.InheritEnv + "=" + held.Slot, strandEnvEntry}})
		if code != 0 {
			t.Errorf("nested exit code = %d, stdout %q; want 0 in a slot of its own", code, nested.stdout.String())
		}
		nestedRecord := nested.standIn(t)
		if nestedRecord.Slot == held.Slot || filepath.Dir(nestedRecord.Slot) != f.pool.Dir {
			t.Errorf("nested %s = %q; want a slot of %s other than the held %q", gateslot.InheritEnv, nestedRecord.Slot, f.pool.Dir, held.Slot)
		}
		if nestedRecord.Strand != "" {
			t.Errorf("nested tier environment %s = %q; want it dropped", agentname.StrandNameEnv, nestedRecord.Strand)
		}

		holder.stop(t)
		_ = (&os.Process{Pid: held.Grandchild}).Kill()
		f.requireFree(t)
	})

	t.Run("status names the held slots, the drain, the newest farm run's CPUs and the last hour's queue", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		f.acquire(t, "holder one")
		lease, err := f.pool.AcquireSlots(context.Background(), gateslot.Holder{Worktree: "/tiered/worktree", Site: "lym gate test tier1", Tier: "tier1"}, 1)
		if err != nil {
			t.Fatalf("AcquireSlots: %v", err)
		}
		t.Cleanup(func() { _ = lease.Release() })
		drain, acquired, err := lock.TryAcquireWriteLock(filepath.Join(f.pool.Dir, "drain.lock"))
		if err != nil || !acquired {
			t.Fatalf("TryAcquireWriteLock(drain) = (%v, %v); want the drain held", acquired, err)
		}
		t.Cleanup(func() { _ = drain.Release() })
		now := time.Now()
		ago := func(minutes int) time.Time { return now.Add(-time.Duration(minutes) * time.Minute) }
		// Of the waits below, 10 minutes and the last 10 of 70 lie in the last hour.
		// The other two are older or of a tier that took no slot.
		for _, record := range []gateslot.RunRecord{
			{Tier: 1, WaitStart: ago(200), SlotsHeld: ago(150), Start: ago(150), End: ago(149), Host: "farm-one", FarmCPUs: farmwire.CPUs{Allowed: 32, Online: 32}},
			{Tier: 1, WaitStart: ago(120), SlotsHeld: ago(50), Start: ago(50), End: ago(40)},
			{Tier: 1, WaitStart: ago(30), SlotsHeld: ago(20), Start: ago(20), End: ago(10), Host: "farm-one", FarmCPUs: farmwire.CPUs{Allowed: 20, Online: 32}},
			{Tier: 1, WaitStart: ago(50), Start: ago(5), End: ago(5), Carried: true},
		} {
			if _, err := gateslot.WriteRunRecord(gateslot.RunLogDir(f.pool.Dir), record, nil, record.End); err != nil {
				t.Fatal(err)
			}
		}

		var envelope struct {
			OK       bool `json:"ok"`
			InHub    bool `json:"in_hub"`
			Slots    int  `json:"slots"`
			Draining bool `json:"draining"`
			// Queued is nil when the envelope lacks it.
			Queued *int `json:"queued_seconds_last_hour"`
			Farm   struct {
				NewestRun struct {
					Host        string `json:"host"`
					CPUsAllowed int    `json:"cpus_allowed"`
					CPUsOnline  int    `json:"cpus_online"`
				} `json:"newest_run"`
			} `json:"farm"`
			Held []struct {
				Slot     int       `json:"slot"`
				Worktree string    `json:"worktree"`
				Site     string    `json:"site"`
				Tier     string    `json:"tier"`
				PID      int       `json:"pid"`
				Started  time.Time `json:"started"`
			} `json:"held"`
		}
		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), f.prime, &out, []string{"status"})
		if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
			t.Fatalf("status output %q is not a JSON envelope: %v", out.String(), err)
		}
		if code != 0 || !envelope.OK || !envelope.InHub || envelope.Slots != 2 || !envelope.Draining || len(envelope.Held) != 2 {
			t.Fatalf("status = exit %d, %+v; want exit 0, ok, in_hub, 2 slots, the drain held and both holders", code, envelope)
		}
		first, second := envelope.Held[0], envelope.Held[1]
		if first.Slot != 1 || first.Worktree != "/other/worktree" || first.Site != "holder one" || first.Tier != "" || first.PID != os.Getpid() || first.Started.IsZero() {
			t.Errorf("status held[0] = %+v; want slot 1 held by holder one with no tier, this pid and a start", first)
		}
		if second.Slot != 2 || second.Worktree != "/tiered/worktree" || second.Site != "lym gate test tier1" || second.Tier != "tier1" || second.Started.Before(first.Started) {
			t.Errorf("status held[1] = %+v; want slot 2 held by the tier1 run, started no earlier than slot 1", second)
		}
		if run := envelope.Farm.NewestRun; run.Host != "farm-one" || run.CPUsAllowed != 20 || run.CPUsOnline != 32 {
			t.Errorf("status farm.newest_run = %+v; want 20 of the 32 CPUs of farm-one", run)
		}
		// The flow's own calls waited too, for seconds, and the hour's start moves on while the status is read.
		if queued := envelope.Queued; queued == nil || *queued <= 10*60 || *queued >= 30*60 {
			t.Errorf("status queued_seconds_last_hour = %v; want about 20 minutes", queued)
		}
	})

	refusals := []struct {
		name   string
		config []byte
		// wantError lists text the refusal must hold, given the row's hub.
		wantError func(f *scenarioHub) []string
		// wantConfigRefusal is whether the call closes its stderr with the config refusal line.
		// It does so for a gate config that is present but does not load.
		wantConfigRefusal bool
	}{
		{
			name:              "a gate.yaml value below 1 is refused before any slot, naming lym config gate",
			config:            []byte("slots: 0\n"),
			wantError:         func(*scenarioHub) []string { return []string{`fix it with "lym config gate" from the prime`} },
			wantConfigRefusal: true,
		},
		{
			name: "a tier whose dir does not exist is refused after its slots are taken, naming the dir",
			config: scenarioConfig(t, func(cfg map[string]any) {
				cfg["tiers"].(map[string]any)["tier0"].(map[string]any)["dir"] = "absent"
			}),
			wantError: func(f *scenarioHub) []string {
				return []string{"could not start the shell for tier0", filepath.Join(f.prime, "absent")}
			},
		},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			f.writeConfig(t, tc.config)
			g, code := callGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}})
			f.writeConfig(t, f.defaultConfig)

			// The gate helper hands the verb's stdout as its error stream,
			// so a refusal on a gate config that does not load puts its config refusal line before the envelope.
			ok, message := lastEnvelope(t, g.stdout.String())
			if code != 1 || ok {
				t.Errorf("gate = exit %d, ok %v, error %q; want exit 1 and ok false", code, ok, message)
			}
			for _, want := range tc.wantError(f) {
				if !strings.Contains(message, want) {
					t.Errorf("gate error = %q; want it to hold %q", message, want)
				}
			}
			unjudged, _ := gateslot.FindUnjudged(g.stdout.String())
			if refused := unjudged.Cause == gateslot.CauseConfigRefused; refused != tc.wantConfigRefusal {
				t.Errorf("config refusal line in stdout %q = %t; want %t", g.stdout.String(), refused, tc.wantConfigRefusal)
			}
			requireNoRecord(t, g, "the gate refused")
			f.requireFree(t)
		})
	}

	t.Run("--guards runs the marked tests of their packages after the listed tier", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		guarded := f.writeModule(t, "guarded", map[string]string{
			"pkg/pkg.go":  "package pkg\n",
			"g/g.go":      "package g\n",
			"g/g_test.go": "package g\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuard(t *testing.T) {}\n",
			"h/h.go":      "package h\n",
			"h/h_test.go": "package h\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardH(t *testing.T) {}\n",
		})
		g, code := callGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "-C", guarded, "--guards", "./pkg"}, env: []string{helperExitEnv + "=3", helperGuardExitEnv + "=5"}})
		if code != 3 {
			t.Errorf("exit code = %d, stdout %q; want the listed tier's 3", code, g.stdout.String())
		}
		wantRuns := [][]string{{"./pkg"}, {"./g", "./h", "-run", "^(TestGuard|TestGuardH)$"}}
		if got := g.tierArgs(t); !reflect.DeepEqual(got, wantRuns) {
			t.Errorf("tier invocations = %q; want the listed tier, then the guard group over both packages: %q", got, wantRuns)
		}
		wantClosing := "gate test: failed runs: tier0 (exit 3), guard tier0 (exit 5); the exit code is tier0's"
		if !strings.Contains(g.stdout.String(), wantClosing+"\n") {
			t.Errorf("stdout = %q; want the closing line %q", g.stdout.String(), wantClosing)
		}
		trimpath := trimpathLine("tier0", []string{"GOFLAGS=-trimpath -p=3"})
		if count := strings.Count(g.stdout.String(), trimpath); count != len(wantRuns) {
			t.Errorf("gate output = %q; want the -trimpath line %q once per run, listed tier and guard group alike, which all run under tier0", g.stdout.String(), trimpath)
		}
		f.requireFree(t)
	})

	t.Run("--guards refuses a package directory the scan cannot read", func(t *testing.T) {
		if os.Geteuid() == 0 || runtime.GOOS == "windows" {
			t.Skip("root reads any file, and Windows mode bits leave any file readable")
		}
		f.writeConfig(t, f.defaultConfig)
		module := f.writeModule(t, "scan", map[string]string{"p/p.go": "package p\n", "c/c.go": "package c\n"})
		permkit.Chmod(t, filepath.Join(module, "c"), 0o000)
		refused, code := callGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "-C", module, "--guards", "./p"}})
		var envelope struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		// The prime has no parent branch, so the call says it widens to no change before it refuses.
		notice := "gate test: --guards over explicit targets runs no test of the packages the change reaches: the worktree has no parent branch to diff from\n"
		rest, found := strings.CutPrefix(refused.stdout.String(), notice)
		if !found {
			t.Errorf("stdout = %q; want it to open with %q", refused.stdout.String(), notice)
		}
		if err := json.Unmarshal([]byte(rest), &envelope); err != nil {
			t.Fatalf("stdout %q does not hold a JSON envelope after the notice: %v", refused.stdout.String(), err)
		}
		if code != 1 || envelope.OK {
			t.Errorf("gate = exit %d, %+v; want exit 1 and ok false", code, envelope)
		}
		for _, want := range []string{`"go list ./..." succeeds there`, "way forward", "the guard step", module} {
			if !strings.Contains(envelope.Error, want) {
				t.Errorf("error %q lacks %q", envelope.Error, want)
			}
		}
		requireNoRecord(t, refused, "the scan refused")
		f.requireFree(t)
	})

	t.Run("an untagged tier and a prebuilding tier in a root without cmd/lym build nothing and strip an inherited prebuilt variable", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		stale := gateslot.PrebuiltLymEnv + "=/stale/lym"
		for _, args := range [][]string{{"test", "./pkg"}, {"test", "--tier", "3", "./pkg"}} {
			g := passGate(t, gateRun{cwd: f.prime, args: args, env: []string{stale}})
			records := g.records(t)
			if len(records) != 1 || records[0].Build || records[0].Prebuilt != "" {
				t.Errorf("gate %q records = %+v; want the tier invocation alone, with no %s", args, records, gateslot.PrebuiltLymEnv)
			}
		}
	})

	t.Run("a prebuilding tier builds lym once, exports it from the store under its content's name and removes the build", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)
		lymDir := filepath.Join(f.prime, "cmd", "lym")
		if err := os.MkdirAll(lymDir, 0o755); err != nil {
			t.Fatal(err)
		}
		// The untagged steps expect a root without cmd/lym.
		t.Cleanup(func() {
			_ = os.Remove(lymDir)
			_ = os.Remove(filepath.Dir(lymDir))
		})
		// buildAndExport runs one prebuilding gate whose stand-in build writes content.
		// It returns the build path and the path the tier saw.
		buildAndExport := func(t *testing.T, content string) (bin, exported string) {
			t.Helper()
			g := passGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "3", "./pkg"}, env: []string{helperBuildContentEnv + "=" + content}})
			// The stand-in prints no go env, so the source key cannot be read and every call builds.
			records := slices.DeleteFunc(g.records(t), func(record standInRecord) bool {
				return len(record.Args) > 0 && record.Args[0] == "env"
			})
			if len(records) != 2 || !records[0].Build || len(records[0].Args) != 9 || records[1].Build {
				t.Fatalf("records = %+v; want one build invocation, then the tier invocation", records)
			}
			bin = records[0].Args[7]
			if want := []string{"build", "-C", f.prime, "-p", "3", "-trimpath", "-o", bin, "./cmd/lym"}; !slices.Equal(records[0].Args, want) {
				t.Errorf("build args = %q; want %q", records[0].Args, want)
			}
			return bin, records[1].Prebuilt
		}

		bin, exported := buildAndExport(t, "lym build one")
		if filepath.Dir(exported) != f.pool.PrebuiltDir() || !strings.HasPrefix(filepath.Base(exported), "lym-") {
			t.Errorf("the tier saw %s = %q; want a lym- entry of the store %s", gateslot.PrebuiltLymEnv, exported, f.pool.PrebuiltDir())
		}
		if got, err := os.ReadFile(exported); err != nil || string(got) != "lym build one" {
			t.Errorf("the stored binary %s = (%q, %v); want the build's content", exported, got, err)
		}
		if _, again := buildAndExport(t, "lym build one"); again != exported {
			t.Errorf("a second run of the same build exported %q; want the same %q", again, exported)
		}
		if _, changed := buildAndExport(t, "lym build two"); changed == exported || filepath.Dir(changed) != f.pool.PrebuiltDir() {
			t.Errorf("a changed build exported %q; want a store entry other than %q", changed, exported)
		}
		if _, err := os.Stat(filepath.Dir(bin)); !os.IsNotExist(err) {
			t.Errorf("the build directory %s survived the gate (stat err=%v); want it removed", filepath.Dir(bin), err)
		}
		// The gate runs in a helper process of its own,
		// so its run directory is a sibling of this process's.
		parentRun, err := lymtemp.Dir()
		if err != nil {
			t.Fatal(err)
		}
		gateRunDir := filepath.Dir(filepath.Dir(bin))
		if filepath.Dir(gateRunDir) != filepath.Dir(parentRun) || gateRunDir == parentRun {
			t.Errorf("the prebuilt binary %s is not in a run directory beside %s", bin, parentRun)
		}
		if _, err := os.Stat(gateRunDir); !os.IsNotExist(err) {
			t.Errorf("the gate's run directory %s survived its exit (stat err=%v); want it removed", gateRunDir, err)
		}
	})

	t.Run("the shared build runs with the env module's variables over the inherited ones and under its own env, its build-server switches stay lym's, and a gate lym starts runs on the account of the worktree's sessions", func(t *testing.T) {
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))
		hubFile := configengine.ConfigFile(f.hub.BoardDir(), "env")
		// Later steps expect a build and tier environment without the env module's variables.
		t.Cleanup(func() {
			_ = os.Remove(hubFile)
			f.writeConfig(t, f.defaultConfig)
		})
		f.writeEnvFile(t, hubFile, "vars:\n  BUILD_MARK: from-env-module\n  GOFLAGS: -from-env-module\n  MSBUILDDISABLENODEREUSE: \"0\"\n")
		g := passGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "./pkg"}, env: []string{"GOFLAGS=-inherited"}})
		builds, tiers := buildRecords(t, g), g.tierRecords(t)
		if len(builds) != 1 || len(tiers) != 1 {
			t.Fatalf("build records %+v, tier records %+v; want one each", builds, tiers)
		}
		if build := builds[0]; build.BuildMark != "1" || build.GoFlags != "-from-env-module" || build.NodeReuse != "1" {
			t.Errorf("build BUILD_MARK %q, GOFLAGS %q, MSBUILDDISABLENODEREUSE %q; want its own BUILD_MARK 1 over the env module's, the env module's GOFLAGS over the inherited one and the build-server switch 1 over the env module's", build.BuildMark, build.GoFlags, build.NodeReuse)
		}
		if tier := tiers[0]; tier.BuildMark != "from-env-module" {
			t.Errorf("tier BUILD_MARK %q; want the env module's, not the build's own", tier.BuildMark)
		}

		loggedIn, loggedOut, noAccount := t.TempDir(), t.TempDir(), t.TempDir()
		accountOf := func(home string, number int) string {
			return filepath.Join(home, fmt.Sprintf(".claude-account%d", number))
		}
		for _, number := range []int{1, 2} {
			filekit.Write(t, filepath.Join(accountOf(loggedIn, number), accountkit.CredentialsFileName), "{}")
			if err := os.MkdirAll(accountOf(loggedOut, number), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		rows := filepath.Join(fabriclayout.ClaudeAccountsDir(f.hub.Location.HubPath), lymdirs.ClaudeAccountsFileName)
		filekit.Write(t, rows, fmt.Sprintf(`{"rows":{%q:{"value":"auto","letter":"B","account":"2"}}}`, f.hub.Location.WorktreeName))
		// Later steps expect a worktree that holds no account.
		t.Cleanup(func() {
			_ = os.Remove(rows)
			f.writeConfig(t, f.defaultConfig)
		})
		ownTierEnv := func(cfg map[string]any) {
			cfg["tiers"].(map[string]any)["tier1"].(map[string]any)["env"] = map[string]string{"CLAUDE_CONFIG_DIR": accountOf(loggedIn, 1)}
		}

		tests := []struct {
			name string
			// home is the home whose account directories the machine registers.
			home string
			// started is the entry that marks who started the call.
			started string
			// inherited is the account directory the call is started with.
			inherited string
			mutate    func(cfg map[string]any)
			wantDir   string
			// wantLetter is the letter the run record names.
			wantLetter string
			wantLine   string
			// envModule is the account directory the env module names; empty leaves the module as it is.
			envModule string
		}{
			{"lym's own gate", loggedIn, gateslot.OwnCallEntry, accountOf(loggedIn, 1), nil, accountOf(loggedIn, 2), "B", "account B", ""},
			{"lym's own gate of a tier that sets its own account", loggedIn, gateslot.OwnCallEntry, "/inherited", ownTierEnv, accountOf(loggedIn, 1), "A", "", ""},
			{"lym's own gate with no logged-in account", loggedOut, gateslot.OwnCallEntry, "/inherited", nil, "", "", "no account could be chosen", ""},
			{"lym's own gate on a machine with no account", noAccount, gateslot.OwnCallEntry, "/inherited", nil, "/inherited", "", "", ""},
			{"an agent's gate", loggedIn, strandEnvEntry, accountOf(loggedIn, 1), nil, accountOf(loggedIn, 1), "A", "", ""},
			{"an agent's gate under an env module that names a directory", loggedIn, strandEnvEntry, accountOf(loggedIn, 1), nil, accountOf(loggedIn, 1), "A", "", "/env-module"},
		}
		for _, tt := range tests {
			if tt.envModule != "" {
				f.writeEnvFile(t, hubFile, fmt.Sprintf("vars:\n  CLAUDE_CONFIG_DIR: %q\n", tt.envModule))
			}
			f.writeConfig(t, scenarioConfig(t, tt.mutate))
			state := t.TempDir()
			g := passGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "1", "./pkg"}, env: []string{
				tt.started, "CLAUDE_CONFIG_DIR=" + tt.inherited, helperCapEnv + "=0", "HOME=" + tt.home, "XDG_STATE_HOME=" + state, "LOCALAPPDATA=" + state,
			}})
			if got := g.standIn(t).ConfigDir; got != tt.wantDir {
				t.Errorf("%s: the tier saw CLAUDE_CONFIG_DIR %q; want %q", tt.name, got, tt.wantDir)
			}
			if run, _ := runRecordOf(t, g.stdout.String(), 1); run.AccountLetter != tt.wantLetter {
				t.Errorf("%s: run record account letter = %q; want %q", tt.name, run.AccountLetter, tt.wantLetter)
			}
			if output := g.stdout.String() + g.stderr.String(); !strings.Contains(output, tt.wantLine) {
				t.Errorf("%s: output = %q; want it to hold %q", tt.name, output, tt.wantLine)
			}
		}
	})

	t.Run("a worktree outside every hub runs unslotted under its own gate.yaml and the env module beneath its env, and records under its own .lym", func(t *testing.T) {
		// The standalone worktree holds its own gate.yaml, so this step runs unslotted under it.
		worktree := standaloneWorktree(t, true)
		if err := os.WriteFile(configengine.ConfigFile(worktree, "env"), []byte("vars:\n  BUILD_MARK: from-env-module\n  GOFLAGS: -from-env-module\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g := passGate(t, gateRun{cwd: worktree, args: []string{"test", "./pkg"}, env: []string{"BUILD_MARK=inherited", strandEnvEntry, helperCapEnv + "=0"}})
		record := g.standIn(t)
		if record.Slot != "" || record.GoFlags != "-count=1 -trimpath -p=3" || record.Cwd != worktree || record.Strand != "" {
			t.Errorf("tier slot %q, GOFLAGS %q, cwd %q, strand %q; want no slot, the tier's GOFLAGS over the env module's, %q and no strand", record.Slot, record.GoFlags, record.Cwd, record.Strand, worktree)
		}
		if record.BuildMark != "from-env-module" {
			t.Errorf("tier BUILD_MARK %q; want the env module's over the inherited one", record.BuildMark)
		}
		if !strings.Contains(g.stderr.String(), "no hub bound applies") {
			t.Errorf("stderr = %q; want the log that no hub bound applies", g.stderr.String())
		}
		run, _ := runRecordOf(t, g.stdout.String(), 0)
		if run.Worktree != worktree || run.Slug != "" {
			t.Errorf("run record = %+v; want the standalone worktree and no slug", run)
		}
		if _, err := os.Stat(gateslot.RunLogDir(gateslot.WaitDir(worktree))); err != nil {
			t.Errorf("the worktree's own run log directory: %v", err)
		}
	})

	t.Run("a broken env config refuses the call before any tier, naming the config and its way forward", func(t *testing.T) {
		worktree := standaloneWorktree(t, true)
		if err := os.WriteFile(configengine.ConfigFile(worktree, "env"), []byte("vars:\n  BAD-NAME: x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g, code := callGate(t, gateRun{cwd: worktree, args: []string{"test", "./pkg"}, env: []string{strandEnvEntry, helperCapEnv + "=0"}})
		output := g.stdout.String()
		if code != 1 || !strings.Contains(output, "cannot read the env config") || !strings.Contains(output, "vars.BAD-NAME") || !strings.Contains(output, "way forward") {
			t.Errorf("exit code = %d, stdout %q; want 1 and a refusal naming the env config, vars.BAD-NAME and a way forward", code, output)
		}
		if invocations := g.tierArgs(t); len(invocations) != 0 {
			t.Errorf("tier invocations = %q; want none after the refusal", invocations)
		}
	})

	t.Run("a prebuilding tier outside every hub exports its own build path and removes it afterwards", func(t *testing.T) {
		worktree := standaloneWorktree(t, true)
		if err := os.MkdirAll(filepath.Join(worktree, "cmd", "lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		g := passGate(t, gateRun{cwd: worktree, args: []string{"test", "--tier", "3", "./pkg"}, env: []string{helperBuildContentEnv + "=lym build"}})
		records := g.records(t)
		if len(records) != 2 || !records[0].Build || len(records[0].Args) != 9 || records[1].Build {
			t.Fatalf("records = %+v; want one build invocation, then the tier invocation", records)
		}
		bin := records[0].Args[7]
		if records[1].Prebuilt != bin {
			t.Errorf("the tier saw %s = %q; want the build's own -o path %q", gateslot.PrebuiltLymEnv, records[1].Prebuilt, bin)
		}
		if _, err := os.Stat(filepath.Dir(bin)); !os.IsNotExist(err) {
			t.Errorf("the build directory %s survived the gate (stat err=%v); want it removed", filepath.Dir(bin), err)
		}
	})

	// The hub's language is Go, so each tier run prints its started line.
	t.Run("the shared build and each tier start in the directory their dir resolves to, in the hub's worktree and in a plain one", func(t *testing.T) {
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend"})
		prime := h.PrimeWorktree()
		anchor := h.Location.AnchorPath()
		if err := os.MkdirAll(filepath.Join(prime, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		gateConfig := scenarioConfig(t, func(cfg map[string]any) {
			cfg["build"] = map[string]any{"command": "'" + os.Args[0] + "' sharedbuild", "timeout_min": 1}
			tiers := cfg["tiers"].(map[string]any)
			tiers["tier0"].(map[string]any)["shared_build"] = true
			tiers["tier6"].(map[string]any)["dir"] = "."
			tiers["tier2"].(map[string]any)["dir"] = "sub"
		})
		if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), gateConfig, 0o644); err != nil {
			t.Fatal(err)
		}
		cwdsOf := func(g *runningGate) []string {
			var cwds []string
			for _, record := range g.records(t) {
				cwds = append(cwds, record.Cwd)
			}
			return cwds
		}

		g := passGate(t, gateRun{cwd: anchor, args: []string{"test", "--tier", "0", "--tier", "2", "--tier", "6", "./pkg"}})
		if want := []string{anchor, anchor, filepath.Join(prime, "sub"), prime}; !slices.Equal(cwdsOf(g), want) {
			t.Errorf("build, tier0, tier2 and tier6 ran in %q; want the build and tier0, which set no dir, in the anchor, tier2, whose dir is sub, in sub under the worktree root, and tier6, whose dir is ., in the worktree root: %q", cwdsOf(g), want)
		}
		var startedRuns []string
		// The helper process writes the call's stdout and stderr to the one stdout.
		for _, started := range gateslot.ParseStartedLines(g.stdout.String()) {
			startedRuns = append(startedRuns, started.Run)
		}
		if want := []string{"tier0", "tier2", "tier6"}; !slices.Equal(startedRuns, want) {
			t.Errorf("started lines name the runs %q; want one per tier run: %q", startedRuns, want)
		}

		// A plain git worktree of the hub's repository, outside the hub, runs the same tiers under the hub's config.
		// Each tier runs in its dir under the plain worktree's root.
		plain := filepath.Join(t.TempDir(), "plain")
		gitkit.Git(t, prime, "worktree", "add", "-q", "--detach", plain)
		plain, err := filepath.EvalSymlinks(plain)
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range []string{"backend", "sub"} {
			if err := os.MkdirAll(filepath.Join(plain, dir), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		g = passGate(t, gateRun{cwd: plain, args: []string{"test", "--tier", "0", "--tier", "2", "--tier", "6", "./pkg"}})
		plainAnchor := filepath.Join(plain, "backend")
		if want := []string{plainAnchor, plainAnchor, filepath.Join(plain, "sub"), plain}; !slices.Equal(cwdsOf(g), want) {
			t.Errorf("in a plain worktree, build, tier0, tier2 and tier6 ran in %q; want the same dirs under the plain worktree's root: %q", cwdsOf(g), want)
		}

		// A target typed from the worktree root names the same package to a tier that runs below the root.
		// The untracked file keeps the green record of the first call out of this one.
		if err := os.MkdirAll(filepath.Join(anchor, "pkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(anchor, "pkg", "new.txt"), []byte("new\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g = passGate(t, gateRun{cwd: anchor, args: []string{"test", "--tier", "0", "--tier", "6", "./backend/pkg"}})
		if want := [][]string{{"./pkg"}, {"./backend/pkg"}}; !reflect.DeepEqual(g.tierArgs(t), want) {
			t.Errorf("tier0 in backend and tier6 in the root got the targets %q; want %q", g.tierArgs(t), want)
		}
		if want := "gate test: tier0 runs in backend, where ./backend/pkg names nothing, so the paths from the worktree root are read as ./pkg\n"; !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want it to hold %q", g.stdout.String(), want)
		}
	})

	t.Run("a run-detached runner abandons its run when its lease passes or it takes a SIGTERM", func(t *testing.T) {
		f.writeConfig(t, f.defaultConfig)

		// A lease step starts the runner under an hour's lease and expires it once the runner reached the step's phase.
		// A slow start under load therefore cannot spend the lease early.
		runnerEnv := []string{helperLeaseReadEnv + "=50ms", helperSlotPollEnv + "=50ms"}

		// startRunner writes a run directory holding a request for tier0 over ./pkg and a lease of length.
		// It starts the runner over that directory.
		startRunner := func(t *testing.T, length time.Duration, env ...string) (*runningGate, detachRun) {
			t.Helper()
			run := detachRun{dir: t.TempDir()}
			data, err := json.Marshal(detachRequest{Verb: verbTest, Args: []string{"./pkg"}, Cwd: f.prime})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(run.dir, requestFile), data, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := run.writeLease(time.Now().Add(length)); err != nil {
				t.Fatal(err)
			}
			return startGate(t, gateRun{cwd: f.prime, args: []string{"run-detached", run.dir}, env: slices.Concat(runnerEnv, env)}), run
		}
		readExit := func(t *testing.T, run detachRun) detachExit {
			t.Helper()
			data, err := os.ReadFile(filepath.Join(run.dir, exitFile))
			if err != nil {
				t.Fatalf("run %s holds no exit file: %v", run.dir, err)
			}
			var exit detachExit
			if err := json.Unmarshal(data, &exit); err != nil {
				t.Fatalf("%s: %v", exitFile, err)
			}
			return exit
		}

		t.Run("a lease that passes while the tier runs kills it, frees the slot and abandons the run", func(t *testing.T) {
			stepStart := time.Now()
			g, run := startRunner(t, time.Hour, helperHoldEnv+"=1")
			record := g.standIn(t)
			if err := run.expireLease(time.Now()); err != nil {
				t.Fatal(err)
			}
			g.wait(t)
			if exit := readExit(t, run); exit != (detachExit{Code: 1, Abandoned: true}) {
				t.Errorf("exit file = %+v; want code 1, abandoned", exit)
			}
			stderr, err := os.ReadFile(filepath.Join(run.dir, stderrFile))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(stderr), abandonedLine(verbTest)) {
				t.Errorf("stderr file = %q; want the abandoned line", stderr)
			}
			pollkit.WaitFor(t, eventualBound, eventualInterval, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
			f.requireFree(t)
			records, err := gateslot.ReadRunRecords(runLogDirOf(f.hub.Location, true))
			if err != nil {
				t.Fatal(err)
			}
			// The hub also holds the abandoned record of the step that signals a gate.
			if !slices.ContainsFunc(records, func(record gateslot.RunRecord) bool {
				return record.Start.After(stepStart) && record.Abandoned && record.CallID != "" && !record.Build
			}) {
				t.Errorf("run records = %+v; want an abandoned tier record with a call id", records)
			}
		})

		if runtime.GOOS != "windows" {
			t.Run("a SIGTERM to the runner abandons the run and frees the slot", func(t *testing.T) {
				g, run := startRunner(t, time.Hour, helperHoldEnv+"=1")
				record := g.standIn(t)
				if err := g.cmd.Process.Signal(syscall.SIGTERM); err != nil {
					t.Fatal(err)
				}
				g.wait(t)
				if exit := readExit(t, run); exit != (detachExit{Code: 128 + int(syscall.SIGTERM), Abandoned: true}) {
					t.Errorf("exit file = %+v; want 143, abandoned", exit)
				}
				pollkit.WaitFor(t, eventualBound, eventualInterval, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
				f.requireFree(t)
			})
		}
	})

	t.Run("card-verify refuses what names no card and runs a card's line with its output and exit code", func(t *testing.T) {
		// worktree returns a git worktree outside every hub holding a plan of cards, or no plan when cards is empty.
		worktree := func(t *testing.T, cards ...plankit.Card) string {
			t.Helper()
			dir := t.TempDir()
			gitkit.Git(t, dir, "init", "-q")
			if len(cards) > 0 {
				plankit.Write(t, planparser.PlanDir(dir), plankit.Plan{Approved: true, Cards: cards})
			}
			return dir
		}
		// The rows only read the two worktrees, so they share them and run in parallel.
		planned := worktree(t, verifyCard(1, "alpha", "true"), verifyCard(2, "beta", ""), verifyCard(3, "gamma", "echo from-the-line; exit 3"))
		unplanned := worktree(t)

		tests := []struct {
			name      string
			dir       string
			id        string
			wantExit  int
			wantParts []string
		}{
			{
				name:      "an unknown id is refused naming the plan's ids",
				dir:       planned,
				id:        "9",
				wantExit:  1,
				wantParts: []string{"names no card", "1-alpha, 2-beta, 3-gamma", "way forward"},
			},
			{
				name:      "a worktree with no plan is refused naming the task worktree",
				dir:       unplanned,
				id:        "1",
				wantExit:  1,
				wantParts: []string{"holds no plan", "run it from the task worktree whose _lym/plan holds the card"},
			},
			{
				name:      "a card with no verify line passes saying so",
				dir:       planned,
				id:        "2",
				wantParts: []string{"card 2-beta has no **Verify:** line"},
			},
			{
				name:      "a line's output reaches the verb's output with its exit code",
				dir:       planned,
				id:        "3-gamma",
				wantExit:  3,
				wantParts: []string{"from-the-line", "exited 3"},
			},
			{
				name:     "a worktree outside every hub runs the line unslotted and passes",
				dir:      planned,
				id:       "01",
				wantExit: 0,
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var out bytes.Buffer
				if got := clihelp.ExecuteIn(Command(), tt.dir, &out, []string{"card-verify", tt.id}); got != tt.wantExit {
					t.Errorf("card-verify %s exit = %d, output %q; want %d", tt.id, got, out.String(), tt.wantExit)
				}
				for _, part := range tt.wantParts {
					if !strings.Contains(out.String(), part) {
						t.Errorf("card-verify %s output = %q; want it to hold %q", tt.id, out.String(), part)
					}
				}
			})
		}

		t.Run("the verb is annotated for the role audience", func(t *testing.T) {
			t.Parallel()
			if got := cardVerifyCmd(defaultDetachSeams()).Annotations[clihelp.AudienceAnnotation]; got != clihelp.AudienceRole {
				t.Errorf("audience annotation = %q; want %q", got, clihelp.AudienceRole)
			}
		})
	})

	t.Run("the exit codes read from real children that exit, take a signal or never start", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("the commands run a POSIX shell")
		}
		tests := []struct {
			name   string
			script string
			// wantTier is the code of a tier command, which reads a crash signal as 128 plus its number;
			// wantPlain is the code of any other child, which reads every signal as 1.
			wantTier  int
			wantPlain int
		}{
			{"Exited", "exit 7", 7, 7},
			{"Passed", "exit 0", 0, 0},
			{"SegmentationFault", "kill -SEGV $$", 128 + int(syscall.SIGSEGV), 1},
			{"Aborted", "kill -ABRT $$", 128 + int(syscall.SIGABRT), 1},
			{"KilledIsNoCrash", "kill -KILL $$", 1, 1},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				err := execkit.Command("sh", "-c", tt.script).Run()
				if got := gaterun.TierExitCode(err); got != tt.wantTier {
					t.Errorf("TierExitCode(%q) = %d; want %d", tt.script, got, tt.wantTier)
				}
				if got := exitCodeOf(err); got != tt.wantPlain {
					t.Errorf("exitCodeOf(%q) = %d; want %d", tt.script, got, tt.wantPlain)
				}
			})
		}

		t.Run("NeverStarted", func(t *testing.T) {
			t.Parallel()
			err := execkit.Command("/nonexistent/lym-gate-test-shell").Run()
			if got := gaterun.TierExitCode(err); got != 1 {
				t.Errorf("TierExitCode(a command that cannot start) = %d; want 1", got)
			}
			if got := exitCodeOf(err); got != 1 {
				t.Errorf("exitCodeOf(a command that cannot start) = %d; want 1", got)
			}
		})
	})

	// The steps of this one run one after another: each changes the one hub's repository that the next step reads.
	t.Run("the failure report reads the changed files and the lint findings of a real repository", func(t *testing.T) {
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}})
		prime := h.PrimeWorktree()
		pair := h.PairCodeWorktree(hubforge.TemplatePairSlug)

		t.Run("PatternHeadroomLintNamesAnOverviewGrownPastTheHeadroom", func(t *testing.T) {
			from, err := patternlint.BaseAt(prime, prime, "HEAD")
			if err != nil {
				t.Fatal(err)
			}
			base := from.Overview
			head := bytes.Repeat([]byte("x"), len(base)+pattern.HeadroomBytes+500)
			if err := os.WriteFile(filepath.Join(prime, "PATTERN.md"), head, 0o644); err != nil {
				t.Fatal(err)
			}

			got := runLints(prime, prime, []string{gateslot.LintPattern}, "", nil, nil)
			message := fmt.Sprintf("PATTERN.md: overview grew to %d bytes from %d, past the %d-byte headroom line; cut %d bytes", len(head), len(base), pattern.HeadroomBytes, len(head)-max(len(base), pattern.HeadroomBytes))
			want := []failedRun{{
				label: "lint pattern", outcome: "1 finding", wayForward: patternlint.WayForward,
				failures: []runFailure{{lines: []string{message}}},
			}}
			if diff := cmp.Diff(want, got, cmp.AllowUnexported(failedRun{}, runFailure{})); diff != "" {
				t.Errorf("runLints() mismatch (-want +got):\n%s", diff)
			}
		})

		t.Run("TheMergeBaseWithTheParentListsCommittedAndUntrackedFiles", func(t *testing.T) {
			for rel, content := range map[string]string{"committed/c.go": "package committed\n", "untracked/u.go": "package untracked\n"} {
				full := filepath.Join(pair, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			gitkit.Git(t, pair, "add", "committed")
			gitkit.Git(t, pair, "commit", "-q", "-m", "commit one file after the merge base")
			location, err := lymcwd.ResolveWorktree(pair)
			if err != nil {
				t.Fatal(err)
			}

			got := touchedFiles(context.Background(), location, pair, true)
			if diff := cmp.Diff([]string{"committed/c.go", "untracked/u.go"}, got); diff != "" {
				t.Errorf("touchedFiles() mismatch (-want +got):\n%s", diff)
			}
		})

		t.Run("AnUnreadableMergeBaseFallsBackToTheFilesChangedSinceHEAD", func(t *testing.T) {
			// Renaming the parent branch the pair's origin record names leaves the merge base unreadable.
			gitkit.Git(t, prime, "branch", "-m", "main", "main-renamed")
			location, err := lymcwd.ResolveWorktree(pair)
			if err != nil {
				t.Fatal(err)
			}

			got := touchedFiles(context.Background(), location, pair, true)
			if diff := cmp.Diff([]string{"untracked/u.go"}, got); diff != "" {
				t.Errorf("touchedFiles() mismatch (-want +got):\n%s", diff)
			}
		})

		t.Run("TierRuleLintNamesATestThatDoesNotOpenWithRequire", func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(pair, "bare_test.go"), []byte("package p\n\nimport \"testing\"\n\nfunc TestBare(t *testing.T) {}\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			got := runLints(pair, pair, []string{gateslot.LintTiers}, "", nil, nil)
			want := []failedRun{{
				label: "lint tiers", outcome: "1 finding", wayForward: tierlint.WayForward,
				failures: []runFailure{{lines: []string{"bare_test.go: TestBare does not open with tiergate.Require(t, N) naming its tier"}}},
			}}
			if diff := cmp.Diff(want, got, cmp.AllowUnexported(failedRun{}, runFailure{})); diff != "" {
				t.Errorf("runLints() mismatch (-want +got):\n%s", diff)
			}
		})
	})

	t.Run("a tier run that leaves new untracked files in its git worktree fails naming them", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("the tier command is a POSIX shell")
		}
		root := newStrayRepo(t)
		if err := os.WriteFile(filepath.Join(root, "before.txt"), []byte("untracked\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		env := []string{"PATH=" + os.Getenv("PATH")}

		// The steps run one after another: each leaves files in the one repository that the next step's listing starts from,
		// so each names files of its own.
		runs := []struct {
			name    string
			command string
			// wantExit is the tier's exit code.
			wantExit int
			// wantNamed are the files the stray-file line names, in order; nil means no line.
			wantNamed []string
		}{
			{name: "ANewFileFailsAPassingTier", command: "mkdir -p internal/p && touch internal/p/.lock", wantExit: 1, wantNamed: []string{"internal/p/.lock"}},
			{name: "AFailingTierKeepsItsExitCode", command: "touch z.lock a.lock; exit 3", wantExit: 3, wantNamed: []string{"a.lock", "z.lock"}},
			{name: "AFileUntrackedBeforeTheRunIsNotNamed", command: "touch before.txt"},
			{name: "AnIgnoredFileIsNotNamed", command: "touch out.ignored"},
			{name: "AFileTheRunRemovesIsNotNamed", command: "touch gone.lock && rm gone.lock"},
		}
		for _, tt := range runs {
			t.Run(tt.name, func(t *testing.T) {
				var stderr bytes.Buffer

				result := runTier(context.Background(), io.Discard, strayRun(tt.command, root), env, strayRequest(root, &stderr))

				if result.refusal != "" || result.record.ExitCode != tt.wantExit {
					t.Fatalf("runTier() = refusal %q, exit %d; want exit %d and no refusal", result.refusal, result.record.ExitCode, tt.wantExit)
				}
				wantOutcome := "failed"
				if tt.wantExit == 0 {
					wantOutcome = "passed"
				}
				if result.record.Outcome != wantOutcome {
					t.Errorf("runTier() outcome = %q; want %q", result.record.Outcome, wantOutcome)
				}
				if tt.wantNamed == nil {
					if stderr.Len() != 0 || len(result.causes) != 0 {
						t.Errorf("runTier() stderr = %q, causes = %q; want neither", stderr.String(), result.causes)
					}
					return
				}
				wantPrefix := strayLinePrefix(tt.wantNamed...)
				line, oneLine := strings.CutSuffix(stderr.String(), "\n")
				if !oneLine || strings.Contains(line, "\n") || !strings.HasPrefix(line, wantPrefix) || !strings.Contains(line, "; way forward: ") {
					t.Fatalf("runTier() stderr = %q; want one line opening %q with a way forward", stderr.String(), wantPrefix)
				}
				if !slices.Contains(result.causes, line) || !strings.Contains(string(result.log), line+"\n") {
					t.Errorf("runTier() causes = %q, log = %q; want the line in both", result.causes, result.log)
				}
			})
		}

		t.Run("ADirectoryOutsideEveryRepositoryIsNotCheckedAndSaysSo", func(t *testing.T) {
			outside := t.TempDir()
			var stderr bytes.Buffer

			result := runTier(context.Background(), io.Discard, strayRun("touch new.lock", outside), env, strayRequest(outside, &stderr))

			if result.refusal != "" || result.record.ExitCode != 0 || len(result.causes) != 0 {
				t.Errorf("runTier() = refusal %q, exit %d, causes %q; want a pass with no cause",
					result.refusal, result.record.ExitCode, result.causes)
			}
			wantPrefix := "gate test: tier1 is not checked for files it leaves in the worktree " + outside + ", "
			line, oneLine := strings.CutSuffix(stderr.String(), "\n")
			if !oneLine || strings.Contains(line, "\n") || !strings.HasPrefix(line, wantPrefix) || !strings.Contains(line, "; way forward: ") {
				t.Errorf("runTier() stderr = %q; want one line opening %q with a way forward", stderr.String(), wantPrefix)
			}
		})

		t.Run("ARefusedRunNamesNoStrayFile", func(t *testing.T) {
			var stderr bytes.Buffer
			// The first invocation leaves a file; the second starts in a directory that does not exist, which refuses the run.
			run := strayRun("touch r.lock", root, filepath.Join(root, "missing"))

			result := runTier(context.Background(), io.Discard, run, env, strayRequest(root, &stderr))

			if result.refusal == "" {
				t.Fatalf("runTier() refusal = %q; want one for a shell that cannot start", result.refusal)
			}
			if strings.Contains(stderr.String(), "untracked files") || len(result.causes) != 0 {
				t.Errorf("runTier() stderr = %q, causes = %q; want no stray-file line for a refused run", stderr.String(), result.causes)
			}
		})

		t.Run("EveryAttemptIsHeldToTheFirstListing", func(t *testing.T) {
			before, err := gaterun.UntrackedFiles(root)
			if err != nil {
				t.Fatalf("UntrackedFiles() = %v; want the repository listed", err)
			}

			first := runTierChecked(context.Background(), io.Discard, strayRun("touch a1.lock; exit 1", root), env, strayRequest(root, io.Discard), before, true)
			var stderr bytes.Buffer
			second := runTierChecked(context.Background(), io.Discard, strayRun("true", root), env, strayRequest(root, &stderr), before, true)

			if first.record.ExitCode != 1 {
				t.Fatalf("first attempt exit = %d; want 1", first.record.ExitCode)
			}
			if second.record.ExitCode != 1 || !strings.Contains(stderr.String(), `"a1.lock"`) {
				t.Errorf("second attempt = exit %d, stderr %q; want exit 1 naming the file the first attempt left", second.record.ExitCode, stderr.String())
			}
		})

		t.Run("ACopiesRunNamesTheStrayFileOnceAndRecordsItAsFailedRunCause", func(t *testing.T) {
			var stderr bytes.Buffer
			request := strayRequest(root, &stderr)
			request.copiesRun = 2
			run := strayRun("touch c.lock", root)

			result := runTier(context.Background(), io.Discard, run, env, request)

			line, _ := strings.CutSuffix(stderr.String(), "\n")
			if result.record.ExitCode != 1 || len(result.causes) != 1 || result.causes[0] != line || !strings.Contains(line, `"c.lock"`) {
				t.Fatalf("runTier() = exit %d, causes %q, stderr %q; want exit 1 and the stray-file line once", result.record.ExitCode, result.causes, stderr.String())
			}
			exe := &execution{request: request}

			exe.addFailedRuns(run, result, "run.log")

			if len(exe.failed) != 1 || exe.failed[0].label != runLabel(run) || !slices.Equal(exe.failed[0].causes, []string{line}) {
				t.Errorf("addFailedRuns() failed = %+v; want one run labelled %q holding the stray-file line", exe.failed, runLabel(run))
			}
		})

		t.Run("TheGreenAwarePathFailsATierThatLeavesAStrayFile", func(t *testing.T) {
			var out, stderr bytes.Buffer
			exe := &execution{
				ctx:       context.Background(),
				out:       &out,
				request:   strayRequest(root, &stderr),
				env:       env,
				runLogDir: t.TempDir(),
				callID:    "stray",
			}

			end := exe.runGreenAware(strayRun("touch s.lock", root))

			if end.code != 1 || end.halt || !strings.Contains(stderr.String(), `"s.lock"`) {
				t.Fatalf("runGreenAware() = %+v, stderr %q; want exit 1 and no halt, naming s.lock", end, stderr.String())
			}
			if len(exe.failed) != 1 || !slices.ContainsFunc(exe.failed[0].causes, func(cause string) bool { return strings.Contains(cause, `"s.lock"`) }) {
				t.Errorf("runGreenAware() failed = %+v; want one failed run holding the stray-file line", exe.failed)
			}
		})
	})

	t.Run("a tier run hands the packages of a covered caching tier to that tier's command", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("the commands echo a POSIX shell variable")
		}

		moduleDir := writeTierModule(t)
		mixed := "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n" +
			"func TestZero(t *testing.T) {\n\ttiergate.Require(t, 0)\n}\n\nfunc TestOne(t *testing.T) {\n\ttiergate.Require(t, 1)\n}\n"
		if err := os.MkdirAll(filepath.Join(moduleDir, "c"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(moduleDir, "c", "p_test.go"), []byte(mixed), 0o644); err != nil {
			t.Fatal(err)
		}
		env := slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "GOFLAGS=") })
		cachedTier0 := gateslot.Tier{Command: "echo zero {test_targets} {args} $GOFLAGS", Counter: counterGoJSON, TestCache: true}
		uncachedTier0 := cachedTier0
		uncachedTier0.TestCache = false
		argslessTier0 := cachedTier0
		argslessTier0.Command = "echo zero {test_targets} $GOFLAGS"
		unsplit := "narrowed ./a ./b ./c -count=1\nwhole ./a ./b ./c\n"

		tests := []struct {
			name       string
			covered    gateslot.Tier
			targets    []string
			runsLive   bool
			wantOutput string
			wantStderr string
		}{
			{
				name:       "a package with tests of a cached covered tier alone runs under that tier's command and cache flag",
				covered:    cachedTier0,
				targets:    []string{"./a", "./b", "./c"},
				wantOutput: "zero ./b -skip=^tier0$\nnarrowed ./a ./c -count=1\nwhole ./a ./b ./c\n",
			},
			{
				name:       "a covered tier without test_cache runs inside the tier's own command",
				covered:    uncachedTier0,
				targets:    []string{"./a", "./b", "./c"},
				wantOutput: unsplit,
			},
			{
				name:       "a call whose runs must start their tests hands no package to a covered tier",
				covered:    cachedTier0,
				targets:    []string{"./a", "./b", "./c"},
				runsLive:   true,
				wantOutput: unsplit,
			},
			{
				name:       "a covered tier whose command lacks {args} runs inside the tier's own command",
				covered:    argslessTier0,
				targets:    []string{"./a", "./b", "./c"},
				wantOutput: unsplit,
			},
			{
				name:       "an invocation whose packages would all go to a covered tier runs unsplit under the tier's own command",
				covered:    cachedTier0,
				targets:    []string{"./b"},
				wantOutput: "narrowed ./b -count=1\nwhole ./b\n",
				wantStderr: "",
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var output, stderr bytes.Buffer
				counter, err := newCounter(counterGoJSON, &output)
				if err != nil {
					t.Fatal(err)
				}
				run := tierRun{
					number:       1,
					tier:         gateslot.Tier{Command: "echo narrowed {test_targets} $GOFLAGS && echo whole {targets}", Counter: counterGoJSON, Covers: []int{0}},
					invocations:  []invocation{{dir: moduleDir, targets: tt.targets}},
					coveredTiers: map[int]gateslot.Tier{0: tt.covered},
				}
				request := testRequest{goBinary: defaultGoBinary, root: moduleDir, stderr: &stderr, pipeWaitDelay: defaultPipeWaitDelay, runsLive: tt.runsLive}

				end, refusal := runInvocations(context.Background(), run, counter, env, request, gaterun.QuietWatch{}, func(string) {})
				if err := counter.Flush(); err != nil {
					t.Fatal(err)
				}
				if end.exit != 0 || refusal != "" {
					t.Errorf("runInvocations() = exit %d, refusal %q; want exit 0 and no refusal", end.exit, refusal)
				}
				if output.String() != tt.wantOutput {
					t.Errorf("command output = %q; want %q", output.String(), tt.wantOutput)
				}
				if stderr.String() != tt.wantStderr {
					t.Errorf("stderr = %q; want %q", stderr.String(), tt.wantStderr)
				}
			})
		}
	})

	t.Run("BuildWorktree answers whether the worktree as it stands builds", func(t *testing.T) {
		cfg := gateslot.Config{Slots: 1, Build: gateslot.BuildStep{
			Language: "go", Command: "cat source.txt && grep -q \"$WANTED\" source.txt", Env: map[string]string{"WANTED": "builds"}, TimeoutMin: 1,
		}}
		for _, tt := range []struct {
			source  string
			wantErr string
		}{
			{"builds\n", ""},
			{"broken\n", "gate.languages.go.build exited 1"},
		} {
			// The file stays uncommitted on purpose: the worktree is built as it stands.
			plankit.WriteTree(t, f.prime, map[string]string{"source.txt": tt.source})
			var out bytes.Buffer

			err := BuildWorktree(context.Background(), f.hub.Location, cfg, cfg.Build, "test build", &out)

			if (err == nil) != (tt.wantErr == "") || (err != nil && err.Error() != tt.wantErr) {
				t.Errorf("BuildWorktree() over %q = %v; want error %q", tt.source, err, tt.wantErr)
			}
			if out.String() != tt.source {
				t.Errorf("BuildWorktree() over %q wrote %q; want the build's output %q", tt.source, out.String(), tt.source)
			}
		}
	})
}

func TestGateTest_CheckoutRootMovesTheBuildAndTierDirs(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: the gate runs in this process, whose environment sets the stand-in's role and record file.

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend"})
	anchor := h.Location.AnchorPath()
	checkout := t.TempDir()
	for _, dir := range []string{"backend", "sub"} {
		if err := os.MkdirAll(filepath.Join(checkout, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The hub's language is dotnet, which runs the shared build in a checkout
	// and prints neither the `-trimpath` line nor a started line.
	gateConfig := scenarioConfig(t, func(cfg map[string]any) {
		cfg["scoper"] = "dotnet"
		cfg["build"] = map[string]any{"command": "'" + os.Args[0] + "' sharedbuild", "dir": "sub", "timeout_min": 1}
		tiers := cfg["tiers"].(map[string]any)
		tiers["tier0"].(map[string]any)["shared_build"] = true
		tiers["tier2"].(map[string]any)["dir"] = "sub"
	})
	if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), gateConfig, 0o644); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(t.TempDir(), "standin.json")
	t.Setenv(helperEnv, helperRoleStandIn)
	t.Setenv(helperRecordEnv, record)
	t.Setenv(gateslot.InheritEnv, "")
	t.Setenv(enclosingGateEnv, "")
	t.Setenv(agentname.StrandNameEnv, "")

	var out, stderr bytes.Buffer
	code := runTest(lymcwd.WithCwd(context.Background(), anchor), &out, testRequest{
		goBinary: os.Args[0], samplePeriod: defaultSamplePeriod, preTierCeiling: defaultPreTierCeiling, timeoutUnit: time.Minute,
		rerunDelay: defaultRerunDelay, pipeWaitDelay: defaultPipeWaitDelay, stderr: &stderr,
		tiers: []int{0, 2}, targets: []string{"./pkg"}, checkoutRoot: checkout,
	})
	if code != 0 {
		t.Fatalf("runTest() = exit %d, stdout %q, stderr %q; want 0", code, out.String(), stderr.String())
	}
	g := &runningGate{record: record}
	var cwds []string
	for _, entry := range g.records(t) {
		cwds = append(cwds, entry.Cwd)
	}
	want := []string{filepath.Join(checkout, "sub"), filepath.Join(checkout, "backend"), filepath.Join(checkout, "sub")}
	if !slices.Equal(cwds, want) {
		t.Errorf("the build, tier0 and tier2 ran in %q; want the checkout's sub, backend and sub: %q", cwds, want)
	}
	if started := gateslot.ParseStartedLines(stderr.String()); len(started) != 0 {
		t.Errorf("started lines = %+v on a dotnet hub; want none", started)
	}
	if strings.Contains(stderr.String(), "-trimpath makes runtime.Caller") {
		t.Errorf("stderr = %q on a dotnet hub; want no -trimpath line", stderr.String())
	}
}

// acquireAll holds every slot of the scenario hub's two-slot pool until the test releases the returned leases or ends.
func acquireAll(t *testing.T, pool *gateslot.Pool) (first, second *gateslot.Lease) {
	t.Helper()
	acquire := func(site string) *gateslot.Lease {
		lease, err := pool.Acquire(context.Background(), gateslot.Holder{Worktree: "/other/worktree", Site: site})
		if err != nil {
			t.Fatalf("Acquire: %v", err)
		}
		t.Cleanup(func() { _ = lease.Release() })
		return lease
	}
	return acquire("holder one"), acquire("holder two")
}
