// watchdogline_test.go covers the CPU watchdog's quit line, the tier timeout line and the closing and budget lines:
// their rendering and the search for them in a log.

package gateslot

import (
	"slices"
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
		{"the timeout line of a language's build", "restoring\n" + BuildTimeoutLine(BuildStep{Language: "go"}, 5*time.Minute) + "\n", "build of go", true},
		{"the timeout line of a tier's own build", BuildTimeoutLine(BuildStep{Tier: "tier3"}, 5*time.Minute) + "\n", "build of tier3", true},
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
	for want, build := range map[string]BuildStep{"--set 'languages.go.build={...}'": {Language: "go"}, "--set 'tiers.tier3.build={...}'": {Tier: "tier3"}} {
		if line := BuildTimeoutLine(build, 5*time.Minute); !strings.Contains(line, want) {
			t.Errorf("BuildTimeoutLine(%s) = %q; want it to name the whole-build step %q", build.Name(), line, want)
		}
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
		{"FarmFault_the farm fault line after the closing line of failed runs", FindFarmFault, FailedRunsPrefix + "tier1 (exit 1)\r\n" + FarmFaultLine("tier1 (exit 1), tier2 (not run)") + "\r\n", "tier1 (exit 1), tier2 (not run)", true},
		{"FarmFault_a memory pressure line is no farm fault", FindFarmFault, pressureLine + "\n", "", false},
		{"MissingToolchain_the line after the closing line of failed runs", FindMissingToolchain, FailedRunsPrefix + "build (exit 127)\r\n" + MissingToolchainLine("build (exit 127, cargo not found)") + "\r\n", "build (exit 127, cargo not found)", true},
		{"MemoryPressure_a crash line is no memory pressure stop", FindMemoryPressureStop, crashLine + "\n", "", false},
		{
			"ConfigRefusal_the refusal line names its cause on one line", FindConfigRefusal,
			"{\"error\":\"gate test: cannot read the hub's gate config\"}\r\n" + ConfigRefusalLine("config key \"gate.gates.x\": scope \"newer\";\n  fix it") + "\r\n",
			"config key \"gate.gates.x\": scope \"newer\"; fix it", true,
		},
		{"ConfigRefusal_a crash line is no config refusal", FindConfigRefusal, crashLine + "\n", "", false},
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

	const pkgA, pkgB = "example.com/m/a", "example.com/m/b"
	budgetTests := []struct {
		name   string
		log    string
		want   BudgetLineFacts
		wantOK bool
	}{
		{
			"the line alone with no other failure", "budget findings: example.com/m/a, example.com/m/b; other failures: none; way forward: cut the tests\r\n",
			BudgetLineFacts{Packages: "example.com/m/a, example.com/m/b"}, true,
		},
		{
			"the line beside a failed test", FailedRunsPrefix + "tier0 (exit 1)\nbudget findings: example.com/m/a; other failures: stand; way forward: cut the tests\n",
			BudgetLineFacts{Packages: pkgA, OthersStand: true}, true,
		},
		{"a line naming neither word reads as standing", "budget findings: example.com/m/a; way forward: cut the tests\n", BudgetLineFacts{Packages: pkgA, OthersStand: true}, true},
		{"a log with no budget line", crashLine + "\n", BudgetLineFacts{}, false},
		{
			"the rendered line names each package once, sorted, and states that the change edits no test file of them",
			BudgetLine([]string{pkgB, pkgA, pkgB}, nil, nil, false) + "\n", BudgetLineFacts{Packages: "example.com/m/a, example.com/m/b", TestsStated: true}, true,
		},
		{
			"the rendered line beside another failure names each package whose tests the change edits once, sorted",
			"--- FAIL: TestA (0.00s)\n" + BudgetLine([]string{pkgA, pkgB}, []string{pkgB, pkgA, pkgB}, nil, true),
			BudgetLineFacts{Packages: "example.com/m/a, example.com/m/b", OthersStand: true, TestsChanged: "example.com/m/a, example.com/m/b", TestsStated: true}, true,
		},
		{
			"the rendered line names each package whose finding names a landing the branch lacks once, sorted",
			BudgetLine([]string{pkgA, pkgB}, []string{pkgA}, []string{pkgB, pkgA, pkgB}, false) + "\n",
			BudgetLineFacts{Packages: "example.com/m/a, example.com/m/b", TestsChanged: pkgA, TestsStated: true, BaselinesBehind: "example.com/m/a, example.com/m/b"}, true,
		},
	}
	for _, tt := range budgetTests {
		t.Run("Budget_"+tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := FindBudgetFindings(tt.log)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("FindBudgetFindings(%q) = %+v, %v; want %+v, %v", tt.log, got, ok, tt.want, tt.wantOK)
			}
		})
	}

	findingLine := BudgetFindingLine("tier0", BudgetFinding{
		Package: "example.com/m/a", BudgetSec: 60, FirstSeconds: 75, FirstHost: "neve", RerunVoid: "its test runner crashed",
		SlowestTests: []TestTime{{Test: "TestSlow", Seconds: 70}},
	})
	// The finding is one of its run's cause lines, so the failed-test readers must name none of its tests.
	report := FailureReportHeader + "\ntier0 (exit 1), log /runs/a.log:\n  " + findingLine + "\n" + FailedRunsPrefix + "tier0 (exit 1)\n"
	if got := NamedFailedTests(report); got != nil {
		t.Errorf("NamedFailedTests(report with a finding) = %+v; want none", got)
	}
	if got, ok := FailedTests(report); ok {
		t.Errorf("FailedTests(report with a finding) = %+v, true; want false", got)
	}
	mixed := FailureReportHeader + "\ntier0 (exit 1), log /runs/a.log:\n  example.com/m/a TestA:\n  " + findingLine + "\n" + FailedRunsPrefix + "tier0 (exit 1)\n"
	wantMixed := []FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}}
	if got, ok := FailedTests(mixed); !ok || !slices.Equal(got, wantMixed) {
		t.Errorf("FailedTests(report with a failed test and a finding) = %+v, %v; want %+v, true", got, ok, wantMixed)
	}
	withBudget := "--- FAIL: TestA (0.00s)\nbudget findings: example.com/m/a; other failures: stand; way forward: cut the tests\r\n" + "  " + findingLine + "\n" + FailedRunsPrefix + "tier0 (exit 1)\n"
	if got, want := WithoutBudgetLines(withBudget), "--- FAIL: TestA (0.00s)\n"+FailedRunsPrefix+"tier0 (exit 1)\n"; got != want {
		t.Errorf("WithoutBudgetLines() = %q; want %q", got, want)
	}
}
