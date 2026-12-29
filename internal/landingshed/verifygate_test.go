// verifygate_test.go covers the verdict a landing gate gives each verify result, over fake verify seams.
// It also covers the bisection probe of failed tests taken from a failed verify.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

func TestVerifyGate_PassesOnlyATreeTheVerifyPassed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	goFailure := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "    a_test.go:3: got 1; want 2")
	outsideAnyTest := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/b"+gateslot.ReportOutsideAnyTestSuffix+":", "    b.go:3: undefined: x")
	rerun, err := gateslot.FailedTestsCall(runtime.GOOS, []gateslot.FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}})
	if err != nil {
		t.Fatal(err)
	}
	// The failed test ended its package's test binary, and the run stopped before a nested module.
	cutShort := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "    panic: a race",
		"  example.com/m/a"+gateslot.ReportCutShortSuffix, "  "+gateslot.ReportUnrunLine([]string{"./nested/..."}))
	cutShortRerun, err := gateslot.FailedTestsCall(runtime.GOOS, []gateslot.FailedTest{{Tier: 0, Package: "example.com/m/a"}, {Tier: 0, Package: "./nested/..."}})
	if err != nil {
		t.Fatal(err)
	}
	unnamedRest := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "  "+gateslot.ReportUnrunLine(nil))
	failed := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}
	passed := verifytree.Result{Status: verifytree.StatusPassed}
	configRefused := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, Cause: gateslot.CauseConfigRefused}
	broken := errors.New("injected failure")
	tests := []struct {
		name string
		// log is every verify call's log.
		log string
		// results are the verify calls' results in order.
		results []verifytree.Result
		// errAt is the 1-based verify call that fails with an error, 0 for none.
		errAt int
		// commandErr makes the read of the gate's command fail.
		commandErr  error
		wantCalls   []string
		wantHalting bool
		wantErr     bool
		// wantReason is what the reason holds, empty for a pass.
		wantReason string
		// wantRecord is whether a landing failure record stands after the check.
		wantRecord bool
	}{
		{name: "Passed", results: []verifytree.Result{passed}, wantCalls: []string{gateLandingCall}},
		{name: "SkippedOverARecordedPass", results: []verifytree.Result{{Status: verifytree.StatusSkipped}}, wantCalls: []string{gateLandingCall}},
		{name: "TestFailureThatPassesAlone", log: goFailure, results: []verifytree.Result{failed, passed}, wantCalls: []string{gateLandingCall, rerun}},
		{name: "TestFailureThatRepeats", log: goFailure, results: []verifytree.Result{failed, failed}, wantCalls: []string{gateLandingCall, rerun}, wantReason: "verify-2.log", wantRecord: true},
		{name: "TestFailureWhoseRerunCannotRun", log: goFailure, results: []verifytree.Result{failed}, errAt: 2, wantCalls: []string{gateLandingCall, rerun}, wantErr: true},
		{name: "TestFailureThatLeftTestsUnrun", log: cutShort, results: []verifytree.Result{failed, passed}, wantCalls: []string{gateLandingCall, cutShortRerun}},
		{name: "TestFailureThatLeftUnnamedTestsUnrun", log: unnamedRest, results: []verifytree.Result{failed, passed}, wantCalls: []string{gateLandingCall}, wantReason: "verify-1.log", wantRecord: true},
		{name: "FailureOutsideAnyTest", log: outsideAnyTest, results: []verifytree.Result{failed, passed}, wantCalls: []string{gateLandingCall}, wantReason: "verify-1.log", wantRecord: true},
		{name: "TimedOut", log: goFailure, results: []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: 1, TimedOut: true}, passed}, wantCalls: []string{gateLandingCall}, wantReason: "timed out"},
		{
			name: "ShellThatDidNotStart", results: []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: -1, Detail: "exec: sh not found"}},
			wantCalls: []string{gateLandingCall}, wantReason: `could not start after merging parent branch "main": exec: sh not found`,
		},
		{
			name: "ShellASignalEnded", log: goFailure, results: []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: -1}, passed},
			wantCalls: []string{gateLandingCall}, wantReason: `was ended by a signal after merging parent branch "main"`,
		},
		{
			name: "RunnerCrash", log: goFailure, results: []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: 134, Cause: gateslot.CauseRunnerCrash}, passed},
			wantCalls: []string{gateLandingCall}, wantHalting: true, wantReason: LandingStopPrefix,
		},
		{
			name: "TimedOutBesideALoneBudgetFinding", log: goFailure,
			results:   []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: 1, TimedOut: true, BudgetFindings: "example.com/m/slow"}, passed},
			wantCalls: []string{gateLandingCall}, wantHalting: true, wantReason: "timed out",
		},
		{
			name: "ShellASignalEndedAfterARunnerCrash", log: goFailure,
			results:   []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: -1, Cause: gateslot.CauseRunnerCrash}, passed},
			wantCalls: []string{gateLandingCall}, wantHalting: true, wantReason: LandingStopPrefix,
		},
		{name: "GateConfigRefusedTwice", results: []verifytree.Result{configRefused, configRefused}, wantCalls: []string{gateLandingCall, gateLandingCall}, wantHalting: true, wantReason: LandingStopPrefix},
		{
			name: "OverBudgetBesideATestFailureThatPassesAlone", log: goFailure,
			results:   []verifytree.Result{{Status: verifytree.StatusFailed, ExitCode: 1, BudgetFindings: "example.com/m/slow", OtherFailuresStand: true}, passed},
			wantCalls: []string{gateLandingCall, rerun}, wantHalting: true, wantReason: LandingStopPrefix,
		},
		{name: "Dirty", results: []verifytree.Result{{Status: verifytree.StatusDirty, Dirty: []string{"a.txt"}}}, wantCalls: []string{gateLandingCall}, wantReason: "a.txt"},
		{name: "UnknownStatus", results: []verifytree.Result{{Status: "bogus"}}, wantCalls: []string{gateLandingCall}, wantErr: true},
		{name: "VerifyError", results: []verifytree.Result{{}}, errAt: 1, wantCalls: []string{gateLandingCall}, wantErr: true},
		{name: "UnreadableCommand", commandErr: broken, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newGateFixture(t, "finalize", gateLandingCall, tt.commandErr)
			writeVerifyLog(t, f, tt.log)
			f.gate.onFlakyPass = func(flakyPass) {}
			// An earlier failed verify left its record.
			f.gate.recorder = &failureRecorder{head: func() (string, error) { return "h1", nil }}
			if err := os.MkdirAll(f.paths.Dir, 0o755); err != nil {
				t.Fatal(err)
			}
			const staleLog = "/stale/verify.log"
			if err := verifytree.WriteLandingFailure(f.paths, verifytree.LandingFailure{Kind: verifytree.FailureKind("finalize"), LogPath: staleLog}); err != nil {
				t.Fatal(err)
			}
			f.fake.onVerify = func() {
				f.fake.result = tt.results[min(f.fake.verifyCalls, len(tt.results))-1]
				if f.fake.verifyCalls == tt.errAt {
					f.fake.verifyErr = broken
				}
			}

			reason, halting, _, err := f.gate.checkResult(context.Background(), "Finalize", "main")

			if (err != nil) != tt.wantErr || halting != tt.wantHalting {
				t.Errorf("checkResult() halting = %v, error = %v; want halting %v and an error %v", halting, err, tt.wantHalting, tt.wantErr)
			}
			if (reason != "") != (tt.wantReason != "") || !strings.Contains(reason, tt.wantReason) {
				t.Errorf("checkResult() reason = %q; want it to hold %q, and none for a pass", reason, tt.wantReason)
			}
			if !slices.Equal(f.fake.commands, tt.wantCalls) {
				t.Errorf("verify commands = %q; want %q", f.fake.commands, tt.wantCalls)
			}
			if tt.wantErr {
				return
			}
			record, found, err := verifytree.ReadLandingFailure(f.paths)
			if err != nil || found != tt.wantRecord {
				t.Errorf("ReadLandingFailure() = %+v, %v, %v; want a record: %v", record, found, err, tt.wantRecord)
			}
			if found && (record.Kind != verifytree.FailureKind("finalize") || record.LogPath == staleLog) {
				t.Errorf("failure record = %+v; want this verify's, of kind finalize", record)
			}
		})
	}

	t.Run("AWorktreeStatusThatCannotBeRead", func(t *testing.T) {
		t.Parallel()
		f := newGateFixture(t, "finalize", gateLandingCall, nil)
		f.fake.dirtyErr = broken
		if reason, err := f.gate.clean("Finalize", "before the merge-in"); reason != "" || !errors.Is(err, broken) {
			t.Errorf("clean() = %q, %v; want %v", reason, err, broken)
		}
	})
}

// failureReport returns a verify log holding one failure report of lines, ending with a failed tier0 run.
func failureReport(lines ...string) string {
	return gateslot.FailureReportHeader + "\n" + strings.Join(lines, "\n") + "\n" + gateslot.FailedRunsPrefix + "tier0 (exit 1)\n"
}

func TestFailedTestsProbe_RunsOnlyNamedGoTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The shell of the host OS quotes the call's arguments.
	quote := "'"
	if runtime.GOOS == "windows" {
		quote = `"`
	}
	testA := gateslot.FailedTest{Tier: 0, Package: "example.com/m/a", Test: "TestA"}
	call := fmt.Sprintf("lym gate test --wait --stop-on-fail --tier 0 %[1]sexample.com/m/a%[1]s -- -run %[1]s^(TestA)$%[1]s", quote)
	testFailure := failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "    a_test.go:3: got 1; want 2")
	tests := []struct {
		name string
		log  string
		// firstRun is what the gate's first run failed, zero when the log is that run's.
		firstRun gateFailures
		want     testsProbe
	}{
		{name: "GoTestFailure", log: testFailure, want: testsProbe{call: call, tests: []gateslot.FailedTest{testA}, coversGate: true}},
		{
			name: "GateFailedInAnotherTierToo", log: testFailure,
			firstRun: gateFailures{tests: []gateslot.FailedTest{testA, {Tier: 2, Package: "example.com/m/b", Test: "TestB"}}},
			want:     testsProbe{call: call, tests: []gateslot.FailedTest{testA}},
		},
		{
			name: "GateWasOverBudgetToo", log: testFailure,
			firstRun: gateFailures{tests: []gateslot.FailedTest{testA}, overBudget: true},
			want:     testsProbe{call: call, tests: []gateslot.FailedTest{testA}},
		},
		{
			name: "GateLeftTestsUnrun",
			log:  failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "  example.com/m/a"+gateslot.ReportCutShortSuffix),
			want: testsProbe{call: call, tests: []gateslot.FailedTest{testA}},
		},
		{
			name: "LeakedProcessPackage",
			log: failureReport("tier0 (exit 1), log /runs/a.log:", "  example.com/m/b"+gateslot.ReportOutsideAnyTestSuffix+":",
				`    testmain: process 4242 left running by the package in /tmp/lym-kit-1: ["sleep" "60"]`),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			failed := verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1, Log: filepath.Join(t.TempDir(), "verify.log")}
			if err := os.WriteFile(failed.Log, []byte(tt.log), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := failedTestsProbe("Finalize", failed, tt.firstRun); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("failedTestsProbe() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
