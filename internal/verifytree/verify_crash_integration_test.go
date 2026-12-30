// verify_crash_integration_test.go covers how Verify reads a failed gate command's log.
// It reads the unjudged, timeout and budget lines over real shell processes.

package verifytree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestVerify_ReadsTheRunnerCrashAndTimeoutLines(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	p := newScratch(t)
	lineOf := func(cause gateslot.UnjudgedCause, named string) string {
		return gateslot.Unjudged{Cause: cause, Named: named}.Line()
	}
	crashLine := lineOf(gateslot.CauseRunnerCrash, "tier1 (exit 134, SIGABRT)")
	pressureLine := lineOf(gateslot.CauseMemoryPressure, "tier1 (exit 1)")
	lostLine := lineOf(gateslot.CausePrebuiltLost, "tier2 (exit 1)")
	timeoutLine := gateslot.TierTimeoutLine("tier2", 30*time.Minute)
	tests := []struct {
		name            string
		logLines        []string
		exit            string
		wantVerdict     Verdict
		wantCause       gateslot.UnjudgedCause
		wantTimedOut    bool
		wantDetail      string
		wantBudget      string
		wantOthersStand bool
		wantBudgetOnly  bool
		// wantTestsChanged and wantTestsStated are what the budget line states of the packages' test files.
		wantTestsChanged string
		wantTestsStated  bool
	}{
		{name: "a crash line", logLines: []string{crashLine}, exit: "134", wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseRunnerCrash, wantDetail: "tier1 (exit 134, SIGABRT)"},
		{name: "a memory pressure line", logLines: []string{pressureLine}, exit: "1", wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseMemoryPressure, wantDetail: "tier1 (exit 1)"},
		{name: "a config refusal line", logLines: []string{lineOf(gateslot.CauseConfigRefused, `config key "gate.gates.x": scope "newer"`)}, exit: "1", wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseConfigRefused, wantDetail: `scope "newer"`},
		{name: "a prebuilt-lost line", logLines: []string{"--- FAIL: TestA (0.00s)", lostLine}, exit: "1", wantVerdict: VerdictUnjudged, wantCause: gateslot.CausePrebuiltLost, wantDetail: "tier2"},
		{name: "a farm fault line", logLines: []string{lineOf(gateslot.CauseFarmFault, "tier2 (exit 1), tier3 (not run)")}, exit: "1", wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseFarmFault, wantDetail: "tier2 (exit 1), tier3 (not run)"},
		{name: "a missing toolchain line", logLines: []string{lineOf(gateslot.CauseMissingToolchain, "build of rust (exit 127, cargo not found)")}, exit: "127", wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseMissingToolchain, wantDetail: "cargo not found"},
		{
			name:     "a temp space line beside a failed test names the space",
			logLines: []string{"--- FAIL: TestA (0.00s)", lineOf(gateslot.CauseTempSpace, "tier2 (exit 1, 900 MB free of 16384 MB at /tmp)")}, exit: "1",
			wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseTempSpace, wantDetail: "900 MB free of 16384 MB at /tmp",
		},
		{name: "a timeout line beside a crash line is a timeout", logLines: []string{timeoutLine, crashLine}, exit: "1", wantVerdict: VerdictTimedOut, wantTimedOut: true, wantDetail: "tier2"},
		// A command of several gate calls can log two causes, and the order of the causes, not of the lines, decides.
		{
			name:     "a crash line after a memory pressure line is a crash",
			logLines: []string{pressureLine, crashLine}, exit: "1",
			wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseRunnerCrash, wantDetail: "gate test runner crashed with no failing test: tier1 (exit 134, SIGABRT)",
		},
		{
			name:     "a memory pressure line after a config refusal line is a pressure stop",
			logLines: []string{lineOf(gateslot.CauseConfigRefused, "no scope"), pressureLine}, exit: "1",
			wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseMemoryPressure, wantDetail: "gate test stopped for a memory limit other load filled: tier1 (exit 1)",
		},
		{
			name:     "a config refusal line after a prebuilt-lost line is a refusal",
			logLines: []string{lostLine, lineOf(gateslot.CauseConfigRefused, "no scope")}, exit: "1",
			wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseConfigRefused, wantDetail: "gate test ran no test, as its gate config did not load: no scope",
		},
		{
			name:     "a prebuilt-lost line after a missing toolchain line is a lost binary",
			logLines: []string{lineOf(gateslot.CauseMissingToolchain, "build (exit 127, cargo not found)"), lostLine}, exit: "1",
			wantVerdict: VerdictUnjudged, wantCause: gateslot.CausePrebuiltLost, wantDetail: "gate test ran without its prebuilt lym binary, which vanished: tier2 (exit 1)",
		},
		{
			name:     "a missing toolchain line after a farm fault line is a missing toolchain",
			logLines: []string{lineOf(gateslot.CauseFarmFault, "tier2 (not run)"), lineOf(gateslot.CauseMissingToolchain, "build (exit 127, cargo not found)")}, exit: "1",
			wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseMissingToolchain, wantDetail: "gate test found no such program: build (exit 127, cargo not found)",
		},
		{
			name:     "a timeout line beside a lone budget line keeps both",
			logLines: []string{timeoutLine, "budget findings: example.com/m/slow; other failures: none; way forward: cut the tests"}, exit: "1",
			wantVerdict: VerdictBudgetOnly, wantTimedOut: true, wantDetail: "tier2", wantBudget: "example.com/m/slow", wantBudgetOnly: true,
		},
		{
			name:     "a crash line beside a lone budget line keeps both",
			logLines: []string{crashLine, "budget findings: example.com/m/slow; other failures: none; way forward: cut the tests"}, exit: "1",
			wantVerdict: VerdictUnjudged, wantCause: gateslot.CauseRunnerCrash, wantDetail: "tier1 (exit 134, SIGABRT)", wantBudget: "example.com/m/slow", wantBudgetOnly: true,
		},
		{name: "a shell a signal ended", logLines: []string{"FAIL"}, exit: "$(kill -KILL $$)", wantVerdict: VerdictNoExit},
		{name: "neither line", logLines: []string{"FAIL"}, exit: "3", wantVerdict: VerdictFailed},
		{
			name:     "a budget line with no other failure naming the package whose tests the change edits",
			logLines: []string{"budget findings: example.com/m/slow; other failures: none; tests changed: example.com/m/slow; way forward: cut the tests"}, exit: "1",
			wantVerdict: VerdictBudgetOnly, wantBudget: "example.com/m/slow", wantBudgetOnly: true, wantTestsChanged: "example.com/m/slow", wantTestsStated: true,
		},
		{name: "a budget line beside a failed test", logLines: []string{"--- FAIL: TestA (0.00s)", "budget findings: example.com/m/slow, example.com/m/slower; other failures: stand; way forward: cut the tests"}, exit: "1", wantVerdict: VerdictFailed, wantBudget: "example.com/m/slow, example.com/m/slower", wantOthersStand: true},
	}
	// Every row's failing command runs over one scratch repo.
	// A failed command writes no record and leaves the tree clean, so each row starts from the same state;
	// the rows share the repo's verify directory, so they run in order, and a failed row ends the test.
	for _, tt := range tests {
		if !t.Run(tt.name, func(t *testing.T) {
			logSource := filepath.Join(t.TempDir(), "gate.log")
			if err := os.WriteFile(logSource, []byte(strings.Join(tt.logLines, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			res, err := Verify(context.Background(), p, Site{Label: "weave gate"}, "cat '"+logSource+"'; exit "+tt.exit)
			if err != nil {
				t.Fatalf("Verify() error = %v", err)
			}

			if res.Status != StatusFailed || res.Cause != tt.wantCause || res.TimedOut != tt.wantTimedOut {
				t.Errorf("Verify() = status %q, cause %q, timed out %v; want %q, %q, %v", res.Status, res.Cause, res.TimedOut, StatusFailed, tt.wantCause, tt.wantTimedOut)
			}
			if got := res.Verdict(); got != tt.wantVerdict {
				t.Errorf("Verdict() = %d; want %d", got, tt.wantVerdict)
			}
			if !strings.Contains(res.Detail, tt.wantDetail) || (tt.wantDetail == "" && res.Detail != "") {
				t.Errorf("Verify() detail = %q; want it to name %q", res.Detail, tt.wantDetail)
			}
			if res.BudgetFindings != tt.wantBudget || res.OtherFailuresStand != tt.wantOthersStand || res.BudgetOnly() != tt.wantBudgetOnly {
				t.Errorf("Verify() = budget findings %q, others stand %v, budget-only %v; want %q, %v, %v", res.BudgetFindings, res.OtherFailuresStand, res.BudgetOnly(), tt.wantBudget, tt.wantOthersStand, tt.wantBudgetOnly)
			}
			if res.BudgetTestsChanged != tt.wantTestsChanged || res.BudgetTestsStated != tt.wantTestsStated {
				t.Errorf("Verify() = budget tests changed %q, stated %v; want %q, %v", res.BudgetTestsChanged, res.BudgetTestsStated, tt.wantTestsChanged, tt.wantTestsStated)
			}
		}) {
			return
		}
	}
}
