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

	crash := Unjudged{CauseRunnerCrash, "tier1 (exit 134, SIGABRT)"}
	pressure := Unjudged{CauseMemoryPressure, "tier1 (exit 1), guard tier1 (exit 1)"}
	fault := Unjudged{CauseFarmFault, "tier1 (exit 1), tier2 (not run)"}
	lacking := Unjudged{CauseMissingToolchain, "build (exit 127, cargo not found)"}
	lost := Unjudged{CausePrebuiltLost, "tier2 (exit 1)"}
	farmLack := Unjudged{CauseFarmLack, "tier1 (exit 1, absent@1.0.0)"}
	noTent := Unjudged{CauseTentRefused, "tier1 (not run)"}
	closingTests := []struct {
		name   string
		log    string
		except []UnjudgedCause
		// want is the zero value for a log that gives no reason.
		want Unjudged
	}{
		{name: "RunnerCrash_the crash line after the closing line of failed runs", log: "Aborted (core dumped)\n" + FailedRunsPrefix + "tier1 (exit 134)\r\n" + crash.Line() + "\r\n", want: crash},
		{name: "RunnerCrash_a log with no crash line", log: "Fatal error. Internal CLR error. (0x80131506)\n" + FailedRunsPrefix + "tier1 (exit 134)\n"},
		{name: "MemoryPressure_the pressure line after the closing line of failed runs", log: "signal: killed\n" + FailedRunsPrefix + "tier1 (exit 1)\r\n" + pressure.Line() + "\r\n", want: pressure},
		{name: "FarmFault_the farm fault line after the closing line of failed runs", log: FailedRunsPrefix + "tier1 (exit 1)\r\n" + fault.Line() + "\r\n", want: fault},
		{name: "MissingToolchain_the line after the closing line of failed runs", log: FailedRunsPrefix + "build (exit 127)\r\n" + lacking.Line() + "\r\n", want: lacking},
		{
			name: "ConfigRefusal_the refusal line names its cause on one line",
			log: "{\"error\":\"gate test: cannot read the hub's gate config\"}\r\n" +
				Unjudged{CauseConfigRefused, "config key \"gate.gates.x\": scope \"newer\";\n  fix it"}.Line() + "\r\n",
			want: Unjudged{CauseConfigRefused, "config key \"gate.gates.x\": scope \"newer\"; fix it"},
		},
		// The log may come from another build of the gate, so each opening is written out.
		{name: "RunnerCrash_the written-out line", log: "lym gate test: runner crash: tier1 (exit 134, SIGABRT); rest\n", want: crash},
		{name: "MemoryPressure_the written-out line", log: "lym gate test: memory pressure stop: tier1 (exit 1), guard tier1 (exit 1); rest\n", want: pressure},
		{name: "ConfigRefusal_the written-out line", log: "lym gate test: config refusal: scope \"newer\"; fix it\n", want: Unjudged{CauseConfigRefused, "scope \"newer\"; fix it"}},
		{name: "PrebuiltLost_the written-out line", log: "lym gate test: prebuilt lym lost: tier2 (exit 1); rest\n", want: lost},
		{name: "MissingToolchain_the written-out line", log: "lym gate test: missing toolchain: build (exit 127, cargo not found); rest\n", want: lacking},
		{name: "FarmFault_the written-out line", log: "lym gate test: farm fault: tier1 (exit 1), tier2 (not run); rest\n", want: fault},
		{name: "TempSpace_the written-out line", log: "lym gate test: temp space stop: tier2 (exit 1, 900 MB free of 16384 MB at /tmp); rest\n", want: Unjudged{CauseTempSpace, "tier2 (exit 1, 900 MB free of 16384 MB at /tmp)"}},
		{name: "FarmLack_the line before a farm fault line", log: fault.Line() + "\n" + farmLack.Line() + "\n", want: farmLack},
		{name: "FarmLack_the written-out line", log: "lym gate test: farm lacks a dependency: tier1 (exit 1, absent@1.0.0); rest\n", want: farmLack},
		{name: "TentRefused_the line after the refusal", log: "{\"error\":\"no tent\"}\n" + noTent.Line() + "\n", want: noTent},
		{name: "TentRefused_the written-out line", log: "lym gate test: tent refusal: tier1 (not run); rest\n", want: noTent},
		{name: "QuotaUsedUp_the written-out line", log: "lym gate test: quota used up: tier4 (exit 1, TestA: resets at noon); rest\n", want: Unjudged{CauseQuotaUsedUp, "tier4 (exit 1, TestA: resets at noon)"}},
		{name: "ServiceDown_the written-out line", log: "lym gate test: service down: tier4 (exit 1, TestA: answered 502); rest\n", want: Unjudged{CauseServiceDown, "tier4 (exit 1, TestA: answered 502)"}},
		{name: "Except_a left-out cause gives way to the next one", log: crash.Line() + "\n" + fault.Line() + "\n", except: []UnjudgedCause{CauseRunnerCrash}, want: fault},
		{name: "Except_a log naming only left-out causes gives none", log: crash.Line() + "\n" + lost.Line() + "\n", except: []UnjudgedCause{CauseRunnerCrash, CausePrebuiltLost}},
	}
	for _, tt := range closingTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			found, ok := FindUnjudged(tt.log, tt.except...)
			if found != tt.want || ok != (tt.want != Unjudged{}) {
				t.Errorf("FindUnjudged(%q, %q) = %+v, %v; want %+v", tt.log, tt.except, found, ok, tt.want)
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
		{"a log with no budget line", crash.Line() + "\n", BudgetLineFacts{}, false},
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
