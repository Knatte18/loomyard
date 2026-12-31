// fixcap_test.go — tier0 unit tests for FixCap.Exceeded.

package landingshed

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestFixCap_Exceeded(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	matcherOf := func(language string) func(string) bool { return (&planparser.Plan{Language: language}).IsTestFile }
	goMatcher := matcherOf("go")
	csharpMatcher := matcherOf("csharp")
	noneMatcher := matcherOf("none")

	tests := []struct {
		name       string
		isTestFile func(string) bool
		change     fabriclayout.LineChange
		want       string
	}{
		{"OverTheLineCap", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 41}, "41 lines, over the cap of 40"},
		{"AtTheLineCap", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 40}, ""},
		{"SmallSourceOnlyChange", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 3, AddedLines: []string{"x := 1"}}, ""},
		{"GoTestFile", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x_test.go"}, Lines: 3}, "test file internal/x/x_test.go"},
		{"CSharpTestFile", csharpMatcher, fabriclayout.LineChange{Paths: []string{"src/FooTests.cs"}, Lines: 3}, "test file src/FooTests.cs"},
		{"CSharpTestFileUnderGoMatcher", goMatcher, fabriclayout.LineChange{Paths: []string{"src/FooTests.cs"}, Lines: 3}, "test file src/FooTests.cs"},
		{"CSharpSourceFileUnderGoMatcher", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 3}, ""},
		{"CSharpSingularTestProject", csharpMatcher, fabriclayout.LineChange{Paths: []string{"MyApp.Test/OrderFacts.cs"}, Lines: 2}, "test file MyApp.Test/OrderFacts.cs"},
		{"CSharpSpecsProject", csharpMatcher, fabriclayout.LineChange{Paths: []string{"MyApp.Specs/OrderSpec.cs"}, Lines: 2}, "test file MyApp.Specs/OrderSpec.cs"},
		{"CSharpTestsPrefixProject", csharpMatcher, fabriclayout.LineChange{Paths: []string{"Tests.MyApp/OrderFacts.cs"}, Lines: 2}, "test file Tests.MyApp/OrderFacts.cs"},
		{"CSharpLowerCaseTestDirectory", csharpMatcher, fabriclayout.LineChange{Paths: []string{"test/MyApp.Facts/OrderFacts.cs"}, Lines: 2}, "test file test/MyApp.Facts/OrderFacts.cs"},
		{"CSharpSourceUnderNamesThatOnlyHoldTheLetters", csharpMatcher, fabriclayout.LineChange{Paths: []string{"src/latest/MyApp.Testing/Inspector/Order.cs"}, Lines: 2}, ""},
		{"TypeScriptHelperInTestsDirectory", matcherOf("typescript"), fabriclayout.LineChange{Paths: []string{"src/__tests__/helper.ts"}, Lines: 2}, "test file src/__tests__/helper.ts"},
		{"PythonHelperInTestDirectory", matcherOf("python"), fabriclayout.LineChange{Paths: []string{"test/helper.py"}, Lines: 2}, "test file test/helper.py"},
		{"ScenarioFileInSpecsProject", csharpMatcher, fabriclayout.LineChange{Paths: []string{"MyApp.Specs/Features/Checkout.feature"}, Lines: 2}, "test file MyApp.Specs/Features/Checkout.feature"},
		{"ScenarioFileOutsideATestDirectory", matcherOf("python"), fabriclayout.LineChange{Paths: []string{"features/checkout.feature"}, Lines: 2}, "test file features/checkout.feature"},
		{"RazorTestComponent", csharpMatcher, fabriclayout.LineChange{Paths: []string{"MyApp.Tests/CounterTest.razor"}, Lines: 2}, "test file MyApp.Tests/CounterTest.razor"},
		{"RazorComponentOutsideATestDirectory", csharpMatcher, fabriclayout.LineChange{Paths: []string{"MyApp/Pages/Counter.razor"}, Lines: 2}, ""},
		{"DocumentInSpecsDirectory", goMatcher, fabriclayout.LineChange{Paths: []string{"docs/specs/order.md"}, Lines: 2}, ""},
		{"VerifiedSnapshot", csharpMatcher, fabriclayout.LineChange{Paths: []string{"MyApp.Tests/OrderTests.Total.verified.txt"}, Lines: 2}, "test file MyApp.Tests/OrderTests.Total.verified.txt"},
		{"ApprovedSnapshot", csharpMatcher, fabriclayout.LineChange{Paths: []string{"src/Order.approved.json"}, Lines: 2}, "test file src/Order.approved.json"},
		{"ReceivedSnapshot", csharpMatcher, fabriclayout.LineChange{Paths: []string{"src/Order.received.txt"}, Lines: 2}, "test file src/Order.received.txt"},
		{"SnapshotDirectory", matcherOf("python"), fabriclayout.LineChange{Paths: []string{"src/__snapshots__/order.ambr"}, Lines: 2}, "test file src/__snapshots__/order.ambr"},
		{"SnapshotExtension", goMatcher, fabriclayout.LineChange{Paths: []string{"src/snapshots/order.snap"}, Lines: 2}, "test file src/snapshots/order.snap"},
		{"AnyFileUnderNoneMatcher", noneMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 1}, "test file internal/x/x.go"},
		{"TestdataFile", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/testdata/in.txt"}, Lines: 1}, "testdata file internal/x/testdata/in.txt"},
		{"GoMod", goMatcher, fabriclayout.LineChange{Paths: []string{"go.mod"}, Lines: 1}, "configuration file go.mod"},
		{"GoSum", goMatcher, fabriclayout.LineChange{Paths: []string{"go.sum"}, Lines: 1}, "configuration file go.sum"},
		{"GoWork", goMatcher, fabriclayout.LineChange{Paths: []string{"go.work"}, Lines: 1}, "configuration file go.work"},
		{"Makefile", goMatcher, fabriclayout.LineChange{Paths: []string{"tools/Makefile"}, Lines: 1}, "configuration file tools/Makefile"},
		{"Csproj", goMatcher, fabriclayout.LineChange{Paths: []string{"src/App.csproj"}, Lines: 1}, "configuration file src/App.csproj"},
		{"Sln", goMatcher, fabriclayout.LineChange{Paths: []string{"App.sln"}, Lines: 1}, "configuration file App.sln"},
		{"Props", goMatcher, fabriclayout.LineChange{Paths: []string{"build/Common.props"}, Lines: 1}, "configuration file build/Common.props"},
		{"Targets", goMatcher, fabriclayout.LineChange{Paths: []string{"build/Common.targets"}, Lines: 1}, "configuration file build/Common.targets"},
		{"DirectoryBuildProps", goMatcher, fabriclayout.LineChange{Paths: []string{"Directory.Build.props"}, Lines: 1}, "configuration file Directory.Build.props"},
		{"GlobalJSON", csharpMatcher, fabriclayout.LineChange{Paths: []string{"global.json"}, Lines: 1}, "configuration file global.json"},
		{"NuGetConfigInAnotherLetterCase", csharpMatcher, fabriclayout.LineChange{Paths: []string{"NuGet.Config"}, Lines: 1}, "configuration file NuGet.Config"},
		{"NuGetLock", csharpMatcher, fabriclayout.LineChange{Paths: []string{"tests/MyApp.Tests/packages.lock.json"}, Lines: 1}, "configuration file tests/MyApp.Tests/packages.lock.json"},
		{"NuGetLockNamedForItsProject", csharpMatcher, fabriclayout.LineChange{Paths: []string{"src/App/packages.App.lock.json"}, Lines: 1}, "configuration file src/App/packages.App.lock.json"},
		{"RunSettings", csharpMatcher, fabriclayout.LineChange{Paths: []string{"ci.runsettings"}, Lines: 1}, "configuration file ci.runsettings"},
		{"PyprojectToml", matcherOf("python"), fabriclayout.LineChange{Paths: []string{"pyproject.toml"}, Lines: 1}, "configuration file pyproject.toml"},
		{"PytestIni", matcherOf("python"), fabriclayout.LineChange{Paths: []string{"pytest.ini"}, Lines: 1}, "configuration file pytest.ini"},
		{"GithubPath", goMatcher, fabriclayout.LineChange{Paths: []string{".github/workflows/ci.yml"}, Lines: 1}, "configuration file .github/workflows/ci.yml"},
		{"GateYaml", goMatcher, fabriclayout.LineChange{Paths: []string{"_lym/config/gate.yaml"}, Lines: 1}, "configuration file _lym/config/gate.yaml"},
		{"AddedTSkip", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 1, AddedLines: []string{"\tt.Skip(\"flaky\")"}}, `skips a test: t.Skip("flaky")`},
		{"AddedTSkipNow", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 1, AddedLines: []string{"\tt.SkipNow()"}}, "skips a test: t.SkipNow()"},
		{"AddedIgnoreAttribute", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 1, AddedLines: []string{"[Ignore]"}}, "skips a test: [Ignore]"},
		{"AddedSkipAssignment", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 1, AddedLines: []string{"[Fact(Skip = \"x\")]"}}, "skips a test: [Fact(Skip = \"x\")]"},
		{"AddedSkipAssignmentWithNoSpaces", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 1, AddedLines: []string{`[Fact(Skip="flaky")]`}}, `skips a test: [Fact(Skip="flaky")]`},
		{"AddedIgnoreAfterAnotherAttribute", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 1, AddedLines: []string{`[Test, Ignore("flaky")]`}}, `skips a test: [Test, Ignore("flaky")]`},
		{"AddedAssertIgnore", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 1, AddedLines: []string{`Assert.Ignore("flaky");`}}, `skips a test: Assert.Ignore("flaky");`},
		{"AddedAssertInconclusive", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 1, AddedLines: []string{`Assert.Inconclusive("flaky");`}}, `skips a test: Assert.Inconclusive("flaky");`},
		{"AddedRustIgnore", langtable.Shipped().IsAnyTestFile, fabriclayout.LineChange{Paths: []string{"src/lib.rs"}, Lines: 1, AddedLines: []string{"    #[ignore]"}}, "skips a test: #[ignore]"},
		{"AddedRustIgnoreWithAReason", langtable.Shipped().IsAnyTestFile, fabriclayout.LineChange{Paths: []string{"src/lib.rs"}, Lines: 1, AddedLines: []string{`#[ignore = "flaky"]`}}, `skips a test: #[ignore = "flaky"]`},
		{"AddedRustIgnoreInsideCfgAttr", langtable.Shipped().IsAnyTestFile, fabriclayout.LineChange{Paths: []string{"src/lib.rs"}, Lines: 1, AddedLines: []string{"#[cfg_attr(miri, ignore)]"}}, "skips a test: #[cfg_attr(miri, ignore)]"},
		{"AddedGoBuildConstraint", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 1, AddedLines: []string{"//go:build linux"}}, "build constraint: //go:build linux"},
		{"AddedPlusBuildConstraint", goMatcher, fabriclayout.LineChange{Paths: []string{"internal/x/x.go"}, Lines: 1, AddedLines: []string{"// +build linux"}}, "build constraint: // +build linux"},
		{"AddedPreprocessorConstraint", goMatcher, fabriclayout.LineChange{Paths: []string{"src/Foo.cs"}, Lines: 1, AddedLines: []string{"#if DEBUG"}}, "build constraint: #if DEBUG"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := FixCap{MaxLines: 40, IsTestFile: tt.isTestFile, Languages: langtable.Shipped()}.Exceeded(tt.change)
			if tt.want == "" {
				if got != "" {
					t.Errorf("Exceeded(%s) = %q; want within the caps", tt.name, got)
				}
				return
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("Exceeded(%s) = %q; want a reason containing %q", tt.name, got, tt.want)
			}
		})
	}
}
