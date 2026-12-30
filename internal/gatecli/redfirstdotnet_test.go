// redfirstdotnet_test.go covers the dotnet path of `lym gate red-first`, with its git reads of the base and the tier runs replaced by fakes.
// It pins the selection of the changed test methods, the base's checkout and the verdict.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// tierSummary returns the summary line of a tier0 run that discovered the given number of tests
// and exited with the given code, followed by a newline.
func tierSummary(discovered, exitCode int) string {
	return gateslot.TierSummaryLine(gateslot.RunRecord{Tier: 0, ScopeForm: "--base main", Discovered: discovered, ExitCode: exitCode}, "/l/tier0.log") + "\n"
}

// unreadPass is the line on a passing run that printed no test summary.
// unreadReport is the failure report of a failing run with neither a failed test nor an error line.
var (
	unreadPass = emptyPassNotice(tierRun{tier: gateslot.Tier{Counter: counterVSTest}},
		invocation{targets: []string{"Calc.Tests.csproj"}}, "/c", 0, true) + "\n"
	unreadReport = strings.Join(renderFailureReport([]failedRun{{label: "tier0", outcome: "exit 1", log: "/l/tier0.log"}}, nil), "\n") + "\n"
)

//testtiming:keep pins parameterized and fully qualified failure-name matching, another test's failure and an out-of-project compile error judging none, and the exact build-error text
func TestJudgeDotnetRedFirst_ReadsTheRunsExitCodeFailureReportAndCompileErrors(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	projectDir := filepath.Join(string(filepath.Separator)+"c", "base", "Calc.Tests")
	addsTwo := dotnetimpact.ChangedTest{File: "Calc.Tests/CalcTests.cs", Class: "Calc.Tests.CalcTests", Method: "AddsTwo"}
	scales := dotnetimpact.ChangedTest{File: "Calc.Tests/CalcTests.cs", Class: "Calc.Tests.CalcTests", Method: "Scales"}
	tests := []dotnetimpact.ChangedTest{addsTwo, scales}
	report := func(failureLines ...string) string {
		lines := append([]string{gateslot.FailureReportHeader, "tier0 (exit 1), log /l/tier0.log:"}, failureLines...)
		return tierSummary(2, 1) + strings.Join(lines, "\n") + "\ngate test: failed runs: tier0 (exit 1)\n"
	}
	compileError := func(file string) string {
		return file + "(3,9): error CS0117: 'Calc' does not contain a definition for 'Two' [" + filepath.Join(projectDir, "Calc.Tests.csproj") + "]\n"
	}

	fixture := dotnetimpact.ChangedTest{File: "Calc.Tests/SizedTests.cs", Class: "Calc.Tests.SizedTests", Method: "Fits", Open: true}
	ran := func(name string, passed bool) methodResult {
		return methodResult{name: name, passed: passed, failed: !passed}
	}
	renamed := dotnetimpact.ChangedTest{File: "Calc.Tests/CalcTests.cs", Class: "Calc.Tests.CalcTests", Method: "AddsTwo", Renamed: true, Others: []string{"Scales"}}

	rows := []struct {
		name     string
		exitCode int
		captured string
		results  []methodResult
		// running are the tests a test host was running when it died.
		running []string
		// tests are the changed tests; nil takes addsTwo and scales.
		tests []dotnetimpact.ChangedTest
		want  dotnetVerdict
	}{
		{
			name: "ATestTheReportGivesAnotherNameIsRedByTheMethodItsResultRan", exitCode: 1, captured: report("  adds two:", "  scales <Int32>:"),
			results: []methodResult{ran("Calc.Tests.CalcTests.AddsTwo", false), ran("Calc.Tests.CalcTests.Scales", true)},
			want:    dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{addsTwo}},
		},
		{
			name: "AFailedCaseUnderANameOfItsOwnMakesItsRenamedTestRed", exitCode: 1, captured: report("  adds two:"), tests: []dotnetimpact.ChangedTest{renamed},
			results: []methodResult{ran("Calc.Tests.CalcTests.adds two", false)},
			want:    dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{renamed}},
		},
		{
			name: "AFailedRenamedCaseBesideAPassedCaseIsRed", exitCode: 1, captured: report("  adds two:"), tests: []dotnetimpact.ChangedTest{renamed},
			results: []methodResult{ran("Calc.Tests.CalcTests.AddsTwo(1)", true), ran("Calc.Tests.CalcTests.adds two", false)},
			want:    dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{renamed}},
		},
		{
			name: "AFailureOfAnotherTestOfTheFixtureLeavesAPassedTestGreen", exitCode: 1, captured: report("  Grows:"), tests: []dotnetimpact.ChangedTest{fixture},
			results: []methodResult{ran("Calc.Tests.SizedTests(1).Fits", true), ran("Calc.Tests.SizedTests(1).Grows", false)},
			want:    dotnetVerdict{outcome: redFirstGreen},
		},
		{
			name: "ARunOfOnlyOtherTestsOfTheFixtureRanNoneOfTheTests", exitCode: 0, captured: tierSummary(1, 0), tests: []dotnetimpact.ChangedTest{fixture},
			results: []methodResult{ran("Calc.Tests.SizedTests(1).Grows", true)},
			want:    dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true},
		},
		{
			name: "AChangedTestThatRanWhenTheTestHostDiedIsRed", exitCode: 1, captured: tierSummary(0, 1) + unreadReport,
			running: []string{"Calc.Tests.CalcTests.Scales(3)"},
			want:    dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{scales}},
		},
		{
			name: "AChangedTestThatRanWhenTheGateCutTheRunShortIsNotRed", exitCode: 1,
			captured: tierSummary(0, 1) + gateslot.TierTimeoutLine("tier0", 30*time.Minute) + "\n",
			running:  []string{"Calc.Tests.CalcTests.Scales(3)"},
			want:     dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ATestHostThatDiedInAnotherTestJudgedNoneAndNamesIt", exitCode: 1, captured: tierSummary(0, 1) + unreadReport,
			running: []string{"Calc.Tests.OtherTests.Overflows"},
			want:    dotnetVerdict{outcome: redFirstUnjudged, crashed: true, running: []string{"Calc.Tests.OtherTests.Overflows"}},
		},
		{name: "ARunThatDiscoveredTestsAndPassedIsGreen", exitCode: 0, captured: tierSummary(2, 0) + "Passed!\n", want: dotnetVerdict{outcome: redFirstGreen}},
		{name: "ARunThatPassedWithNoSummaryLineIsGreen", exitCode: 0, captured: "Passed!\n", want: dotnetVerdict{outcome: redFirstGreen}},
		{
			name: "ARunThatPassedWithNoTestDiscoveredJudgedNoneAsNoTestRan", exitCode: 0, captured: tierSummary(0, 0),
			want: dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true},
		},
		{
			name: "ARunThatPassedWithNoSummaryToReadIsUnread", exitCode: 0, captured: unreadPass + tierSummary(0, 0),
			want: dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true, unread: true},
		},
		{
			name: "ARunThatFailedWithNothingToReadIsUnread", exitCode: 1, captured: tierSummary(0, 1) + unreadReport,
			want: dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true, unread: true},
		},
		{
			name: "ATestTheReportNamesWithASpaceBeforeItsArgumentsIsRed", exitCode: 1, captured: report("  Scales (2):"),
			want: dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{scales}},
		},
		{
			name: "ATestTheReportNamesByItsMethodIsRed", exitCode: 1, captured: report("  AddsTwo:", "    Expected: 2"),
			want: dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{addsTwo}},
		},
		{
			name: "AParameterizedTestTheReportNamesWithItsArgumentsIsRed", exitCode: 1, captured: report("  Scales(2):"),
			want: dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{scales}},
		},
		{
			name: "ATestTheReportNamesByItsFullyQualifiedNameIsRed", exitCode: 1, captured: report("  Calc.Tests.CalcTests.AddsTwo:"),
			want: dotnetVerdict{outcome: redFirstRed, red: []dotnetimpact.ChangedTest{addsTwo}},
		},
		{name: "AFailureOfAnotherTestJudgedNone", exitCode: 1, captured: report("  AddsThree:"), want: dotnetVerdict{outcome: redFirstUnjudged}},
		{
			name: "ACompileErrorInAFileOfTheTestProjectMakesEveryTestRed", exitCode: 1, captured: compileError(filepath.Join(projectDir, "CalcTests.cs")),
			want: dotnetVerdict{outcome: redFirstRed, red: tests, buildError: "CalcTests.cs: CS0117: 'Calc' does not contain a definition for 'Two'"},
		},
		{
			name: "ACompileErrorOutsideTheTestProjectJudgedNoneAsNoTestRan", exitCode: 1,
			captured: compileError(filepath.Join(string(filepath.Separator)+"c", "base", "Calc", "Calc.cs")) + tierSummary(0, 1),
			want:     dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true},
		},
		{
			name: "AFailedSharedBuildJudgedNoneAsNoTestRan", exitCode: 1,
			captured: recordedLine(t, "analyzer-error.txt", "error xUnit1013") + "\n" + gateslot.BuildSummaryLine(gateslot.RunRecord{Tier: 0, ExitCode: 1}, "/l/build.log") + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true},
		},
		{
			name: "ARunWhoseCommandLineDotnetRefusedIsUnread", exitCode: 1,
			captured: dotnetTestRecording(t, "property-refused.txt") + tierSummary(0, 1),
			want:     dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true, unread: true},
		},
		{
			name: "ARunThatSaysOnlyThatItsTestRunFailedIsUnread", exitCode: 1,
			captured: recordedLine(t, "property-failed.txt", "error run failed:") + "\n" + tierSummary(0, 1),
			want:     dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true, unread: true},
		},
		{
			name: "ARefusedRunIsNoRunWithoutTests", exitCode: 1,
			captured: `{"error":"gate test: tier0 got no slot; way forward: re-run the same command","ok":false}` + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunRefusedAfterItsBuildPassedIsNoRunWithoutTests", exitCode: 1,
			captured: gateslot.BuildSummaryLine(gateslot.RunRecord{Tier: 0}, "/l/build.log") + "\n" +
				`{"error":"gate test: tier0 got no slot; way forward: re-run the same command","ok":false}` + "\n",
			want: dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunRefusedAfterACrashedBuildAndItsRerunIsNoRunWithoutTests", exitCode: 1,
			captured: gateslot.BuildSummaryLine(gateslot.RunRecord{Tier: 0, ExitCode: 134}, "/l/build.log") + "\n" +
				gateslot.BuildSummaryLine(gateslot.RunRecord{Tier: 0}, "/l/build.log") + "\n" +
				`{"error":"gate test: tier0 got no slot; way forward: re-run the same command","ok":false}` + "\n",
			want: dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunThatTimedOutWithNoTestDiscoveredRanTests", exitCode: 1,
			captured: tierSummary(0, 1) + gateslot.TierTimeoutLine("tier0", 30*time.Minute) + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunThatCrashedItsRunnerWithNoTestDiscoveredRanTests", exitCode: 139,
			captured: tierSummary(0, 139) + lineOf(gateslot.CauseRunnerCrash, "tier0 (exit 139, SIGSEGV)") + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunStoppedForMemoryPressureWithNoTestDiscoveredRanTests", exitCode: 1,
			captured: tierSummary(0, 1) + lineOf(gateslot.CauseMemoryPressure, "tier0 (exit 1)") + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunTheFarmGaveNoVerdictRanTests", exitCode: 1,
			captured: tierSummary(0, 1) + lineOf(gateslot.CauseFarmFault, "tier0 (exit 1)") + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunThatLackedAProgramSaysNothingOfItsTests", exitCode: 127,
			captured: tierSummary(0, 127) + lineOf(gateslot.CauseMissingToolchain, "tier0 (exit 127, dotnet not found)") + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ARunThatLostItsBinaryIsARunWithoutTests", exitCode: 1,
			captured: tierSummary(0, 1) + lineOf(gateslot.CausePrebuiltLost, "tier0 (exit 1)") + "\n",
			want:     dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true},
		},
		{
			name: "AConfigRefusalLineLeavesAFailedTierARunWithoutTests", exitCode: 1,
			captured: lineOf(gateslot.CauseConfigRefused, `scope "newer"`) + "\n" + tierSummary(0, 1),
			want:     dotnetVerdict{outcome: redFirstUnjudged, noTestRan: true},
		},
		{
			name: "ARunThatDiscoveredTestsAndJudgedNoneRanTests", exitCode: 1, captured: tierSummary(3, 1),
			want: dotnetVerdict{outcome: redFirstUnjudged},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			changed := tests
			if tt.tests != nil {
				changed = tt.tests
			}
			got := judgeDotnetRedFirst(tt.exitCode, tt.captured, tt.results, tt.running, changed, []string{projectDir})
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(dotnetVerdict{})); diff != "" {
				t.Errorf("judgeDotnetRedFirst(%d, ...) mismatch (-want +got):\n%s", tt.exitCode, diff)
			}
		})
	}
}

// The fixture worktree: a production project Calc and a test project Calc.Tests.
// The diff changes Calc.cs, adds the test AddsTwo to CalcTests.cs and changes the test project's data.json.
const (
	dotnetBaseTests = "namespace Calc.Tests;\n\npublic class CalcTests\n{\n    [Test]\n    public void Kept() { }\n}\n"
	dotnetHeadTests = "namespace Calc.Tests;\n\npublic class CalcTests\n{\n    [Test]\n    public void Kept() { }\n\n" +
		"    [Test]\n    public void AddsTwo() { Assert.That(Calc.Add(1, 1), Is.EqualTo(2)); }\n}\n"
	dotnetAbstractTests = "namespace Calc.Tests;\n\npublic abstract class CalcTests\n{\n    [Test]\n    public void AddsTwo() { }\n}\n"
	// dotnetCrashTests adds the test that the recording of a stack overflow names.
	dotnetCrashTests = "namespace Ns;\n\npublic class Circle\n{\n    [Test]\n    public void Overflows() { }\n}\n"
	// dotnetMixedTests adds AddsTwo to a concrete class and Shared to an abstract one.
	dotnetMixedTests = dotnetHeadTests + "\npublic abstract class SharedTests\n{\n    [Test]\n    public void Shared() { }\n}\n"
	// dotnetOverloadTests adds Zeta and Alpha out of name order, and two overloads of Mid.
	dotnetOverloadTests = "namespace Calc.Tests;\n\npublic class CalcTests\n{\n    [Test]\n    public void Kept() { }\n\n" +
		"    [Test]\n    public void Zeta() { }\n\n    [Test]\n    public void Alpha() { }\n\n" +
		"    [TestCase(1)]\n    public void Mid(int x) { }\n\n    [TestCase(\"a\")]\n    public void Mid(string x) { }\n}\n"
	// referencesTestSupport is the project file of a test project that references TestSupport.
	referencesTestSupport = "<Project><ItemGroup><ProjectReference Include=\"..\\TestSupport\\TestSupport.csproj\" /></ItemGroup></Project>\n"
	// referencesSupportAndOther is the project file of a test project that references TestSupport and Other.Tests.
	referencesSupportAndOther = "<Project><ItemGroup><ProjectReference Include=\"..\\TestSupport\\TestSupport.csproj\" />" +
		"<ProjectReference Include=\"..\\Other.Tests\\Other.Tests.csproj\" /></ItemGroup></Project>\n"
	// dbTestBase is a fixture base that declares a test class in a project that serves tests alone.
	dbTestBase = "namespace TestSupport;\n\n[TestFixture]\npublic abstract class DbTestBase { }\n"
	// appChecks is a test file of a project whose name does not say it holds tests.
	appChecks = "namespace App; public class Checks { [Test] public void HasSides() { Assert.That(new Cube().Sides(), Is.EqualTo(6)); } }\n"
	// A helper of a project that serves tests alone, in the base and in the diff, and an unchanged test that calls it.
	supportBaseNumbers = "namespace TestSupport;\n\npublic static class Numbers\n{\n    public static int One() { return 1; }\n}\n"
	supportHeadNumbers = "namespace TestSupport;\n\npublic static class Numbers\n{\n    public static int One() { return 2; }\n}\n"
	supportStepTests   = "namespace Calc.Tests;\n\npublic class StepTests\n{\n    [Test]\n    public void Steps() { Numbers.One(); }\n}\n"
	// The second test project's file Other.Tests/Base.cs, in the base and in the diff, whose changed helper no test reaches.
	otherBaseBase = "namespace Other.Tests;\n\npublic class Base\n{\n    [Test]\n    public void Holds() { }\n\n    int Rows() => 1;\n}\n"
	otherHeadBase = "namespace Other.Tests;\n\npublic class Base\n{\n    [Test]\n    public void Holds() { }\n\n    int Rows() => 2;\n}\n"
	// The second test project's file Other.Tests/OtherTests.cs, in the base and in the diff.
	otherBaseTests = "namespace Other.Tests;\n\npublic class OtherTests\n{\n    [Test]\n    public void Kept() { }\n}\n"
	otherHeadTests = "namespace Other.Tests;\n\npublic class OtherTests\n{\n    [Test]\n    public void Kept() { }\n\n" +
		"    [Test]\n    public void Mul() { Assert.That(Calc.Mul(2, 3), Is.EqualTo(6)); }\n}\n"
	// dataFileTests is a test file whose tests take their data from types that other files declare.
	dataFileTests = "namespace Calc.Tests;\n\npublic class CalcTests\n{\n    [Theory] [ClassData(typeof(CalcData))]\n    public void Adds(int x) { }\n\n" +
		"    [Theory] [MemberData(nameof(Catalog.All), MemberType = typeof(Catalog))]\n    public void Lists(int x) { }\n}\n"
	// The files of those types, each in the base and with the row that the diff adds.
	baseCalcData = "namespace Calc.Tests;\n\npublic class CalcData { int[] rows = { 1 }; }\n"
	headCalcData = "namespace Calc.Tests;\n\npublic class CalcData { int[] rows = { 1, 2 }; }\n"
	baseCatalog  = "namespace Calc;\n\npublic class Catalog { public static int[] All = { 1 }; }\n"
	headCatalog  = "namespace Calc;\n\npublic class Catalog { public static int[] All = { 1, 2 }; }\n"
	// The data member of CalcCases is unchanged and reads the field that gains the row.
	baseCalcCases = "namespace Calc.Tests;\n\npublic class CalcCases { static int[] rows = { 1 }; public static int[] All => rows; }\n"
	headCalcCases = "namespace Calc.Tests;\n\npublic class CalcCases { static int[] rows = { 1, 2 }; public static int[] All => rows; }\n"
	// sumsTest is a test that the diff adds after those of dataFileTests.
	sumsTest = "\n    [Theory] [MemberData(nameof(CalcCases.All), MemberType = typeof(CalcCases))]\n    public void Sums(int x) { }\n}\n"
	// A Directory.Packages.props in the base, and three changes to it.
	// The first only adds packages, the second also changes a version, and the third gives a package a second version.
	baseVersions  = "<Project>\n  <ItemGroup>\n    <PackageVersion Include=\"NUnit\" Version=\"4.2.2\" />\n  </ItemGroup>\n</Project>\n"
	addedVersions = "<Project>\n  <!-- mocks -->\n  <ItemGroup>\n    <PackageVersion Include=\"Moq\" Version=\"4.20.72\" />\n" +
		"    <PackageVersion Include=\"NUnit\" Version=\"4.2.2\" />\n  </ItemGroup>\n" +
		"  <ItemGroup Label=\"new\">\n    <PackageVersion Include=\"Bogus\" Version=\"35.6.1\" />\n  </ItemGroup>\n</Project>\n"
	bumpedVersions = "<Project>\n  <ItemGroup>\n    <PackageVersion Include=\"Moq\" Version=\"4.20.72\" />\n" +
		"    <PackageVersion Include=\"NUnit\" Version=\"4.3.0\" />\n  </ItemGroup>\n</Project>\n"
	overriddenVersions = "<Project>\n  <ItemGroup>\n    <PackageVersion Include=\"NUnit\" Version=\"4.2.2\" />\n" +
		"    <PackageVersion Include=\"nunit\" Version=\"4.3.0\" />\n  </ItemGroup>\n</Project>\n"
	// referencesMoq is the project file of a test project that takes a package's version from a Directory.Packages.props.
	referencesMoq = "<Project><ItemGroup><PackageReference Include=\"Moq\" /></ItemGroup></Project>\n"
)

// fakeTierEnd is how one tier run ends.
type fakeTierEnd struct {
	exit   int
	output string
}

// tierRunWant is one expected tier run: the test project's path and the filter terms of its tests.
type tierRunWant struct {
	project string
	terms   []string
}

func TestDotnetRedFirstCallRun_RunsTheChangedTestMethodsInACheckoutOfTheBase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	redReport := gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  AddsTwo:\n"
	addsTwoRun := []tierRunWant{{"Calc.Tests/Calc.Tests.csproj", []string{"FullyQualifiedName~Calc.Tests.CalcTests.AddsTwo"}}}
	// The second test project Other.Tests, beside the first.
	otherFiles := map[string]string{"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/OtherTests.cs": otherHeadTests}
	otherBase := map[string]string{"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/OtherTests.cs": otherBaseTests}
	otherChanged := []string{"Other.Tests/OtherTests.cs"}
	bothRuns := append(slices.Clone(addsTwoRun), tierRunWant{"Other.Tests/Other.Tests.csproj", []string{"FullyQualifiedName~Other.Tests.OtherTests.Mul"}})
	bothReport := gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  AddsTwo:\n  Mul:\n"
	// neverBuilt is the output of a tier run that failed since no build reached the project.
	neverBuilt := func(project string) string {
		return "gate test: tier0 ran no test of " + project + ": dotnet test exited 0, but the project was never built, since its directory holds no obj/project.assets.json\n" + tierSummary(0, 1)
	}
	rows := []struct {
		name string
		// command is tier0's command.
		// empty takes `dotnet test {targets} {filter}`.
		command string
		// headTests is CalcTests.cs in the working tree.
		// empty takes dotnetHeadTests.
		headTests string
		// extraFiles are written into the working tree before the call.
		extraFiles map[string]string
		// extraBase are added to the base's tree, and extraChanged to the paths that differ from it.
		extraBase    map[string]string
		extraChanged []string
		// removeTestProject drops Calc.Tests.csproj from the working tree.
		removeTestProject bool
		// noProductionChange leaves Calc.cs out of the changed paths.
		noProductionChange bool
		// noDataChange leaves the test project's data.json out of the changed paths.
		noDataChange bool
		// exportFails makes the export of the base's tree fail.
		exportFails bool
		// tierExit and tierOutput are what every tier run on the base ends with.
		tierExit   int
		tierOutput string
		// crash is a recorded results file of a crashed test host that a run on the base leaves; empty for none.
		crash string
		// failsWithTheChange ends a tier run in the checkout that holds every change as one on the base ends.
		// Otherwise that run passes.
		failsWithTheChange bool
		// changeEnds replaces, per test project, how its tier run with every change ends.
		changeEnds map[string]fakeTierEnd
		// links are directory links made in the working tree, each to the directory it names.
		links        map[string]string
		wantExit     int
		wantContains []string
		// wantRuns are the tier runs on the base, in order.
		// None means no tier runs.
		// The same runs follow in the checkout that holds every change when the tests are red on the base.
		wantRuns []tierRunWant
		// wantAbsent are checkout files that the tier runs must find missing.
		wantAbsent []string
		// ends are the ends of the runs that differ from tierExit and tierOutput, by the run's number from 0.
		ends map[int]fakeTierEnd
		// wantCheckout are more checkout files and the text each run must find, by the run's number from 0.
		wantCheckout []map[string]string
	}{
		{
			name: "AChangedProjectThatServesTestsAloneKeepsItsTextInTheCheckout", tierExit: 0, tierOutput: tierSummary(1, 0), wantRuns: addsTwoRun,
			extraFiles: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesTestSupport, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": "head numbers\n",
				"TestSupport/DbTestBase.cs": dbTestBase,
			},
			extraBase: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesTestSupport, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": "base numbers\n",
				"TestSupport/DbTestBase.cs": dbTestBase,
			},
			extraChanged: []string{"TestSupport/Numbers.cs"},
			wantCheckout: []map[string]string{{"TestSupport/Numbers.cs": "head numbers\n"}},
			wantExit:     gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "AFixInASupportProjectBesideAChangedHelperTakesTheBasesText", noProductionChange: true, tierExit: 1, tierOutput: redReport, wantRuns: addsTwoRun,
			extraFiles: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesTestSupport, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": "head numbers\n",
				"Calc.Tests/Helper.cs": "head helper\n", "Calc/README.md": "no production data\n",
				"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/OtherTests.cs": otherBaseTests, "Other.Tests/Helper.cs": "head other helper\n",
			},
			extraBase: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesTestSupport, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": "base numbers\n",
				"Calc.Tests/Helper.cs":           "base helper\n",
				"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/OtherTests.cs": otherBaseTests, "Other.Tests/Helper.cs": "base other helper\n",
			},
			extraChanged: []string{"TestSupport/Numbers.cs", "Calc.Tests/Helper.cs", "Calc/README.md", "Other.Tests/Helper.cs"},
			wantCheckout: []map[string]string{{
				"TestSupport/Numbers.cs": "base numbers\n", "Calc.Tests/Helper.cs": "base helper\n", "Other.Tests/Helper.cs": "base other helper\n",
			}},
			wantExit: 0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`},
		},
		{
			name: "ACodeProjectWithTestsOfItsOwnStillHoldsProductionCode", noProductionChange: true, tierExit: 1, tierOutput: redReport + "  Steps:\n",
			wantRuns: []tierRunWant{{"Calc.Tests/Calc.Tests.csproj", []string{
				"FullyQualifiedName~Calc.Tests.CalcTests.AddsTwo", "FullyQualifiedName~Calc.Tests.StepTests.Steps",
			}}},
			extraFiles: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesTestSupport, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": supportHeadNumbers,
				"Calc.Tests/StepTests.cs": supportStepTests, "App/App.csproj": "<Project />\n", "App/Checks.cs": appChecks, "App/Cube.cs": "head cube\n",
			},
			extraBase: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesTestSupport, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": supportBaseNumbers,
				"Calc.Tests/StepTests.cs": supportStepTests, "App/App.csproj": "<Project />\n", "App/Checks.cs": appChecks, "App/Cube.cs": "base cube\n",
			},
			extraChanged: []string{"TestSupport/Numbers.cs", "App/Cube.cs"},
			wantCheckout: []map[string]string{{"TestSupport/Numbers.cs": supportHeadNumbers, "App/Cube.cs": "base cube\n"}},
			wantExit:     0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo","Calc.Tests.StepTests.Steps"]`},
		},
		{
			name: "AFixInACodeProjectThatHoldsAChangedTestKeepsTheSupportProjectsText", noProductionChange: true, tierExit: 0, tierOutput: tierSummary(1, 0),
			// Other.Tests serves tests alone too, since only a test project references it.
			extraFiles: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesSupportAndOther, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": "head numbers\n",
				"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/Base.cs": otherHeadBase,
				"App/App.csproj": "<Project />\n", "App/Checks.cs": appChecks, "App/Cube.cs": "head cube\n",
			},
			extraBase: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesSupportAndOther, "TestSupport/TestSupport.csproj": "<Project />\n", "TestSupport/Numbers.cs": "base numbers\n",
				"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/Base.cs": otherBaseBase,
				"App/App.csproj": "<Project />\n", "App/Cube.cs": "base cube\n",
			},
			extraChanged: []string{"TestSupport/Numbers.cs", "Other.Tests/Base.cs", "App/Checks.cs", "App/Cube.cs"},
			wantRuns:     []tierRunWant{{"App/App.csproj", []string{"FullyQualifiedName~App.Checks.HasSides"}}, addsTwoRun[0]},
			wantCheckout: []map[string]string{
				{"App/Cube.cs": "base cube\n", "TestSupport/Numbers.cs": "head numbers\n", "Other.Tests/Base.cs": otherHeadBase},
				{"App/Cube.cs": "base cube\n", "TestSupport/Numbers.cs": "head numbers\n", "Other.Tests/Base.cs": otherHeadBase},
			},
			wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "ProductionCodeOfTheTestProjectTakesTheBasesText", tierExit: 1, tierOutput: redReport, wantRuns: addsTwoRun,
			extraFiles:   map[string]string{"Calc.Tests/Cube.cs": "head cube\n"},
			extraBase:    map[string]string{"Calc.Tests/Cube.cs": "base cube\n"},
			extraChanged: []string{"Calc.Tests/Cube.cs"},
			wantCheckout: []map[string]string{{"Calc.Tests/Cube.cs": "base cube\n"}},
			wantExit:     0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`},
		},
		{
			name: "ANewHelperOfTheTestProjectIsPutBackWhenTheTestsDoNotBuildWithoutIt", tierExit: 0, tierOutput: tierSummary(1, 0),
			extraFiles:   map[string]string{"Calc.Tests/Numbers.cs": "head numbers\n"},
			extraChanged: []string{"Calc.Tests/Numbers.cs"},
			ends:         map[int]fakeTierEnd{0: {1, "CHECKOUT/Calc.Tests/CalcTests.cs(9,55): error CS0103: The name 'Numbers' does not exist\n"}},
			wantRuns:     append(slices.Clone(addsTwoRun), addsTwoRun...),
			wantCheckout: []map[string]string{nil, {"Calc.Tests/Numbers.cs": "head numbers\n"}},
			wantExit:     gateslot.RedFirstUnjudgedExit, wantContains: []string{"Calc.Tests/Numbers.cs, which may be a test helper or the fix itself"},
		},
		{
			name: "AHelperOfAnotherTestProjectIsPutBackForTheProjectThatDidNotBuildAlone", tierExit: 0, tierOutput: tierSummary(1, 0),
			extraFiles: map[string]string{
				"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/OtherTests.cs": otherHeadTests, "Other.Tests/Numbers.cs": "head numbers\n",
			},
			extraBase:    map[string]string{"Other.Tests/Other.Tests.csproj": "<Project />\n", "Other.Tests/OtherTests.cs": otherBaseTests},
			extraChanged: []string{"Other.Tests/OtherTests.cs", "Other.Tests/Numbers.cs"},
			ends:         map[int]fakeTierEnd{0: {1, "CHECKOUT/Calc.Tests/CalcTests.cs(9,55): error CS0103: The name 'Numbers' does not exist\n"}},
			wantRuns: []tierRunWant{
				addsTwoRun[0], {"Other.Tests/Other.Tests.csproj", []string{"FullyQualifiedName~Other.Tests.OtherTests.Mul"}}, addsTwoRun[0],
			},
			wantCheckout: []map[string]string{nil, nil, {"Other.Tests/Numbers.cs": "head numbers\n"}},
			wantExit:     gateslot.RedFirstUnjudgedExit, wantContains: []string{"Other.Tests/Numbers.cs, which may be a test helper or the fix itself"},
		},
		{
			name: "TestsThatBuildOnlyBesideAFileThatMayBeTheFixCannotBeJudged", tierExit: 0, tierOutput: tierSummary(1, 0),
			extraFiles:   map[string]string{"App/App.csproj": "<Project />\n", "App/Checks.cs": appChecks, "App/Cube.cs": "head cube\n"},
			extraBase:    map[string]string{"App/App.csproj": "<Project />\n", "App/Cube.cs": "base cube\n"},
			extraChanged: []string{"App/Checks.cs", "App/Cube.cs"},
			ends:         map[int]fakeTierEnd{0: {1, "CHECKOUT/App/Checks.cs(1,55): error CS0117: 'Cube' does not contain a definition for 'Sides'\n"}},
			wantRuns: []tierRunWant{
				{"App/App.csproj", []string{"FullyQualifiedName~App.Checks.HasSides"}}, addsTwoRun[0],
				{"App/App.csproj", []string{"FullyQualifiedName~App.Checks.HasSides"}},
			},
			wantCheckout: []map[string]string{{"App/Cube.cs": "base cube\n"}, nil, {"App/Cube.cs": "head cube\n"}},
			wantExit:     gateslot.RedFirstUnjudgedExit, wantContains: []string{"App/Cube.cs, which may be a test helper or the fix itself"},
		},
		{
			name: "ARowInADataFileOfTheTestProjectIsKeptAndOneInProductionCodeIsNot", headTests: strings.TrimSuffix(dataFileTests, "}\n") + sumsTest, tierExit: 1,
			tierOutput: gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  Adds:\n  Lists:\n  Sums:\n",
			extraFiles: map[string]string{"Calc.Tests/CalcData.cs": headCalcData, "Calc.Tests/CalcCases.cs": headCalcCases, "Calc/Catalog.cs": headCatalog},
			extraBase: map[string]string{
				"Calc.Tests/CalcTests.cs": dataFileTests, "Calc.Tests/CalcData.cs": baseCalcData, "Calc.Tests/CalcCases.cs": baseCalcCases,
				"Calc/Catalog.cs": baseCatalog,
			},
			extraChanged: []string{"Calc.Tests/CalcData.cs", "Calc.Tests/CalcCases.cs", "Calc/Catalog.cs"},
			wantRuns: []tierRunWant{{"Calc.Tests/Calc.Tests.csproj", []string{
				"FullyQualifiedName~Calc.Tests.CalcTests.Adds", "FullyQualifiedName~Calc.Tests.CalcTests.Lists",
				"FullyQualifiedName~Calc.Tests.CalcTests.Sums",
			}}},
			wantCheckout: []map[string]string{{"Calc.Tests/CalcData.cs": headCalcData, "Calc.Tests/CalcCases.cs": headCalcCases, "Calc/Catalog.cs": baseCatalog}},
			wantExit:     0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.Adds","Calc.Tests.CalcTests.Lists","Calc.Tests.CalcTests.Sums"]`},
		},
		{
			name: "APackageVersionsFileKeepsItsTextWhenItOnlyGainsPackages", tierExit: 0, tierOutput: tierSummary(1, 0), wantRuns: addsTwoRun,
			extraFiles: map[string]string{
				"Calc.Tests/Calc.Tests.csproj": referencesMoq, "Directory.Packages.props": addedVersions,
				"bumped/Directory.Packages.props": bumpedVersions, "overridden/Directory.Packages.props": overriddenVersions,
			},
			extraBase: map[string]string{
				"Directory.Packages.props": baseVersions, "bumped/Directory.Packages.props": baseVersions, "overridden/Directory.Packages.props": baseVersions,
			},
			extraChanged: []string{
				"Calc.Tests/Calc.Tests.csproj", "Directory.Packages.props", "bumped/Directory.Packages.props", "overridden/Directory.Packages.props",
			},
			wantCheckout: []map[string]string{{
				"Calc.Tests/Calc.Tests.csproj": referencesMoq, "Directory.Packages.props": addedVersions,
				"bumped/Directory.Packages.props": baseVersions, "overridden/Directory.Packages.props": baseVersions,
			}},
			wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "ATestThatFailsOnTheBaseExitsZeroNamingIt", tierExit: 1, tierOutput: redReport, wantRuns: addsTwoRun,
			wantExit: 0, wantContains: []string{`"ok":true`, `"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`},
		},
		{
			name: "ATestThatFailsWithTheChangeTooCannotBeJudged", tierExit: 1, tierOutput: redReport, failsWithTheChange: true, wantRuns: addsTwoRun,
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"Calc.Tests.CalcTests.AddsTwo failed on the base abc123 but did not pass"},
		},
		{
			name: "ATestMarkedByAnAttributeAnUnchangedFileDeclaresIsRun", tierExit: 1, tierOutput: redReport, wantRuns: addsTwoRun,
			headTests:  strings.Replace(dotnetHeadTests, "[Test]\n    public void AddsTwo", "[Smoke]\n    public void AddsTwo", 1),
			extraFiles: map[string]string{"Testing/SmokeAttribute.cs": "class SmokeAttribute : TestAttribute { }\n"},
			extraBase:  map[string]string{"Testing/SmokeAttribute.cs": "class SmokeAttribute : TestAttribute { }\n"},
			wantExit:   0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`},
		},
		{
			name: "ATestThatPassesOnTheBaseExitsWithTheGreenCode", tierExit: 0, tierOutput: tierSummary(2, 0), wantRuns: addsTwoRun,
			wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug", gateslot.NoBugFixedTitle},
		},
		{
			name: "ATestThatDoesNotBuildOnTheBaseExitsZeroNamingTheCompileError", tierExit: 1, wantRuns: addsTwoRun,
			tierOutput: "CHECKOUT/Calc.Tests/CalcTests.cs(9,55): error CS0117: 'Calc' does not contain a definition for 'Add'\n",
			wantExit:   0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`, `"build_errors"`, "CS0117"},
		},
		{
			name: "AChangedTestThatTheResultsNameAsRunningAtACrashIsRed", tierExit: 1, headTests: dotnetCrashTests,
			wantRuns:   []tierRunWant{{"Calc.Tests/Calc.Tests.csproj", []string{"FullyQualifiedName~Ns.Circle.Overflows"}}},
			tierOutput: "The active test run was aborted. Reason: Test host process crashed\n" + tierSummary(0, 1),
			crash:      "gate.trx",
			wantExit:   0, wantContains: []string{`"red_tests":["Ns.Circle.Overflows"]`},
		},
		{
			name: "ACrashInAnotherTestExitsOneNamingIt", tierExit: 1, wantRuns: addsTwoRun,
			tierOutput: "The active test run was aborted. Reason: Test host process crashed\n" + tierSummary(0, 1),
			crash:      "Sequence_1.xml",
			wantExit:   1, wantContains: []string{"crashed on the base abc123 while it ran Ns.Quits.Leaves"},
		},
		{
			name: "ARunThatRanTestsAndJudgedNoneExitsOne", tierExit: 1, tierOutput: tierSummary(3, 1), wantRuns: addsTwoRun,
			wantExit: 1, wantContains: []string{"judged none of"},
		},
		{
			name: "ARunThatFailedBeforeAnyTestRanCannotBeJudged", tierExit: 1, wantRuns: addsTwoRun,
			tierOutput: recordedLine(t, "vstest-compile-error.txt", "error CS0117") + "\n" + tierSummary(0, 1),
			wantExit:   gateslot.RedFirstUnjudgedExit, wantContains: []string{"before any test ran", "a red-first gate passes this exit"},
		},
		{
			name: "ARunWhoseCommandLineDotnetRefusedIsAFault", tierExit: 1, wantRuns: addsTwoRun,
			tierOutput: dotnetTestRecording(t, "property-refused.txt") + tierSummary(0, 1),
			wantExit:   1, wantContains: []string{"no error line of its output shows", "way forward"},
		},
		{
			name: "ARunThatSaysOnlyThatItsTestRunFailedIsAFault", tierExit: 1, wantRuns: addsTwoRun,
			tierOutput: recordedLine(t, "property-failed.txt", "error run failed:") + "\n" + tierSummary(0, 1),
			wantExit:   1, wantContains: []string{"no error line of its output shows", "way forward"},
		},
		{
			name: "AProjectOfTheBaseThatWasNeverBuiltIsAFault", tierExit: 1, tierOutput: neverBuilt("Calc.Tests/Calc.Tests.csproj"), wantRuns: addsTwoRun,
			wantExit: 1, wantContains: []string{"no error line of its output shows", "way forward"},
		},
		{
			name: "ATestProjectTheDiffAddsThatNoBuildOfTheBaseReachedCannotBeJudged", tierExit: 0, tierOutput: tierSummary(1, 0),
			// A test file the base lacks adds every test it holds.
			wantRuns: append(slices.Clone(addsTwoRun), tierRunWant{"Other.Tests/Other.Tests.csproj", []string{
				"FullyQualifiedName~Other.Tests.OtherTests.Kept", "FullyQualifiedName~Other.Tests.OtherTests.Mul",
			}}),
			extraFiles: otherFiles, extraChanged: []string{"Other.Tests/Other.Tests.csproj", "Other.Tests/OtherTests.cs"},
			ends:     map[int]fakeTierEnd{1: {1, neverBuilt("Other.Tests/Other.Tests.csproj")}},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"no build of the base reached Other.Tests/Other.Tests.csproj"},
		},
		{
			name: "AnAddedTestProjectThatPassedWithNoSummaryCannotBeJudged", tierExit: 0, tierOutput: tierSummary(1, 0),
			wantRuns: append(slices.Clone(addsTwoRun), tierRunWant{"Other.Tests/Other.Tests.csproj", []string{
				"FullyQualifiedName~Other.Tests.OtherTests.Kept", "FullyQualifiedName~Other.Tests.OtherTests.Mul",
			}}),
			extraFiles: otherFiles, extraChanged: []string{"Other.Tests/Other.Tests.csproj", "Other.Tests/OtherTests.cs"},
			ends:     map[int]fakeTierEnd{1: {0, unreadPass + tierSummary(0, 0)}},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"no build of the base reached Other.Tests/Other.Tests.csproj"},
		},
		{
			name: "AnAddedTestProjectThatWasRestoredAndPassedWithNoSummaryIsAFault", tierExit: 0, tierOutput: tierSummary(1, 0),
			wantRuns: append(slices.Clone(addsTwoRun), tierRunWant{"Other.Tests/Other.Tests.csproj", []string{
				"FullyQualifiedName~Other.Tests.OtherTests.Kept", "FullyQualifiedName~Other.Tests.OtherTests.Mul",
			}}),
			extraFiles: otherFiles, extraChanged: []string{"Other.Tests/Other.Tests.csproj", "Other.Tests/OtherTests.cs"},
			// The export stands for the restore, which leaves this file in the checkout.
			extraBase: map[string]string{"Other.Tests/obj/project.assets.json": "{}\n"},
			ends:      map[int]fakeTierEnd{1: {0, unreadPass + tierSummary(0, 0)}},
			wantExit:  1, wantContains: []string{"its output held no test summary"},
		},
		{
			name: "ARefusedRunExitsOne", tierExit: 1, wantRuns: addsTwoRun,
			tierOutput: `{"error":"gate test: tier0 got no slot; way forward: re-run the same command","ok":false}` + "\n",
			wantExit:   1, wantContains: []string{"judged none of"},
		},
		{
			name: "ARunWhoseToolchainCrashedBeforeAnyTestRanNamesTheCrash", tierExit: 134, tierOutput: "Internal CLR error. (0x80131506)\n" + tierSummary(0, 134), wantRuns: addsTwoRun,
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"ended with exit 134 before any test ran, as its toolchain crashed (SIGABRT)"},
		},
		{
			name: "AFilterThatSelectedNoTestCannotBeJudged", tierExit: 0, tierOutput: tierSummary(0, 0), wantRuns: addsTwoRun,
			wantExit:     gateslot.RedFirstUnjudgedExit,
			wantContains: []string{"selected no test", "FullyQualifiedName~Calc.Tests.CalcTests.AddsTwo", "a red-first gate passes this exit"},
		},
		{
			name: "ARunThatPassedWithNoSummaryToReadIsAFault", tierExit: 0, tierOutput: unreadPass + tierSummary(0, 0), wantRuns: addsTwoRun,
			wantExit: 1, wantContains: []string{"the run of Calc.Tests/Calc.Tests.csproj exited 0, but its output held no test summary", "way forward"},
		},
		{
			name: "ARunThatFailedWithNothingToReadIsAFault", tierExit: 1, tierOutput: tierSummary(0, 1) + unreadReport, wantRuns: addsTwoRun,
			wantExit: 1, wantContains: []string{"no error line of its output shows", "way forward"},
		},
		{
			name: "ADiffThatChangesNoTestMethodExitsWithTheNoTestCode", headTests: dotnetBaseTests, noDataChange: true,
			extraFiles: map[string]string{"Calc/rates.json": "head rates\n", "Calc.Tests/README.md": "notes\n"},
			extraBase:  map[string]string{"Calc/rates.json": "base rates\n"}, extraChanged: []string{"Calc/rates.json", "Calc.Tests/README.md"},
			wantExit: gateslot.RedFirstNoTestExit, wantContains: []string{"adds or changes no test", gateslot.NoTestSeamTitle},
		},
		{
			name: "ADiffOfNoTestMethodThatChangesATestProjectsDataOrOtherCodeCannotBeJudged", headTests: dotnetBaseTests,
			extraFiles: map[string]string{
				"Shapes.Tests/Shapes.Tests.fsproj": "<Project />\n", "Shapes.Tests/ShapeTests.fs": "module ShapeTests\n",
				"Checks/Checks.vbproj": "<Project><ItemGroup><PackageReference Include=\"Microsoft.NET.Test.Sdk\" /></ItemGroup></Project>\n", "Checks/Sums.vb": "Module Sums\n",
				"Shapes/Shapes.fsproj": "<Project />\n", "Shapes/Shape.fs": "module Shape\n",
			},
			extraChanged: []string{"Shapes.Tests/ShapeTests.fs", "Checks/Sums.vb", "Shapes/Shape.fs"},
			wantExit:     gateslot.RedFirstUnjudgedExit, wantContains: []string{"cannot be told: Calc.Tests/data.json, Shapes.Tests/ShapeTests.fs, Checks/Sums.vb"},
		},
		{
			name: "ATestOfAnAbstractClassCannotBeJudged", headTests: dotnetAbstractTests,
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"methods of abstract classes", "a red-first gate passes this exit"},
		},
		{
			name: "AbstractClassTestsMixedWithConcreteOnesRunOnlyTheConcreteOnes", headTests: dotnetMixedTests, tierExit: 1, tierOutput: redReport,
			wantRuns: addsTwoRun, wantExit: 0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`},
		},
		{
			name: "AKeyWithNoTierThatTakesTargetsCannotBeJudged", command: "dotnet test Calc.sln {filter}",
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"holds {targets}"},
		},
		{
			name: "ATestFileNoProjectHoldsCannotBeJudged", removeTestProject: true,
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"no .csproj holds Calc.Tests/CalcTests.cs"},
		},
		{
			name: "ATestFileBesideTwoProjectsCannotBeJudged", extraFiles: map[string]string{"Calc.Tests/Other.Tests.csproj": "<Project />\n"},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"Calc.Tests holds more than one .csproj"},
		},
		{
			name: "TestsOfTwoProjectsRunOncePerProjectAndBothProjectsRedTestsAreNamed", tierExit: 1, tierOutput: bothReport,
			extraFiles: otherFiles, extraBase: otherBase, extraChanged: otherChanged, wantRuns: bothRuns,
			wantExit: 0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo","Other.Tests.OtherTests.Mul"]`},
		},
		{
			name: "AProjectThatDiscoversNoTestWithTheChangeKeepsWhatTheOtherProved", tierExit: 1, tierOutput: bothReport,
			extraFiles: otherFiles, extraBase: otherBase, extraChanged: otherChanged, wantRuns: bothRuns,
			changeEnds: map[string]fakeTierEnd{"Other.Tests/Other.Tests.csproj": {1, tierSummary(0, 1)}},
			wantExit:   0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`, "Other.Tests.OtherTests.Mul failed on the base"},
		},
		{
			name: "AProjectWhoseRunWithTheChangeJudgesNoneKeepsWhatTheOtherProved", tierExit: 1, tierOutput: bothReport,
			extraFiles: otherFiles, extraBase: otherBase, extraChanged: otherChanged, wantRuns: bothRuns,
			changeEnds: map[string]fakeTierEnd{"Other.Tests/Other.Tests.csproj": {1, tierSummary(3, 1)}},
			wantExit:   0, wantContains: []string{`"red_tests":["Calc.Tests.CalcTests.AddsTwo"]`, "Other.Tests.OtherTests.Mul failed on the base"},
		},
		{
			name: "ARunWithTheChangeThatTimesOutAfterAFailureProvesNoneOfTheProjectsTests", headTests: dotnetOverloadTests, tierExit: 1,
			tierOutput: gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  Alpha:\n  Mid:\n  Zeta:\n",
			wantRuns: []tierRunWant{{"Calc.Tests/Calc.Tests.csproj", []string{
				"FullyQualifiedName~Calc.Tests.CalcTests.Alpha", "FullyQualifiedName~Calc.Tests.CalcTests.Mid", "FullyQualifiedName~Calc.Tests.CalcTests.Zeta",
			}}},
			changeEnds: map[string]fakeTierEnd{"Calc.Tests/Calc.Tests.csproj": {1, gateslot.FailureReportHeader +
				"\ntier0 (exit 1), log /l/tier0.log:\n  Alpha:\n" + gateslot.TierTimeoutLine("tier0", 30*time.Minute) + "\n"}},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"Calc.Tests.CalcTests.Zeta"},
		},
		{
			name: "ARunWithTheChangeWhoseTestHostDiesAfterAFailureProvesNoneOfTheProjectsTests", headTests: dotnetOverloadTests, tierExit: 1,
			tierOutput: gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  Alpha:\n  Mid:\n  Zeta:\n",
			wantRuns: []tierRunWant{{"Calc.Tests/Calc.Tests.csproj", []string{
				"FullyQualifiedName~Calc.Tests.CalcTests.Alpha", "FullyQualifiedName~Calc.Tests.CalcTests.Mid", "FullyQualifiedName~Calc.Tests.CalcTests.Zeta",
			}}},
			changeEnds: map[string]fakeTierEnd{"Calc.Tests/Calc.Tests.csproj": {1, "The active test run was aborted. Reason: Test host process crashed\n" +
				gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  Alpha:\n"}},
			wantExit: gateslot.RedFirstUnjudgedExit, wantContains: []string{"Calc.Tests.CalcTests.Zeta"},
		},
		{
			name: "APathThatChangedBetweenFileDirectoryAndLinkDoesNotStopTheCopy", tierExit: 0, tierOutput: tierSummary(2, 0), wantRuns: addsTwoRun,
			extraBase:  map[string]string{"Calc.Tests/tool": "tool\n", "Calc.Tests/lib/a.txt": "a\n"},
			extraFiles: map[string]string{"Calc.Tests/tool/main": "main\n", "Calc.Tests/moved/b.txt": "b\n"},
			links:      map[string]string{"Calc.Tests/lib": "Calc.Tests/moved"},
			// The order is git's: a link before the file it replaced a directory of, and a new file before the file it displaced.
			extraChanged: []string{"Calc.Tests/lib", "Calc.Tests/lib/a.txt", "Calc.Tests/tool/main", "Calc.Tests/tool"},
			wantAbsent:   []string{"Calc.Tests/lib/a.txt"},
			wantExit:     gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "TheFilterTermsAreSortedAndHoldOverloadsOfOneMethodOnce", headTests: dotnetOverloadTests, tierExit: 0, tierOutput: tierSummary(4, 0),
			wantRuns: []tierRunWant{{"Calc.Tests/Calc.Tests.csproj", []string{
				"FullyQualifiedName~Calc.Tests.CalcTests.Alpha", "FullyQualifiedName~Calc.Tests.CalcTests.Mid", "FullyQualifiedName~Calc.Tests.CalcTests.Zeta",
			}}},
			wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
		{
			name: "AnExportOfTheBaseThatFailsExitsOneWithoutRunningATier", exportFails: true,
			wantExit: 1, wantContains: []string{"cannot check out the base"},
		},
		{
			name: "AChangedTestProjectFileTheWorkingTreeDeletedIsRemovedFromTheCheckout", tierExit: 0, tierOutput: tierSummary(2, 0), wantRuns: addsTwoRun,
			extraBase: map[string]string{"Calc.Tests/old.json": "old\n"}, extraChanged: []string{"Calc.Tests/old.json"},
			wantAbsent: []string{"Calc.Tests/old.json"},
			wantExit:   gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			headTests, command := tt.headTests, tt.command
			if headTests == "" {
				headTests = dotnetHeadTests
			}
			if command == "" {
				command = "dotnet test {targets} {filter}"
			}
			root := t.TempDir()
			head := map[string]string{
				"Calc/Calc.csproj":             "<Project />\n",
				"Calc/Calc.cs":                 "head calc\n",
				"Calc.Tests/Calc.Tests.csproj": "<Project />\n",
				"Calc.Tests/CalcTests.cs":      headTests,
				"Calc.Tests/data.json":         "head data\n",
			}
			for rel, text := range tt.extraFiles {
				head[rel] = text
			}
			if tt.removeTestProject {
				delete(head, "Calc.Tests/Calc.Tests.csproj")
			}
			for rel, text := range head {
				filekit.WriteIn(t, root, rel, text)
			}
			for link, target := range tt.links {
				if err := fslink.CreateDirLink(filepath.Join(root, filepath.FromSlash(link)), filepath.Join(root, filepath.FromSlash(target))); err != nil {
					t.Fatal(err)
				}
			}
			base := memoryTree{
				"Calc/Calc.csproj":             []byte("<Project />\n"),
				"Calc/Calc.cs":                 []byte("base calc\n"),
				"Calc.Tests/Calc.Tests.csproj": []byte("<Project />\n"),
				"Calc.Tests/CalcTests.cs":      []byte(dotnetBaseTests),
				"Calc.Tests/data.json":         []byte("base data\n"),
			}
			for rel, text := range tt.extraBase {
				base[rel] = []byte(text)
			}
			var gotRuns, gotChangeRuns []tierRunWant
			changed := append([]string{"Calc/Calc.cs", "Calc.Tests/CalcTests.cs", "Calc.Tests/data.json"}, tt.extraChanged...)
			changed = slices.DeleteFunc(changed, func(rel string) bool {
				return tt.noProductionChange && rel == "Calc/Calc.cs" || tt.noDataChange && rel == "Calc.Tests/data.json"
			})
			call := checkoutRedFirstCall{
				redFirstDiff: redFirstDiff{
					request: redFirstRequest{gate: "rf"},
					cfg:     gateslot.Config{Tiers: map[string]gateslot.Tier{"tier0": {Command: command, Dir: "."}}},
					tiers:   []int{0}, root: root, base: "abc123",
					changed:  changed,
					baseTree: base,
				},
				exportBase: func(dest string) error {
					if tt.exportFails {
						return errors.New("the object store is unreadable")
					}
					for rel, data := range base {
						filekit.WriteIn(t, dest, rel, string(data))
					}
					return nil
				},
				runTiers: func(_ context.Context, out io.Writer, request testRequest) int {
					checkout := request.checkoutRoot
					if len(request.targets) != 1 {
						t.Errorf("tier run targets = %v; want one test project", request.targets)
						return 1
					}
					project, err := filepath.Rel(checkout, request.targets[0])
					if err != nil {
						t.Errorf("tier run target %s lies outside the checkout %s: %v", request.targets[0], checkout, err)
						return 1
					}
					if !request.noCarry || !slices.Equal(request.tiers, []int{0}) {
						t.Errorf("tier run request = noCarry %v, tiers %v; want no carry and tier0", request.noCarry, request.tiers)
					}
					for _, rel := range tt.wantAbsent {
						if _, err := os.Stat(filepath.Join(checkout, filepath.FromSlash(rel))); !errors.Is(err, os.ErrNotExist) {
							t.Errorf("checkout %s: stat error = %v; want it absent, since the working tree deleted it", rel, err)
						}
					}
					run := tierRunWant{filepath.ToSlash(project), request.terms}
					end := fakeTierEnd{tt.tierExit, tt.tierOutput}
					withTheChange := !slices.ContainsFunc(changed, func(rel string) bool {
						// A changed path may be deleted or a directory, and then neither side has a text.
						inHead, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
						got, _ := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel)))
						return !bytes.Equal(inHead, got)
					})
					if withTheChange {
						gotChangeRuns = append(gotChangeRuns, run)
						if !tt.failsWithTheChange {
							end = fakeTierEnd{0, tierSummary(1, 0)}
						}
						if differing, ok := tt.changeEnds[run.project]; ok {
							end = differing
						}
					} else {
						number := len(gotRuns)
						gotRuns = append(gotRuns, run)
						if tt.crash != "" {
							recorded, err := os.ReadFile(filepath.Join("testdata", "dotnetcrash", tt.crash))
							if err != nil {
								t.Error(err)
							}
							filekit.WriteIn(t, request.trxDir, "tier0-0/"+tt.crash, string(recorded))
						}
						if differing, ok := tt.ends[number]; ok {
							end = differing
						}
						wantFiles := map[string]string{"Calc/Calc.cs": "base calc\n", "Calc.Tests/CalcTests.cs": headTests, "Calc.Tests/data.json": "head data\n"}
						if number < len(tt.wantCheckout) {
							maps.Copy(wantFiles, tt.wantCheckout[number])
						}
						for rel, want := range wantFiles {
							if got, err := os.ReadFile(filepath.Join(checkout, filepath.FromSlash(rel))); err != nil || string(got) != want {
								t.Errorf("checkout %s = %q, %v; want %q", rel, got, err, want)
							}
						}
					}
					_, _ = io.WriteString(out, strings.ReplaceAll(end.output, "CHECKOUT", checkout))
					return end.exit
				},
			}
			var out bytes.Buffer
			code := call.runDotnet(context.Background()).print(&out)
			if code != tt.wantExit {
				t.Errorf("run() = exit %d, output %q; want exit %d", code, out.String(), tt.wantExit)
			}
			if diff := cmp.Diff(tt.wantRuns, gotRuns, cmp.AllowUnexported(tierRunWant{})); diff != "" {
				t.Errorf("run() tier runs mismatch (-want +got):\n%s", diff)
			}
			var wantChangeRuns []tierRunWant
			if tt.wantExit == 0 || tt.failsWithTheChange || tt.changeEnds != nil {
				wantChangeRuns = tt.wantRuns
			}
			if diff := cmp.Diff(wantChangeRuns, gotChangeRuns, cmp.AllowUnexported(tierRunWant{})); diff != "" {
				t.Errorf("run() tier runs with every change mismatch (-want +got):\n%s", diff)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(out.String(), want) {
					t.Errorf("run() output = %q; want it to contain %q", out.String(), want)
				}
			}
		})
	}
}
