// failedtests_test.go covers the read of a failure report's failed tests and the call that runs them alone.

package gateslot

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reportReadings is what each reader of a failure report returns for one report.
type reportReadings struct {
	failed, rerun     []FailedTest
	failedOK, rerunOK bool
	named             []FailedTest
	reported          []ReportedFailure
	complete          bool
	runFailures       []string
	runFailuresOK     bool
	names, outside    []string
	unrun             []FailedTest
	// unrunUnnamed is set for a report that does not name everything its runs left unrun.
	unrunUnnamed bool
}

func TestFailureReportReadersDifferOverOneReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const pkgA, pkgB = "example.com/m/a", "example.com/m/b"
	// Every row reads these lines and then its own.
	shared := []string{
		"tier0 (exit 1), log /runs/a.log:",
		"  example.com/m/a TestA/sub:",
		"    a_test.go:3: got 1; want 2",
		"    example.com/m/z, failed outside any test:",
		"    " + ReportCutPrefix + "3" + HiddenLinesMid + " the log holds them",
		"guard tier0 (exit 1), log /runs/g.log:",
		"  example.com/m/a TestA/sub:",
		"  example.com/m/a TestA/other:",
	}
	testA := []FailedTest{{Tier: 0, Package: pkgA, Test: "TestA"}}
	reported := []ReportedFailure{
		{Package: pkgA, Test: "TestA/sub", Lines: []string{"a_test.go:3: got 1; want 2", "example.com/m/z, failed outside any test:"}},
		{Package: pkgA, Test: "TestA/sub"},
		{Package: pkgA, Test: "TestA/other"},
	}
	runFailures := []string{"tier0 example.com/m/a TestA/sub", "guard tier0 example.com/m/a TestA/sub", "guard tier0 example.com/m/a TestA/other"}
	names := []string{"example.com/m/a TestA/sub", "example.com/m/a TestA/other"}

	tests := []struct {
		name string
		more []string
		want reportReadings
	}{
		{
			name: "repeats across a tier and a guard run",
			want: reportReadings{
				failed: testA, failedOK: true, rerun: testA, rerunOK: true, named: testA,
				reported: reported, complete: true, runFailures: runFailures, runFailuresOK: true, names: names,
			},
		},
		{
			name: "a cut",
			more: []string{ReportCutPrefix + "3 more lines in the log", "  example.com/m/b TestB:", "  example.com/m/b, failed outside any test:"},
			want: reportReadings{named: testA, reported: reported, runFailures: runFailures, runFailuresOK: true, names: names},
		},
		{
			name: "an empty tier run",
			more: []string{"tier1 (exit 1), log /runs/b.log:"},
			want: reportReadings{
				named: testA, reported: reported,
				runFailures: slices.Concat(runFailures, []string{"tier1 (exit 1)"}), runFailuresOK: true, names: names,
			},
		},
		{
			name: "an unknown line",
			more: []string{"  lym gate test: tier timeout: tier0 exceeded timeout_min 30m0s; find the hang"},
			want: reportReadings{named: testA, reported: reported, complete: true, runFailures: runFailures, runFailuresOK: true, names: names},
		},
		{
			name: "a run that is no tier's",
			more: []string{"vet tier1 (exit 1), log /runs/v.log:", "  example.com/m/b TestB:", "  example.com/m/b, failed outside any test:"},
			want: reportReadings{
				named: slices.Concat(testA, []FailedTest{{Tier: -1, Package: pkgB, Test: "TestB"}}), reported: reported, complete: true,
				names: names, outside: []string{pkgB},
			},
		},
		{
			name: "a run with a budget finding alone",
			more: []string{"tier1 (exit 1), log /runs/b.log:", "  " + budgetFindingPrefix + "tier1 example.com/m/b took 75 s"},
			want: reportReadings{
				failed: testA, failedOK: true, rerun: testA, rerunOK: true, named: testA, reported: reported,
				runFailures: slices.Concat(runFailures, []string{"tier1 (exit 1)"}), runFailuresOK: true, names: names,
			},
		},
		{
			name: "a test of a language that names no package",
			more: []string{"tier1 (exit 1), log /runs/b.log:", "  Ns.Tests.Scales(2):"},
			want: reportReadings{
				named: testA, reported: reported, runFailures: slices.Concat(runFailures, []string{"tier1 Ns.Tests.Scales(2)"}), runFailuresOK: true,
				names: slices.Concat(names, []string{"Ns.Tests.Scales(2)"}),
			},
		},
		{
			name: "a package that left a process running, twice",
			more: []string{
				"tier1 (exit 1), log /runs/b.log:",
				"  example.com/m/b, failed outside any test:", "    " + leakedLine,
				"  example.com/m/b, failed outside any test:", "    " + leakedLine,
			},
			want: reportReadings{
				rerun: slices.Concat(testA, []FailedTest{{Tier: 1, Package: pkgB}}), rerunOK: true, named: testA,
				reported: slices.Concat(reported, []ReportedFailure{{Package: pkgB, Lines: []string{leakedLine}}, {Package: pkgB, Lines: []string{leakedLine}}}), complete: true,
				runFailures:   slices.Concat(runFailures, []string{"tier1 example.com/m/b, failed outside any test", "tier1 example.com/m/b, failed outside any test"}),
				runFailuresOK: true, names: names, outside: []string{pkgB},
			},
		},
		{
			name: "a package cut short and targets the run did not get to",
			more: []string{
				"tier1 (exit 1), log /runs/b.log:", "  example.com/m/b TestB:",
				"  example.com/m/b" + ReportCutShortSuffix, "  " + ReportUnrunLine([]string{"./c", "./nested/..."}),
			},
			want: reportReadings{
				failed: slices.Concat(testA, []FailedTest{{Tier: 1, Package: pkgB, Test: "TestB"}}), failedOK: true,
				rerun: slices.Concat(testA, []FailedTest{{Tier: 1, Package: pkgB, Test: "TestB"}}), rerunOK: true,
				named:    slices.Concat(testA, []FailedTest{{Tier: 1, Package: pkgB, Test: "TestB"}}),
				reported: slices.Concat(reported, []ReportedFailure{{Package: pkgB, Test: "TestB"}}), complete: true,
				runFailures: slices.Concat(runFailures, []string{"tier1 example.com/m/b TestB"}), runFailuresOK: true,
				names: slices.Concat(names, []string{"example.com/m/b TestB"}),
				unrun: []FailedTest{{Tier: 1, Package: pkgB}, {Tier: 1, Package: "./c"}, {Tier: 1, Package: "./nested/..."}},
			},
		},
		{
			name: "a run that ended early and does not name what it left",
			more: []string{"tier1 (exit 1), log /runs/b.log:", "  example.com/m/b TestB:", "  " + ReportUnrunLine(nil)},
			want: reportReadings{
				failed: slices.Concat(testA, []FailedTest{{Tier: 1, Package: pkgB, Test: "TestB"}}), failedOK: true,
				rerun: slices.Concat(testA, []FailedTest{{Tier: 1, Package: pkgB, Test: "TestB"}}), rerunOK: true,
				named:    slices.Concat(testA, []FailedTest{{Tier: 1, Package: pkgB, Test: "TestB"}}),
				reported: slices.Concat(reported, []ReportedFailure{{Package: pkgB, Test: "TestB"}}), complete: true,
				runFailures: slices.Concat(runFailures, []string{"tier1 example.com/m/b TestB"}), runFailuresOK: true,
				names: slices.Concat(names, []string{"example.com/m/b TestB"}), unrunUnnamed: true,
			},
		},
		{
			name: "a package that does not compile",
			more: []string{"tier1 (exit 1), log /runs/b.log:", "  example.com/m/b, failed outside any test:", "    b_test.go:3: undefined: x"},
			want: reportReadings{
				named: testA, reported: slices.Concat(reported, []ReportedFailure{{Package: pkgB, Lines: []string{"b_test.go:3: undefined: x"}}}), complete: true,
				names: names, outside: []string{pkgB},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			log := "FAIL\r\n" + FailureReportHeader + "\r\n" + strings.Join(slices.Concat(shared, tt.more), "\r\n") + "\r\n" +
				FailedRunsPrefix + "tier0 (exit 1); the exit code is tier0's\r\n"
			var got reportReadings
			got.failed, got.failedOK = FailedTests(log)
			got.rerun, got.rerunOK = RerunTargets(log)
			got.named = NamedFailedTests(log)
			got.reported, got.complete = ReportedFailures(log)
			got.runFailures, got.runFailuresOK = TierRunFailures(log)
			got.names, got.outside = TierFailureNames(log), PackagesFailedOutsideTests(log)
			unrun, allNamed := UnrunTargets(log)
			got.unrun, got.unrunUnnamed = unrun, !allNamed
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("readings = %+v; want %+v", got, tt.want)
			}
		})
	}
}

// rerunWant is the rerun a case expects of its report when that differs from the failed tests it expects.
type rerunWant struct {
	targets []FailedTest
	ok      bool
}

func TestFailedTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	report := func(lines ...string) string {
		return "=== RUN   TestA\nFAIL\n" + FailureReportHeader + "\n" + strings.Join(lines, "\n") + "\n" +
			FailedRunsPrefix + "tier0 (exit 1); the exit code is tier0's\n"
	}
	tests := []struct {
		name   string
		log    string
		want   []FailedTest
		wantOK bool
		// rerun is nil when the report's rerun matches want and wantOK.
		rerun *rerunWant
	}{
		{
			name: "tests of a tier and a guard run each keep their run's tier, a subtest folded into its test once",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/a TestA/sub:",
				"    a_test.go:3: got 1; want 2",
				"  example.com/m/a TestA/other:",
				"  example.com/m/b TestB:",
				"guard tier1 (exit 1), log /runs/g.log:",
				"  example.com/m/g TestGuard:",
				"gate test: the change touches a/a.go",
			),
			want:   []FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}, {Tier: 0, Package: "example.com/m/b", Test: "TestB"}, {Tier: 1, Package: "example.com/m/g", Test: "TestGuard"}},
			wantOK: true,
		},
		{
			name: "a log with no report names none",
			log:  "--- FAIL: TestA (0.00s)\nFAIL\texample.com/m/a\t0.1s\n",
		},
		{
			name: "a failure outside any test names none",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "  example.com/m/b, failed outside any test:", "    b.go:3: undefined: x"),
		},
		{
			name: "a build step names none",
			log:  report("build (exit 2), log /runs/b.log:", "  its output:", "    main.go:1: syntax error"),
		},
		{
			name: "a vet run names none",
			log:  report("vet tier1 (exit 1), log /runs/v.log:", "  example.com/m/a TestA:"),
		},
		{
			name: "a timed-out run's cause line names none",
			log:  report("tier1 (timed out), log /runs/a.log:", "  lym gate test: tier timeout: tier1 exceeded timeout_min 30m0s; find the hang"),
		},
		{
			name: "a run that names no failed test beside one that does names none",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  no failing test or error line was read from its output; its log holds the cause", "tier1 (exit 1), log /runs/b.log:", "  example.com/m/a TestA:"),
		},
		{
			name: "a cut report names none",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "... 12 more lines cut (tier0: 12); the logs named above hold the cut lines of a run with a log"),
		},
		{
			name: "a failed test and a package that left a process running, each with its run's tier, are rerun",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/a TestA:",
				"tier1 (exit 1), log /runs/b.log:",
				"  example.com/m/b, failed outside any test:",
				"    "+leakedLine,
			),
			rerun: &rerunWant{targets: []FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}, {Tier: 1, Package: "example.com/m/b"}}, ok: true},
		},
		{
			name: "a package that left a process running beside lines that fail nothing is rerun whole",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/b, failed outside any test:",
				"    "+leakedLine,
				"    exit status 1",
			),
			rerun: &rerunWant{targets: []FailedTest{{Tier: 0, Package: "example.com/m/b"}}, ok: true},
		},
		{
			name: "a leaked process following a race report in the same package names none",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/b, failed outside any test:",
				"    WARNING: DATA RACE",
				"    "+leakedLine,
			),
		},
		{
			name: "a leaked process past the report's cut names none",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/b, failed outside any test:", ReportCutPrefix+"3 more lines cut (tier0: 3); the logs named above hold the cut lines of a run with a log", "    "+leakedLine),
		},
		{
			name: "a package that left a process running under a vet run names none",
			log:  report("vet tier1 (exit 1), log /runs/v.log:", "  example.com/m/b, failed outside any test:", "    "+leakedLine),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := FailedTests(tt.log)
			if ok != tt.wantOK || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("FailedTests() = %+v, %v; want %+v, %v", got, ok, tt.want, tt.wantOK)
			}
			wantRerun, wantRerunOK := tt.want, tt.wantOK
			if tt.rerun != nil {
				wantRerun, wantRerunOK = tt.rerun.targets, tt.rerun.ok
			}
			gotRerun, rerunOK := RerunTargets(tt.log)
			if rerunOK != wantRerunOK || !reflect.DeepEqual(gotRerun, wantRerun) {
				t.Errorf("RerunTargets() = %+v, %v; want %+v, %v", gotRerun, rerunOK, wantRerun, wantRerunOK)
			}
		})
	}
}

// leakedLine is the output line that names a process a package's tests left running.
const leakedLine = `testmain: process 4242 left running by the package in /tmp/lym-kit-1: ["sleep" "60"]`

func TestNamedFailedTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	report := func(lines ...string) string {
		return "=== RUN   TestA\nFAIL\n" + FailureReportHeader + "\n" + strings.Join(lines, "\n") + "\n" +
			FailedRunsPrefix + "tier0 (exit 1); the exit code is tier0's\n"
	}
	tests := []struct {
		name string
		log  string
		want []FailedTest
	}{
		{
			name: "tests of a tier and a guard run keep their run's tier, a subtest folded into its test once",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/a TestA/sub:",
				"    a_test.go:3: got 1; want 2",
				"  example.com/m/a TestA/other:",
				"guard tier1 (exit 1), log /runs/g.log:",
				"  example.com/m/g TestGuard:",
			),
			want: []FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}, {Tier: 1, Package: "example.com/m/g", Test: "TestGuard"}},
		},
		{
			name: "a test beside a cut line is read, and a test below the cut line is not",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/a TestA:",
				ReportCutPrefix+"12 more lines cut (tier0: 12); the logs named above hold the cut lines of a run with a log",
				"  example.com/m/b TestB:",
			),
			want: []FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}},
		},
		{
			name: "a test beside another package's failure outside any test is read",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/b"+ReportOutsideAnyTestSuffix+":",
				"    b.go:3: undefined: x",
				"  example.com/m/a TestA:",
			),
			want: []FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}},
		},
		{
			name: "a test beside a cause line and unparsed output is read",
			log: report(
				"tier1 (timed out), log /runs/a.log:",
				"  lym gate test: tier timeout: tier1 exceeded timeout_min 30m0s; find the hang",
				"  "+ReportOutputLine,
				"    stray line",
				"  example.com/m/a TestA:",
			),
			want: []FailedTest{{Tier: 1, Package: "example.com/m/a", Test: "TestA"}},
		},
		{
			name: "a test under a run that is no tier or guard run has tier -1",
			log:  report("vet tier1 (exit 1), log /runs/v.log:", "  example.com/m/a TestA:"),
			want: []FailedTest{{Tier: -1, Package: "example.com/m/a", Test: "TestA"}},
		},
		{name: "a log with no report names none", log: "--- FAIL: TestA (0.00s)\nFAIL\texample.com/m/a\t0.1s\n"},
		{name: "a report that names no test names none", log: report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/b"+ReportOutsideAnyTestSuffix+":")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := NamedFailedTests(tt.log); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("NamedFailedTests() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestTierFailureNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	report := func(lines ...string) string {
		return "Failed!\n" + FailureReportHeader + "\n" + strings.Join(lines, "\n") + "\n" +
			FailedRunsPrefix + "tier0 (exit 1); the exit code is tier0's\n"
	}
	tests := []struct {
		name string
		log  string
		want []string
	}{
		{
			name: "the failures of a tier and a guard run are read once each, a Go test with its package",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  AreaIsPositive:",
				"    Expected: greater than 0",
				"  Scales(2):",
				"  AreaIsPositive:",
				"guard tier1 (exit 1), log /runs/g.log:",
				"  example.com/m/g TestGuard:",
			),
			want: []string{"AreaIsPositive", "Scales(2)", "example.com/m/g TestGuard"},
		},
		{
			name: "a package that failed outside any test, a cause line and a build run's lines name none",
			log: report(
				"build (exit 1), log /runs/b.log:",
				"  "+ReportOutputLine,
				"    error CS0117: no Two",
				"tier0 (timed out), log /runs/a.log:",
				"  lym gate test: tier timeout: tier0 exceeded timeout_min 30m0s; find the hang",
				"  example.com/m/b"+ReportOutsideAnyTestSuffix+":",
				"  AreaIsPositive:",
			),
			want: []string{"AreaIsPositive"},
		},
		{
			name: "a failure line under a build run names none",
			log: report(
				"build (exit 1), log /runs/b.log:",
				"  Ns.C.M:",
				"tier0 (exit 1), log /runs/a.log:",
				"  AreaIsPositive:",
			),
			want: []string{"AreaIsPositive"},
		},
		{
			name: "a failure below the cut line is not read",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  AreaIsPositive:",
				ReportCutPrefix+"12 more lines cut (tier0: 12); the logs named above hold the cut lines of a run with a log",
				"  Scales:",
			),
			want: []string{"AreaIsPositive"},
		},
		{name: "a log with no report names none", log: "Failed AreaIsPositive [3 ms]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := TierFailureNames(tt.log); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("TierFailureNames() = %q; want %q", got, tt.want)
			}
		})
	}
}

func TestTierRunFailures(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	report := func(lines ...string) string {
		return "FAIL\n" + FailureReportHeader + "\n" + strings.Join(lines, "\n") + "\n" +
			FailedRunsPrefix + "tier0 (exit 1); the exit code is tier0's\n"
	}
	tests := []struct {
		name   string
		log    string
		want   []string
		wantOK bool
	}{
		{
			name: "every failure of tier and guard runs is named with its run's label, a run naming none by its outcome, up to a cut",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/a TestA/sub:",
				"    a_test.go:3: got 1; want 2",
				"  Ns.Tests.EnumeratesTree(x: 1):",
				"    System.UnauthorizedAccessException : denied",
				"tier1 (exit 1), log /runs/b.log:",
				"  its output:",
				"    some line",
				"guard tier1 (exit 1), log /runs/g.log:",
				"  example.com/m/g TestGuard:",
				"... 3 more lines cut (guard tier1: 3); the logs named above hold the cut lines of a run with a log",
			),
			want:   []string{"tier0 example.com/m/a TestA/sub", "tier0 Ns.Tests.EnumeratesTree(x: 1)", "tier1 (exit 1)", "guard tier1 example.com/m/g TestGuard"},
			wantOK: true,
		},
		{
			name:   "a run with a cause line and no failure is listed by its outcome",
			log:    report("tier1 (timed out), log /runs/a.log:", "  lym gate test: tier timeout: tier1 exceeded timeout_min 30m0s; find the hang"),
			want:   []string{"tier1 (timed out)"},
			wantOK: true,
		},
		{
			name: "a package that failed outside any test is no test run",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "  example.com/m/b, failed outside any test:", "    b.go:3: undefined: x"),
		},
		{
			name: "a package that failed outside any test by leaving a process running is listed",
			log: report(
				"tier0 (exit 1), log /runs/a.log:",
				"  example.com/m/a TestA:",
				"  example.com/m/b, failed outside any test:",
				"    exit status 1",
				"    "+leakedLine,
			),
			want:   []string{"tier0 example.com/m/a TestA", "tier0 example.com/m/b, failed outside any test"},
			wantOK: true,
		},
		{
			name: "a leaked process following a race report in the same package is no rerunnable failure",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/b, failed outside any test:", "    WARNING: DATA RACE", "    "+leakedLine),
		},
		{
			name: "a leaked process named under another failure does not make a failure outside any test rerunnable",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/b, failed outside any test:", "    b.go:3: undefined: x", "  example.com/m/a TestA:", "    "+leakedLine),
		},
		{
			name: "a report that lists no run names none",
			log:  report(),
		},
		{
			name: "a build step beside a tier run is no test run",
			log:  report("tier0 (exit 1), log /runs/a.log:", "  example.com/m/a TestA:", "build (exit 2), log /runs/b.log:", "  its output:"),
		},
		{
			name: "a vet run is no test run",
			log:  report("vet tier1 (exit 1), log /runs/v.log:", "  its output:", "    p.go:3:2: unreachable code"),
		},
		{
			name: "a lint step is no test run",
			log:  report("lint comments (1 finding); way forward: fix it:", "  a.go:3: // wrapped at the"),
		},
		{
			name: "a log with no report names none",
			log:  "--- FAIL: TestA (0.00s)\nFAIL\texample.com/m/a\t0.1s\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := TierRunFailures(tt.log)
			if ok != tt.wantOK || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("TierRunFailures() = %q, %v; want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestFailedTestsCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		goos    string
		failed  []FailedTest
		want    string
		wantErr bool
	}{
		{
			name: "one call per tier in tier order, each package and name once",
			goos: "linux",
			failed: []FailedTest{
				{Tier: 1, Package: "example.com/m/b", Test: "TestB"},
				{Tier: 0, Package: "example.com/m/c", Test: "TestA"},
				{Tier: 0, Package: "example.com/m/a", Test: "TestC"},
				{Tier: 0, Package: "example.com/m/a", Test: "TestA"},
			},
			want: "lym gate test --wait --stop-on-fail --tier 0 'example.com/m/a' 'example.com/m/c' -- -run '^(TestA|TestC)$'" +
				" && lym gate test --wait --stop-on-fail --tier 1 'example.com/m/b' -- -run '^(TestB)$'",
		},
		{
			name: "a package to run whole follows its tier's named tests in a call of its own",
			goos: "linux",
			failed: []FailedTest{
				{Tier: 1, Package: "example.com/m/c"},
				{Tier: 0, Package: "example.com/m/b"},
				{Tier: 0, Package: "example.com/m/a", Test: "TestA"},
			},
			want: "lym gate test --wait --stop-on-fail --tier 0 'example.com/m/a' -- -run '^(TestA)$'" +
				" && lym gate test --wait --stop-on-fail --tier 0 'example.com/m/b'" +
				" && lym gate test --wait --stop-on-fail --tier 1 'example.com/m/c'",
		},
		{
			name:   "cmd quoting on windows",
			goos:   "windows",
			failed: []FailedTest{{Tier: 0, Package: "example.com/m/a", Test: "TestA"}},
			want:   `lym gate test --wait --stop-on-fail --tier 0 "example.com/m/a" -- -run "^(TestA)$"`,
		},
		{
			name:    "no failed test is refused",
			goos:    "linux",
			wantErr: true,
		},
		{
			name:    "a package cmd cannot quote is refused",
			goos:    "windows",
			failed:  []FailedTest{{Tier: 0, Package: "example.com/m/100%", Test: "TestA"}},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := FailedTestsCall(tt.goos, tt.failed)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("FailedTestsCall(%q, %+v) = %q, %v; want %q, error %v", tt.goos, tt.failed, got, err, tt.want, tt.wantErr)
			}
		})
	}
}
