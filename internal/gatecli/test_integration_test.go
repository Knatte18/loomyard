// test_integration_test.go drives `lym gate test` over one hubforge hub and a stand-in tier command.
// Each run is a process of its own, so a test can signal the gate it started.
// The tests cover the tier run, slots, signals, timeouts, orphans, the prebuild and the run record.
// It is Tier 2: it builds a real hub and spawns git, the stand-in and a few real go test runs,
// so it needs the integration build tag.

package gatecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

const (
	// helperRoleGate runs `lym gate test` over helperCwdEnv and the process arguments;
	// the stand-in is its go binary unless helperGoEnv is empty.
	helperRoleGate = "gate"
	// helperRoleStandIn records its invocation, then exits with helperExitEnv or, under helperHoldEnv, sleeps until killed.
	// Under helperShortageEnv a tier invocation prints a resource-shortage error and exits 1 instead.
	// Under helperOrphanEnv, the invocation first starts a sleeper child that holds its stdout and exits without waiting.
	// helperOrphanEnv holds helperOrphanTier for a tier invocation or helperOrphanBuild for the shared build.
	// A build invocation writes helperBuildContentEnv to its `-o` file on success and exits with helperBuildExitEnv.
	// Shared build runs it as `sharedbuild`: it holds under helperHoldEnv and prints helperBuildFailureLine when it fails.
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
	helperOrphanEnv        = "GATECLI_TEST_ORPHAN"
	// helperOrphanTier and helperOrphanBuild are the helperOrphanEnv values that name the invocation leaving the orphan.
	helperOrphanTier  = "tier"
	helperOrphanBuild = "build"
	// helperShortageEnv makes a tier invocation print a resource-shortage error and exit 1.
	// The value `once` does so on the first run only, and `always` does so on every run.
	helperShortageEnv = "GATECLI_TEST_SHORTAGE"
	// helperCeilingEnv, helperUnitEnv and helperPipeDelayEnv are durations passed to newCommand in place of its defaults.
	// The helper always passes a shortage-rerun delay of 0.
	helperCeilingEnv   = "GATECLI_TEST_CEILING"
	helperUnitEnv      = "GATECLI_TEST_UNIT"
	helperPipeDelayEnv = "GATECLI_TEST_PIPE_DELAY"
	// helperDelayEnv is how long a tier invocation sleeps, after printing a line, before it exits with its code.
	helperDelayEnv = "GATECLI_TEST_DELAY"
	// helperCapEnv is the keep-warm cap the gate helper's resolver answers: a duration, `0` for a zero cap, or `fallback`.
	// `fallback` answers DefaultAwaitCap with a fallback cause, as the real resolver answers over an unloadable claude.yaml.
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
	// `none` starts nothing, `late` starts it two seconds late, and `error` fails the launch.
	// Any other value, or none, starts it at once.
	helperLaunchEnv = "GATECLI_TEST_LAUNCH"
	// helperRoleRunGate calls RunGate over helperCwdEnv with the gate key as its first argument.
	// The process it runs in carries a strand and helperCapEnv.
	helperRoleRunGate = "rungate"
	// helperRoleEnded exits at once, so a front's launch seam can name the pid of a process that already ended.
	helperRoleEnded = "ended"
	// runnerNeverStartedLine is what the launch mode `none` writes to the run's runner log in place of a runner.
	runnerNeverStartedLine = "gate helper: the runner was never started"
)

func init() {
	helperRoles[helperRoleGate] = runGateHelper
	helperRoles[helperRoleStandIn] = runStandIn
	helperRoles[helperRoleSleeper] = func() int { select {} }
	helperRoles[helperRoleRunGate] = runGateRoleHelper
	helperRoles[helperRoleEnded] = func() int { return 0 }
}

// standInRecord is what the stand-in appends to helperRecordEnv, one line of JSON per invocation.
type standInRecord struct {
	// Args are the stand-in's arguments as the tier command or the prebuild passed them.
	Args []string `json:"args"`
	// Build is set for the `go build` of the prebuild and for the shared build step, which the stand-in also stands for.
	Build   bool   `json:"build"`
	Cwd     string `json:"cwd"`
	GoFlags string `json:"goflags"`
	// BuildMark is the BUILD_MARK variable the stand-in saw, which the scenarios set in the shared build's env.
	BuildMark string `json:"build_mark"`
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
	Grandchild    int    `json:"grandchild"`
}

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
	durations := map[string]time.Duration{helperCeilingEnv: 2 * time.Minute, helperUnitEnv: time.Minute, helperPipeDelayEnv: defaultPipeWaitDelay}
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
	code := clihelp.ExecuteIn(newCommand(goBinary, time.Second, durations[helperCeilingEnv], durations[helperUnitEnv], 0, durations[helperPipeDelayEnv], seams), os.Getenv(helperCwdEnv), os.Stdout, os.Args[1:])
	// The helper stands for `lym`'s main, which removes the process run directory on exit.
	_ = lymtemp.Remove()
	return code
}

// helperSeams returns the front seams the gate helper runs with.
// They are the production values, except that helperLaunch replaces the launcher,
// and the helper's environment replaces the bounds and cap.
// It reports false when a duration in the environment does not parse.
func helperSeams() (detachSeams, bool) {
	seams := defaultDetachSeams()
	seams.launch = helperLaunch
	durationSeams := map[string]*time.Duration{
		helperLockMarginEnv: &seams.lockMargin,
		helperClaimBoundEnv: &seams.claimBound,
		helperGraceEnv:      &seams.grace,
		helperPollEnv:       &seams.pollPeriod,
		helperLeaseReadEnv:  &seams.leaseReadPeriod,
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

// helperLaunch launches the gate helper's runner, detached, over `run-detached <run dir>`.
// Its output goes to the run's runner log.
// Under helperLaunchEnv `none` it writes runnerNeverStartedLine to the runner log and starts nothing;
// it returns the pid of a process that already ended.
// Under helperLaunchEnv `late` it starts the runner two seconds after it returns;
// meanwhile it returns the calling process's pid.
// Under helperLaunchEnv `error` it fails.
func helperLaunch(spawn runnerSpawn) (int, error) {
	switch os.Getenv(helperLaunchEnv) {
	case "error":
		return 0, errors.New("gate helper: the launch failed")
	case "none":
		if err := os.WriteFile(filepath.Join(spawn.runDir, runnerLogFile), []byte(runnerNeverStartedLine+"\n"), 0o644); err != nil {
			return 0, err
		}
		ended := exec.Command(os.Args[0])
		ended.Env = append(os.Environ(), helperEnv+"="+helperRoleEnded)
		if err := ended.Run(); err != nil {
			return 0, err
		}
		return ended.Process.Pid, nil
	case "late":
		go func() {
			time.Sleep(2 * time.Second)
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
	cmd := exec.Command(os.Args[0], "run-detached", spawn.runDir)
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

// runGateRoleHelper calls RunGate over the directory in helperCwdEnv, with the gate key in its first argument.
// The stand-in's tier command runs it.
// The test starts it with a strand name and helperCapEnv, which RunGate never reads.
func runGateRoleHelper() int {
	logger.SetOutput(os.Stderr)
	logger.SetVerbosity(1)
	os.Setenv(helperEnv, helperRoleStandIn)
	code := RunGate(context.Background(), os.Getenv(helperCwdEnv), os.Args[1], os.Stdout, os.Stderr, TierObserver{})
	_ = lymtemp.Remove()
	return code
}

func runStandIn() int {
	cwd, _ := os.Getwd()
	sharedBuild := len(os.Args) > 1 && os.Args[1] == "sharedbuild"
	isBuild := sharedBuild || (len(os.Args) > 1 && os.Args[1] == "build")
	record := standInRecord{Args: os.Args[1:], Build: isBuild, Cwd: cwd, GoFlags: os.Getenv("GOFLAGS"), BuildMark: os.Getenv("BUILD_MARK"), Slot: os.Getenv(gateslot.InheritEnv), Strand: os.Getenv(agentname.StrandNameEnv), Prebuilt: os.Getenv(gateslot.PrebuiltLymEnv), Enclosing: os.Getenv(enclosingGateEnv), Trace: os.Getenv(logger.TraceIDEnv), NodeReuse: os.Getenv("MSBUILDDISABLENODEREUSE"), MSBuildServer: os.Getenv("DOTNET_CLI_USE_MSBUILD_SERVER"), PID: os.Getpid()}
	// A prebuild invocation only records itself and exits with its own code;
	// the hold belongs to the tier's invocation and to the shared build's.
	hold := (!isBuild || sharedBuild) && os.Getenv(helperHoldEnv) != ""
	orphanTarget := os.Getenv(helperOrphanEnv)
	orphan := (!isBuild && orphanTarget == helperOrphanTier) || (sharedBuild && orphanTarget == helperOrphanBuild)
	if hold || orphan {
		sleeper := exec.Command(os.Args[0])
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
	prior, _ := os.ReadFile(os.Getenv(helperRecordEnv))
	priorRecords := bytes.Count(prior, []byte("\n"))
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
	if shortage := os.Getenv(helperShortageEnv); shortage == "always" || shortage == "once" && priorRecords == 0 {
		fmt.Println("fork/exec /usr/bin/git: Resource temporarily unavailable")
		return 1
	}
	if delay, err := time.ParseDuration(os.Getenv(helperDelayEnv)); err == nil {
		fmt.Println("standin ran")
		time.Sleep(delay)
	}
	code, _ := strconv.Atoi(os.Getenv(exitEnv))
	return code
}

// strandEnvEntry is the strand-name entry a gate run is started with, which the gate must not hand to its tier commands.
var strandEnvEntry = agentname.StrandNameEnv + "=gate-test-strand"

// gateRun is one `lym gate test` process to start.
type gateRun struct {
	cwd  string
	args []string
	// env holds extra KEY=VALUE entries for the gate process, and so for its tier commands.
	env []string
	// realGo makes the prebuild and the vet step run the real go command instead of the stand-in.
	realGo bool
}

// runningGate is a started gate process and the files and buffers its run leaves.
type runningGate struct {
	cmd    *exec.Cmd
	stdout bytes.Buffer
	stderr bytes.Buffer
	record string
	// exit is the exit code of a gate a helper has waited for.
	exit int
}

// startGate starts the test binary in the gate role and returns it running.
func startGate(t *testing.T, run gateRun) *runningGate {
	t.Helper()
	holdHeavyTree(t, gateTreeUnits)

	g := &runningGate{record: filepath.Join(t.TempDir(), "standin.json")}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	g.cmd = exec.CommandContext(ctx, os.Args[0], run.args...)
	// The outer environment's slot, enclosing gate or strand, must not make the gate think it is nested or an agent's.
	// Its GOFLAGS is dropped too: a session value differing from the tier's would add an env line to every run.
	g.cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, gateslot.InheritEnv+"=") || strings.HasPrefix(entry, enclosingGateEnv+"=") || strings.HasPrefix(entry, agentname.StrandNameEnv+"=") || strings.HasPrefix(entry, "GOFLAGS=")
	})
	g.cmd.Env = append(g.cmd.Env, helperEnv+"="+helperRoleGate, helperCwdEnv+"="+run.cwd, helperRecordEnv+"="+g.record)
	if !run.realGo {
		g.cmd.Env = append(g.cmd.Env, helperGoEnv+"="+os.Args[0])
	}
	g.cmd.Env = append(g.cmd.Env, run.env...)
	// A child that outlives its gate keeps the output pipe open,
	// and the delay lets Wait return so the test reports that instead of hanging.
	g.cmd.WaitDelay = 5 * time.Second
	g.cmd.Stdout = &g.stdout
	g.cmd.Stderr = &g.stderr
	if err := g.cmd.Start(); err != nil {
		t.Fatalf("start gate: %v", err)
	}
	t.Cleanup(func() { _ = g.cmd.Process.Kill() })
	return g
}

// wait waits for the gate to end and returns its exit code.
func (g *runningGate) wait(t *testing.T) int {
	t.Helper()

	err := g.cmd.Wait()
	if err == nil {
		return 0
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("wait gate: %v", err)
	}
	return exitErr.ExitCode()
}

// stop ends a gate that holds its tier, and waits for it.
// Where the platform has a catchable signal, it sends that, so the gate kills its tier's whole tree.
func (g *runningGate) stop(t *testing.T) {
	t.Helper()

	if runtime.GOOS == "windows" {
		_ = g.cmd.Process.Kill()
	} else if err := g.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	g.wait(t)
}

// records returns every complete record the stand-in has appended so far, in invocation order.
func (g *runningGate) records(t *testing.T) []standInRecord {
	t.Helper()

	data, err := os.ReadFile(g.record)
	if err != nil {
		return nil
	}
	var records []standInRecord
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if !strings.HasSuffix(line, "\n") {
			break
		}
		var record standInRecord
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("stand-in record %q: %v", line, err)
		}
		records = append(records, record)
	}
	return records
}

// tierRecords returns the stand-in's tier invocations so far, in order, leaving out a build.
func (g *runningGate) tierRecords(t *testing.T) []standInRecord {
	t.Helper()

	return slices.DeleteFunc(g.records(t), func(record standInRecord) bool { return record.Build })
}

// standIn waits for the stand-in to record its first tier invocation and returns the record.
func (g *runningGate) standIn(t *testing.T) standInRecord {
	t.Helper()

	var record standInRecord
	eventually(t, "the stand-in's tier record", func() bool {
		if records := g.tierRecords(t); len(records) > 0 {
			record = records[0]
			return true
		}
		return false
	})
	return record
}

// tierArgs returns the arguments of each tier invocation the stand-in recorded, in order.
func (g *runningGate) tierArgs(t *testing.T) [][]string {
	t.Helper()

	var invocations [][]string
	for _, record := range g.tierRecords(t) {
		invocations = append(invocations, record.Args)
	}
	return invocations
}

// eventually polls ok until it holds, failing the test after a generous bound.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()

	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// runGate runs the gate to its end and returns its exit code and stdout.
func runGate(t *testing.T, run gateRun) (int, string) {
	t.Helper()

	g := startGate(t, run)
	code := g.wait(t)
	return code, g.stdout.String()
}

// processGone reports whether pid has ended; a zombie nobody reaped counts as ended.
func processGone(pid int) bool {
	state, ok := tmuxkit.ProcState(pid)
	if !ok {
		return !proc.IsAlive(pid)
	}
	return state == "Z"
}

// summaryLogPath returns the log path the last summary line of tier in output names, a guard group's line apart.
// The gate helper hands the verb's stdout as its error stream, so the summary lines are in stdout.
func summaryLogPath(t *testing.T, output string, tier int) string {
	t.Helper()

	return summaryLogPathOf(t, output, tier, summaryTier)
}

// summaryKind says which summary line of a tier summaryLogPathOf finds.
type summaryKind int

const (
	// summaryTier is a tier's own summary line, a guard group's apart.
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
// It skips a guard group's line.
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

// scenarioConfig returns the gate.yaml the scenario's hub holds, after mutate has changed it.
// tier0 runs the stand-in over targets and args with a GOFLAGS of its own;
// tier1 holds every slot; tier2 holds no placeholder; tier3 prebuilds lym;
// tier5 runs a real go test; tier6 runs the stand-in over targets and args;
// tier7 replaces its shell with the stand-in.
func scenarioConfig(t *testing.T, mutate func(cfg map[string]any)) []byte {
	t.Helper()

	standIn := "'" + os.Args[0] + "'"
	tier := func(command string, extra map[string]any) map[string]any {
		tier := map[string]any{"command": command, "all_targets": "./pkg", "timeout_min": 1, "counter": "go-json"}
		for key, value := range extra {
			tier[key] = value
		}
		return tier
	}
	cfg := map[string]any{
		"slots":  2,
		"scoper": "go",
		"tiers": map[string]any{
			"tier0": tier(standIn+" {targets} {args}", map[string]any{"parallel": 3, "env": map[string]string{"GOFLAGS": "-trimpath -p={parallel}"}}),
			"tier1": tier(standIn+" {targets} {args}", map[string]any{"slots": "all"}),
			"tier2": tier(standIn+" whole", nil),
			"tier3": tier(standIn+" {targets} {args}", map[string]any{"parallel": 3, "prebuilt_lym": true}),
			"tier5": tier("go test -json {targets} {args}", map[string]any{"all_targets": "./..."}),
			"tier6": tier(standIn+" {targets} {args}", nil),
			"tier7": tier("exec "+standIn+" {targets} {args}", nil),
		},
	}
	if mutate != nil {
		mutate(cfg)
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// standaloneWorktree returns a git worktree outside every hub, holding gate.yaml when withConfig is set.
func standaloneWorktree(t *testing.T, withConfig bool) string {
	t.Helper()
	dir := t.TempDir()
	gitkit.Git(t, dir, "init", "-q")
	if withConfig {
		file := configengine.ConfigFile(dir, "gate")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, scenarioConfig(t, func(cfg map[string]any) { cfg["scoper"] = "none" }), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestGoJSONCounter_MarksTheFailureOfAKilledTestBinary(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the test binary ends itself with SIGKILL")
	}

	module := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":    "module example.com/killed\n\ngo 1.21\n",
		"p_test.go": "package p\n\nimport (\n\t\"syscall\"\n\t\"testing\"\n)\n\nfunc TestKilled(t *testing.T) {\n\tsyscall.Kill(syscall.Getpid(), syscall.SIGKILL)\n\tselect {}\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(module, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	counter, err := newCounter(counterGoJSON, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-json", "./...")
	cmd.Dir = module
	cmd.Env = append(os.Environ(), "GOWORK=off")
	cmd.Stdout, cmd.Stderr = counter, counter

	if err := cmd.Run(); err == nil {
		t.Fatal("go test passed; want it to fail on the killed test binary")
	}
	if err := counter.Flush(); err != nil {
		t.Fatal(err)
	}

	failures := counter.Failures()
	if len(failures) != 1 || failures[0].pkg != "example.com/killed" || failures[0].test != "" || !failures[0].killed {
		t.Errorf("Failures() = %+v; want the package example.com/killed alone, marked killed", failures)
	}
}

// scenarioHub is one hubforge hub the scenario rows run `lym gate test` over, with a gate config written into it.
// Every row that runs in a hub builds its own, so rows share no state and run in parallel.
type scenarioHub struct {
	hub *hubforge.Hub
	// configPath is the hub's gate.yaml.
	configPath string
	// defaultConfig is the gate.yaml the hub starts with, which a row that breaks the config rewrites to repair it.
	defaultConfig []byte
	prime         string
	pool          *gateslot.Pool
	waitDir       string
	// greenPath is the green record the hub's gate calls read and write.
	greenPath string
	// buildDir is a directory under the prime for a shared build step to run in.
	buildDir string
	// dirt is a file in the prime that keeps its worktree dirty.
	// The prime starts dirty, so the green record neither carries nor records;
	// a row that tests the carry cleans it first.
	dirt string
}

// newScenarioHub copies a hub anchored at its root and writes the default gate config into it.
// It also writes the dirt file into the prime and creates the build dir.
func newScenarioHub(t *testing.T) *scenarioHub {
	t.Helper()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	f := &scenarioHub{
		hub:           h,
		configPath:    configengine.ConfigFile(h.BoardDir(), "gate"),
		defaultConfig: scenarioConfig(t, nil),
		prime:         h.PrimeWorktree(),
		pool:          hubgeom.GateSlots(h.Location),
		waitDir:       gateslot.WaitDir(h.Location.AnchorPath()),
	}
	f.greenPath = filepath.Join(f.waitDir, greenFileName)
	f.buildDir = filepath.Join(f.prime, "sub")
	f.dirt = filepath.Join(f.prime, "dirt.txt")
	f.writeConfig(t, f.defaultConfig)
	if err := os.WriteFile(f.dirt, []byte("dirt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(f.buildDir, 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

// writeConfig replaces the hub's gate.yaml with data.
func (f *scenarioHub) writeConfig(t *testing.T, data []byte) {
	t.Helper()

	if err := os.WriteFile(f.configPath, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// requireFree fails the test unless every gate slot of the hub ends up free with no wait record left.
func (f *scenarioHub) requireFree(t *testing.T) {
	t.Helper()

	eventually(t, "the slots to be free", func() bool {
		holders, err := f.pool.Holders()
		return err == nil && len(holders) == 0
	})
	if waits, err := gateslot.ReadWaits(f.waitDir); err != nil || len(waits) != 0 {
		t.Errorf("ReadWaits = (%+v, %v); want no wait record left", waits, err)
	}
}

// acquire takes one slot of the hub's pool for site and releases it when the test ends.
func (f *scenarioHub) acquire(t *testing.T, site string) *gateslot.Lease {
	t.Helper()

	lease, err := f.pool.Acquire(context.Background(), gateslot.Holder{Worktree: "/other/worktree", Site: site})
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	return lease
}

// writeModule writes a nested module named name under the prime holding files, and returns its directory.
func (f *scenarioHub) writeModule(t *testing.T, name string, files map[string]string) string {
	t.Helper()

	root := filepath.Join(f.prime, name)
	files["go.mod"] = "module example.com/" + name + "\n\ngo 1.21\n"
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// clean removes the dirt file, so the prime's worktree is clean and the green record carries and records.
func (f *scenarioHub) clean(t *testing.T) {
	t.Helper()

	if err := os.Remove(f.dirt); err != nil {
		t.Fatal(err)
	}
}

// writeEnvFile writes an env module file with content at path, creating its directory.
func (f *scenarioHub) writeEnvFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// wrapComment writes a Go file into the prime whose new comment wraps in the middle of a sentence.
// The comments lint finds that file.
func (f *scenarioHub) wrapComment(t *testing.T) {
	t.Helper()

	wrapped := filepath.Join(f.prime, "wrapped.go")
	if err := os.WriteFile(wrapped, []byte("package hub\n\n// a fresh comment that wraps in the\n// middle of a sentence.\nfunc Fresh() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// withSharedBuild returns a change to a gate config that declares a build step over the stand-in, run in dir.
// It also sets shared_build on tier0 and tier6.
func withSharedBuild(dir string) func(cfg map[string]any) {
	return func(cfg map[string]any) {
		cfg["build"] = map[string]any{"command": "'" + os.Args[0] + "' sharedbuild", "dir": dir, "env": map[string]string{"BUILD_MARK": "1"}, "timeout_min": 1}
		tiers := cfg["tiers"].(map[string]any)
		for _, name := range []string{"tier0", "tier6"} {
			tiers[name].(map[string]any)["shared_build"] = true
		}
	}
}

// buildRecords returns the stand-in records of the build steps the gate g ran, in invocation order.
// It leaves out the tier invocations.
func buildRecords(t *testing.T, g *runningGate) []standInRecord {
	t.Helper()

	return slices.DeleteFunc(g.records(t), func(record standInRecord) bool { return !record.Build })
}

// closingOf returns the last closing line of failed runs in output, or the empty string when output holds none.
func closingOf(output string) string {
	closing := ""
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, gateslot.FailedRunsPrefix) {
			closing = line
		}
	}
	return closing
}

func TestGateTest_Scenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("a second --gate run over the same clean tree carries every tier, taking no slot and running no command", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.clean(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"finalize": map[string]any{"tiers": []int{0, 2}, "scope": "all"}}
		}))

		first := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "finalize"}})
		if code := first.wait(t); code != 0 || !reflect.DeepEqual(first.tierArgs(t), [][]string{{"./pkg"}, {"whole"}}) {
			t.Fatalf("first run = exit %d, tier invocations %q; want exit 0 and both tiers run", code, first.tierArgs(t))
		}

		// Both slots held: a carried tier takes none, so a call that took one would block here.
		firstLease, secondLease := f.acquire(t, "holder one"), f.acquire(t, "holder two")
		second := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "finalize"}})
		if code := second.wait(t); code != 0 || len(second.tierArgs(t)) != 0 {
			t.Fatalf("second run = exit %d, tier invocations %q, stdout %q; want exit 0 and no command run", code, second.tierArgs(t), second.stdout.String())
		}
		for _, tier := range []int{0, 2} {
			if run, _ := runRecordOf(t, second.stdout.String(), tier); !run.Carried || run.ExitCode != 0 || run.Outcome != "passed" || run.GateKey != "finalize" {
				t.Errorf("tier%d run record = %+v; want a carried pass of gate key finalize", tier, run)
			}
			firstLog := summaryLogPath(t, first.stdout.String(), tier)
			if run, _ := runRecordOf(t, second.stdout.String(), tier); !slices.Equal(run.ReusedFrom, []string{firstLog}) {
				t.Errorf("tier%d carried record reused_from = %q; want the first call's run %q", tier, run.ReusedFrom, firstLog)
			}
			if !strings.Contains(second.stdout.String(), "gate test: tier"+strconv.Itoa(tier)+" all carried wait 0.0s discovered 0 passed 0 failed 0 skipped 0") {
				t.Errorf("stdout = %q; want tier%d's summary line marked carried", second.stdout.String(), tier)
			}
		}
		_ = firstLease.Release()
		_ = secondLease.Release()
	})

	t.Run("the billed tier, a manual tier and a key with reuse false run again over the same clean tree, and the key's pass is still recorded", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.clean(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			tiers := cfg["tiers"].(map[string]any)
			delete(tiers["tier3"].(map[string]any), "prebuilt_lym")
			tiers["tier6"].(map[string]any)["manual"] = true
			cfg["gates"] = map[string]any{
				"finalize": map[string]any{"tiers": []int{0, gateslot.BilledTier, 6}, "scope": "all"},
				"fresh":    map[string]any{"tiers": []int{0}, "scope": "all", "reuse": false},
			}
		}))
		gate := func(key string) *runningGate {
			g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", key}})
			if code := g.wait(t); code != 0 {
				t.Fatalf("gate %s = exit %d, stdout %q; want 0", key, code, g.stdout.String())
			}
			return g
		}

		if got, want := gate("finalize").tierArgs(t), [][]string{{"./pkg"}, {"./pkg"}, {"./pkg"}}; !reflect.DeepEqual(got, want) {
			t.Fatalf("first finalize tier invocations = %q; want %q", got, want)
		}
		second := gate("finalize")
		if got, want := second.tierArgs(t), [][]string{{"./pkg"}, {"./pkg"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("second finalize tier invocations = %q; want tier%d and tier6 run again", got, gateslot.BilledTier)
		}
		if run, _ := runRecordOf(t, second.stdout.String(), 0); !run.Carried {
			t.Errorf("second finalize tier0 record = %+v; want it carried", run)
		}

		fresh := gate("fresh")
		if got, want := fresh.tierArgs(t), [][]string{{"./pkg"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("fresh tier invocations = %q; want tier0 run again despite its green entry", got)
		}
		freshLog := summaryLogPath(t, fresh.stdout.String(), 0)
		named := slices.ContainsFunc(readGreen(f.greenPath).Entries, func(entry greenEntry) bool { return entry.Whole && slices.Equal(entry.Runs, []string{freshLog}) })
		if !named {
			t.Errorf("green record entries = %+v; want a whole entry naming the fresh call's run %s", readGreen(f.greenPath).Entries, freshLog)
		}
	})

	t.Run("a --copies run over a clean tree records no green pass", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.clean(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"copied": map[string]any{"tiers": []int{0}, "scope": "all"}}
		}))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "copied", "--copies", "2", "./pkg"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("copies run = exit %d, stdout %q, stderr %q; want exit 0", code, g.stdout.String(), g.stderr.String())
		}
		if _, err := os.Stat(f.greenPath); !os.IsNotExist(err) {
			t.Errorf("green record after a copies run: stat error = %v; want it unwritten, the copies running live", err)
		}
	})

	t.Run("the shared build runs once before the first opted-in tier, in its dir with the slot and its env and none of the call's words, and the tier's clock starts after it", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "6", "./pkg", "--", "-count=1"}, env: []string{"MSBUILDDISABLENODEREUSE=0", "DOTNET_CLI_USE_MSBUILD_SERVER=1"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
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
		if !build.Build || build.ScopeForm != "build" || build.Tier != 0 || build.ExitCode != 0 || !strings.Contains(logPath, "-build-") {
			t.Errorf("build run record = %+v at %s; want a passed build record before tier0 named with -build-", build, logPath)
		}
		if tier0.Start.Before(build.End) {
			t.Errorf("tier0 started at %s, before the build ended at %s; want its timeout_min counted after the build", tier0.Start, build.End)
		}
		f.requireFree(t)
	})

	t.Run("the shared build runs with the env module's variables over the inherited ones and under its own env, and its build-server switches stay lym's", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))
		f.writeEnvFile(t, configengine.ConfigFile(f.hub.BoardDir(), "env"), "vars:\n  BUILD_MARK: from-env-module\n  GOFLAGS: -from-env-module\n  MSBUILDDISABLENODEREUSE: \"0\"\n")

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "./pkg"}, env: []string{"GOFLAGS=-inherited"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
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
	})

	t.Run("inside a hub the env module loads the hub file with this machine's file winning name by name", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeEnvFile(t, configengine.ConfigFile(f.hub.BoardDir(), "env"), "vars:\n  BUILD_MARK: from-hub-file\n")
		hubOnly := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "./pkg"}})
		if code := hubOnly.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, hubOnly.stdout.String())
		}
		if got := hubOnly.standIn(t).BuildMark; got != "from-hub-file" {
			t.Errorf("tier BUILD_MARK with only the hub file = %q; want from-hub-file", got)
		}

		f.writeEnvFile(t, configengine.MachineFile(f.hub.BoardDir(), "env"), "vars:\n  BUILD_MARK: from-machine-file\n")
		withMachine := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "./pkg"}})
		if code := withMachine.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, withMachine.stdout.String())
		}
		if got := withMachine.standIn(t).BuildMark; got != "from-machine-file" {
			t.Errorf("tier BUILD_MARK with the machine file = %q; want from-machine-file", got)
		}
	})

	t.Run("a failing build blocks every opted-in tier, names the build first in the closing line and still runs a tier that did not opt in", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "2", "--tier", "6", "./pkg"}, env: []string{helperBuildExitEnv + "=3"}})
		if code := g.wait(t); code != 3 {
			t.Errorf("exit code = %d, stdout %q; want the build's 3", code, g.stdout.String())
		}
		if got, want := g.tierArgs(t), [][]string{{"whole"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("tier invocations = %q; want tier2 alone, since it does not opt into the build", got)
		}
		output := g.stdout.String()
		buildLog := summaryLogPathOf(t, output, 0, summaryBuild)
		for _, tier := range []string{"tier0", "tier6"} {
			if want := "gate test: " + tier + " did not run, since the build failed; see " + buildLog; !strings.Contains(output, want+"\n") {
				t.Errorf("stdout = %q; want the line %q", output, want)
			}
			for _, line := range strings.Split(output, "\n") {
				if strings.HasPrefix(line, "gate test: "+tier+" ") && strings.Contains(line, " discovered ") {
					t.Errorf("stdout holds the summary line %q; want none for a blocked %s", line, tier)
				}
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
		want := "gate test: failed runs: build (exit 3), tier0 (blocked by the build), tier6 (blocked by the build); the exit code is build's"
		if !strings.Contains(output, want+"\n") {
			t.Errorf("stdout = %q; want the closing line %q", output, want)
		}
		wantReport := "build (exit 3), log " + buildLog + ":\n  its output:\n    " + helperBuildFailureLine + "\n"
		report, closing := strings.Index(output, failureReportHeader), strings.Index(output, want)
		if at := strings.Index(output, wantReport); report < 0 || at < report || closing < at {
			t.Errorf("stdout = %q; want the failure report listing %q between its header and the closing line", output, wantReport)
		}
		f.requireFree(t)
	})

	t.Run("a build that outlives its timeout_min is killed with the build timeout line and exits 1", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "./pkg"}, env: []string{helperHoldEnv + "=1", helperUnitEnv + "=1s"}})
		code := g.wait(t)
		// tierRecords leaves out a build, so the held sleeper is read from the build's own record.
		for _, record := range buildRecords(t, g) {
			t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
		}
		if tier, ok := gateslot.FindTierTimeout(g.stdout.String()); code != 1 || !ok || tier != "build" {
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

	t.Run("a build whose dir is missing is refused naming the dir and the way forward, and runs no tier command", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("missing")))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "2", "./pkg"}})
		code := g.wait(t)
		var envelope struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		// The notice that tier2's command runs whole precedes the envelope, which is the last line.
		stdoutLines := strings.Split(strings.TrimSpace(g.stdout.String()), "\n")
		if err := json.Unmarshal([]byte(stdoutLines[len(stdoutLines)-1]), &envelope); err != nil {
			t.Fatalf("stdout %q does not end in a JSON envelope: %v", g.stdout.String(), err)
		}
		missing := filepath.Join(f.prime, "missing")
		if code != 1 || envelope.OK || !strings.Contains(envelope.Error, "could not start the shell for the build in "+missing) || !strings.Contains(envelope.Error, "make build.dir an existing directory and put the platform shell on PATH, then re-run the same command") {
			t.Errorf("gate = exit %d, %+v; want exit 1 and the refusal naming %s and the way forward", code, envelope, missing)
		}
		if len(g.records(t)) != 0 {
			t.Errorf("stand-in records = %+v; want no tier command, tier2 included", g.records(t))
		}
		f.requireFree(t)
	})

	t.Run("a second --all run over the same clean tree carries both opted-in tiers and runs no build", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.clean(t)
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))

		first := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--all", "--tier", "0", "--tier", "6"}})
		if code := first.wait(t); code != 0 || len(buildRecords(t, first)) != 1 {
			t.Fatalf("first run = exit %d, builds %+v; want exit 0 and the one build", code, buildRecords(t, first))
		}
		second := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--all", "--tier", "0", "--tier", "6"}})
		if code := second.wait(t); code != 0 || len(second.records(t)) != 0 || strings.Contains(second.stdout.String(), "build before") {
			t.Errorf("second run = exit %d, stand-in records %+v, stdout %q; want both tiers carried and no build", code, second.records(t), second.stdout.String())
		}
	})

	t.Run("--guards plans a group per tier of the guard tests' files, a repeat carries both groups, and a plain run of their packages runs them", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.clean(t)
		for rel, content := range map[string]string{
			"guardtiers/go.mod":            "module example.com/guardtiers\n\ngo 1.21\n",
			"guardtiers/pkg/pkg.go":        "package pkg\n",
			"guardtiers/g/g.go":            "package g\n",
			"guardtiers/g/g_test.go":       "package g\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardZero(t *testing.T) {}\n",
			"guardtiers/h/h.go":            "package h\n",
			"guardtiers/h/h_tier1_test.go": "//go:build tier1\n\npackage h\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardOne(t *testing.T) {}\n",
		} {
			full := filepath.Join(f.prime, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		gitkit.Git(t, f.prime, "add", "guardtiers")
		gitkit.Git(t, f.prime, "commit", "-q", "-m", "add the guard tiers module")

		module := filepath.Join(f.prime, "guardtiers")
		run := func(args ...string) *runningGate {
			g := startGate(t, gateRun{cwd: t.TempDir(), args: append([]string{"test", "-C", module}, args...)})
			if code := g.wait(t); code != 0 {
				t.Fatalf("gate %q = exit %d, stdout %q; want 0", args, code, g.stdout.String())
			}
			return g
		}

		both := run("--guards", "./pkg")
		wantBoth := [][]string{{"./pkg"}, {"./g", "-run", "^(TestGuardZero)$"}, {"./h", "-run", "^(TestGuardOne)$"}}
		if got := both.tierArgs(t); !reflect.DeepEqual(got, wantBoth) {
			t.Errorf("first call tier invocations = %q; want the listed tier, then one guard group per tier: %q", got, wantBoth)
		}

		repeat := run("--guards", "./pkg")
		if got := repeat.tierArgs(t); len(got) != 0 || strings.Count(repeat.stdout.String(), " carried ") != 3 {
			t.Errorf("repeat tier invocations = %q, stdout %q; want the listed tier and both guard groups carried", got, repeat.stdout.String())
		}

		packages := run("./g", "./h")
		if got, want := packages.tierArgs(t), [][]string{{"./g", "./h"}}; !reflect.DeepEqual(got, want) {
			t.Errorf("plain run tier invocations = %q; want %q, since a guard entry never covers an empty-args request", got, want)
		}
	})

	t.Run("a dirty worktree carries nothing and writes nothing", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		for attempt := 1; attempt <= 2; attempt++ {
			g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--all"}})
			if code := g.wait(t); code != 0 || !reflect.DeepEqual(g.tierArgs(t), [][]string{{"./pkg"}}) {
				t.Errorf("run %d on the dirty prime = exit %d, tier invocations %q; want the tier to run", attempt, code, g.tierArgs(t))
			}
		}
		if _, err := os.Stat(f.greenPath); !os.IsNotExist(err) {
			t.Errorf("green record after dirty runs: stat error = %v; want it unwritten", err)
		}
	})

	t.Run("a free slot runs the tier under its env, exits with its code and records the run", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg", "--", "-run", "X"}, env: []string{helperExitEnv + "=7", strandEnvEntry, helperCapEnv + "=0", logger.TraceIDEnv + "=0123456789abcdef", "MSBUILDDISABLENODEREUSE=0", "DOTNET_CLI_USE_MSBUILD_SERVER=1"}})
		if code := g.wait(t); code != 7 {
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

	t.Run("a test_cache tier's command gets its own cache key flag, and the cache-off flag when the run must start its tests", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			tiers := cfg["tiers"].(map[string]any)
			delete(tiers["tier3"].(map[string]any), "prebuilt_lym")
			for _, name := range []string{"tier0", "tier3", "tier6", "tier7"} {
				tier := tiers[name].(map[string]any)
				tier["test_cache"] = true
				tier["env"] = map[string]string{"GOFLAGS": "-trimpath"}
			}
			tiers["tier7"].(map[string]any)["manual"] = true
			cfg["gates"] = map[string]any{
				"copied": map[string]any{"tiers": []int{6}, "scope": "all"},
				"fresh":  map[string]any{"tiers": []int{6}, "scope": "all", "reuse": false},
			}
		}))
		guarded := f.writeModule(t, "guarded", map[string]string{
			"pkg/pkg.go":  "package pkg\n",
			"g/g.go":      "package g\n",
			"g/g_test.go": "package g\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardZero(t *testing.T) {}\n",
		})
		gitkit.Git(t, f.prime, "add", "guarded")
		gitkit.Git(t, f.prime, "commit", "-q", "-m", "add the guarded module")

		live := "-count=1 -trimpath"
		for _, tc := range []struct {
			flags []string
			want  []string
		}{
			{[]string{"--tier", "6"}, []string{"-skip=^tier6$ -trimpath"}},
			{[]string{"--tier", "6", "--no-carry"}, []string{live}},
			{[]string{"--gate", "copied", "--copies", "2"}, []string{live, live}},
			{[]string{"--gate", "fresh"}, []string{live}},
			{[]string{"--tier", "7"}, []string{live}},
			{[]string{"--tier", strconv.Itoa(gateslot.BilledTier)}, []string{live}},
			// The second run is tier0's guard step.
			{[]string{"-C", guarded, "--tier", "6", "--guards", "--no-carry"}, []string{live, live}},
		} {
			g := startGate(t, gateRun{cwd: f.prime, args: slices.Concat([]string{"test"}, tc.flags, []string{"./pkg"})})
			if code := g.wait(t); code != 0 {
				t.Fatalf("gate %q = exit %d, stdout %q, stderr %q; want 0", tc.flags, code, g.stdout.String(), g.stderr.String())
			}
			var got []string
			for _, record := range g.tierRecords(t) {
				got = append(got, record.GoFlags)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("gate %q tier GOFLAGS = %q; want %q", tc.flags, got, tc.want)
			}
		}
	})

	t.Run("a tier's own env overrides the MSBuild variables the gate sets", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["tiers"].(map[string]any)["tier6"].(map[string]any)["env"] = map[string]string{"MSBUILDDISABLENODEREUSE": "0", "ENV_LINE_MARK": "tier"}
		}))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "./pkg"}, env: []string{"ENV_LINE_MARK=session"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
		if record := g.standIn(t); record.NodeReuse != "0" || record.MSBuildServer != "0" {
			t.Errorf("tier environment MSBUILDDISABLENODEREUSE = %q, DOTNET_CLI_USE_MSBUILD_SERVER = %q; want the tier's 0 and the gate's 0", record.NodeReuse, record.MSBuildServer)
		}
		// The gate's own session environment holds a value of the mark that the tier's env overrides.
		const envLineOpening = "gate test: tier6 runs with env values that differ from this session's environment: "
		_, log := runRecordOf(t, g.stdout.String(), 6)
		// The gate helper hands the verb's stderr lines to its stdout.
		for name, text := range map[string]string{"gate output": g.stdout.String(), "tier log": log} {
			if !strings.Contains(text, envLineOpening) || !strings.Contains(text, "ENV_LINE_MARK=tier") || strings.Contains(text, "ENV_LINE_MARK=session") {
				t.Errorf("%s = %q; want the env line naming ENV_LINE_MARK=tier and not the session's value", name, text)
			}
		}
		f.requireFree(t)

		equal := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "./pkg"}, env: []string{"ENV_LINE_MARK=tier"}})
		if code := equal.wait(t); code != 0 {
			t.Fatalf("exit code with an equal session value = %d, stdout %q; want 0", code, equal.stdout.String())
		}
		if strings.Contains(equal.stdout.String(), "ENV_LINE_MARK") {
			t.Errorf("gate output with an equal session value = %q; want no env line naming ENV_LINE_MARK", equal.stdout.String())
		}
		f.requireFree(t)
	})

	t.Run("a tier that fails once on a resource shortage is rerun and ends passed with the rerun announced", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "./pkg"}, env: []string{helperShortageEnv + "=once"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0 after the rerun", code, g.stdout.String())
		}
		if got := len(g.tierRecords(t)); got != 2 {
			t.Errorf("tier invocations = %d; want the run and its one rerun", got)
		}
		if !strings.Contains(g.stdout.String(), "gate test: tier6 failed on a resource shortage") {
			t.Errorf("stdout = %q; want the rerun announced", g.stdout.String())
		}
		f.requireFree(t)
	})

	t.Run("a tier that fails on a resource shortage twice keeps its exit code and is named a resource shortage in the closing line", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "./pkg"}, env: []string{helperShortageEnv + "=always"}})
		if code := g.wait(t); code != 1 {
			t.Fatalf("exit code = %d, stdout %q; want the run's own 1", code, g.stdout.String())
		}
		if got := len(g.tierRecords(t)); got != 2 {
			t.Errorf("tier invocations = %d; want the run and one rerun, no more", got)
		}
		closing := ""
		for _, line := range strings.Split(g.stdout.String(), "\n") {
			if strings.HasPrefix(line, gateslot.FailedRunsPrefix) {
				closing = line
			}
		}
		if !strings.Contains(closing, "tier6 (exit 1, a resource shortage") {
			t.Errorf("closing line = %q; want it to name tier6 as a resource shortage", closing)
		}
		f.requireFree(t)
	})

	t.Run("status names each held slot's number, worktree, site, tier and start, the slot count and the drain", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.acquire(t, "holder one")
		lease, err := f.pool.AcquireSlots(context.Background(), gateslot.Holder{Worktree: "/tiered/worktree", Site: "lym gate test tier1", Tier: "tier1"}, 1)
		if err != nil {
			t.Fatalf("AcquireSlots: %v", err)
		}
		t.Cleanup(func() { _ = lease.Release() })

		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), f.prime, &out, []string{"status"})
		var envelope struct {
			OK       bool `json:"ok"`
			InHub    bool `json:"in_hub"`
			Slots    int  `json:"slots"`
			Draining bool `json:"draining"`
			Held     []struct {
				Slot     int       `json:"slot"`
				Worktree string    `json:"worktree"`
				Site     string    `json:"site"`
				Tier     string    `json:"tier"`
				PID      int       `json:"pid"`
				Started  time.Time `json:"started"`
			} `json:"held"`
		}
		if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
			t.Fatalf("status output %q is not a JSON envelope: %v", out.String(), err)
		}
		if code != 0 || !envelope.OK || !envelope.InHub || envelope.Slots != 2 || envelope.Draining || len(envelope.Held) != 2 {
			t.Fatalf("status = exit %d, %+v; want exit 0, ok, in_hub, 2 slots, no drain and both holders", code, envelope)
		}
		first, second := envelope.Held[0], envelope.Held[1]
		if first.Slot != 1 || first.Worktree != "/other/worktree" || first.Site != "holder one" || first.Tier != "" || first.PID != os.Getpid() || first.Started.IsZero() {
			t.Errorf("status held[0] = %+v; want slot 1 held by holder one with no tier, this pid and a start", first)
		}
		if second.Slot != 2 || second.Worktree != "/tiered/worktree" || second.Site != "lym gate test tier1" || second.Tier != "tier1" || second.Started.Before(first.Started) {
			t.Errorf("status held[1] = %+v; want slot 2 held by the tier1 run, started no earlier than slot 1", second)
		}
	})

	t.Run("status reports draining true while a multi-slot acquire holds the drain lock", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		if err := os.MkdirAll(f.pool.Dir, 0o755); err != nil {
			t.Fatal(err)
		}
		drain, acquired, err := lock.TryAcquireWriteLock(filepath.Join(f.pool.Dir, "drain.lock"))
		if err != nil || !acquired {
			t.Fatalf("TryAcquireWriteLock(drain) = (%v, %v); want the drain held", acquired, err)
		}
		t.Cleanup(func() { _ = drain.Release() })

		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), f.prime, &out, []string{"status"})
		var envelope struct {
			OK       bool `json:"ok"`
			Draining bool `json:"draining"`
		}
		if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
			t.Fatalf("status output %q is not a JSON envelope: %v", out.String(), err)
		}
		if code != 0 || !envelope.OK || !envelope.Draining {
			t.Errorf("status = exit %d, %+v; want exit 0, ok and draining true", code, envelope)
		}
	})

	t.Run("status outside every hub answers in_hub false", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), t.TempDir(), &out, []string{"status"})
		var envelope struct {
			OK    bool  `json:"ok"`
			InHub *bool `json:"in_hub"`
			Held  []any `json:"held"`
		}
		if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
			t.Fatalf("status output %q is not a JSON envelope: %v", out.String(), err)
		}
		if code != 0 || !envelope.OK || envelope.InHub == nil || *envelope.InHub || len(envelope.Held) != 0 {
			t.Errorf("status = exit %d, %q; want exit 0, ok, in_hub false and nothing held", code, out.String())
		}
	})

	t.Run("--wait blocks until a slot frees", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		first, second := f.acquire(t, "holder one"), f.acquire(t, "holder two")
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--wait", "./pkg"}})
		eventually(t, "the gate's wait record", func() bool {
			waits, err := gateslot.ReadWaits(f.waitDir)
			return err == nil && len(waits) == 1
		})
		ended := make(chan error, 1)
		go func() { ended <- g.cmd.Wait() }()
		select {
		case err := <-ended:
			t.Fatalf("gate ended with %v while every slot was held; want it to keep waiting", err)
		case <-time.After(500 * time.Millisecond):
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
		t.Parallel()
		f := newScenarioHub(t)
		held := f.acquire(t, "holder")
		// A call with no strand takes no cap: one that took the 50ms cap would have answered SlotBusyExit by now.
		waiting := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "1", "./pkg"}, env: []string{helperCapEnv + "=50ms"}})
		ended := make(chan error, 1)
		go func() { ended <- waiting.cmd.Wait() }()
		select {
		case err := <-ended:
			t.Fatalf("gate ended with %v, stdout %q, while one of two slots was held; want it to keep waiting for every slot", err, waiting.stdout.String())
		case <-time.After(500 * time.Millisecond):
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

	t.Run("an inherited held slot runs without acquiring", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		holder := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./held"}, env: []string{helperHoldEnv + "=1"}})
		held := holder.standIn(t)
		holders, err := f.pool.Holders()
		if err != nil || len(holders) != 1 || holders[0].Worktree != f.prime || holders[0].Tier != "tier0" || holders[0].Site != "lym gate test tier0 ./held" {
			t.Errorf("Holders = (%+v, %v); want the holding gate's worktree, tier and site", holders, err)
		}

		nested := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./nested"}, env: []string{gateslot.InheritEnv + "=" + held.Slot, strandEnvEntry}})
		if code := nested.wait(t); code != 0 {
			t.Errorf("nested exit code = %d, stdout %q; want 0 inside the held slot", code, nested.stdout.String())
		}
		nestedRecord := nested.standIn(t)
		if nestedRecord.Slot != held.Slot {
			t.Errorf("nested %s = %q; want the held slot %q", gateslot.InheritEnv, nestedRecord.Slot, held.Slot)
		}
		if nestedRecord.Strand != "" {
			t.Errorf("nested tier environment %s = %q; want it dropped", agentname.StrandNameEnv, nestedRecord.Strand)
		}
		if !strings.Contains(nested.stderr.String(), "CPU watchdog started") {
			t.Errorf("nested stderr = %q; want the watchdog's start log, an inherited slot being no enclosing run", nested.stderr.String())
		}

		// The gate is a child of this process, so a value naming this process names a live ancestor of the gate.
		enclosed := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./enclosed"}, env: []string{gateslot.InheritEnv + "=" + held.Slot, enclosingGateEnv + "=" + strconv.Itoa(os.Getpid())}})
		if code := enclosed.wait(t); code != 0 {
			t.Errorf("enclosed exit code = %d, stdout %q; want 0 inside the held slot", code, enclosed.stdout.String())
		}
		if stderr := enclosed.stderr.String(); !strings.Contains(stderr, "enclosing lym gate test") || strings.Contains(stderr, "CPU watchdog started") {
			t.Errorf("enclosed stderr = %q; want the enclosing-run reason and no watchdog start", stderr)
		}

		holder.stop(t)
		_ = (&os.Process{Pid: held.Grandchild}).Kill()
	})

	t.Run("-C names a worktree from a cwd outside the hub and the slot is taken", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "-C", f.prime, "./pkg"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d; want 0", code)
		}
		record := g.standIn(t)
		if record.Cwd != f.prime || !slices.Equal(record.Args, []string{"./pkg"}) || filepath.Dir(record.Slot) != f.pool.Dir {
			t.Errorf("tier cwd %q, args %q, slot %q; want %q running ./pkg inside a slot of %s", record.Cwd, record.Args, record.Slot, f.prime, f.pool.Dir)
		}
	})

	t.Run("-C names a nested module directory inside a hub worktree and the slot is taken", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		nestedModule := filepath.Join(f.prime, "nested")
		if err := os.MkdirAll(nestedModule, 0o755); err != nil {
			t.Fatal(err)
		}
		g := startGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "-C", nestedModule, "./..."}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d; want 0", code)
		}
		record := g.standIn(t)
		if record.Cwd != nestedModule || filepath.Dir(record.Slot) != f.pool.Dir {
			t.Errorf("tier cwd %q, slot %q; want %s inside a slot of %s", record.Cwd, record.Slot, nestedModule, f.pool.Dir)
		}
	})

	t.Run("a real go test tier in the nested module passes with nothing discovered", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		nestedModule := filepath.Join(f.prime, "nested")
		if err := os.MkdirAll(nestedModule, 0o755); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"go.mod":         "module example.com/nested\n\ngo 1.21\n",
			"nested.go":      "package nested\n\nfunc Add(a, b int) int { return a + b }\n",
			"nested_test.go": "package nested\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n",
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(nestedModule, name), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		code, stdout := runGate(t, gateRun{cwd: t.TempDir(), realGo: true, args: []string{"test", "--tier", "5", "-C", nestedModule, "./..."}})
		if code != 0 || !strings.Contains(stdout, "ok") {
			t.Errorf("real go test tier = exit %d, %q; want 0 and go's ok line", code, stdout)
		}
		if run, _ := runRecordOf(t, stdout, 5); run.Discovered != 0 || run.Outcome != "passed" {
			t.Errorf("run record = %+v; want a pass with nothing discovered", run)
		}
		f.requireFree(t)
	})

	t.Run("a real go test tier whose command lacks its tag fails on a package holding a test file under it", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		module := f.writeModule(t, "emptytier", map[string]string{
			"p/p.go":           "package p\n",
			"p/main_test.go":   "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(m.Run()) }\n",
			"p/tagged_test.go": "//go:build tier5\n\npackage p\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) {}\n",
		})
		code, stdout := runGate(t, gateRun{cwd: t.TempDir(), realGo: true, args: []string{"test", "--tier", "5", "-C", module, "./..."}})
		if code != 1 {
			t.Errorf("exit code = %d, stdout %q; want 1", code, stdout)
		}
		for _, want := range []string{"tier5", "example.com/emptytier/p", "lym config gate"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout %q lacks %q", stdout, want)
			}
		}
		run, log := runRecordOf(t, stdout, 5)
		if run.Outcome != "failed" || run.ExitCode != 1 || !strings.Contains(log, "example.com/emptytier/p") {
			t.Errorf("run record = %+v, log %q; want a failure whose log names the package", run, log)
		}
		f.requireFree(t)
	})

	t.Run("a real go test tier's failed test and broken package are both in the failure report, with file:line, values, the log and the touched files", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		module := f.writeModule(t, "report", map[string]string{
			"p/p.go":                "package p\n",
			"p/p_test.go":           "package p\n\nimport \"testing\"\n\nfunc TestFails(t *testing.T) {\n\tt.Errorf(\"got %d; want %d\", 1, 2)\n}\n",
			"broken/broken.go":      "package broken\n\nvar x = undefinedThing\n",
			"broken/broken_test.go": "package broken\n\nimport \"testing\"\n\nfunc TestBuilds(t *testing.T) {}\n",
		})
		code, stdout := runGate(t, gateRun{cwd: t.TempDir(), realGo: true, args: []string{"test", "--tier", "5", "-C", module, "./..."}})
		if code != 1 {
			t.Errorf("exit code = %d, stdout %q; want 1", code, stdout)
		}
		logPath := summaryLogPath(t, stdout, 5)
		for _, want := range []string{
			failureReportHeader,
			"tier5 (exit 1), log " + logPath + ":",
			"  example.com/report/p TestFails:",
			"    report/p/p_test.go:6: got 1; want 2",
			"  example.com/report/broken, failed outside any test:",
			"undefined: undefinedThing",
			"gate test: the change touches ",
			"report/p/p_test.go",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout %q lacks %q", stdout, want)
			}
		}
		if report, closing := strings.Index(stdout, failureReportHeader), strings.Index(stdout, gateslot.FailedRunsPrefix); report < 0 || closing < report {
			t.Errorf("stdout %q; want the failure report before the closing line", stdout)
		}
		f.requireFree(t)
	})

	t.Run("a gate key's lint step runs after its tiers and fails the call with its findings in the report", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"linted": map[string]any{"tiers": []int{6}, "scope": "all", "lints": []string{"comments"}}}
		}))
		f.wrapComment(t)

		code, stdout := runGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "linted"}})
		if code != 1 {
			t.Errorf("exit code = %d, stdout %q; want 1 from the lint step", code, stdout)
		}
		for _, want := range []string{
			"lint comments (1 finding); way forward: " + lintWayForward[gateslot.LintComments] + ":",
			"  wrapped.go:3: wrapped break: // a fresh comment that wraps in the",
			gateslot.FailedRunsPrefix + "lint comments (1 finding); the exit code is lint comments's",
		} {
			if !strings.Contains(stdout, want) {
				t.Errorf("stdout %q lacks %q", stdout, want)
			}
		}
		f.requireFree(t)
	})

	t.Run("a failing lint after a failing tier keeps the tier's exit code and is named last in the closing line", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"linted": map[string]any{"tiers": []int{6}, "scope": "all", "lints": []string{"comments"}}}
		}))
		f.wrapComment(t)

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "linted"}, env: []string{helperExitEnv + "=7"}})
		if code := g.wait(t); code != 7 {
			t.Errorf("exit code = %d, stdout %q; want the failing tier's 7", code, g.stdout.String())
		}
		want := "gate test: failed runs: tier6 (exit 7), lint comments (1 finding); the exit code is tier6's"
		if !strings.Contains(g.stdout.String(), want+"\n") {
			t.Errorf("stdout = %q; want the closing line %q", g.stdout.String(), want)
		}
		f.requireFree(t)
	})

	// A stand-in exiting 134 with no test event is a tier whose test runner crashed on SIGABRT, as a shell reports one.
	crashEnv := []string{helperExitEnv + "=134"}

	t.Run("a tier that crashes its test runner twice closes the call with the runner crash line", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "./pkg"}, env: crashEnv})
		if code := g.wait(t); code != 134 {
			t.Fatalf("exit code = %d, stdout %q; want the crash's 134", code, g.stdout.String())
		}
		if got := len(g.tierRecords(t)); got != 2 {
			t.Errorf("tier invocations = %d; want the run and one rerun", got)
		}
		runs, found := gateslot.FindRunnerCrash(g.stdout.String())
		if !found || runs != "tier6 (exit 134, SIGABRT)" {
			t.Errorf("runner crash line runs = %q, %v; want tier6 (exit 134, SIGABRT)", runs, found)
		}
		f.requireFree(t)
	})

	t.Run("a crash beside a run that judged the code closes the call without the runner crash line", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name  string
			setup func(t *testing.T, f *scenarioHub) (gate string, env []string)
			want  []string
		}{
			{
				name: "a failing tier",
				setup: func(t *testing.T, f *scenarioHub) (string, []string) {
					f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
						cfg["tiers"].(map[string]any)["tier7"] = map[string]any{"command": "exit 1", "all_targets": "./pkg", "timeout_min": 1, "counter": "go-json"}
						cfg["gates"] = map[string]any{"mixed": map[string]any{"tiers": []int{6, 7}, "scope": "all"}}
					}))
					return "mixed", crashEnv
				},
				want: []string{"tier6 (exit 134, a runner crash, SIGABRT", "tier7 (exit 1)"},
			},
			{
				name: "a lint finding",
				setup: func(t *testing.T, f *scenarioHub) (string, []string) {
					f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
						cfg["gates"] = map[string]any{"linted": map[string]any{"tiers": []int{6}, "scope": "all", "lints": []string{"comments"}}}
					}))
					f.wrapComment(t)
					return "linted", crashEnv
				},
				want: []string{"tier6 (exit 134, a runner crash, SIGABRT", "lint comments (1 finding)"},
			},
			{
				name: "a tier blocked by the build",
				setup: func(t *testing.T, f *scenarioHub) (string, []string) {
					f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
						withSharedBuild(f.buildDir)(cfg)
						cfg["gates"] = map[string]any{"built": map[string]any{"tiers": []int{0, 2}, "scope": "all"}}
					}))
					return "built", append(slices.Clone(crashEnv), helperBuildExitEnv+"=3")
				},
				want: []string{"build (exit 3)", "tier0 (blocked by the build)", "tier2 (exit 134, a runner crash, SIGABRT"},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newScenarioHub(t)
				gate, env := tt.setup(t, f)

				g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", gate}, env: env})
				g.wait(t)

				if runs, found := gateslot.FindRunnerCrash(g.stdout.String()); found {
					t.Errorf("stdout = %q; want no runner crash line, which a run that judged the code rules out, got runs %q", g.stdout.String(), runs)
				}
				closing := closingOf(g.stdout.String())
				for _, want := range tt.want {
					if !strings.Contains(closing, want) {
						t.Errorf("closing line = %q; want it to name %q", closing, want)
					}
				}
				f.requireFree(t)
			})
		}
	})

	t.Run("a halted call prints its failure report before the closing line and runs no lint", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		if err := os.MkdirAll(filepath.Join(f.prime, "cmd", "lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["gates"] = map[string]any{"halting": map[string]any{"tiers": []int{0, 3}, "scope": "all", "lints": []string{"comments"}}}
		}))
		f.wrapComment(t)

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "halting"}, env: []string{helperExitEnv + "=7", helperBuildExitEnv + "=1"}})
		if code := g.wait(t); code != 1 {
			t.Errorf("exit code = %d, stdout %q; want the refusal's 1", code, g.stdout.String())
		}
		stdout := g.stdout.String()
		closing := gateslot.FailedRunsPrefix + "tier0 (exit 7); the exit code is tier0's; the call stopped there, so later runs did not run"
		report, end := strings.Index(stdout, failureReportHeader), strings.Index(stdout, closing)
		if report < 0 || end < report {
			t.Errorf("stdout = %q; want the failure report before the closing line %q", stdout, closing)
		}
		if !strings.Contains(stdout, "tier0 (exit 7), log ") {
			t.Errorf("stdout = %q; want tier0 in the failure report", stdout)
		}
		if strings.Contains(stdout, "lint comments") {
			t.Errorf("stdout = %q; want no lint run after the call halted", stdout)
		}
		f.requireFree(t)
	})

	if runtime.GOOS == "linux" {
		t.Run("a test binary that keeps cores busy past busy_quit_sec is quit with its stacks printed", func(t *testing.T) {
			t.Parallel()
			f := newScenarioHub(t)
			spinModule := f.writeModule(t, "spin", map[string]string{
				"spin_test.go": "package spin\n\nimport (\n\t\"sync/atomic\"\n\t\"testing\"\n)\n\nvar sink atomic.Uint64\n\nfunc spinForever() {\n\tfor {\n\t\tsink.Add(1)\n\t}\n}\n\nfunc TestSpin(t *testing.T) {\n\tfor i := 0; i < 4; i++ {\n\t\tgo spinForever()\n\t}\n\tspinForever()\n}\n",
			})
			f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) { cfg["busy_quit_sec"] = 1 }))

			g := startGate(t, gateRun{cwd: t.TempDir(), realGo: true, args: []string{"test", "--tier", "5", "-C", spinModule, "./..."}})
			code := g.wait(t)

			stdout := g.stdout.String()
			if code == 0 || !strings.Contains(stdout, "SIGQUIT: quit") || !strings.Contains(stdout, "goroutine ") {
				t.Errorf("spin run = exit %d, stdout %q; want a non-zero exit and the Go runtime's SIGQUIT stacks", code, stdout)
			}
			// The watchdog's own quit line, not the tier's timeout, proves what ended the run.
			if window, ok := gateslot.FindWatchdogQuit(stdout); !ok || window != "1s" {
				t.Errorf("FindWatchdogQuit(stdout) = %q, %v; want the run's own 1s window, which the template's 120s cannot produce", window, ok)
			}
			f.requireFree(t)
		})
	}

	t.Run("a two-tier call runs both tiers in turn", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "6", "--tier", "0", "./pkg"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
		if got := g.tierArgs(t); !reflect.DeepEqual(got, [][]string{{"./pkg"}, {"./pkg"}}) {
			t.Errorf("tier invocations = %q; want one per tier", got)
		}
		if strings.Contains(g.stdout.String(), "failed runs") {
			t.Errorf("stdout = %q; want no closing line of failed runs when every tier passed", g.stdout.String())
		}
		var callIDs []string
		for _, tier := range []int{0, 6} {
			run, _ := runRecordOf(t, g.stdout.String(), tier)
			if !slices.Equal(run.TierList, []int{0, 6}) {
				t.Errorf("tier%d run record tier list = %v; want [0 6]", tier, run.TierList)
			}
			if run.Abandoned {
				t.Errorf("tier%d run record is abandoned; want a finished call", tier)
			}
			callIDs = append(callIDs, run.CallID)
		}
		if callIDs[0] == "" || callIDs[0] != callIDs[1] {
			t.Errorf("tier call ids = %q; want one non-empty id shared by both records", callIDs)
		}
	})

	t.Run("a failing tier stops no later tier and the call exits with the first failure's code", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["tiers"].(map[string]any)["tier6"].(map[string]any)["command"] = "exit 9"
		}))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "6", "./pkg"}, env: []string{helperExitEnv + "=7"}})
		if code := g.wait(t); code != 7 {
			t.Errorf("exit code = %d, stdout %q; want the first failing tier's 7", code, g.stdout.String())
		}
		if run, _ := runRecordOf(t, g.stdout.String(), 6); run.ExitCode != 9 || run.Outcome != "failed" {
			t.Errorf("tier6 run record = %+v; want tier6 run after tier0 failed, failing with its own 9", run)
		}
		want := "gate test: failed runs: tier0 (exit 7), tier6 (exit 9); the exit code is tier0's"
		if !strings.Contains(g.stdout.String(), want+"\n") {
			t.Errorf("stdout = %q; want the closing line %q", g.stdout.String(), want)
		}
		f.requireFree(t)
	})

	t.Run("--stop-on-fail ends the call at the first failing tier and names the tier it skipped", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["tiers"].(map[string]any)["tier6"].(map[string]any)["command"] = "exit 9"
		}))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--stop-on-fail", "--tier", "0", "--tier", "6", "./pkg"}, env: []string{helperExitEnv + "=7"}})
		if code := g.wait(t); code != 7 {
			t.Errorf("exit code = %d, stdout %q; want tier0's 7", code, g.stdout.String())
		}
		for _, want := range []string{
			"gate test: --stop-on-fail ended the call after tier0 failed, so tier6 did not run\n",
			"gate test: failed runs: tier0 (exit 7); the exit code is tier0's\n",
		} {
			if !strings.Contains(g.stdout.String(), want) {
				t.Errorf("stdout = %q; want the line %q", g.stdout.String(), want)
			}
		}
		if strings.Contains(g.stdout.String(), "gate test: tier6 ") {
			t.Errorf("stdout = %q; want no tier6 summary line, since tier6 never ran", g.stdout.String())
		}
		f.requireFree(t)
	})

	t.Run("--stop-on-fail ends the call at a tier the build blocked and names the build as the failure", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			withSharedBuild(f.buildDir)(cfg)
			cfg["gates"] = map[string]any{"built": map[string]any{"tiers": []int{0, 2}, "scope": "all"}}
		}))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--stop-on-fail", "--gate", "built"}, env: []string{helperBuildExitEnv + "=3"}})
		g.wait(t)
		if want := "gate test: --stop-on-fail ended the call after build failed, so tier2 did not run\n"; !strings.Contains(g.stdout.String(), want) {
			t.Errorf("stdout = %q; want the line %q", g.stdout.String(), want)
		}
		if strings.Contains(g.stdout.String(), "gate test: tier2 ") {
			t.Errorf("stdout = %q; want no tier2 summary line, since tier2 never ran", g.stdout.String())
		}
		f.requireFree(t)
	})

	t.Run("--stop-on-fail does not stop the call at a tier that crashed its test runner twice", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["tiers"].(map[string]any)["tier7"] = map[string]any{"command": "exit 1", "all_targets": "./pkg", "timeout_min": 1, "counter": "go-json"}
			cfg["gates"] = map[string]any{"mixed": map[string]any{"tiers": []int{6, 7}, "scope": "all"}}
		}))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--stop-on-fail", "--gate", "mixed"}, env: crashEnv})
		g.wait(t)
		if strings.Contains(g.stdout.String(), "--stop-on-fail ended the call") {
			t.Errorf("stdout = %q; want no stop, since a crashed runner judged no code", g.stdout.String())
		}
		closing := closingOf(g.stdout.String())
		for _, want := range []string{"tier6 (exit 134, a runner crash, SIGABRT", "tier7 (exit 1)"} {
			if !strings.Contains(closing, want) {
				t.Errorf("closing line = %q; want it to name %q", closing, want)
			}
		}
		f.requireFree(t)
	})

	t.Run("a refusal after a failed tier ends the call with the closing line and the refusal's code", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		if err := os.MkdirAll(filepath.Join(f.prime, "cmd", "lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "--tier", "3", "./pkg"}, env: []string{helperExitEnv + "=7", helperBuildExitEnv + "=1"}})
		if code := g.wait(t); code != 1 {
			t.Errorf("exit code = %d, stdout %q; want the refusal's 1", code, g.stdout.String())
		}
		want := "gate test: failed runs: tier0 (exit 7); the exit code is tier0's; the call stopped there, so later runs did not run"
		if !strings.Contains(g.stdout.String(), want+"\n") {
			t.Errorf("stdout = %q; want the closing line %q", g.stdout.String(), want)
		}
		f.requireFree(t)
	})

	t.Run("a tier that outlives timeout_min is killed with the timeout line", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}, env: []string{helperHoldEnv + "=1", helperUnitEnv + "=1s"}})
		code := g.wait(t)
		record := g.standIn(t)
		t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
		if tier, ok := gateslot.FindTierTimeout(g.stdout.String()); code != 1 || !ok || tier != "tier0" {
			t.Errorf("gate = exit %d, FindTierTimeout = (%q, %v), stdout %q; want exit 1 and the tier0 timeout line", code, tier, ok, g.stdout.String())
		}
		eventually(t, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
		run, log := runRecordOf(t, g.stdout.String(), 0)
		if !run.TimedOut || run.ExitCode != 1 || !strings.Contains(log, "tier timeout") {
			t.Errorf("run record = %+v, log %q; want a timed-out run with the timeout line in its log", run, log)
		}
		f.requireFree(t)
	})

	t.Run("a tier whose shell exits while an orphan holds its output ends with the shell's code and kills the orphan", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name        string
			shellExit   int
			wantOutcome string
		}{
			{"FailingExit", 134, "failed"},
			{"ZeroExit", 0, "passed"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newScenarioHub(t)
				g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}, env: []string{helperOrphanEnv + "=" + helperOrphanTier, helperExitEnv + "=" + strconv.Itoa(tt.shellExit), helperPipeDelayEnv + "=100ms"}})
				code := g.wait(t)
				record := g.standIn(t)
				t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
				if code != tt.shellExit {
					t.Errorf("exit code = %d, stdout %q; want the shell's %d", code, g.stdout.String(), tt.shellExit)
				}
				eventually(t, "the orphan holding the tier's output to end", func() bool { return processGone(record.Grandchild) })
				if run, _ := runRecordOf(t, g.stdout.String(), 0); run.ExitCode != tt.shellExit || run.Outcome != tt.wantOutcome || run.TimedOut {
					t.Errorf("run record = %+v; want a %s run with the shell's exit code %d and no timeout", run, tt.wantOutcome, tt.shellExit)
				}
				f.requireFree(t)
			})
		}
	})

	t.Run("a shared build whose shell exits while an orphan holds its output ends with the shell's code and kills the orphan", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, withSharedBuild("sub")))

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "0", "./pkg"}, env: []string{helperOrphanEnv + "=" + helperOrphanBuild, helperBuildExitEnv + "=1", helperPipeDelayEnv + "=100ms"}})
		code := g.wait(t)
		builds := buildRecords(t, g)
		if len(builds) != 1 {
			t.Fatalf("build invocations = %+v; want the build once", builds)
		}
		orphan := builds[0].Grandchild
		t.Cleanup(func() { _ = (&os.Process{Pid: orphan}).Kill() })
		if code != 1 {
			t.Errorf("exit code = %d, stdout %q; want the build's 1", code, g.stdout.String())
		}
		eventually(t, "the orphan holding the build's output to end", func() bool { return processGone(orphan) })
		if build, _ := buildRunRecordOf(t, g.stdout.String(), 0); build.ExitCode != 1 || build.Outcome != "failed" || build.TimedOut {
			t.Errorf("build run record = %+v; want a failed run with the build's exit code 1 and no timeout", build)
		}
		f.requireFree(t)
	})

	if runtime.GOOS != "windows" {
		t.Run("a catchable signal kills the tier's whole group and frees the slot", func(t *testing.T) {
			t.Parallel()
			f := newScenarioHub(t)
			g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./held"}, env: []string{helperHoldEnv + "=1"}})
			record := g.standIn(t)
			if err := g.cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if code := g.wait(t); code != 128+int(syscall.SIGTERM) {
				t.Errorf("exit code = %d; want 128 plus SIGTERM", code)
			}
			eventually(t, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
			if run, _ := runRecordOf(t, g.stdout.String(), 0); !run.Abandoned {
				t.Errorf("run record of the signalled tier = %+v; want it marked abandoned", run)
			}
			f.requireFree(t)
		})
	}

	if runtime.GOOS == "linux" {
		t.Run("a SIGKILL of the gate ends the tier's command", func(t *testing.T) {
			t.Parallel()
			f := newScenarioHub(t)
			// Only the shell the gate started carries the parent-death signal,
			// so the tier's command is the one `exec` replaces it with.
			g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "7", "./held"}, env: []string{helperHoldEnv + "=1"}})
			record := g.standIn(t)
			t.Cleanup(func() { _ = (&os.Process{Pid: record.Grandchild}).Kill() })
			if err := g.cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			g.wait(t)
			eventually(t, "the tier's command to end with its killed parent", func() bool { return processGone(record.PID) })
			f.requireFree(t)
		})
	}

	stale := gateslot.PrebuiltLymEnv + "=/stale/lym"
	t.Run("an untagged tier builds nothing and strips an inherited prebuilt variable", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "./pkg"}, env: []string{stale}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d; want 0", code)
		}
		records := g.records(t)
		if len(records) != 1 || records[0].Build || records[0].Prebuilt != "" {
			t.Errorf("records = %+v; want the tier invocation alone, with no %s", records, gateslot.PrebuiltLymEnv)
		}
	})

	t.Run("a prebuilding tier in a root without cmd/lym builds nothing and strips an inherited prebuilt variable", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "3", "./pkg"}, env: []string{stale}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d; want 0", code)
		}
		records := g.records(t)
		if len(records) != 1 || records[0].Build || records[0].Prebuilt != "" {
			t.Errorf("records = %+v; want the tier invocation alone, with no %s", records, gateslot.PrebuiltLymEnv)
		}
	})

	t.Run("a prebuilding tier builds lym once, exports it from the store under its content's name and removes the build", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		if err := os.MkdirAll(filepath.Join(f.prime, "cmd", "lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		// buildAndExport runs one prebuilding gate whose stand-in build writes content.
		// It returns the build path and the path the tier saw.
		buildAndExport := func(t *testing.T, content string) (bin, exported string) {
			t.Helper()
			g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--tier", "3", "./pkg"}, env: []string{helperBuildContentEnv + "=" + content}})
			if code := g.wait(t); code != 0 {
				t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
			}
			records := g.records(t)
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
		// so its run directory is a sibling of this process's, as the temp package's beside-the-parent rule places it.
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

	t.Run("a tier runs with the env module's variables beneath its own env", func(t *testing.T) {
		t.Parallel()
		worktree := standaloneWorktree(t, true)
		envFile := configengine.ConfigFile(worktree, "env")
		if err := os.WriteFile(envFile, []byte("vars:\n  BUILD_MARK: from-env-module\n  GOFLAGS: -from-env-module\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g := startGate(t, gateRun{cwd: worktree, args: []string{"test", "./pkg"}, env: []string{strandEnvEntry, helperCapEnv + "=0", "BUILD_MARK=inherited"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
		record := g.standIn(t)
		if record.BuildMark != "from-env-module" || record.GoFlags != "-count=1 -trimpath -p=3" {
			t.Errorf("tier BUILD_MARK %q, GOFLAGS %q; want the env module's BUILD_MARK over the inherited one and the tier's own GOFLAGS over the env module's", record.BuildMark, record.GoFlags)
		}
	})
	t.Run("a broken env config refuses the call before any tier, naming the config and its way forward", func(t *testing.T) {
		t.Parallel()
		worktree := standaloneWorktree(t, true)
		if err := os.WriteFile(configengine.ConfigFile(worktree, "env"), []byte("vars:\n  BAD-NAME: x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g := startGate(t, gateRun{cwd: worktree, args: []string{"test", "./pkg"}, env: []string{strandEnvEntry, helperCapEnv + "=0"}})
		code, output := g.wait(t), g.stdout.String()
		if code != 1 || !strings.Contains(output, "cannot read the env config") || !strings.Contains(output, "vars.BAD-NAME") || !strings.Contains(output, "way forward") {
			t.Errorf("exit code = %d, stdout %q; want 1 and a refusal naming the env config, vars.BAD-NAME and a way forward", code, output)
		}
		if invocations := g.tierArgs(t); len(invocations) != 0 {
			t.Errorf("tier invocations = %q; want none after the refusal", invocations)
		}
	})
	t.Run("a worktree outside every hub runs unslotted under its own gate.yaml and records under its own .lym", func(t *testing.T) {
		t.Parallel()
		worktree := standaloneWorktree(t, true)
		g := startGate(t, gateRun{cwd: worktree, args: []string{"test", "./pkg"}, env: []string{strandEnvEntry, helperCapEnv + "=0"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
		record := g.standIn(t)
		if record.Slot != "" || record.GoFlags != "-count=1 -trimpath -p=3" || record.Cwd != worktree || record.Strand != "" {
			t.Errorf("tier slot %q, GOFLAGS %q, cwd %q, strand %q; want no slot, the tier's GOFLAGS, %q and no strand", record.Slot, record.GoFlags, record.Cwd, record.Strand, worktree)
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

	t.Run("a prebuilding tier outside every hub exports its own build path and removes it afterwards", func(t *testing.T) {
		t.Parallel()
		worktree := standaloneWorktree(t, true)
		if err := os.MkdirAll(filepath.Join(worktree, "cmd", "lym"), 0o755); err != nil {
			t.Fatal(err)
		}
		g := startGate(t, gateRun{cwd: worktree, args: []string{"test", "--tier", "3", "./pkg"}, env: []string{helperBuildContentEnv + "=lym build"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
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

	t.Run("a prebuilding tier whose targeted package's tests do not use the lym binary builds nothing", func(t *testing.T) {
		t.Parallel()
		worktree := standaloneWorktree(t, true)
		quiet := filepath.Join(worktree, "quiet")
		for _, dir := range []string{filepath.Join(worktree, "cmd", "lym"), quiet} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(quiet, "quiet_test.go"), []byte("package quiet\n\nimport \"testing\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		g := startGate(t, gateRun{cwd: worktree, args: []string{"test", "--tier", "3", "./quiet"}, env: []string{helperBuildContentEnv + "=lym build"}})
		if code := g.wait(t); code != 0 {
			t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
		records := g.records(t)
		if len(records) != 1 || records[0].Build || records[0].Prebuilt != "" {
			t.Errorf("records = %+v; want the tier invocation alone, with no build and no %s", records, gateslot.PrebuiltLymEnv)
		}
	})

	// Each row breaks its own hub in its setup and repairs it in the returned restore.
	// The restore runs before requireFree reads the slots.
	refusals := []struct {
		name string
		// args defaults to `test ./pkg`.
		args  []string
		setup func(t *testing.T, f *scenarioHub) (restore func())
		env   []string
		// wantError lists text the refusal must hold, given the row's hub.
		wantError func(f *scenarioHub) []string
		// wantConfigRefusal is whether the call closes its stderr with the config refusal line.
		// It does so for a gate config that is present but does not load.
		wantConfigRefusal bool
	}{
		{
			name: "an absent gate.yaml names lym fabric reconcile",
			setup: func(t *testing.T, f *scenarioHub) func() {
				if err := os.Remove(f.configPath); err != nil {
					t.Fatal(err)
				}
				return func() { f.writeConfig(t, f.defaultConfig) }
			},
			wantError: func(*scenarioHub) []string {
				return []string{`way forward: run "lym fabric reconcile", then re-run the same command; a session lym refuses the verb from reports status: FAILED and the orch runs it`}
			},
		},
		{
			name: "a gate.yaml value below 1 names lym config gate",
			setup: func(t *testing.T, f *scenarioHub) func() {
				f.writeConfig(t, []byte("slots: 0\n"))
				return func() { f.writeConfig(t, f.defaultConfig) }
			},
			wantError:         func(*scenarioHub) []string { return []string{`fix it with "lym config gate" from the prime`} },
			wantConfigRefusal: true,
		},
		{
			name: "a machine tier_parallel below 1 names both files and both ways forward",
			setup: func(t *testing.T, f *scenarioHub) func() {
				machinePath := configengine.MachineFile(f.hub.BoardDir(), "gate")
				if err := os.MkdirAll(filepath.Dir(machinePath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(machinePath, []byte("tier_parallel:\n  tier0: 0\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				return func() {
					if err := os.Remove(machinePath); err != nil {
						t.Fatal(err)
					}
				}
			},
			wantError: func(f *scenarioHub) []string {
				return []string{
					configengine.ConfigFile(f.hub.BoardDir(), "gate"),
					configengine.MachineFile(f.hub.BoardDir(), "gate"),
					"lym config gate --layer machine",
					"by removing",
					"take the step it names, then re-run the same command",
					"a session that is not the prime takes none of these steps; it reports status: FAILED and the orch runs them",
				}
			},
			wantConfigRefusal: true,
		},
		{
			name: "a hub with no tier names lym config gate",
			setup: func(t *testing.T, f *scenarioHub) func() {
				f.writeConfig(t, []byte("slots: 2\n"))
				return func() { f.writeConfig(t, f.defaultConfig) }
			},
			wantError: func(*scenarioHub) []string {
				return []string{"declares no tier0", `"lym config gate"`, "reports status: FAILED"}
			},
		},
		{
			name:      "an undeclared tier names lym config gate",
			args:      []string{"test", "--tier", "9", "./pkg"},
			setup:     func(t *testing.T, f *scenarioHub) func() { return func() {} },
			wantError: func(*scenarioHub) []string { return []string{"declares no tier9", `"lym config gate"`} },
		},
		{
			name:  "words after -- for a tier without {args} name lym config gate",
			args:  []string{"test", "--tier", "2", "./pkg", "--", "-v"},
			setup: func(t *testing.T, f *scenarioHub) func() { return func() {} },
			wantError: func(*scenarioHub) []string {
				return []string{"command of tier2 holds no {args}", `"lym config gate"`, "reports status: FAILED"}
			},
		},
		{
			name: "a tier whose dir does not exist is a refusal naming the dir",
			setup: func(t *testing.T, f *scenarioHub) func() {
				f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
					cfg["tiers"].(map[string]any)["tier0"].(map[string]any)["dir"] = "absent"
				}))
				return func() { f.writeConfig(t, f.defaultConfig) }
			},
			wantError: func(f *scenarioHub) []string {
				return []string{"could not start the shell for tier0", filepath.Join(f.prime, "absent")}
			},
		},
		{
			name:  "work before the first tier outliving the ceiling names the re-run",
			setup: func(t *testing.T, f *scenarioHub) func() { return func() {} },
			env:   []string{helperCeilingEnv + "=1ns"},
			wantError: func(*scenarioHub) []string {
				return []string{"outlived its 1ns ceiling", "run the same command again"}
			},
		},
		{
			name: "a slot directory that cannot be created is a re-run refusal",
			setup: func(t *testing.T, f *scenarioHub) func() {
				aside := f.pool.Dir + ".aside"
				if err := os.MkdirAll(f.pool.Dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(f.pool.Dir, aside); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(f.pool.Dir, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				return func() {
					if err := os.Remove(f.pool.Dir); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(aside, f.pool.Dir); err != nil {
						t.Fatal(err)
					}
				}
			},
			wantError: func(*scenarioHub) []string { return []string{"cannot acquire a gate slot"} },
		},
	}
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newScenarioHub(t)
			restore := tc.setup(t, f)
			args := tc.args
			if args == nil {
				args = []string{"test", "./pkg"}
			}
			g := startGate(t, gateRun{cwd: f.prime, args: args, env: tc.env})
			code := g.wait(t)
			restore()

			var envelope struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			// The gate helper hands the verb's stdout as its error stream,
			// so a refusal on a gate config that does not load puts its config refusal line before the envelope.
			outputLines := strings.Split(strings.TrimSpace(g.stdout.String()), "\n")
			if err := json.Unmarshal([]byte(outputLines[len(outputLines)-1]), &envelope); err != nil {
				t.Fatalf("stdout %q does not end in a JSON envelope: %v", g.stdout.String(), err)
			}
			if code != 1 || envelope.OK {
				t.Errorf("gate = exit %d, %+v; want exit 1 and ok false", code, envelope)
			}
			for _, want := range tc.wantError(f) {
				if !strings.Contains(envelope.Error, want) {
					t.Errorf("gate error = %q; want it to hold %q", envelope.Error, want)
				}
			}
			if _, refused := gateslot.FindConfigRefusal(g.stdout.String()); refused != tc.wantConfigRefusal {
				t.Errorf("config refusal line in stdout %q = %t; want %t", g.stdout.String(), refused, tc.wantConfigRefusal)
			}
			if _, err := os.Stat(g.record); err == nil {
				t.Error("the stand-in ran although the gate refused")
			}
			f.requireFree(t)
		})
	}

	t.Run("a --gate call in a hub that declares no tier passes with nothing to run", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, []byte("slots: 2\n"))
		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "finalize"}})
		if code, out := g.wait(t), g.stdout.String(); code != 0 || !strings.Contains(out, `the hub declares no tier, so --gate "finalize" runs no tier, only its lints`) {
			t.Errorf("gate = exit %d, stdout %q; want exit 0 and the line naming the hub's missing tiers", code, out)
		}
		if _, err := os.Stat(g.record); err == nil {
			t.Error("the stand-in ran although the hub declares no tier")
		}
	})

	t.Run("a --gate call in a hub that declares no tier still runs the key's lints and fails on a finding", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		f.writeConfig(t, scenarioConfig(t, func(cfg map[string]any) {
			cfg["tiers"] = map[string]any{}
			cfg["gates"] = map[string]any{"linted": map[string]any{"tiers": []int{0}, "scope": "all", "lints": []string{"comments"}}}
		}))
		f.wrapComment(t)

		g := startGate(t, gateRun{cwd: f.prime, args: []string{"test", "--gate", "linted"}})
		code, out := g.wait(t), g.stdout.String()
		if code != 1 {
			t.Errorf("gate = exit %d, stdout %q; want exit 1 from the lint step", code, out)
		}
		for _, want := range []string{
			"  wrapped.go:3: wrapped break: // a fresh comment that wraps in the",
			gateslot.FailedRunsPrefix + "lint comments (1 finding); the exit code is lint comments's",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("stdout %q lacks %q", out, want)
			}
		}
		if _, err := os.Stat(g.record); err == nil {
			t.Error("the stand-in ran although the hub declares no tier")
		}
	})

	t.Run("a worktree outside every hub with no gate.yaml names lym config gate", func(t *testing.T) {
		t.Parallel()
		g := startGate(t, gateRun{cwd: standaloneWorktree(t, false), args: []string{"test", "./pkg"}})
		code := g.wait(t)
		if code != 1 || !strings.Contains(g.stdout.String(), `lym config gate`) {
			t.Errorf("gate = exit %d, stdout %q; want exit 1 and a refusal naming lym config gate", code, g.stdout.String())
		}
		if _, refused := gateslot.FindConfigRefusal(g.stdout.String()); refused {
			t.Errorf("stdout %q holds a config refusal line; want none for a worktree with no gate.yaml", g.stdout.String())
		}
	})

	t.Run("a directory in no git worktree names lym config gate run in one", func(t *testing.T) {
		t.Parallel()
		g := startGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "./pkg"}})
		code := g.wait(t)
		if code != 1 || !strings.Contains(g.stdout.String(), "is in no git worktree") || !strings.Contains(g.stdout.String(), `lym config gate`) {
			t.Errorf("gate = exit %d, stdout %q; want exit 1 and a refusal naming lym config gate in a git worktree", code, g.stdout.String())
		}
	})

	guardRun := []string{"./g", "./h", "-run", "^(TestGuard|TestGuardH)$"}
	guardTests := []struct {
		name     string
		args     []string
		env      []string
		wantExit int
		want     [][]string
		// wantClosing is the closing line of failed runs the output must hold; empty when no run fails.
		wantClosing string
	}{
		{
			name: "named targets run before the guard group runs over the guard packages by name",
			args: []string{"--guards", "./pkg"},
			want: [][]string{{"./pkg"}, guardRun},
		},
		{
			name: "words after -- precede the guard's own -run, which wins",
			args: []string{"--guards", "./pkg", "--", "-run", "X"},
			want: [][]string{{"./pkg", "-run", "X"}, {"./g", "./h", "-run", "X", "-run", "^(TestGuard|TestGuardH)$"}},
		},
		{
			name:        "a failing tier still runs the guards, a failing guard run is named in the closing line, and the exit is the tier's code",
			args:        []string{"--guards", "./pkg"},
			env:         []string{helperExitEnv + "=3", helperGuardExitEnv + "=5"},
			wantExit:    3,
			want:        [][]string{{"./pkg"}, guardRun},
			wantClosing: "gate test: failed runs: tier0 (exit 3), guard tier0 (exit 5); the exit code is tier0's",
		},
	}
	for _, tc := range guardTests {
		t.Run("--guards: "+tc.name, func(t *testing.T) {
			t.Parallel()
			f := newScenarioHub(t)
			guarded := f.writeModule(t, "guarded", map[string]string{
				"pkg/pkg.go":  "package pkg\n",
				"g/g.go":      "package g\n",
				"g/g_test.go": "package g\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuard(t *testing.T) {}\n",
				"h/h.go":      "package h\n",
				"h/h_test.go": "package h\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardH(t *testing.T) {}\n",
			})
			g := startGate(t, gateRun{cwd: t.TempDir(), args: append([]string{"test", "-C", guarded}, tc.args...), env: tc.env})
			if code := g.wait(t); code != tc.wantExit {
				t.Errorf("exit code = %d, stdout %q; want %d", code, g.stdout.String(), tc.wantExit)
			}
			if got := g.tierArgs(t); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("tier invocations = %q; want %q", got, tc.want)
			}
			if tc.wantClosing != "" && !strings.Contains(g.stdout.String(), tc.wantClosing+"\n") {
				t.Errorf("stdout = %q; want the closing line %q", g.stdout.String(), tc.wantClosing)
			}
			trimpath := trimpathLine("tier0", []string{"GOFLAGS=-trimpath -p=3"})
			if count := strings.Count(g.stdout.String(), trimpath); count != len(tc.want) {
				t.Errorf("gate output = %q; want the -trimpath line %q once per run, listed tier and guard group alike, which all run under tier0", g.stdout.String(), trimpath)
			}
			f.requireFree(t)
		})
	}

	t.Run("--guards: a module with no marked test runs the listed tier and no guard step", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		bare := f.writeModule(t, "bare", map[string]string{"pkg/pkg.go": "package pkg\n"})
		g := startGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "-C", bare, "--guards", "./pkg"}})
		if code := g.wait(t); code != 0 {
			t.Errorf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
		if got := g.tierArgs(t); !reflect.DeepEqual(got, [][]string{{"./pkg"}}) {
			t.Errorf("tier invocations = %q; want the listed tier alone", got)
		}
		f.requireFree(t)
	})

	t.Run("--guards: a guard in the module's root package runs as the . package", func(t *testing.T) {
		t.Parallel()
		f := newScenarioHub(t)
		rooted := f.writeModule(t, "rooted", map[string]string{
			"root.go":      "package rooted\n",
			"root_test.go": "package rooted\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuardRoot(t *testing.T) {}\n",
		})
		g := startGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "-C", rooted, "--guards", "."}})
		if code := g.wait(t); code != 0 {
			t.Errorf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
		}
		want := [][]string{{"."}, {".", "-run", "^(TestGuardRoot)$"}}
		if got := g.tierArgs(t); !reflect.DeepEqual(got, want) {
			t.Errorf("tier invocations = %q; want %q", got, want)
		}
		f.requireFree(t)
	})

	// Each row writes its own module, so a broken one never disturbs another.
	// makeUnreadable removes a path's permissions until the row ends.
	makeUnreadable := func(t *testing.T, path string) {
		t.Helper()
		if os.Geteuid() == 0 {
			t.Skip("root reads any file")
		}
		permkit.Chmod(t, path, 0o000)
	}
	scanRefusals := []struct {
		name  string
		files map[string]string
		// unreadable is a module-relative path made unreadable before the run.
		unreadable string
		// wantError lists text the refusal must hold.
		wantError []string
		// wantModule is whether the refusal must also name the module directory.
		wantModule bool
	}{
		{
			name:      "a misplaced marker names its file and line and says to move it",
			files:     map[string]string{"p/p.go": "package p\n", "p/p_test.go": "package p\n\n//lym:guard\nfunc helper() {}\n"},
			wantError: []string{"p/p_test.go:3", "move the marker directly above its func Test line"},
		},
		{
			name:      "a marker in a tier2 file names its file and line and says to move it into a tier0 or tier1 file",
			files:     map[string]string{"p/p.go": "package p\n", "p/p_test.go": "//go:build tier2\n\npackage p\n\nimport \"testing\"\n\n//lym:guard\nfunc TestA(t *testing.T) {}\n"},
			wantError: []string{"p/p_test.go:7", "move the marked test into a tier0 or tier1 file"},
		},
		{
			name:      "a watch marker with no pattern names its file and line and says to give it patterns",
			files:     map[string]string{"p/p.go": "package p\n", "p/p_test.go": "package p\n\nimport \"testing\"\n\n//lym:guard\n//lym:watch\nfunc TestA(t *testing.T) {}\n"},
			wantError: []string{"p/p_test.go:6", "write the marker as"},
		},
		{
			name:       "an unreadable test file names it and says to make it readable or fix it",
			files:      map[string]string{"p/p.go": "package p\n", "p/p_test.go": "package p\n"},
			unreadable: "p/p_test.go",
			wantError:  []string{"p/p_test.go", "make the file readable or fix it until it parses"},
		},
		{
			name:       "an unreadable package directory names the module and says to make go list succeed",
			files:      map[string]string{"p/p.go": "package p\n", "c/c.go": "package c\n"},
			unreadable: "c",
			wantError:  []string{`"go list ./..." succeeds there`},
			wantModule: true,
		},
	}
	for i, tc := range scanRefusals {
		// Windows mode bits leave any file readable, so Windows generates no subtest for an unreadable row.
		if tc.unreadable != "" && runtime.GOOS == "windows" {
			continue
		}
		t.Run("--guards: "+tc.name, func(t *testing.T) {
			t.Parallel()
			f := newScenarioHub(t)
			module := f.writeModule(t, "scan"+strconv.Itoa(i), tc.files)
			if tc.unreadable != "" {
				makeUnreadable(t, filepath.Join(module, filepath.FromSlash(tc.unreadable)))
			}
			g := startGate(t, gateRun{cwd: t.TempDir(), args: []string{"test", "-C", module, "--guards", "./p"}})
			code := g.wait(t)

			var envelope struct {
				OK    bool   `json:"ok"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(g.stdout.Bytes(), &envelope); err != nil {
				t.Fatalf("stdout %q is not a JSON envelope: %v", g.stdout.String(), err)
			}
			if code != 1 || envelope.OK {
				t.Errorf("gate = exit %d, %+v; want exit 1 and ok false", code, envelope)
			}
			wants := append(slices.Clone(tc.wantError), "way forward", "the guard step")
			if tc.wantModule {
				wants = append(wants, module)
			}
			for _, want := range wants {
				if !strings.Contains(envelope.Error, want) {
					t.Errorf("error %q lacks %q", envelope.Error, want)
				}
			}
			if _, err := os.Stat(g.record); err == nil {
				t.Error("the stand-in ran although the scan refused")
			}
			f.requireFree(t)
		})
	}
}

func TestGateTest_UnsetDirFollowsTheAnchor(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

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

	g := startGate(t, gateRun{cwd: anchor, args: []string{"test", "--tier", "0", "--tier", "2", "--tier", "6", "./pkg"}})
	if code := g.wait(t); code != 0 {
		t.Fatalf("exit code = %d, stdout %q; want 0", code, g.stdout.String())
	}
	var cwds []string
	for _, record := range g.records(t) {
		cwds = append(cwds, record.Cwd)
	}
	if want := []string{anchor, anchor, filepath.Join(prime, "sub"), prime}; !slices.Equal(cwds, want) {
		t.Errorf("build, tier0, tier2 and tier6 ran in %q; want the build and tier0, which set no dir, in the anchor, tier2, whose dir is sub, in sub under the worktree root, and tier6, whose dir is ., in the worktree root: %q", cwds, want)
	}
}

// TestGateTest_CheckoutRootMovesTheBuildAndTierDirs pins that a request's checkout root moves the shared build's dir.
// It moves the tiers' dirs too, since both resolve against the root.
// It runs in this process, whose environment sets the stand-in's role and record file, so it is not parallel.
func TestGateTest_CheckoutRootMovesTheBuildAndTierDirs(t *testing.T) {
	tiergate.Require(t, 1)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend"})
	anchor := h.Location.AnchorPath()
	checkout := t.TempDir()
	for _, dir := range []string{"backend", "sub"} {
		if err := os.MkdirAll(filepath.Join(checkout, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gateConfig := scenarioConfig(t, func(cfg map[string]any) {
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
}

// TestGateRunner starts the gate helper as `run-detached` over run directories the test writes itself.
// The stand-in is the tier command.
func TestGateRunner(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), scenarioConfig(t, nil), 0o644); err != nil {
		t.Fatal(err)
	}
	prime := h.PrimeWorktree()
	pool := hubgeom.GateSlots(h.Location)
	waitDir := gateslot.WaitDir(h.Location.AnchorPath())

	// leaseLength outlasts the stand-in's start by a wide margin and is short enough to pass inside a row.
	const leaseLength = 3 * time.Second

	// startRunner writes a run directory holding a request for tier0 over ./pkg and a lease of length.
	// It starts the runner over that directory.
	startRunner := func(t *testing.T, length time.Duration, env ...string) (*runningGate, detachRun) {
		t.Helper()
		// The unit is taken before the lease starts counting, so a wait for a free unit cannot spend the lease.
		holdHeavyTree(t, gateTreeUnits)
		run := detachRun{dir: t.TempDir()}
		data, err := json.Marshal(detachRequest{Verb: verbTest, Args: []string{"./pkg"}, Cwd: prime})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(run.dir, requestFile), data, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := run.writeLease(time.Now().Add(length)); err != nil {
			t.Fatal(err)
		}
		return startGate(t, gateRun{cwd: prime, args: []string{"run-detached", run.dir}, env: env}), run
	}
	readJSONFile := func(t *testing.T, path string, into any) bool {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		if err := json.Unmarshal(data, into); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return true
	}
	waitForPhase := func(t *testing.T, run detachRun, want runPhase) {
		t.Helper()
		eventually(t, "phase "+want.State+" "+want.Tier, func() bool {
			var got runPhase
			return readJSONFile(t, filepath.Join(run.dir, phaseFile), &got) && got == want
		})
	}
	readExit := func(t *testing.T, run detachRun) detachExit {
		t.Helper()
		var exit detachExit
		if !readJSONFile(t, filepath.Join(run.dir, exitFile), &exit) {
			t.Fatalf("run %s holds no exit file", run.dir)
		}
		return exit
	}
	readText := func(t *testing.T, run detachRun, name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(run.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	requireFree := func(t *testing.T) {
		t.Helper()
		eventually(t, "the slots to be free", func() bool {
			holders, err := pool.Holders()
			return err == nil && len(holders) == 0
		})
		if waits, err := gateslot.ReadWaits(waitDir); err != nil || len(waits) != 0 {
			t.Errorf("ReadWaits = (%+v, %v); want no wait record left", waits, err)
		}
	}
	// requireAbandonedTierRecord fails unless the hub's run log holds an abandoned tier record that carries a call id.
	requireAbandonedTierRecord := func(t *testing.T) {
		t.Helper()
		records, err := gateslot.ReadRunRecords(runLogDirOf(h.Location, true))
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(records, func(record gateslot.RunRecord) bool { return record.Abandoned && record.CallID != "" && !record.Build }) {
			t.Errorf("run records = %+v; want an abandoned tier record with a call id", records)
		}
	}

	t.Run("a tier that runs a while shows its phase, then leaves its output and exit file", func(t *testing.T) {
		g, run := startRunner(t, time.Hour, helperDelayEnv+"=2s", helperExitEnv+"=7")
		waitForPhase(t, run, runPhase{State: phaseRunning, Tier: "tier0"})
		if code := g.wait(t); code != 0 {
			t.Fatalf("runner exit = %d, stdout %q; want 0", code, g.stdout.String())
		}
		if exit := readExit(t, run); exit != (detachExit{Code: 7}) {
			t.Errorf("exit file = %+v; want code 7, not abandoned", exit)
		}
		if got := readText(t, run, stdoutFile); !strings.Contains(got, "standin ran") {
			t.Errorf("stdout file = %q; want the tier's output", got)
		}
		if got := readText(t, run, stderrFile); !strings.Contains(got, "gate test: tier0") {
			t.Errorf("stderr file = %q; want the tier's summary line", got)
		}
	})

	t.Run("a lease that passes while the tier runs kills it, frees the slot and abandons the run", func(t *testing.T) {
		g, run := startRunner(t, leaseLength, helperHoldEnv+"=1")
		record := g.standIn(t)
		g.wait(t)
		if exit := readExit(t, run); exit != (detachExit{Code: 1, Abandoned: true}) {
			t.Errorf("exit file = %+v; want code 1, abandoned", exit)
		}
		if got := readText(t, run, stderrFile); !strings.Contains(got, abandonedLine(verbTest)) {
			t.Errorf("stderr file = %q; want the abandoned line", got)
		}
		eventually(t, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
		requireFree(t)
		requireAbandonedTierRecord(t)
	})

	t.Run("a lease that passes in the slot wait runs no tier and leaves no wait record", func(t *testing.T) {
		first, second := acquireAll(t, pool)
		g, run := startRunner(t, leaseLength)
		waitForPhase(t, run, runPhase{State: phaseSlots, Tier: "tier0"})
		g.wait(t)
		if exit := readExit(t, run); exit != (detachExit{Code: 1, Abandoned: true}) {
			t.Errorf("exit file = %+v; want code 1, abandoned", exit)
		}
		if records := g.tierRecords(t); len(records) != 0 {
			t.Errorf("tier invocations = %+v; want none", records)
		}
		var phase runPhase
		if !readJSONFile(t, filepath.Join(run.dir, phaseFile), &phase) || phase != (runPhase{State: phaseSlots, Tier: "tier0"}) {
			t.Errorf("phase file = %+v; want the slot wait of tier0", phase)
		}
		if err := errors.Join(first.Release(), second.Release()); err != nil {
			t.Fatal(err)
		}
		requireFree(t)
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
			eventually(t, "the tier's command and its sleeper to end", func() bool { return processGone(record.PID) && processGone(record.Grandchild) })
			requireFree(t)
		})
	}
}

// acquireAll holds every slot of the scenario hub's two-slot pool until the test releases the returned leases.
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
