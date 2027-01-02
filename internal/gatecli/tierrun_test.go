// tierrun_test.go covers how a run of a tier and of its build step is counted, stopped and rerun,
// how the closing line and a failed run's label name a failure, which targets make a run build the `lym` binary,
// and the line that names a tier's env values differing from the session's.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runTierUnlisted runs a tier without the stray-file check and returns its result.
// Use it for a root that is no git worktree, to keep the warning that the run is not checked out of stderr.
func runTierUnlisted(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest) tierResult {
	return runTierChecked(ctx, out, run, env, request, nil, false)
}

// cancelOnWrite cancels a call at its first write.
// It stands in for a cancellation that arrives while a tier waits to rerun.
type cancelOnWrite struct {
	io.Writer
	cancel context.CancelFunc
}

// Write implements io.Writer and cancels the call before it writes p.
func (w cancelOnWrite) Write(p []byte) (int, error) {
	w.cancel()
	return w.Writer.Write(p)
}

func TestRetryTier(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	failed := func(exit int, log string) tierResult {
		return tierResult{record: gateslot.RunRecord{ExitCode: exit}, log: []byte(log)}
	}
	eagain := failed(2, "fork/exec /usr/bin/git: Resource temporarily unavailable\n")
	thread := failed(2, "runtime: failed to create new OS thread (have 12 already; errno=11)\n")
	nugetUnreachable := failed(1, "/src/App.Tests/App.Tests.csproj : error NU1301: Unable to load the service index for source https://api.nuget.org/v3/index.json.\n"+
		"  Resource temporarily unavailable (api.nuget.org:443)\n")
	abort := 128 + int(syscall.SIGABRT)
	aborted := failed(abort, "Fatal error. Internal CLR error. (0x80131506)\nAborted (core dumped)\n")
	segv := failed(128+int(syscall.SIGSEGV), "Segmentation fault (core dumped)\n")
	abortedWithFailure := tierResult{record: gateslot.RunRecord{ExitCode: abort, Failed: 1}, log: aborted.log}
	pressured := tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte("signal: killed\n"), memoryStopped: true, slicePressure: true}
	pressuredTimedOut := tierResult{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, memoryStopped: true, slicePressure: true}
	const shortageAnnounced = "gate test: tier0 failed on a resource shortage"
	crashAnnounced := fmt.Sprintf("gate test: tier0 crashed its test runner (exit %d, SIGABRT) with no failing test", abort)
	const pressureAnnounced = "gate test: tier0 had a test binary killed by the memory guard for a memory limit other load filled"
	tests := []struct {
		name      string
		attempts  []tierResult
		cancelled bool
		// cancelDuringDelay cancels the call when the rerun is announced, so the wait before the rerun ends on the cancellation.
		cancelDuringDelay bool
		wantAttempts      int
		wantExit          int
		wantShortage      string
		wantCrash         string
		wantPressureStop  bool
		// wantRerunMarked is whether the rerun's record carries the memory pressure mark.
		wantRerunMarked bool
		// wantAnnounced opens stderr when the rerun is announced, and is empty when it is not.
		wantAnnounced string
	}{
		{name: "PassIsNotRerun", attempts: []tierResult{failed(0, "Resource temporarily unavailable\n")}, wantAttempts: 1},
		{name: "FailureWithoutMarkerIsNotRerun", attempts: []tierResult{failed(1, "--- FAIL: TestX\n")}, wantAttempts: 1, wantExit: 1},
		{name: "AFailedTestBesideAShortageMarkerIsNotRerun", attempts: []tierResult{{record: gateslot.RunRecord{ExitCode: 1, Failed: 1}, log: eagain.log}, failed(0, "ok\n")}, wantAttempts: 1, wantExit: 1},
		{name: "TimeoutIsNotRerun", attempts: []tierResult{{record: gateslot.RunRecord{ExitCode: 1, TimedOut: true}, log: eagain.log}}, wantAttempts: 1, wantExit: 1},
		{name: "RefusalIsNotRerun", attempts: []tierResult{{refusal: "no shell", log: eagain.log}}, wantAttempts: 1},
		{name: "CancelledCallIsNotRerun", attempts: []tierResult{eagain}, cancelled: true, wantAttempts: 1, wantExit: 2},
		{name: "CancelDuringTheDelayReturnsTheFirstResult", attempts: []tierResult{eagain}, cancelDuringDelay: true, wantAttempts: 1, wantExit: 2, wantAnnounced: shortageAnnounced},
		{name: "ShortageThenPassEndsPassed", attempts: []tierResult{eagain, failed(0, "ok\n")}, wantAttempts: 2, wantAnnounced: shortageAnnounced},
		{name: "ShortageThenOrdinaryFailureCarriesNoShortage", attempts: []tierResult{thread, failed(1, "--- FAIL: TestX\n")}, wantAttempts: 2, wantExit: 1, wantAnnounced: shortageAnnounced},
		{name: "ShortageTwiceCarriesTheMarker", attempts: []tierResult{eagain, thread}, wantAttempts: 2, wantExit: 2, wantShortage: "failed to create new os thread", wantAnnounced: shortageAnnounced},
		{name: "NuGetRestoreErrorIsNotAShortage", attempts: []tierResult{nugetUnreachable, nugetUnreachable}, wantAttempts: 1, wantExit: 1},
		{name: "ShellForkFailureIsAShortage", attempts: []tierResult{failed(1, "sh: Cannot fork\n"), failed(1, "bash: fork: Cannot fork\n")}, wantAttempts: 2, wantExit: 1, wantShortage: "cannot fork", wantAnnounced: shortageAnnounced},
		{name: "CrashThenPassEndsPassed", attempts: []tierResult{aborted, failed(0, "Passed!  - Failed: 0, Passed: 138, Skipped: 0, Total: 138\n")}, wantAttempts: 2, wantAnnounced: crashAnnounced},
		{name: "CrashTwiceCarriesTheSignal", attempts: []tierResult{aborted, segv}, wantAttempts: 2, wantExit: 128 + int(syscall.SIGSEGV), wantCrash: "SIGSEGV", wantAnnounced: crashAnnounced},
		{name: "CrashThenFailingTestCarriesNoCrash", attempts: []tierResult{aborted, abortedWithFailure}, wantAttempts: 2, wantExit: abort, wantAnnounced: crashAnnounced},
		{name: "ShortageThenCrashCarriesNoCrash", attempts: []tierResult{eagain, aborted}, wantAttempts: 2, wantExit: abort, wantAnnounced: shortageAnnounced},
		{name: "SignalExitWithAFailingTestIsNotRerun", attempts: []tierResult{abortedWithFailure}, wantAttempts: 1, wantExit: abort},
		{name: "TerminatedRunIsNoCrash", attempts: []tierResult{failed(128+int(syscall.SIGTERM), "Terminated\n")}, wantAttempts: 1, wantExit: 128 + int(syscall.SIGTERM)},
		{name: "SlicePressureThenPassEndsPassed", attempts: []tierResult{pressured, failed(0, "ok\n")}, wantAttempts: 2, wantAnnounced: pressureAnnounced},
		{name: "SlicePressureThenOrdinaryFailureCarriesNoPressureStop", attempts: []tierResult{pressured, failed(1, "--- FAIL: TestX\n")}, wantAttempts: 2, wantExit: 1, wantAnnounced: pressureAnnounced},
		{name: "SlicePressureTwiceIsAPressureStop", attempts: []tierResult{pressured, pressured}, wantAttempts: 2, wantExit: 1, wantPressureStop: true, wantRerunMarked: true, wantAnnounced: pressureAnnounced},
		{name: "ShortageThenSlicePressureCarriesNoPressureStop", attempts: []tierResult{eagain, pressured}, wantAttempts: 2, wantExit: 1, wantRerunMarked: true, wantAnnounced: shortageAnnounced},
		{name: "TimedOutSlicePressureIsNotRerun", attempts: []tierResult{pressuredTimedOut}, wantAttempts: 1, wantExit: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.cancelled {
				cancel()
			}
			var stderr bytes.Buffer
			var out io.Writer = &stderr
			delay := time.Duration(0)
			if tt.cancelDuringDelay {
				out = cancelOnWrite{Writer: &stderr, cancel: cancel}
				delay = time.Hour
			}
			calls := 0
			var recorded []tierResult
			got := retryTier(ctx, out, "tier0", delay, func() tierResult {
				calls++
				return tt.attempts[calls-1]
			}, func(first tierResult) { recorded = append(recorded, first) })
			if calls != tt.wantAttempts {
				t.Errorf("retryTier ran %d attempts; want %d", calls, tt.wantAttempts)
			}
			if got.record.ExitCode != tt.wantExit || got.shortage != tt.wantShortage || got.crash != tt.wantCrash || got.record.RunnerCrash != tt.wantCrash || got.pressureStop != tt.wantPressureStop {
				t.Errorf("retryTier() = exit %d, shortage %q, crash %q, record crash %q, pressure stop %v; want exit %d, shortage %q, crash %q, pressure stop %v", got.record.ExitCode, got.shortage, got.crash, got.record.RunnerCrash, got.pressureStop, tt.wantExit, tt.wantShortage, tt.wantCrash, tt.wantPressureStop)
			}
			retried := tt.wantAnnounced != ""
			if announced := retried && strings.HasPrefix(stderr.String(), tt.wantAnnounced); announced != retried || (!retried && stderr.Len() > 0) {
				t.Errorf("stderr = %q; want the rerun announced with %q", stderr.String(), tt.wantAnnounced)
			}
			if calls != 2 {
				if len(recorded) != 0 {
					t.Errorf("recorded %d first runs; want none for a run that was not rerun", len(recorded))
				}
				return
			}
			if !strings.HasPrefix(string(got.log), stderr.String()) || !got.record.Rerun {
				t.Errorf("rerun log = %q, rerun mark %v; want the log to open with the announcement %q and the record marked a rerun", got.log, got.record.Rerun, stderr.String())
			}
			wantFirstPressure := tt.wantAnnounced == pressureAnnounced
			if recorded[0].record.MemoryPressure != wantFirstPressure || got.record.MemoryPressure != tt.wantRerunMarked {
				t.Errorf("memory pressure marks = first %v, rerun %v; want %v, %v", recorded[0].record.MemoryPressure, got.record.MemoryPressure, wantFirstPressure, tt.wantRerunMarked)
			}
			wantFirstCrash := ""
			if tt.wantAnnounced == crashAnnounced {
				wantFirstCrash = "SIGABRT"
			}
			if len(recorded) != 1 || recorded[0].record.ExitCode != tt.attempts[0].record.ExitCode || recorded[0].record.Rerun || recorded[0].record.RunnerCrash != wantFirstCrash {
				t.Errorf("recorded first runs = %+v; want the first run once, not marked a rerun, with runner crash %q", recorded, wantFirstCrash)
			}
		})
	}
}

//testtiming:keep the poll lengths and the cause of the timeout_min bound on a fake clock
func TestWithTimeoutMin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		timeout time.Duration
		// readings are the monotonic time passed, one per poll in order; the last repeats.
		readings []time.Duration
		// readyPolls is how many polls end at once; every later poll waits until the context ends.
		readyPolls int
		// wantPolls are the waits the bound asks for, in order.
		wantPolls []time.Duration
		// wantCause is the context's cause once the polls are done, nil for a context still open.
		wantCause error
	}{
		{
			name: "ASuspendBetweenTwoPollsKeepsTheTimeLeftOnTheBound", timeout: 25 * time.Second,
			readings: []time.Duration{0, 21 * time.Hour}, readyPolls: 1, wantPolls: []time.Duration{timeoutMinPoll, timeoutMinPoll},
		},
		{
			name: "APollLateByLessThanAPollCountsInFull", timeout: 25 * time.Second,
			readings: []time.Duration{0, 19 * time.Second}, readyPolls: 1, wantPolls: []time.Duration{timeoutMinPoll, 6 * time.Second},
		},
		{
			name: "AStepOfExactlyOnePollPastItsWaitCountsInFull", timeout: 25 * time.Second,
			readings: []time.Duration{0, 20 * time.Second}, readyPolls: 1, wantPolls: []time.Duration{timeoutMinPoll, 5 * time.Second},
		},
		{
			name: "AFirstReadingMoreThanAPollInCountsNothing", timeout: 25 * time.Second,
			readings: []time.Duration{21 * time.Hour}, wantPolls: []time.Duration{timeoutMinPoll},
		},
		{
			name: "ABoundNotYetPassedKeepsTheContextOpen", timeout: 35 * time.Minute,
			readings: []time.Duration{time.Second}, readyPolls: 1, wantPolls: []time.Duration{timeoutMinPoll, timeoutMinPoll},
		},
		{
			name: "TheLastPollWaitsOnlyWhatIsLeft", timeout: 3 * time.Second,
			readings: []time.Duration{time.Second, 3 * time.Second}, readyPolls: 1,
			wantPolls: []time.Duration{2 * time.Second}, wantCause: errTimeoutMinPassed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var read atomic.Int32
			elapsed := func() time.Duration {
				return tt.readings[min(int(read.Add(1))-1, len(tt.readings)-1)]
			}
			polls := make(chan time.Duration, len(tt.wantPolls)+1)
			var polled atomic.Int32
			after := func(wait time.Duration) <-chan time.Time {
				polls <- wait
				if int(polled.Add(1)) > tt.readyPolls {
					return nil
				}
				ready := make(chan time.Time, 1)
				ready <- time.Time{}
				return ready
			}

			ctx, cancel := withTimeoutMin(context.Background(), tt.timeout, elapsed, after)
			t.Cleanup(cancel)

			var got []time.Duration
			for range tt.wantPolls {
				select {
				case wait := <-polls:
					got = append(got, wait)
				case <-ctx.Done():
					// Every poll is sent before the context ends, so one still buffered is taken here.
					select {
					case wait := <-polls:
						got = append(got, wait)
					default:
					}
				}
			}
			if tt.wantCause != nil {
				<-ctx.Done()
			}
			if !slices.Equal(got, tt.wantPolls) {
				t.Errorf("withTimeoutMin() polled %v; want %v", got, tt.wantPolls)
			}
			if cause := context.Cause(ctx); cause != tt.wantCause {
				t.Errorf("withTimeoutMin() context cause = %v; want %v", cause, tt.wantCause)
			}
		})
	}
}

// clockOnceCounted returns a build clock that stands still until the file runs holds a counted run.
// Each wait on it then passes at once.
func clockOnceCounted(runs string) func() (func() time.Duration, func(time.Duration) <-chan time.Time) {
	counted := func() bool {
		content, err := os.ReadFile(runs)
		return err == nil && strings.Contains(string(content), "run\n")
	}
	return func() (func() time.Duration, func(time.Duration) <-chan time.Time) {
		var passed atomic.Int64
		elapsed := func() time.Duration { return time.Duration(passed.Load()) }
		after := func(wait time.Duration) <-chan time.Time {
			fired := make(chan time.Time, 1)
			go func() {
				if pollkit.Until(time.Minute, time.Millisecond, counted) {
					passed.Add(int64(wait))
					fired <- time.Time{}
				}
			}()
			return fired
		}
		return elapsed, after
	}
}

func TestRunBuild(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the build command is a POSIX shell command")
	}

	// No loaded machine reaches this unit, and the row that must time out takes a clock of its own.
	const unit = time.Minute
	const countRun = "echo run >> runs; "
	abort := 128 + int(syscall.SIGABRT)
	crashAnnounced := fmt.Sprintf("gate test: the build before tier0 crashed (exit %d, SIGABRT), which judges no code; running it once more in 0s", abort)
	tests := []struct {
		name         string
		command      string
		wantOK       bool
		wantTimedOut bool
		// wantRuns is how many times the build ran.
		wantRuns int
		// wantExit is the exit code a failed build blocks its tiers with.
		wantExit int
		// wantAnnounced is whether stderr announces the rerun of a crashed build.
		wantAnnounced bool
	}{
		{name: "ABuildThatEndsInTime", command: countRun + "exit 0", wantOK: true, wantRuns: 1},
		{name: "ABuildThatOutlivesItsTimeout", command: countRun + "sleep 300", wantTimedOut: true, wantRuns: 1, wantExit: 1},
		{name: "AFailedBuildIsNotRerun", command: countRun + "exit 1", wantRuns: 1, wantExit: 1},
		{
			name: "ACrashedBuildWhoseRerunPassesLetsItsTierRun", command: countRun + fmt.Sprintf("[ $(wc -l < runs) -ge 2 ] || exit %d", abort),
			wantOK: true, wantRuns: 2, wantAnnounced: true,
		},
		{name: "ABuildThatCrashesTwiceFailsOnTheRerun", command: countRun + "kill -ABRT $$", wantRuns: 2, wantExit: abort, wantAnnounced: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var stderr bytes.Buffer
			e := &execution{
				ctx:       context.Background(),
				out:       io.Discard,
				request:   testRequest{root: dir, stderr: &stderr, timeoutUnit: unit, pipeWaitDelay: defaultPipeWaitDelay},
				cfg:       gateslot.Config{Build: gateslot.BuildStep{Command: tt.command, Dir: dir, TimeoutMin: 1}},
				runLogDir: t.TempDir(),
			}
			if tt.wantTimedOut {
				e.buildClock = clockOnceCounted(filepath.Join(dir, "runs"))
			}

			result, ok := e.runBuild(tierRun{number: 0}, []string{"PATH=" + os.Getenv("PATH")})

			if ok != tt.wantOK || result.buildFailed == tt.wantOK {
				t.Errorf("runBuild() = ok %v, buildFailed %v; want ok %v", ok, result.buildFailed, tt.wantOK)
			}
			timeoutLine := gateslot.BuildTimeoutLine(gateslot.BuildStep{}, unit)
			if got := strings.Contains(stderr.String(), timeoutLine); got != tt.wantTimedOut {
				t.Errorf("runBuild() stderr = %q; want it to hold the timeout line: %v", stderr.String(), tt.wantTimedOut)
			}
			built := e.builds[e.cfg.Build.ID()]
			if blocked := built.failureLog != ""; blocked == tt.wantOK || built.exit != tt.wantExit {
				t.Errorf("runBuild() left the build outcome %+v; want a failure log: %v, exit %d", built, !tt.wantOK, tt.wantExit)
			}
			runs, err := os.ReadFile(filepath.Join(dir, "runs"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(string(runs), "run\n"); got != tt.wantRuns {
				t.Errorf("the build ran %d times; want %d", got, tt.wantRuns)
			}
			if got := strings.Contains(stderr.String(), crashAnnounced); got != tt.wantAnnounced {
				t.Errorf("runBuild() stderr = %q; want it to announce the rerun %q: %v", stderr.String(), crashAnnounced, tt.wantAnnounced)
			}
		})
	}
}

func TestLocalShellsGetTheGatesVariables(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the check is a POSIX shell command")
	}

	dir := t.TempDir()
	check := `[ -n "$GOFLAGS" ] && [ "$` + enclosingGateEnv + `" = 1 ] && [ "$` + gateslot.InheritEnv + `" = slot ] && [ "$OWN" = own ]`
	env := []string{"PATH=" + os.Getenv("PATH"), "GOFLAGS=-trimpath", enclosingGateEnv + "=1", gateslot.InheritEnv + "=slot"}
	own := map[string]string{"OWN": "own"}
	request := testRequest{root: dir, stderr: io.Discard, timeoutUnit: time.Minute, pipeWaitDelay: defaultPipeWaitDelay}

	run := tierRun{
		number:      0,
		tier:        gateslot.Tier{Command: check, Env: own, Counter: counterGoJSON, TimeoutMin: 1},
		invocations: []invocation{{dir: dir}},
	}
	if result := runTier(context.Background(), io.Discard, run, env, request); result.record.ExitCode != 0 {
		t.Errorf("runTier() exit = %d, log %q; want 0", result.record.ExitCode, result.log)
	}

	e := &execution{
		ctx: context.Background(), out: io.Discard, request: request, runLogDir: t.TempDir(),
		cfg: gateslot.Config{Build: gateslot.BuildStep{Command: check, Env: own, Dir: dir, TimeoutMin: 1}},
	}
	if _, ok := e.runBuild(tierRun{number: 0}, env); !ok {
		t.Errorf("runBuild() = not ok, outcomes %+v; want ok", e.builds)
	}
}

func TestRunTierProcessCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell loop")
	}

	const shortage = "resource temporarily unavailable"
	const capLine = "gate test: the run held 2 processes at once, over the cap of 1"
	tests := []struct {
		name string
		// marked is whether the run's environment carries the run marker.
		marked bool
		// wait is whether the command waits for the stand-in cap to trip before it exits 0.
		wait       bool
		wantCapped bool
		wantStarts int32
	}{
		{name: "TrippedCapFailsACommandThatExitedZero", marked: true, wait: true, wantCapped: true, wantStarts: 1},
		{name: "NoRunMarkerStartsNoCap", wantCapped: false, wantStarts: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			tripped := filepath.Join(dir, "tripped")
			command := "echo " + shortage
			if tt.wait {
				command = fmt.Sprintf("until [ -f %q ]; do sleep 0.01; done; echo %s", tripped, shortage)
			}
			env := []string{"PATH=" + os.Getenv("PATH")}
			if tt.marked {
				env = append(env, enclosingGateEnv+"=1")
			}
			var starts atomic.Int32
			var stderr bytes.Buffer
			request := testRequest{
				root: dir, stderr: &stderr, samplePeriod: time.Millisecond, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay,
				processCapFor: func(_ context.Context, marker string) string {
					starts.Add(1)
					if want := enclosingGateEnv + "=1"; marker != want {
						t.Errorf("process cap marker = %q; want %q", marker, want)
					}
					if err := os.WriteFile(tripped, nil, 0o644); err != nil {
						t.Error(err)
					}
					return capLine
				},
			}
			run := tierRun{
				number:      0,
				tier:        gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1},
				invocations: []invocation{{dir: dir}},
			}

			result := runTierUnlisted(context.Background(), io.Discard, run, env, request)

			if got := starts.Load(); got != tt.wantStarts {
				t.Errorf("runTier() started the process cap %d times; want %d", got, tt.wantStarts)
			}
			if result.processCapped != tt.wantCapped {
				t.Errorf("runTier() processCapped = %v; want %v", result.processCapped, tt.wantCapped)
			}
			if !tt.wantCapped {
				if result.record.ExitCode != 0 || stderr.Len() != 0 {
					t.Errorf("runTier() exit = %d, stderr = %q; want exit 0 and no stderr", result.record.ExitCode, stderr.String())
				}
				return
			}
			if result.record.ExitCode != 1 {
				t.Errorf("runTier() exit = %d; want 1 for a command that exited 0 under a tripped cap", result.record.ExitCode)
			}
			if !slices.Contains(result.causes, capLine) || !strings.Contains(stderr.String(), capLine) {
				t.Errorf("runTier() causes = %q, stderr = %q; want the cap line in both", result.causes, stderr.String())
			}
			if resourceShortage(result.log) == "" {
				t.Fatalf("runTier() log = %q; want it to hold the shortage marker the command printed", result.log)
			}
			if got := failedOnShortage(result); got != "" {
				t.Errorf("failedOnShortage() = %q; want none, so a capped run is never rerun", got)
			}
		})
	}
}

func TestRunTierNamesWhatAQuietCommandStillRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell loop")
	}

	const running = `printf '%s\n' '{"Action":"run","Package":"example.com/m/p","Test":"TestHang"}'; `
	// repeatedSlow is what cargo-nextest goes on printing, colored and not, while one of its tests hangs.
	const repeatedSlow = `sh -c 'sleep 30; true' suite::hangs & while :; do ` +
		`printf '\033[33m        SLOW\033[0m [> 60.000s] suite::hangs\n  TRY 2 SLOW [> 60.000s] suite::hangs\n'; sleep 0.02; done`
	tests := []struct {
		name    string
		command string
		counter string
		// quietAfter is the silence before the first report, and timeoutSec the tier's timeout.
		quietAfter time.Duration
		timeoutSec int
		// want is what the line on stderr names, and wantCause what a cause of the timed-out run names.
		// An empty wantCause means no cause holds that line.
		want, wantCause string
	}{
		{name: "AStartedTest", command: running + "sleep 30", counter: counterGoJSON, quietAfter: 50 * time.Millisecond, timeoutSec: 1, want: "the tests still running: example.com/m/p: TestHang", wantCause: "TestHang"},
		{name: "ACommandOfARunnerThatReportsNoStart", command: "sh -c 'sleep 30; true' suite::hangs; true", counter: "exit-code", quietAfter: 1200 * time.Millisecond, timeoutSec: 2, want: "suite::hangs", wantCause: "suite::hangs"},
		{name: "ATestThatNextestRepeatsAsSlow", command: repeatedSlow, counter: "nextest", quietAfter: 700 * time.Millisecond, timeoutSec: 2, want: "suite::hangs", wantCause: "suite::hangs"},
		{name: "ASilenceThatOutputEnded", command: "sleep 0.8; while :; do echo tick; sleep 0.02; done", counter: "exit-code", quietAfter: 500 * time.Millisecond, timeoutSec: 2, want: "sleep 0.8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			var stderr bytes.Buffer
			request := testRequest{root: dir, stderr: &stderr, timeoutUnit: time.Second, quietAfter: tt.quietAfter, pipeWaitDelay: defaultPipeWaitDelay}
			run := tierRun{tier: gateslot.Tier{Command: tt.command, Counter: tt.counter, TimeoutMin: tt.timeoutSec}, invocations: []invocation{{dir: dir}}}
			// recorded is the quiet line of the latest phase the run recorded, and reports counts those that held one.
			recorded, reports := "", 0
			request.phase = func(phase runPhase) {
				recorded = phase.Quiet
				if phase.Quiet != "" {
					reports++
				}
			}

			result := runTierUnlisted(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

			if !result.record.TimedOut {
				t.Fatalf("runTier() = exit %d, refusal %q; want a timed-out run", result.record.ExitCode, result.refusal)
			}
			if !strings.Contains(stderr.String(), "gate test: tier0 has printed nothing for ") || !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("runTier() stderr = %q; want a line on the silence that names %q", stderr.String(), tt.want)
			}
			if reports == 0 {
				t.Error("runTier() recorded no phase holding a quiet line; want one")
			}
			if tt.wantCause == "" {
				if recorded != "" {
					t.Errorf("runTier() last recorded quiet line = %q; want none once output resumed", recorded)
				}
				if slices.ContainsFunc(result.causes, func(cause string) bool { return strings.Contains(cause, "has printed nothing for") }) {
					t.Errorf("runTier() causes = %q; want none on a silence that had ended", result.causes)
				}
				return
			}
			if !strings.Contains(recorded, tt.want) {
				t.Errorf("runTier() last recorded quiet line = %q; want one naming %q", recorded, tt.want)
			}
			if !slices.ContainsFunc(result.causes, func(cause string) bool { return strings.Contains(cause, tt.wantCause) }) {
				t.Errorf("runTier() causes = %q; want one naming %q", result.causes, tt.wantCause)
			}
		})
	}
}

func TestRunTierMemoryGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell loop")
	}

	const shortage = "resource temporarily unavailable"
	const (
		overCapLine  = "lym gate: memory guard: killed the test binary pkg.test (pid 42): it held 5000 MB, over gate.memory_quit_mb's 4096 MB"
		pressureLine = "lym gate: memory guard: killed the test binary pkg.test (pid 42): other load filled the memory limit of /user.slice"
	)
	// killedPackageEvents are what go test reports for the package of a killed binary.
	killedPackageEvents := []string{
		`{"Action":"output","Package":"example.com/m/p","Test":"TestHog","Output":"signal: killed\n"}`,
		`{"Action":"fail","Package":"example.com/m/p"}`,
	}
	tests := []struct {
		name string
		// guarding is whether the request turns the memory guard on.
		guarding bool
		// slicePressure has the guard report a slice-pressure kill instead of a kill over the cap.
		slicePressure bool
		// events are further test events the command prints.
		events     []string
		wantKilled bool
		// wantRerun is whether the result is marked for the slice-pressure rerun.
		wantRerun  bool
		wantStarts int32
		// args are the call's words, and wantPartial whether the record then marks its peaks partial.
		args        []string
		wantPartial bool
		// wantMissing is what the record says of the packages with no peak.
		wantMissing []gateslot.MissingPeaks
	}{
		{
			name: "AGuardKillFailsACommandThatExitedZero", guarding: true, wantKilled: true, wantStarts: 1,
			events: []string{
				`{"Action":"start","Package":"example.com/m/cached"}`,
				`{"Action":"output","Package":"example.com/m/cached","Output":"ok  \texample.com/m/cached\t(cached)\n"}`,
				`{"Action":"pass","Package":"example.com/m/cached"}`,
				`{"Action":"start","Package":"example.com/m/broken"}`,
				`{"Action":"fail","Package":"example.com/m/broken","FailedBuild":"example.com/m/broken"}`,
			},
			wantMissing: []gateslot.MissingPeaks{
				{Reason: peakNotBuilt, Packages: []string{"example.com/m/broken"}},
				{Reason: peakCached, Packages: []string{"example.com/m/cached"}},
			},
		},
		{
			name: "ASlicePressureKillMarksTheRunForARerun", guarding: true, slicePressure: true, wantKilled: true, wantRerun: true, wantStarts: 1,
			args: []string{"-run=TestHog"}, wantPartial: true,
		},
		{
			name: "TheKilledPackagesOwnFailureKeepsTheRerun", guarding: true, slicePressure: true,
			events: killedPackageEvents, wantKilled: true, wantRerun: true, wantStarts: 1,
		},
		{
			name: "AnotherPackagesFailureBesideASlicePressureKillIsJudged", guarding: true, slicePressure: true,
			events: append(slices.Clone(killedPackageEvents), `{"Action":"fail","Package":"example.com/m/other"}`), wantKilled: true, wantStarts: 1,
		},
		{
			name: "AFailedTestBesideASlicePressureKillIsJudged", guarding: true, slicePressure: true,
			events: []string{`{"Action":"fail","Package":"example.com/m/p","Test":"TestOther"}`}, wantKilled: true, wantStarts: 1,
		},
		{name: "NoGuardLeavesAPassingCommandPassing", guarding: false, wantKilled: false, wantStarts: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			wantLine := overCapLine
			if tt.slicePressure {
				wantLine = pressureLine
			}
			wantKill := gateslot.GuardKill{Binary: "pkg.test", PID: 42, Dir: "/work/p", HeldMB: 5000, SlicePressure: tt.slicePressure}
			killed := filepath.Join(dir, "killed")
			command := "echo " + shortage
			if tt.guarding {
				// printf takes each event verbatim, where echo would expand the JSON's own escapes.
				events := append([]string{`{"Action":"run","Package":"example.com/m/p","Test":"TestHog"}`}, tt.events...)
				command = fmt.Sprintf(`printf '%%s\n' '%s'; until [ -f %q ]; do sleep 0.01; done; echo %s`, strings.Join(events, "' '"), killed, shortage)
			}
			var starts atomic.Int32
			var stderr bytes.Buffer
			request := testRequest{
				root: dir, stderr: &stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay, memoryGuarding: tt.guarding,
				args: tt.args,
				memoryGuardFor: func(context.Context, int) gaterun.GuardReport {
					starts.Add(1)
					fmt.Fprintln(&stderr, wantLine)
					if err := os.WriteFile(killed, nil, 0o644); err != nil {
						t.Error(err)
					}
					return gaterun.GuardReport{
						Kills: []gaterun.GuardKill{{Line: wantLine, Killed: wantKill}},
						Peaks: gaterun.MemoryPeaks{Dirs: map[string]int64{filepath.Join(dir, "p"): 5000<<20 - 1, "/elsewhere": 1 << 20}},
					}
				},
			}
			run := tierRun{
				number:      0,
				tier:        gateslot.Tier{Command: command, Counter: counterGoJSON, TimeoutMin: 1},
				invocations: []invocation{{dir: dir}},
			}

			result := runTierUnlisted(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

			if got := starts.Load(); got != tt.wantStarts {
				t.Errorf("runTier() built the memory guard %d times; want %d", got, tt.wantStarts)
			}
			if result.memoryStopped != tt.wantKilled {
				t.Errorf("runTier() memoryStopped = %v; want %v", result.memoryStopped, tt.wantKilled)
			}
			if !tt.wantKilled {
				if result.record.ExitCode != 0 || stderr.Len() != 0 || result.record.GuardKills != nil {
					t.Errorf("runTier() exit = %d, stderr = %q, record guard kills = %+v; want exit 0, no stderr and no kill",
						result.record.ExitCode, stderr.String(), result.record.GuardKills)
				}
				if missing := result.record.MissingPeaks; len(missing) != 1 || missing[0].Reason != gaterun.PeaksUnguarded || result.record.PackagePeaks != nil {
					t.Errorf("runTier() record peaks = %+v, missing %+v; want none, since no guard ran", result.record.PackagePeaks, missing)
				}
				return
			}
			if want := []gateslot.PackagePeak{{Package: "p", PeakMB: 5000}}; !slices.Equal(result.record.PackagePeaks, want) {
				t.Errorf("runTier() record peaks = %+v; want %+v", result.record.PackagePeaks, want)
			}
			if !reflect.DeepEqual(result.record.MissingPeaks, tt.wantMissing) || result.record.PeaksPartial != tt.wantPartial {
				t.Errorf("runTier() record missing peaks = %+v, partial %v; want %+v and %v",
					result.record.MissingPeaks, result.record.PeaksPartial, tt.wantMissing, tt.wantPartial)
			}
			if result.record.ExitCode != 1 {
				t.Errorf("runTier() exit = %d; want 1 for a command that exited 0 after a guard kill", result.record.ExitCode)
			}
			if want := []gateslot.GuardKill{wantKill}; !slices.Equal(result.record.GuardKills, want) {
				t.Errorf("runTier() record guard kills = %+v; want %+v", result.record.GuardKills, want)
			}
			if !slices.Contains(result.causes, wantLine) || !strings.Contains(stderr.String(), wantLine) || !strings.Contains(string(result.log), wantLine+"\n") {
				t.Errorf("runTier() causes = %q, stderr = %q, log = %q; want the kill line %q in each", result.causes, stderr.String(), result.log, wantLine)
			}
			if result.slicePressure != tt.wantRerun || stoppedOnSlicePressure(result) != tt.wantRerun {
				t.Errorf("runTier() slicePressure = %v, stoppedOnSlicePressure() = %v; want %v for both", result.slicePressure, stoppedOnSlicePressure(result), tt.wantRerun)
			}
			if !slices.ContainsFunc(result.causes, func(cause string) bool {
				return strings.Contains(cause, "example.com/m/p") && strings.Contains(cause, "TestHog")
			}) {
				t.Errorf("runTier() causes = %q; want one naming the test TestHog that was running in example.com/m/p", result.causes)
			}
			if resourceShortage(result.log) == "" {
				t.Fatalf("runTier() log = %q; want it to hold the shortage marker the command printed", result.log)
			}
			if got := failedOnShortage(result); got != "" {
				t.Errorf("failedOnShortage() = %q; want none, so a run the guard killed is never rerun", got)
			}
		})
	}
}

func TestRunTierStartFailureKeepsTheShellRefusal(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell")
	}

	tests := []struct {
		name     string
		memoryMB int
		want     []string
		wantNot  string
	}{
		{name: "UnderAMemoryCapTheShellRefusalStands", memoryMB: 64, want: []string{"could not start the shell for tier0"}, wantNot: "memory_mb"},
		{name: "WithNoCapTheShellRefusalStands", want: []string{"could not start the shell for tier0"}, wantNot: "memory_mb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			missing := filepath.Join(t.TempDir(), "missing")
			request := testRequest{root: t.TempDir(), timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
			run := tierRun{
				number:      0,
				tier:        gateslot.Tier{Command: "true", Counter: counterGoJSON, TimeoutMin: 1, MemoryMB: tt.memoryMB},
				invocations: []invocation{{dir: missing}},
			}

			result := runTier(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

			for _, want := range tt.want {
				if !strings.Contains(result.refusal, want) {
					t.Errorf("runTier() refusal = %q; want it to hold %q", result.refusal, want)
				}
			}
			if tt.wantNot != "" && strings.Contains(result.refusal, tt.wantNot) {
				t.Errorf("runTier() refusal = %q; want it without %q", result.refusal, tt.wantNot)
			}
		})
	}
}

func TestRunTierNoTestNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell case")
	}

	const summary = "Passed!  - Failed:     0, Passed:     1, Skipped:     0, Total:     1, Duration: 1 s - ran.dll (net8.0)"
	command := "case \"{targets}\" in *ran*) echo '" + summary + "';; *bad*) exit 3;; *) echo 'Restored the project';; esac"
	// notice builds the expected line; project "{dir}" stands for the invocation's run directory.
	notice := func(project, classes string) string {
		return "gate test: tier0 ran no test of " + project + classes + ": dotnet test exited 0 and reported no test, and its output held no test summary the gate can read, as it does for a project the build step does not build and for one that sets IsTestProject false unless an MSBuild property is passed, so the gate's pass covers none of its tests; the gate reads only the invocation's total, so it cannot tell which, names no property and sees no skip inside an invocation that ran some test; way forward: check that the solution the build step builds lists the project and builds it; when its project file has an IsTestProject condition, those tests must run and the hub's gate.refuse_raw does not list dotnet test, run them by hand with dotnet test <project> -p:<property>=true, the property that condition names, and check that the run's summary line reports them; otherwise report the skipped tests to your parent"
	}
	const unbuilt = "gate test: tier0 ran no test of new/new.csproj: dotnet test exited 0, but the project was never built, since its directory holds no obj/project.assets.json, as when the solution the build step builds does not list it; way forward: run dotnet sln add new/new.csproj, naming the solution file too when the directory holds several, then re-run the same command"
	const leftOut = "gate test: tier0 ran no test of e2e/a.spec.ts: the run passed and reported no test, as it does when the include patterns of its config leave the files out, so the gate's pass covers none of their tests; way forward: when no other tier runs them, add the files to those patterns, then re-run the same command"
	const deselected = "gate test: tier0 ran no test of tests/test_a.py: the run passed and reported no test, as it does when the files hold nothing its config collects, or the options of the run deselect every test, so the gate's pass covers none of their tests; way forward: when no other tier runs them, check that the files hold tests the config collects and that neither the tier's command nor the words after \"--\" deselect them all, then re-run the same command"
	const unlisted = "gate test: tier0 cannot test old/ran.csproj: the build step builds All.sln, which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: run dotnet sln add old/ran.csproj, naming the solution file too when the directory holds several, then re-run the same command"
	const unlistedInDir = "gate test: tier0 cannot test ran.csproj: the build step builds all/All.slnx, which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: run dotnet sln add ran.csproj, naming the solution file too when the directory holds several, then re-run the same command"
	const noBuild = " # dotnet test --no-build"
	// builtOnce is a project that some earlier build left output of, and a solution that lists only another one.
	builtOnce := map[string]string{
		"old/ran.csproj": "<Project />", "old/obj/project.assets.json": "{}", "all/all.csproj": "<Project />",
		"All.sln": `= "all", "all\all.csproj", "{1}"`,
	}
	// secondSolution is a solution, ran.slnx, that lists a test project besides the one of All.slnx and Fast.slnf.
	secondSolution := map[string]string{
		"All.slnx": `<Solution><Project Path="all/all.csproj" /></Solution>`, "all/all.csproj": "<Project />",
		"all/AllTests.cs":   "namespace All;\npublic class AllTests { [Test] public void Runs() { } }\n",
		"ran.slnx":          `<Solution><Project Path="all/all.csproj" /><Project Path="tool/tool.csproj" /></Solution>`,
		"tool/tool.csproj":  "<Project />",
		"tool/ToolTests.cs": "namespace Tool;\npublic class ToolTests { [Test] public void Runs() { } }\n",
		"Fast.slnf":         `{"solution":{"path":"ran.slnx","projects":["all\\all.csproj"]}}`,
		"ran.slnf":          `{"solution":{"path":"ran.slnx","projects":["tool\\tool.csproj"]}}`,
		"commented.slnf":    `{"solution":{"path":"ran.slnx","projects":["all\\all.csproj"] /* ran */}}`,
	}
	// configured is a solution that builds the project ran in Release and the project off in Debug alone.
	// Its Fast configuration builds the project ran in Release too.
	configured := map[string]string{
		"ran/ran.csproj": "<Project />", "off/ran.csproj": "<Project />", "ran/AllTests.cs": secondSolution["all/AllTests.cs"],
		"All.sln": "Project(\"{F}\") = \"ran\", \"ran\\ran.csproj\", \"{A1}\"\nEndProject\n" +
			"Project(\"{F}\") = \"off\", \"off\\ran.csproj\", \"{B2}\"\nEndProject\n" +
			"\t\t{A1}.Debug|Any CPU.ActiveCfg = Debug|Any CPU\n\t\t{A1}.Debug|Any CPU.Build.0 = Debug|Any CPU\n" +
			"\t\t{A1}.Release|Any CPU.ActiveCfg = Release|Any CPU\n\t\t{A1}.Release|Any CPU.Build.0 = Release|Any CPU\n" +
			"\t\t{A1}.Fast|Any CPU.ActiveCfg = Release|Any CPU\n\t\t{A1}.Fast|Any CPU.Build.0 = Release|Any CPU\n" +
			"\t\t{B2}.Debug|Any CPU.ActiveCfg = Debug|Any CPU\n\t\t{B2}.Debug|Any CPU.Build.0 = Debug|Any CPU\n" +
			"\t\t{B2}.Release|Any CPU.ActiveCfg = Release|Any CPU\n" +
			"\t\t{B2}.Release|x64.ActiveCfg = Release|x64\n\t\t{B2}.Release|x64.Build.0 = Release|x64\n",
		"All.slnx": `<Solution><Folder Name="/ran/"><Project Path="ran/ran.csproj" /></Folder>` +
			`<Project Path="off/ran.csproj"><Build Solution="Release|*" Project="false" /></Project></Solution>`,
		"own/ran.csproj": "<Project><PropertyGroup><Configuration>Release</Configuration></PropertyGroup></Project>",
	}
	// noReleaseLine declares Release and gives the project off no line in it.
	noReleaseLine := map[string]string{
		"ran/ran.csproj": "<Project />", "off/ran.csproj": "<Project />",
		"All.sln": "Project(\"{F}\") = \"ran\", \"ran\\ran.csproj\", \"{A1}\"\nEndProject\n" +
			"Project(\"{F}\") = \"off\", \"off\\ran.csproj\", \"{B2}\"\nEndProject\n" +
			"\tGlobalSection(SolutionConfigurationPlatforms) = preSolution\n\t\tRelease|Any CPU = Release|Any CPU\n\tEndGlobalSection\n" +
			"\t\t{A1}.Release|Any CPU.ActiveCfg = Release|Any CPU\n\t\t{A1}.Release|Any CPU.Build.0 = Release|Any CPU\n" +
			"\t\t{B2}.Debug|Any CPU.ActiveCfg = Debug|Any CPU\n\t\t{B2}.Debug|Any CPU.Build.0 = Debug|Any CPU\n",
	}
	// referencedWithoutLine is noReleaseLine whose project ran references off.
	referencedWithoutLine := maps.Clone(noReleaseLine)
	referencedWithoutLine["ran/ran.csproj"] = `<Project><ItemGroup><ProjectReference Include="..\off\ran.csproj" /></ItemGroup></Project>`
	// switchedOffBehindFilter switches the referenced project off in the solution, under a filter that lists only ran.
	switchedOffBehindFilter := maps.Clone(referencedWithoutLine)
	switchedOffBehindFilter["All.sln"] += "\t\t{B2}.Release|Any CPU.ActiveCfg = Release|Any CPU\n"
	switchedOffBehindFilter["ran.slnf"] = `{"solution":{"path":"All.sln","projects":["ran\\ran.csproj"]}}`
	// ownPlatforms is solutions whose platforms are x64 and x86, which build the project off for x86 alone.
	ownPlatforms := map[string]string{
		"off/ran.csproj": "<Project />",
		"All.sln": "Project(\"{F}\") = \"off\", \"off\\ran.csproj\", \"{B2}\"\nEndProject\n" +
			"\tGlobalSection(SolutionConfigurationPlatforms) = preSolution\n\t\tRelease|x64 = Release|x64\n\t\tRelease|x86 = Release|x86\n\tEndGlobalSection\n" +
			"\t\t{B2}.Release|x64.ActiveCfg = Release|x64\n" +
			"\t\t{B2}.Release|x86.ActiveCfg = Release|x86\n\t\t{B2}.Release|x86.Build.0 = Release|x86\n",
		"All.slnx": `<Solution><Configurations><Platform Name="x64" /><Platform Name="x86" /></Configurations>` +
			`<Project Path="off/ran.csproj"><Build Solution="*|x64" Project="false" /></Project></Solution>`,
	}
	// filteredOut is configured with a solution filter over All.sln, and a test in the project off.
	filteredOut := maps.Clone(configured)
	filteredOut["off/OffTests.cs"] = secondSolution["tool/ToolTests.cs"]
	filteredOut["ran.slnf"] = `{"solution":{"path":"All.sln","projects":["ran\\ran.csproj","off\\ran.csproj"]}}`
	switchedOff := func(solution string) string {
		return "gate test: tier0 cannot test off/ran.csproj: the build step builds " + solution + ", which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: make the solution build off/ran.csproj in the configuration of the build step, with a Build.0 line in a .sln file or without <Build Project=\"false\" /> in a .slnx file, then re-run the same command"
	}
	otherConfiguration := "gate test: tier0 cannot test ran/ran.csproj: the build step builds the configuration Release, and the tier's command builds nothing and tests the configuration Debug, so it would test old binaries or none; way forward: name one configuration in both " +
		gateslot.BuildStep{Command: "dotnet build"}.KeyName() + ".command and gate.tiers.tier0.command, such as -c Release, with \"lym config gate\" from the prime" + roleClause
	const unlistedBySolution = "gate test: tier0 cannot test tool/tool.csproj: the build step builds All.slnx, which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: run dotnet sln add tool/tool.csproj, naming the solution file too when the directory holds several, then re-run the same command"
	const unbuiltInSolution = "gate test: tier0 ran no test of all/all.csproj: dotnet test exited 0, but the project was never built, since no obj/project.assets.json stands in the directory of any project named here, as when the build step does not build All.slnx; way forward: have the build step build it, then re-run the same command"
	const unlistedByFilter = "gate test: tier0 cannot test tool/tool.csproj: the build step builds Fast.slnf, which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: have the command of "
	noMatchRecording, err := filepath.Abs(filepath.Join(dotnetTestRecordingsDir, "vstest-no-match.txt"))
	if err != nil {
		t.Fatal(err)
	}
	exitZeroRecording := filepath.Join(filepath.Dir(noMatchRecording), "property-exit-zero.txt")
	// saysNoMatch makes the command also print what VSTest prints on a filter that matches nothing.
	saysNoMatch := "; cat '" + noMatchRecording + "'"
	filtered := func(others, wayForward string) string {
		return "gate test: tier0 ran no test of slow.csproj: dotnet test exited 0 and no test of slow.csproj matched the filter among the words after \"--\"; " + others + "; way forward: " + wayForward
	}
	tests := []struct {
		name        string
		counter     string
		invocations []invocation
		// files are the files of the run directory.
		files map[string]string
		// args are the call's own words after `--`, and otherTiers the declared tiers the call does not run.
		args       []string
		otherTiers []int
		// commandTail is appended to the tier's command.
		commandTail string
		// build is the command of the tier's build step, empty for a tier with none.
		build string
		// hubEnv holds the hub env module's variables.
		hubEnv map[string]string
		// wantExit is the tier's exit code.
		wantExit int
		want     []string
	}{
		{
			name: "ACallerFilterThatMatchesNoTestNamesTheTiersTheCallDoesNotRun", counter: counterVSTest,
			invocations: []invocation{{targets: []string{"slow.csproj"}}}, args: []string{"--filter", "FullyQualifiedName~Ns.Slow"}, otherTiers: []int{1, 3},
			commandTail: saysNoMatch,
			want: []string{filtered("the hub also declares tier1, tier3, which this call does not run, and the test may belong to one of them",
				"run the test through the tier that holds it, with lym gate test --tier <N> <its package or test project> -- <args> and the same words after \"--\"")},
		},
		{
			name: "ACallerFilterInAHubWithNoOtherTierNamesTheFilter", counter: counterVSTest,
			invocations: []invocation{{targets: []string{"slow.csproj"}}}, args: []string{"-p:VSTestTestCaseFilter=Name=X"},
			commandTail: saysNoMatch,
			want:        []string{filtered("the hub declares no tier besides those this call runs", "check that the filter selects a test of the project, then re-run the same command")},
		},
		{
			name: "ACallerFilterIsNotBlamedWithoutASummaryToRead", counter: counterVSTest,
			invocations: []invocation{{targets: []string{"slow.csproj"}}}, args: []string{"--filter", "FullyQualifiedName~Ns.Slow"},
			want: []string{notice("slow.csproj", "")},
		},
		{
			name: "ARunThatSaysItFoundNoTestHasASummaryToRead", counter: counterVSTest,
			invocations: []invocation{{targets: []string{"slow.csproj"}}}, commandTail: saysNoMatch,
			want: []string{strings.Replace(notice("slow.csproj", ""), ", and its output held no test summary the gate can read", "", 1)},
		},
		{name: "AProjectThatReportsATestPrintsNoLine", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran.csproj"}}}},
		{
			name:    "ANarrowedProjectThatReportsNoTestIsNamedWithItsClassFilter",
			counter: counterVSTest,
			invocations: []invocation{
				{targets: []string{"ran.csproj"}},
				{targets: []string{"slow.csproj"}, terms: []string{"FullyQualifiedName~Ns.SlowA", "FullyQualifiedName~Ns.SlowB"}, partial: true},
			},
			want: []string{notice("slow.csproj", " under the class filter FullyQualifiedName~Ns.SlowA|FullyQualifiedName~Ns.SlowB")},
		},
		{name: "AWholeRunThatReportsNoTestIsNamed", counter: counterVSTest, invocations: []invocation{{targets: []string{"all.sln"}}}, want: []string{notice("all.sln", "")}},
		{name: "AnInvocationWithNoTargetsNamesItsRunDirectory", counter: counterVSTest, invocations: []invocation{{}}, want: []string{notice("{dir}", "")}},
		{
			name: "AProjectThatWasNeverBuiltFailsTheRun", counter: counterVSTest, invocations: []invocation{{targets: []string{"new/new.csproj"}}},
			files: map[string]string{"new/new.csproj": "<Project />"}, wantExit: 1, want: []string{unbuilt},
		},
		{
			name: "ABuiltProjectWithNoTestPasses", counter: counterVSTest, invocations: []invocation{{targets: []string{"new/new.csproj"}}},
			files: map[string]string{"new/new.csproj": "<Project />", "new/obj/project.assets.json": "{}"}, want: []string{notice("new/new.csproj", "")},
		},
		{
			name: "AProjectWhoseBuildOutputIsElsewherePasses", counter: counterVSTest, invocations: []invocation{{targets: []string{"new/new.csproj"}}},
			files: map[string]string{"new/new.csproj": "<Project />", "Directory.Build.props": "<UseArtifactsOutput>true</UseArtifactsOutput>"},
			want:  []string{notice("new/new.csproj", "")},
		},
		{
			name: "AProjectWhoseCommandMovesTheBuildOutputPasses", counter: counterVSTest, invocations: []invocation{{targets: []string{"new/new.csproj"}}},
			files: map[string]string{"new/new.csproj": "<Project />"}, commandTail: " # --artifacts-path out",
			want: []string{notice("new/new.csproj", "")},
		},
		{
			name: "AProjectOutsideTheBuiltSolutionFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: builtOnce, commandTail: noBuild, build: "dotnet tool restore && dotnet restore && dotnet build All.sln -m", wantExit: 1, want: []string{unlisted},
		},
		{
			name: "AProjectOfTheRunDirectoryOutsideTheBuiltSolutionFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"."}}},
			files: map[string]string{
				"ran.csproj": "<Project />", "all/all.csproj": "<Project />", "all/All.slnx": `<Solution><Project Path="all.csproj" /></Solution>`,
			},
			commandTail: noBuild, build: "dotnet build all/All.slnx", wantExit: 1, want: []string{unlistedInDir},
		},
		{
			name: "AProjectOutsideTheSolutionOfTheBuildDirectoryFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"old"}}},
			files: builtOnce, commandTail: noBuild, build: "dotnet build -c Release", wantExit: 1, want: []string{unlisted},
		},
		{
			name: "AProjectWhoseTestProcessEndedEarlyWithExitZeroFails", counter: counterVSTest,
			invocations: []invocation{{targets: []string{"ran.csproj"}}}, commandTail: "; cat '" + exitZeroRecording + "'", wantExit: 1,
			want: []string{endedEarlyLine(0, []string{"P.dll"})},
		},
		{
			name: "AProjectOutsideTheSolutionOfABlockCommandFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: builtOnce, commandTail: noBuild, build: "# restore first\ndotnet restore\ndotnet build All.sln \\\n  -m\n", wantExit: 1, want: []string{unlisted},
		},
		{
			name: "AProjectTheTestedSolutionFilterLeavesOutOfItsBuildRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran.slnf"}}},
			files: filteredOut, commandTail: noBuild + " -c Release", build: "dotnet build All.sln -c Release",
		},
		{
			name: "AProjectBuiltInAnotherConfigurationFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran/ran.csproj"}}},
			files: configured, commandTail: noBuild, build: "dotnet build All.sln -c Release", wantExit: 1, want: []string{otherConfiguration},
		},
		{
			name: "ASolutionBuiltInAnotherConfigurationFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"All.slnx"}}},
			files: configured, commandTail: noBuild, build: "dotnet build All.slnx -p:Configuration=Release", wantExit: 1, want: []string{otherConfiguration},
		},
		{
			name: "AProjectTheSolutionBuildsInTheTestedConfigurationRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran/ran.csproj"}}},
			files: configured, commandTail: noBuild + " --configuration Release", build: "dotnet build All.sln --configuration=Fast",
		},
		{
			name: "AProjectThatSetsItsConfigurationRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"own/ran.csproj"}}},
			files: configured, commandTail: noBuild, build: "dotnet build own -c Release",
		},
		{
			name: "AProjectTheSolutionListsButDoesNotBuildFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: configured, commandTail: noBuild + " -c Release", build: "dotnet build All.sln -c Release", wantExit: 1, want: []string{switchedOff("All.sln")},
		},
		{
			name: "AProjectNotBuiltInTheHubEnvsConfigurationFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: configured, commandTail: noBuild, build: "dotnet build All.sln", hubEnv: map[string]string{"Configuration": "Release"},
			wantExit: 1, want: []string{switchedOff("All.sln")},
		},
		{
			name: "AProjectAnXMLSolutionListsButDoesNotBuildFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: configured, commandTail: noBuild + " -c Release", build: "dotnet build All.slnx -c Release", wantExit: 1, want: []string{switchedOff("All.slnx")},
		},
		{
			name: "AProjectWithNoLineForTheBuiltPairFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: noReleaseLine, commandTail: noBuild + " -c Release", build: "dotnet build All.sln -c Release", wantExit: 1, want: []string{switchedOff("All.sln")},
		},
		{
			name: "AProjectWithNoLineThatABuiltOneReferencesRunsInTheDefaultConfiguration", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: referencedWithoutLine, commandTail: noBuild, build: "dotnet build All.sln -c Release",
		},
		{
			name: "AReferencedProjectThatAFiltersSolutionSwitchesOffFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: switchedOffBehindFilter, commandTail: noBuild + " -c Release", build: "dotnet build ran.slnf -c Release", wantExit: 1,
			want: []string{"gate test: tier0 cannot test off/ran.csproj: the build step builds ran.slnf, which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: have the command of " +
				gateslot.BuildStep{Command: "dotnet build ran.slnf"}.KeyName() + " build it, with \"lym config gate\" from the prime" + roleClause},
		},
		{
			name: "AProjectNotBuiltForTheFirstPlatformOfASolutionFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: ownPlatforms, commandTail: noBuild + " -c Release", build: "dotnet build All.sln -c Release", wantExit: 1, want: []string{switchedOff("All.sln")},
		},
		{
			name: "AProjectNotBuiltForTheFirstPlatformOfAnXMLSolutionFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: ownPlatforms, commandTail: noBuild + " -c Release", build: "dotnet build All.slnx -c Release", wantExit: 1, want: []string{switchedOff("All.slnx")},
		},
		{
			name: "AProjectTheSolutionBuildsInThisConfigurationRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"off/ran.csproj"}}},
			files: configured, commandTail: noBuild, build: "dotnet build All.sln && dotnet build All.slnx",
		},
		{
			name: "AProjectABuiltOneReferencesRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: map[string]string{
				"old/ran.csproj": "<Project />", "All.slnx": `<Solution><Project Path="all/all.csproj" /></Solution>`,
				"all/all.csproj": `<Project><ItemGroup><ProjectReference Include="..\old\ran.csproj" /></ItemGroup></Project>`,
			},
			commandTail: noBuild, build: "dotnet build All.slnx",
		},
		{
			name: "AProjectABuiltOneReferencesThroughAPropertyRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: map[string]string{
				"old/ran.csproj": "<Project />", "All.slnx": `<Solution><Project Path="all/all.csproj" /></Solution>`,
				"all/all.csproj": `<Project><ItemGroup><ProjectReference Include="$(RepoRoot)\src\..\old\ran.csproj" /></ItemGroup></Project>`,
			},
			commandTail: noBuild, build: "dotnet build All.slnx",
		},
		{
			name: "AProjectNoBuiltOneReferencesFailsBesideReferencesThroughProperties", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: map[string]string{
				"old/ran.csproj": "<Project />", "lib/lib.csproj": "<Project />", "All.sln": builtOnce["All.sln"],
				"all/all.csproj": `<Project><ItemGroup><ProjectReference Include="$(SolutionDir)lib\lib.csproj" />` +
					`<ProjectReference Include="$(MSBuildProjectDirectory)\..\lib\lib.csproj;$(SolutionDir)..\lib\lib.csproj" /></ItemGroup></Project>`,
			},
			commandTail: noBuild, build: "dotnet build All.sln", wantExit: 1, want: []string{unlisted},
		},
		{
			name: "AProjectTheBuildNamesBesideTheSolutionRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: builtOnce, commandTail: noBuild, build: "dotnet build All.sln && dotnet build old",
		},
		{
			name: "ASolutionWithATestProjectOutsideTheBuiltOneFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran.slnx"}}},
			files: secondSolution, commandTail: noBuild, build: "dotnet build All.slnx", wantExit: 1, want: []string{unlistedBySolution},
		},
		{
			name: "ASolutionFilterWithATestProjectOutsideTheBuiltSolutionFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran.slnf"}}},
			files: secondSolution, commandTail: noBuild, build: "dotnet build All.slnx", wantExit: 1, want: []string{unlistedBySolution},
		},
		{
			name: "ASolutionWithATestProjectOutsideTheBuiltFilterFailsWithoutARun", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran.slnx"}}},
			files: secondSolution, commandTail: noBuild, build: "dotnet build Fast.slnf", wantExit: 1,
			want: []string{unlistedByFilter + gateslot.BuildStep{Command: "dotnet build Fast.slnf"}.KeyName() + " build it, with \"lym config gate\" from the prime" + roleClause},
		},
		{
			name: "ASolutionWhoseTestProjectsTheBuildNamesRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran.slnx"}}},
			files: secondSolution, commandTail: noBuild, build: "dotnet build All.slnx && dotnet build tool",
		},
		{
			name: "ASolutionFilterWithACommentIsNotJudged", counter: counterVSTest, invocations: []invocation{{targets: []string{"ran.csproj", "commented.slnf"}}},
			files: secondSolution, commandTail: noBuild, build: "dotnet build All.slnx",
		},
		{
			name: "ASolutionWithAProjectAScriptedBuildNeverBuiltFailsTheRun", counter: counterVSTest, invocations: []invocation{{targets: []string{"All.slnx"}}},
			files: secondSolution, commandTail: noBuild, build: "./build.sh", wantExit: 1, want: []string{unbuiltInSolution},
		},
		{
			name: "AProjectOutsideAScriptedBuildRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: builtOnce, commandTail: noBuild, build: "./build.sh All.sln",
		},
		{
			name: "AProjectTheTestCommandBuildsRuns", counter: counterVSTest, invocations: []invocation{{targets: []string{"old/ran.csproj"}}},
			files: builtOnce, commandTail: " # dotnet test", build: "dotnet build All.sln",
		},
		{
			name: "ANarrowedPytestShareThatReportsNoTestIsNamed", counter: counterPytest,
			invocations: []invocation{{targets: []string{"tests/test_a.py"}, share: true}}, want: []string{deselected},
		},
		{
			name: "ANarrowedVitestShareThatReportsNoTestIsNamed", counter: counterVitest,
			invocations: []invocation{{targets: []string{"e2e/a.spec.ts"}, share: true}}, want: []string{leftOut},
		},
		{name: "AFailingInvocationPrintsNoLine", counter: counterVSTest, invocations: []invocation{{targets: []string{"bad.csproj"}}}, wantExit: 3},
		{name: "AGoJSONRunPrintsNoLine", counter: counterGoJSON, invocations: []invocation{{targets: []string{"slow"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			plankit.WriteTree(t, dir, tt.files)
			for i := range tt.invocations {
				tt.invocations[i].dir = dir
			}
			var stderr bytes.Buffer
			request := testRequest{root: dir, stderr: &stderr, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
			request.hubEnv.Vars = tt.hubEnv
			run := tierRun{number: 0, tier: gateslot.Tier{Command: command + tt.commandTail, Counter: tt.counter, TimeoutMin: 1}, invocations: tt.invocations, args: tt.args, otherTiers: tt.otherTiers, build: gateslot.BuildStep{Command: tt.build}}

			result := runTierUnlisted(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

			if result.refusal != "" || result.record.ExitCode != tt.wantExit {
				t.Fatalf("runTier() = refusal %q, exit %d; want exit %d and no refusal", result.refusal, result.record.ExitCode, tt.wantExit)
			}
			var want []string
			for _, line := range tt.want {
				want = append(want, strings.ReplaceAll(line, "{dir}", dir))
			}
			got := strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
			if stderr.Len() == 0 {
				got = nil
			}
			if !slices.Equal(got, want) {
				t.Errorf("runTier() stderr lines = %q; want %q", got, want)
			}
			if tt.wantExit != 0 && !slices.Equal(result.causes, want) {
				t.Errorf("runTier() causes = %q; want %q", result.causes, want)
			}
			for _, line := range want {
				if !strings.Contains(string(result.log), line+"\n") {
					t.Errorf("runTier() log = %q; want it to hold %q", result.log, line)
				}
			}
			// Each row with words after "--" filters for a test that the command does not report.
			if tt.args != nil {
				if got := selectionOf(result, testRequest{args: tt.args}, counterKindOf(run.tier)); got != selectionEmpty {
					t.Errorf("selectionOf(%q) = %d; want %d, no test selected", tt.args, got, selectionEmpty)
				}
			}
		})
	}
}

func TestRunTierReadsTheJUnitFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell case")
	}

	tests := []struct {
		name string
		// counter is the tier's counter, pytest when empty.
		counter string
		// recording is the file of testdata/junit the command copies, "" for a command that writes none.
		recording string
		// content is the text of the file the command copies instead of a recording.
		content string
		// treeFile is a file the run's directory holds, empty for none.
		treeFile string
		exit     int
		// namedFile makes the run write to a file the test names, which must stay after counting.
		namedFile    bool
		wantExit     int
		wantCounts   [4]int
		wantFailures []string
		// wantCauses may name the file as {file}.
		wantCauses    []string
		wantToolSkips []toolSkip
		// args are words after `--` of the call, and wantSelection the selection of the run under them.
		args          []string
		wantSelection testSelection
	}{
		{
			name: "AnOptionThatOnlyShapesOutputPicksNoTest", recording: "no-tests.xml", exit: 5,
			args: []string{"-v", "--tb=short"}, wantSelection: selectionNone,
		},
		{
			name: "AWordThatMayPickTestsAndSelectsNoneIsAnEmptyPick", recording: "no-tests.xml", exit: 5,
			args: []string{"-v", "-k", "nothing"}, wantSelection: selectionEmpty,
		},
		{name: "APassingFileCountsItsTests", recording: "passed.xml", wantCounts: [4]int{3, 2, 0, 1}},
		{
			name: "APytestCommandThatExitsZeroOverAFailedTestFails", recording: "failed.xml", wantExit: 1,
			wantCounts: [4]int{2, 1, 1, 0}, wantFailures: []string{"test_failing.test_breaks"},
			wantCauses: []string{"gate test: pytest of tier0 exited with code 0, but its JUnit XML file records a failed test"},
		},
		{
			// pytest writes one skipped test for a module that skips itself whole, and ends with its code for no test.
			name: "AModuleThatSkipsItselfWholePassesAndNamesTheProgramItLacks", exit: 5,
			content: `<testsuites name="pytest tests"><testsuite name="pytest" errors="0" failures="0" skipped="1" tests="1">` +
				`<testcase classname="" name="test_lacking" time="0.000"><skipped type="pytest.skip" message="collection skipped">` +
				`('/w/test_lacking.py', 3, 'Skipped: farmtool is not on PATH')</skipped></testcase></testsuite></testsuites>`,
			wantCounts:    [4]int{1, 0, 0, 1},
			wantToolSkips: []toolSkip{{test: "test_lacking", reason: "('/w/test_lacking.py', 3, 'Skipped: farmtool is not on PATH')"}},
		},
		{
			// Node's reporter writes both elements for a failing todo test and counts it among the suite's failures.
			name: "AFailingTodoTestCountsAsSkipped", counter: counterJUnit,
			content: `<testsuites><testsuite name="s" errors="0" tests="1" failures="1" skipped="1">` +
				`<testcase name="later" classname="test" failure="not yet"><skipped type="todo" message="true"/>` +
				`<failure type="testCodeFailure" message="not yet">not yet</failure></testcase></testsuite></testsuites>`,
			wantCounts: [4]int{1, 0, 0, 1},
		},
		{
			name: "AFailureASuiteCountsBesideItsFailingTodoTestFails", counter: counterJUnit, wantExit: 1,
			content: `<testsuites><testsuite name="s" errors="0" tests="1" failures="2" skipped="1">` +
				`<testcase name="later" classname="test"><skipped type="todo" message="true"/><failure message="not yet"/></testcase></testsuite></testsuites>`,
			wantCounts: [4]int{1, 0, 0, 1},
			wantCauses: []string{"gate test: the command of tier0 exited with code 0, but its JUnit XML file records a failure of the suite s"},
		},
		{
			name: "AFailedTestIsNamedWithTheExitCode", recording: "failed.xml", exit: 1, wantExit: 1,
			wantCounts: [4]int{2, 1, 1, 0}, wantFailures: []string{"test_failing.test_breaks"},
			wantCauses: []string{"gate test: pytest of tier0 exited with code 1"},
		},
		{
			name: "ACollectionErrorCountsAsAFailedTestNamedByItsNode", recording: "collection-error.xml", exit: 2, wantExit: 2,
			wantCounts: [4]int{1, 0, 1, 0}, wantFailures: []string{"test_broken"},
			wantCauses: []string{"gate test: pytest of tier0 exited with code 2, an interrupt"},
		},
		{name: "ARunThatCollectedNoTestPasses", recording: "no-tests.xml", exit: 5},
		{
			name: "AMissingFileFailsTheRunNamingIt", namedFile: true, wantExit: 1,
			wantCauses: []string{"gate test: tier0 wrote no readable JUnit XML file at {file}: open {file}: no such file or directory"},
		},
		{name: "AFileTheCallerNamedStaysAfterCounting", recording: "passed.xml", namedFile: true, wantCounts: [4]int{3, 2, 0, 1}},
		{name: "AVitestPassingFileCountsItsTests", counter: counterVitest, recording: "vitest-passed.xml", wantCounts: [4]int{3, 2, 0, 1}},
		{
			name: "AVitestFailedTestIsNamedByItsFileAndTitle", counter: counterVitest, recording: "vitest-failed.xml", exit: 1, wantExit: 1,
			wantCounts: [4]int{2, 1, 1, 0}, wantFailures: []string{"src/failing.test.ts.halves > breaks"},
			wantCauses: []string{"gate test: vitest of tier0 exited with code 1"},
		},
		{
			name: "AVitestFileThatFailsToLoadIsAFailedTest", counter: counterVitest, recording: "vitest-load-error.xml", exit: 1, wantExit: 1,
			wantCounts: [4]int{1, 0, 1, 0}, wantFailures: []string{"src/broken.test.ts.src/broken.test.ts"},
			wantCauses: []string{"gate test: vitest of tier0 exited with code 1"},
		},
		{
			name: "AVitestCommandThatExitsZeroOverAFailedTestFails", counter: counterVitest, recording: "vitest-failed.xml", wantExit: 1,
			wantCounts: [4]int{2, 1, 1, 0}, wantFailures: []string{"src/failing.test.ts.halves > breaks"},
			wantCauses: []string{"gate test: vitest of tier0 exited with code 0, but its JUnit XML file records a failed test"},
		},
		{name: "AVitestRunThatFoundNoTestPasses", counter: counterVitest, recording: "vitest-no-tests.xml"},
		{
			name: "AVitestRunOfATreeWithNoTestFilePasses", counter: counterVitest, recording: "vitest-no-tests.xml", exit: 1,
			treeFile: "src/a.ts",
		},
		{
			name: "AVitestRunThatFoundNoTestFailsInATreeWithATestFile", counter: counterVitest, recording: "vitest-no-tests.xml", exit: 1, wantExit: 1,
			treeFile: "lib/a.test.ts",
			wantCauses: []string{"gate test: vitest of tier0 exited with code 1, and its JUnit XML file holds no test, as when its targets match no test file; " +
				"way forward: name targets that hold test files, in the call or in gate.tiers.tier0.all_targets"},
		},
		{
			name: "AVitestRunThatFoundNoTestFailsInATreeWithAJavaScriptTestFile", counter: counterVitest, recording: "vitest-no-tests.xml", exit: 1, wantExit: 1,
			treeFile: "lib/a.test.js",
			wantCauses: []string{"gate test: vitest of tier0 exited with code 1, and its JUnit XML file holds no test, as when its targets match no test file; " +
				"way forward: name targets that hold test files, in the call or in gate.tiers.tier0.all_targets"},
		},
		{
			name: "AVitestRunThatWritesNoFileFailsNamingIt", counter: counterVitest, namedFile: true, wantExit: 1,
			wantCauses: []string{"gate test: tier0 wrote no readable JUnit XML file at {file}: open {file}: no such file or directory"},
		},
		{name: "AnyCommandsFileCountsItsTests", counter: counterJUnit, recording: "passed.xml", wantCounts: [4]int{3, 2, 0, 1}},
		{
			name: "AFailedTestOfAnyCommandIsNamedWithTheExitCode", counter: counterJUnit, recording: "failed.xml", exit: 3, wantExit: 3,
			wantCounts: [4]int{2, 1, 1, 0}, wantFailures: []string{"test_failing.test_breaks"},
			wantCauses: []string{"gate test: the command of tier0 exited with code 3"},
		},
		{
			name: "ACommandThatExitsZeroOverAFailedTestFails", counter: counterJUnit, recording: "failed.xml", wantExit: 1,
			wantCounts: [4]int{2, 1, 1, 0}, wantFailures: []string{"test_failing.test_breaks"},
			wantCauses: []string{"gate test: the command of tier0 exited with code 0, but its JUnit XML file records a failed test"},
		},
		{
			name: "ACommandThatExitsZeroOverAFailureOfTheRootAloneFails", counter: counterJUnit, recording: "root-error.xml", wantExit: 1,
			wantCauses: []string{"gate test: the command of tier0 exited with code 0, but its JUnit XML file records a failure"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.treeFile != "" {
				plankit.WriteTree(t, dir, map[string]string{tt.treeFile: ""})
			}
			copyRecording := ":"
			if tt.content != "" {
				source := filepath.Join(t.TempDir(), "content.xml")
				if err := os.WriteFile(source, []byte(tt.content), 0o644); err != nil {
					t.Fatal(err)
				}
				copyRecording = "cp '" + source + "' \"${a#*=}\""
			}
			if tt.recording != "" {
				recording, err := filepath.Abs(filepath.Join("testdata", "junit", tt.recording))
				if err != nil {
					t.Fatal(err)
				}
				copyRecording = "cp '" + recording + "' \"${a#*=}\""
			}
			command := "for a in {args}; do case \"$a\" in --junit-xml=*|--outputFile.junit=*) " + copyRecording + ";; esac; done; exit " + fmt.Sprint(tt.exit)
			file := filepath.Join(dir, "named.xml")
			counter := tt.counter
			switch counter {
			case "":
				counter = counterPytest
			case counterJUnit:
				command = "a=file={results_file}; " + copyRecording + "; exit " + fmt.Sprint(tt.exit)
			}
			run := tierRun{
				number:      0,
				tier:        gateslot.Tier{Command: command, Counter: counter, Results: resultsJUnit, TimeoutMin: 1},
				invocations: []invocation{{dir: dir}},
			}
			if tt.namedFile {
				run.junitFile = file
			}
			request := testRequest{root: dir, stderr: io.Discard, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}

			result := runTier(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

			if result.refusal != "" {
				t.Fatalf("runTier() refusal = %q; want none", result.refusal)
			}
			wantOutcome := "passed"
			if tt.wantExit != 0 {
				wantOutcome = "failed"
			}
			if tt.args != nil {
				if got := selectionOf(result, testRequest{args: tt.args}, counterKindOf(run.tier)); got != tt.wantSelection {
					t.Errorf("selectionOf(%q) = %d; want %d", tt.args, got, tt.wantSelection)
				}
			}
			record := result.record
			if record.ExitCode != tt.wantExit || record.Outcome != wantOutcome {
				t.Errorf("runTier() record exit = %d, outcome = %q; want %d, %q", record.ExitCode, record.Outcome, tt.wantExit, wantOutcome)
			}
			if got := [4]int{record.Discovered, record.Passed, record.Failed, record.Skipped}; got != tt.wantCounts {
				t.Errorf("runTier() record discovered, passed, failed, skipped = %v; want %v", got, tt.wantCounts)
			}
			var failures []string
			for _, failure := range record.Failures {
				failures = append(failures, failure.Test)
			}
			if !slices.Equal(failures, tt.wantFailures) {
				t.Errorf("runTier() record failures = %q; want %q", failures, tt.wantFailures)
			}
			var wantCauses []string
			for _, cause := range tt.wantCauses {
				wantCauses = append(wantCauses, strings.ReplaceAll(cause, "{file}", file))
			}
			if !slices.Equal(result.causes, wantCauses) {
				t.Errorf("runTier() causes = %q; want %q", result.causes, wantCauses)
			}
			if !slices.Equal(result.toolSkips, tt.wantToolSkips) {
				t.Errorf("runTier() tool skips = %+v; want %+v", result.toolSkips, tt.wantToolSkips)
			}
			_, statErr := os.Stat(file)
			if kept := statErr == nil; kept != (tt.namedFile && tt.recording != "") {
				t.Errorf("the named file kept = %v after the run; want it kept exactly when the command wrote it", kept)
			}
		})
	}
}

func TestRunTierEndsAVSTestSummaryWithItsInvocation(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the tier command is a POSIX shell case")
	}

	command := "case \"{targets}\" in *cut*) echo 'Total tests: 1';; *) echo '     Passed: 1';; esac"
	dir := t.TempDir()
	request := testRequest{root: dir, timeoutUnit: 30 * time.Second, pipeWaitDelay: defaultPipeWaitDelay}
	run := tierRun{
		tier:        gateslot.Tier{Command: command, Counter: counterVSTest, TimeoutMin: 1},
		invocations: []invocation{{dir: dir, targets: []string{"cut.csproj"}}, {dir: dir, targets: []string{"next.csproj"}}},
	}

	result := runTier(context.Background(), io.Discard, run, []string{"PATH=" + os.Getenv("PATH")}, request)

	if result.refusal != "" || result.record.Discovered != 1 || result.record.Passed != 0 {
		t.Errorf("runTier() = refusal %q, discovered %d, passed %d; want no refusal, 1 and 0", result.refusal, result.record.Discovered, result.record.Passed)
	}
}

// The reasons a run judges no code, as the end of a run holds them.
var (
	crashReason    = gateslot.Unjudged{Cause: gateslot.CauseRunnerCrash, Named: "SIGABRT"}
	pressureReason = gateslot.Unjudged{Cause: gateslot.CauseMemoryPressure}
	lostReason     = gateslot.Unjudged{Cause: gateslot.CausePrebuiltLost}
	faultReason    = gateslot.Unjudged{Cause: gateslot.CauseFarmFault}
	lackingReason  = gateslot.Unjudged{Cause: gateslot.CauseMissingToolchain, Named: "cargo not found"}
	farmLackReason = gateslot.Unjudged{Cause: gateslot.CauseFarmLack, Named: "absent@1.0.0"}
)

// lineOf returns the line a call closes with for cause, naming named.
func lineOf(cause gateslot.UnjudgedCause, named string) string {
	return gateslot.Unjudged{Cause: cause, Named: named}.Line()
}

func TestUnjudgedRunsClosingLineAndStopsCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pressure := runEnd{code: 1, ran: true, unjudged: []gateslot.Unjudged{pressureReason}}
	crash := runEnd{code: 134, ran: true, unjudged: []gateslot.Unjudged{crashReason}}
	failure := runEnd{code: 2, ran: true}
	lost := runEnd{code: 1, ran: true, unjudged: []gateslot.Unjudged{lostReason}}
	faulted := runEnd{code: 1, ran: true, unjudged: []gateslot.Unjudged{faultReason}}
	lacking := runEnd{code: 127, ran: true, unjudged: []gateslot.Unjudged{lackingReason}}
	lackingLine := lineOf(gateslot.CauseMissingToolchain, "tier0 (exit 127, cargo not found)")
	pressureLine := lineOf(gateslot.CauseMemoryPressure, "tier1 (exit 1)")
	tests := []struct {
		name string
		ends []runEnd
		// lintFailed is whether a lint step found something.
		lintFailed bool
		want       string
		// wantStops is whether each of ends stops a --stop-on-fail call.
		wantStops []bool
	}{
		{name: "NothingFailed"},
		{name: "APressureStop", ends: []runEnd{pressure}, want: pressureLine, wantStops: []bool{false}},
		{name: "ACrash", ends: []runEnd{crash}, want: lineOf(gateslot.CauseRunnerCrash, "tier0 (exit 134, SIGABRT)"), wantStops: []bool{false}},
		{name: "ACrashAndAPressureStopCloseWithThePressureLine", ends: []runEnd{crash, pressure}, want: pressureLine, wantStops: []bool{false, false}},
		{name: "APressureStopBesideAFailure", ends: []runEnd{pressure, failure}, wantStops: []bool{false, true}},
		{name: "APressureStopBesideALintFinding", ends: []runEnd{pressure}, lintFailed: true, wantStops: []bool{false}},
		{name: "ALostBinary", ends: []runEnd{lost}, want: lineOf(gateslot.CausePrebuiltLost, "tier0 (exit 1)"), wantStops: []bool{false}},
		{name: "ALostBinaryBesideAFailure", ends: []runEnd{lost, failure}, wantStops: []bool{false, true}},
		{name: "AFarmFaultBesideAPressureStop", ends: []runEnd{faulted, pressure}, want: lineOf(gateslot.CauseFarmFault, "tier0 (exit 1)"), wantStops: []bool{false, false}},
		{
			name: "ALackOfTheFarmBesideAFarmFault", ends: []runEnd{faulted, {code: 1, ran: true, unjudged: []gateslot.Unjudged{farmLackReason}}},
			want: lineOf(gateslot.CauseFarmLack, "tier0 (exit 1, absent@1.0.0)"), wantStops: []bool{false, false},
		},
		{name: "AFarmFaultBesideAFailure", ends: []runEnd{faulted, failure}, wantStops: []bool{false, true}},
		{name: "AMissingToolchainBesideAFarmFault", ends: []runEnd{faulted, lacking}, want: lackingLine, wantStops: []bool{false, false}},
		{name: "AMissingToolchainBesideAFailure", ends: []runEnd{lacking, failure}, wantStops: []bool{false, true}},
		{name: "APressureStopBesideALostBinary", ends: []runEnd{lost, pressure}, want: pressureLine, wantStops: []bool{false, false}},
		{name: "ALostBinaryBesideACrash", ends: []runEnd{crash, lost}, want: lineOf(gateslot.CausePrebuiltLost, "tier0 (exit 1)"), wantStops: []bool{false, false}},
		{
			name: "ARunThatLacksAProgramOnAFaultyFarm", ends: []runEnd{{code: 127, ran: true, unjudged: []gateslot.Unjudged{lackingReason, faultReason}}},
			want: lackingLine, wantStops: []bool{false},
		},
		{
			name: "ARunThatLostItsBinaryOnAFaultyFarm", ends: []runEnd{{code: 1, ran: true, unjudged: []gateslot.Unjudged{lostReason, faultReason}}},
			want: lineOf(gateslot.CausePrebuiltLost, "tier0 (exit 1)"), wantStops: []bool{false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var runs unjudgedRuns
			for i, end := range tt.ends {
				label := "tier0"
				if _, pressured := end.unjudgedBy(gateslot.CauseMemoryPressure); pressured {
					label = "tier1"
				}
				runs.add(label, end)
				if got := stopsCall(end); got != tt.wantStops[i] {
					t.Errorf("stopsCall(%+v) = %v; want %v", end, got, tt.wantStops[i])
				}
			}
			runs.judged = runs.judged || tt.lintFailed
			if got := runs.closingLine(); got != tt.want {
				t.Errorf("closingLine() = %q; want %q", got, tt.want)
			}
		})
	}

	result := tierResult{
		record: gateslot.RunRecord{ExitCode: 127, Command: "cargo test"}, log: []byte("bash: line 1: cargo: command not found\n"),
		crash: "SIGABRT", pressureStop: true, prebuiltLost: true, noVerdict: "the farm went away",
	}
	want := []gateslot.Unjudged{lackingReason, crashReason, pressureReason, lostReason, faultReason}
	if got := (&execution{ctx: context.Background()}).unjudgedReasons(tierRun{}, result); !slices.Equal(got, want) {
		t.Errorf("unjudgedReasons() = %+v; want %+v, the one that decides the closing line first", got, want)
	}

	const outsideLog = "--- FAIL: TestHead (0.21s)\n    head_test.go:40: read pull request #2: 403 API rate limit exceeded\n" +
		"    githublive.go:53: no verdict, quota used up: TestHead: GitHub's quota resets at 08:48; wait\n" +
		"--- FAIL: TestRepo (0.35s)\n    repo_test.go:12: list issues: 502\n" +
		"    githublive.go:55: no verdict, service down: TestRepo: GitHub answered 502 to GET /issues\n"
	quotaFailures := []runFailure{{pkg: "m/a", test: "TestHead/Open"}, {pkg: "m/a", test: "TestHead/Closed"}}
	downFailure := runFailure{pkg: "m/b", test: "TestRepo"}
	for _, tt := range []struct {
		name     string
		failures []runFailure
		stray    string
		cutShort []string
		want     string
	}{
		{name: "every failed test met the quota", failures: quotaFailures, want: "quota used up: TestHead: GitHub's quota resets at 08:48, wait"},
		{name: "every failed test met a service that was down", failures: []runFailure{downFailure}, want: "service down: TestRepo: GitHub answered 502 to GET /issues"},
		{
			name: "one test met the quota and another a service that was down", failures: append(slices.Clone(quotaFailures), downFailure),
			want: "service down: TestHead: GitHub's quota resets at 08:48, wait, TestRepo: GitHub answered 502 to GET /issues",
		},
		{name: "another test failed beside a service that was down", failures: []runFailure{downFailure, {pkg: "m/b", test: "TestRepoOfFork"}}},
		{name: "another test failed too", failures: append(slices.Clone(quotaFailures), runFailure{pkg: "m/a", test: "TestHeadOfFork"})},
		{name: "a package failed outside its tests", failures: append(slices.Clone(quotaFailures), runFailure{pkg: "m/b"})},
		{name: "the run left a stray file", failures: quotaFailures, stray: "gate test: stray file"},
		{name: "a test binary ended early", failures: quotaFailures, cutShort: []string{"m/a"}},
	} {
		result := tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: []byte(outsideLog), failures: tt.failures, strayLine: tt.stray, cutShort: tt.cutShort}
		got := ""
		for _, reason := range (&execution{ctx: context.Background()}).unjudgedReasons(tierRun{}, result) {
			got += string(reason.Cause) + ": " + reason.Named
		}
		if got != tt.want {
			t.Errorf("unjudgedReasons() when %s gives %q; want %q", tt.name, got, tt.want)
		}
	}

	lacks := func(names ...string) tierResult {
		result := tierResult{record: gateslot.RunRecord{ExitCode: 1, Host: "farm", FarmLacks: names}}
		for _, name := range names {
			result.log = append(result.log, name+": reading file:///c/x.zip: no such file or directory\n"...)
		}
		return result
	}
	for want, first := range map[gateslot.Unjudged][]string{farmLackReason: {"other@1.0.0", "absent@1.0.0"}, faultReason: {"other@1.0.0"}} {
		again := lacks("absent@1.0.0")
		again.lackedAgain = lackedByBoth(first, again.record.FarmLacks)
		if got := (&execution{ctx: context.Background()}).unjudgedReasons(tierRun{}, again); !slices.Equal(got, []gateslot.Unjudged{want}) {
			t.Errorf("unjudgedReasons() of a rerun that lacks absent@1.0.0 after %q = %+v; want %+v", first, got, want)
		}
	}
}

func TestFailedRunLabel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	restoreLog := []byte("/src/App.Tests/App.Tests.csproj : error NU1101: Unable to find package Absent.Package.\n")
	tests := []struct {
		name string
		end  runEnd
		// result, when set, is the run's result, and its report gives the end in place of end.
		result *tierResult
		want   string
	}{
		{name: "OrdinaryFailure", end: runEnd{code: 1, ran: true}, want: "tier1 (exit 1)"},
		{
			name: "ShortageTwice",
			end:  runEnd{code: 2, ran: true, shortage: "cannot fork"},
			want: `tier1 (exit 2, a resource shortage, "cannot fork", in its run and its rerun: an environment error, not a test failure; way forward: re-run the same command once the machine's process load drops)`,
		},
		{
			name: "CrashTwice",
			end:  runEnd{code: 134, ran: true, unjudged: []gateslot.Unjudged{crashReason}},
			want: "tier1 (exit 134, a runner crash, SIGABRT, in its run and its rerun with no failing test: the code under test was not judged)",
		},
		{
			name: "PressureStopTwice",
			end:  runEnd{code: 1, ran: true, unjudged: []gateslot.Unjudged{pressureReason}},
			want: "tier1 (exit 1, a memory guard kill in its run and its rerun for a memory limit other load filled: an infrastructure stop, not a test failure; way forward: re-run the same command once that load ends)",
		},
		{
			name: "NoFarmVerdictTwice",
			end:  runEnd{code: 1, ran: true, unjudged: []gateslot.Unjudged{faultReason}},
			want: "tier1 (exit 1, a farm fault in its rerun: an infrastructure fault, not a test failure; way forward: re-run the same command once `lym gate status` shows that the farm takes runs)",
		},
		{
			name: "TheSameDependencyLackedTwice",
			end:  runEnd{code: 1, ran: true, unjudged: []gateslot.Unjudged{farmLackReason}},
			want: "tier1 (exit 1, the farm lacks the same dependency in its run and its rerun, absent@1.0.0: no test failure, and waiting does not help; way forward: re-run the same command with `--host local`)",
		},
		{
			name: "ALackedProgramOnAFaultyFarm",
			end:  runEnd{code: 127, ran: true, unjudged: []gateslot.Unjudged{lackingReason, faultReason}},
			want: "tier1 (exit 127, a farm fault in its rerun: an infrastructure fault, not a test failure; way forward: re-run the same command once `lym gate status` shows that the farm takes runs)",
		},
		{
			name: "ALackedProgram",
			end:  runEnd{code: 127, ran: true, unjudged: []gateslot.Unjudged{lackingReason}},
			want: "tier1 (exit 127, cargo not found: an infrastructure stop, not a test failure)",
		},
		{
			name: "ALostBinary",
			end:  runEnd{code: 1, ran: true, unjudged: []gateslot.Unjudged{lostReason}},
			want: "tier1 (exit 1)",
		},
		{
			name:   "NuGetRestoreError",
			result: &tierResult{record: gateslot.RunRecord{Tier: 1, ExitCode: 1}, log: restoreLog},
			want:   "tier1 (exit 1, a NuGet restore failure, NU1101: a package source the restore could not reach or a package it lacks, not a resource shortage; way forward: run dotnet restore on this machine with its package sources reachable, then re-run the same command)",
		},
		{
			name:   "AFailingTestThatPrintsANuGetRestoreError",
			result: &tierResult{record: gateslot.RunRecord{Tier: 1, ExitCode: 1, Failed: 1}, log: restoreLog},
			want:   "tier1 (exit 1)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			end := tt.end
			if tt.result != nil {
				e := &execution{ctx: context.Background(), out: io.Discard, request: testRequest{root: t.TempDir(), stderr: io.Discard}, runLogDir: t.TempDir()}
				end = e.report(tierRun{number: 1}, *tt.result, slotWait{})
			}
			got := failedRunLabel(tierRun{number: 1}, end)
			if got != tt.want {
				t.Errorf("failedRunLabel() = %q; want %q", got, tt.want)
			}
			if tt.end.shortage == "" {
				return
			}
			// A reader of the closing line tells a shortage from a failure by the note inside the run's label.
			var closing bytes.Buffer
			printFailedRuns(&closing, []string{got}, "tier1", false)
			if runs := gateslot.FailedRuns(closing.String()); !slices.Equal(runs, []string{got}) || !strings.Contains(runs[0], gateslot.ShortageNote) {
				t.Errorf("FailedRuns(%q) = %q; want the one label, holding %q", closing.String(), runs, gateslot.ShortageNote)
			}
		})
	}
}

func TestEnvOverrideLine_NamesOnlyTheTiersValuesOfVariablesTheSessionSetsDifferently(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const opening = "gate test: tier6 runs with env values that differ from this session's environment: "
	tests := []struct {
		name    string
		tierEnv []string
		session []string
		// want is the variables the line names, or empty when it is no line.
		want string
		// wantAbsent is text the line must not hold, such as a session value that may be a secret.
		wantAbsent string
	}{
		{name: "NoTierEnvIsNoLine", session: []string{"A=1"}},
		{name: "AnEqualSessionValueIsNoLine", tierEnv: []string{"A=1"}, session: []string{"A=1"}},
		{name: "ASessionThatLeavesTheVariableUnsetIsNoLine", tierEnv: []string{"A=1"}, session: []string{"B=2"}},
		{
			name:       "ADifferingValueNamesTheTiersValueAndNeverTheSessionsSecret",
			tierEnv:    []string{"A=tier", "B=same"},
			session:    []string{"A=session-secret", "B=same"},
			want:       "A=tier",
			wantAbsent: "session-secret",
		},
		{
			name:    "EveryDifferingVariableIsNamedInTheTiersOrder",
			tierEnv: []string{"B=2", "A=1"},
			session: []string{"A=x", "B=y"},
			want:    "B=2, A=1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := envOverrideLine("tier6", tt.tierEnv, tt.session)
			if tt.want == "" {
				if got != "" {
					t.Errorf("envOverrideLine = %q; want no line", got)
				}
				return
			}
			if !strings.HasPrefix(got, opening+tt.want+"; ") || !strings.HasSuffix(got, "change tiers.tier6.env with \"lym config gate\" from the prime") {
				t.Errorf("envOverrideLine = %q; want the opening naming %q and the way forward", got, tt.want)
			}
			if tt.wantAbsent != "" && strings.Contains(got, tt.wantAbsent) {
				t.Errorf("envOverrideLine = %q; want no %q", got, tt.wantAbsent)
			}
		})
	}
}

func TestInvocationsUseLymBinary(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	// user's tests import the kit, plain's do not, and mod/user is a nested module's package whose tests import it.
	for rel, content := range map[string]string{
		"user/user_test.go":     "package user_test\n\nimport \"github.com/Knatte18/loomyard/internal/testkit/lymbin\"\n",
		"plain/plain_test.go":   "package plain\n\nimport \"testing\"\n",
		"mod/user/user_test.go": "package user\n\nimport \"example.com/mod/internal/testkit/lymbin\"\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name        string
		invocations []invocation
		want        bool
	}{
		{"NoTargetRunsWhole", []invocation{{dir: "."}}, true},
		{"WholePattern", []invocation{{dir: ".", targets: []string{"./..."}}}, true},
		{"SubtreePattern", []invocation{{dir: ".", targets: []string{"./plain/..."}}}, true},
		{"ImportPathTarget", []invocation{{dir: ".", targets: []string{"example.com/plain"}}}, true},
		{"PackageWhoseTestsImportTheKit", []invocation{{dir: ".", targets: []string{"./plain", "./user"}}}, true},
		{"AbsolutePackageWhoseTestsImportTheKit", []invocation{{dir: ".", targets: []string{filepath.Join(root, "user")}}}, true},
		{"NestedModulePackageResolvedFromItsRunDir", []invocation{{dir: ".", targets: []string{"./plain"}}, {dir: "mod", targets: []string{"./user"}}}, true},
		{"PackagesWhoseTestsDoNotImportTheKit", []invocation{{dir: ".", targets: []string{"./plain"}}}, false},
		{"CurrentDirectoryTarget", []invocation{{dir: "plain", targets: []string{"."}}}, false},
		{"ParentDirectoryTarget", []invocation{{dir: "plain/sub", targets: []string{".."}}}, false},
		{"TargetOpeningWithTheParentDirectory", []invocation{{dir: "mod", targets: []string{"../plain"}}}, false},
		{"NoInvocation", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := invocationsUseLymBinary(root, tt.invocations); got != tt.want {
				t.Errorf("invocationsUseLymBinary(%+v) = %v; want %v", tt.invocations, got, tt.want)
			}
		})
	}

	t.Run("CommandWithoutTargetsRunsWhole", func(t *testing.T) {
		t.Parallel()
		run := tierRun{
			tier:        gateslot.Tier{Command: "go test ./...", PrebuiltLym: true},
			invocations: []invocation{{dir: ".", targets: []string{"./plain"}}},
		}
		if !needsPrebuiltLym(run, testRequest{root: root}) {
			t.Errorf("needsPrebuiltLym(%q over ./plain) = false; want true", run.tier.Command)
		}
	})

	t.Run("ScopeKindThatReadsNoTierTestsBuilds", func(t *testing.T) {
		t.Parallel()
		run := tierRun{
			tier:        gateslot.Tier{Command: "go test {targets}", PrebuiltLym: true},
			invocations: []invocation{{dir: ".", targets: []string{"./plain"}}},
		}
		if !needsPrebuiltLym(run, testRequest{root: root, tierTestsUnread: true}) {
			t.Errorf("needsPrebuiltLym(%q over ./plain, tier tests unread) = false; want true", run.tier.Command)
		}
	})
}
