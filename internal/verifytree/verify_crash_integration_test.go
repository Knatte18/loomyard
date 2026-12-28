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
	crashLine := gateslot.RunnerCrashLine("tier1 (exit 134, SIGABRT)")
	timeoutLine := gateslot.TierTimeoutLine("tier2", 30*time.Minute)
	tests := []struct {
		name            string
		logLines        []string
		exit            string
		wantCrash       bool
		wantTimedOut    bool
		wantPressure    bool
		wantRefused     bool
		wantLost        bool
		wantFarmFault   bool
		wantMissing     bool
		wantDetail      string
		wantBudget      string
		wantOthersStand bool
		wantBudgetOnly  bool
		// wantTestsChanged and wantTestsStated are what the budget line states of the packages' test files.
		wantTestsChanged string
		wantTestsStated  bool
	}{
		{name: "a crash line", logLines: []string{crashLine}, exit: "134", wantCrash: true, wantDetail: "tier1 (exit 134, SIGABRT)"},
		{name: "a memory pressure line", logLines: []string{gateslot.MemoryPressureLine("tier1 (exit 1)")}, exit: "1", wantPressure: true, wantDetail: "tier1 (exit 1)"},
		{name: "a config refusal line", logLines: []string{gateslot.ConfigRefusalLine(`config key "gate.gates.x": scope "newer"`)}, exit: "1", wantRefused: true, wantDetail: `scope "newer"`},
		{name: "a prebuilt-lost line", logLines: []string{"--- FAIL: TestA (0.00s)", gateslot.PrebuiltLostLine("tier2 (exit 1)")}, exit: "1", wantLost: true, wantDetail: "tier2"},
		{name: "a farm fault line", logLines: []string{gateslot.FarmFaultLine("tier2 (exit 1), tier3 (not run)")}, exit: "1", wantFarmFault: true, wantDetail: "tier2 (exit 1), tier3 (not run)"},
		{name: "a missing toolchain line", logLines: []string{gateslot.MissingToolchainLine("build of rust (exit 127, cargo not found)")}, exit: "127", wantMissing: true, wantDetail: "cargo not found"},
		{name: "a timeout line beside a crash line is a timeout", logLines: []string{timeoutLine, crashLine}, exit: "1", wantTimedOut: true, wantDetail: "tier2"},
		{name: "neither line", logLines: []string{"FAIL"}, exit: "3"},
		{
			name:     "a budget line with no other failure naming the package whose tests the change edits",
			logLines: []string{"budget findings: example.com/m/slow; other failures: none; tests changed: example.com/m/slow; way forward: cut the tests"}, exit: "1",
			wantBudget: "example.com/m/slow", wantBudgetOnly: true, wantTestsChanged: "example.com/m/slow", wantTestsStated: true,
		},
		{name: "a budget line beside a failed test", logLines: []string{"--- FAIL: TestA (0.00s)", "budget findings: example.com/m/slow, example.com/m/slower; other failures: stand; way forward: cut the tests"}, exit: "1", wantBudget: "example.com/m/slow, example.com/m/slower", wantOthersStand: true},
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

			if res.Status != StatusFailed || res.RunnerCrash != tt.wantCrash || res.TimedOut != tt.wantTimedOut {
				t.Errorf("Verify() = status %q, runner crash %v, timed out %v; want %q, %v, %v", res.Status, res.RunnerCrash, res.TimedOut, StatusFailed, tt.wantCrash, tt.wantTimedOut)
			}
			if res.FarmFault != tt.wantFarmFault || res.MissingToolchain != tt.wantMissing {
				t.Errorf("Verify() = farm fault %v, missing toolchain %v; want %v, %v", res.FarmFault, res.MissingToolchain, tt.wantFarmFault, tt.wantMissing)
			}
			wantUnjudged := tt.wantCrash || tt.wantPressure || tt.wantRefused || tt.wantLost || tt.wantFarmFault || tt.wantMissing
			if res.MemoryPressure != tt.wantPressure || res.ConfigRefused != tt.wantRefused || res.PrebuiltLost != tt.wantLost || res.Unjudged() != wantUnjudged {
				t.Errorf("Verify() = memory pressure %v, config refused %v, prebuilt lost %v, unjudged %v; want %v, %v, %v, %v", res.MemoryPressure, res.ConfigRefused, res.PrebuiltLost, res.Unjudged(), tt.wantPressure, tt.wantRefused, tt.wantLost, wantUnjudged)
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
