// watchdogline_test.go covers the CPU watchdog's quit line, the tier timeout line and the closing and budget lines:
// their rendering and the search a verify gate runs over a log.

package gateslot

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWatchdogLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	line := WatchdogLine("/tmp/x/a.test", 42, 2*time.Minute)
	tests := []struct {
		name       string
		log        string
		wantWindow string
		wantOK     bool
	}{
		{"the line alone", line, "2m0s", true},
		{"the line amid test output with a SIGQUIT header after it", "=== RUN   TestX\n" + line + "\nSIGQUIT: quit\nPC=0x1 m=0 sigcode=0\n\ngoroutine 1 [running]:\n", "2m0s", true},
		{"test output with no watchdog line", "=== RUN   TestX\n--- PASS: TestX (0.00s)\nPASS\nok  \texample.com/x\t0.01s\n", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			window, ok := FindWatchdogQuit(tt.log)
			if window != tt.wantWindow || ok != tt.wantOK {
				t.Errorf("FindWatchdogQuit() = %q, %v; want %q, %v", window, ok, tt.wantWindow, tt.wantOK)
			}
		})
	}

	timeoutLine := TierTimeoutLine("tier2", 30*time.Minute)
	timeoutTests := []struct {
		name     string
		log      string
		wantTier string
		wantOK   bool
	}{
		{"the timeout line amid test output", "=== RUN   TestX\n" + timeoutLine + "\nSIGQUIT: quit\n", "tier2", true},
		{"the build timeout line", "restoring\n" + BuildTimeoutLine(5*time.Minute) + "\n", "build", true},
		{"test output with no timeout line", "=== RUN   TestX\n--- PASS: TestX (0.00s)\nPASS\n", "", false},
	}
	for _, tt := range timeoutTests {
		t.Run("TierTimeout_"+tt.name, func(t *testing.T) {
			t.Parallel()

			tier, ok := FindTierTimeout(tt.log)
			if tier != tt.wantTier || ok != tt.wantOK {
				t.Errorf("FindTierTimeout() = %q, %v; want %q, %v", tier, ok, tt.wantTier, tt.wantOK)
			}
		})
	}
	if want := "--set 'tiers.tier2={...}'"; !strings.Contains(timeoutLine, want) {
		t.Errorf("TierTimeoutLine() = %q; want it to name the whole-tier step %q", timeoutLine, want)
	}
	if line, want := BuildTimeoutLine(5*time.Minute), "--set 'build={...}'"; !strings.Contains(line, want) {
		t.Errorf("BuildTimeoutLine() = %q; want it to name the whole-build step %q", line, want)
	}

	crashLine := RunnerCrashLine("tier1 (exit 134, SIGABRT)")
	pressureLine := MemoryPressureLine("tier1 (exit 1), guard tier1 (exit 1)")
	closingTests := []struct {
		name     string
		find     func(log string) (string, bool)
		log      string
		wantRuns string
		wantOK   bool
	}{
		{"RunnerCrash_the crash line after the closing line of failed runs", FindRunnerCrash, "Aborted (core dumped)\n" + FailedRunsPrefix + "tier1 (exit 134)\r\n" + crashLine + "\r\n", "tier1 (exit 134, SIGABRT)", true},
		{"RunnerCrash_a log with no crash line", FindRunnerCrash, "Fatal error. Internal CLR error. (0x80131506)\n" + FailedRunsPrefix + "tier1 (exit 134)\n", "", false},
		{"RunnerCrash_a memory pressure line is no crash", FindRunnerCrash, pressureLine + "\n", "", false},
		{"MemoryPressure_the pressure line after the closing line of failed runs", FindMemoryPressureStop, "signal: killed\n" + FailedRunsPrefix + "tier1 (exit 1)\r\n" + pressureLine + "\r\n", "tier1 (exit 1), guard tier1 (exit 1)", true},
		{"MemoryPressure_a crash line is no memory pressure stop", FindMemoryPressureStop, crashLine + "\n", "", false},
	}
	for _, tt := range closingTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			runs, ok := tt.find(tt.log)
			if runs != tt.wantRuns || ok != tt.wantOK {
				t.Errorf("finder(%q) = %q, %v; want %q, %v", tt.log, runs, ok, tt.wantRuns, tt.wantOK)
			}
		})
	}

	budgetTests := []struct {
		name            string
		log             string
		wantPackages    string
		wantOthersStand bool
		wantOK          bool
	}{
		{"the line alone with no other failure", "budget findings: example.com/m/a, example.com/m/b; other failures: none; way forward: cut the tests\r\n", "example.com/m/a, example.com/m/b", false, true},
		{"the line beside a failed test", FailedRunsPrefix + "tier0 (exit 1)\nbudget findings: example.com/m/a; other failures: stand; way forward: cut the tests\n", "example.com/m/a", true, true},
		{"a line naming neither word reads as standing", "budget findings: example.com/m/a; way forward: cut the tests\n", "example.com/m/a", true, true},
		{"a log with no budget line", crashLine + "\n", "", false, false},
	}
	for _, tt := range budgetTests {
		t.Run("Budget_"+tt.name, func(t *testing.T) {
			t.Parallel()

			packages, othersStand, ok := FindBudgetFindings(tt.log)
			if packages != tt.wantPackages || othersStand != tt.wantOthersStand || ok != tt.wantOK {
				t.Errorf("FindBudgetFindings(%q) = %q, %v, %v; want %q, %v, %v", tt.log, packages, othersStand, ok, tt.wantPackages, tt.wantOthersStand, tt.wantOK)
			}
		})
	}

	withBudget := "--- FAIL: TestA (0.00s)\nbudget findings: example.com/m/a; other failures: stand; way forward: cut the tests\r\n" + FailedRunsPrefix + "tier0 (exit 1)\n"
	if got, want := WithoutBudgetLines(withBudget), "--- FAIL: TestA (0.00s)\n"+FailedRunsPrefix+"tier0 (exit 1)\n"; got != want {
		t.Errorf("WithoutBudgetLines() = %q; want %q", got, want)
	}
}
