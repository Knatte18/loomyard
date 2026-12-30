// redfirstdotnet_integration_test.go drives `lym gate red-first` against a small .NET solution in a real hub.
// It is a Tier 1 test.

package gatecli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//lym:only upkeep
func TestGateRedFirst_Dotnet(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}
	// The hub's scoper is dotnet.
	files, _ := dotnetFixtureFiles(t, dotnet)
	gateYAML := files["_lym/config/gate.yaml"] + "gates:\n  rf: {tiers: [0], scope: diff}\n"
	delete(files, "_lym/config/gate.yaml")
	delete(files, ".gitignore")
	baseCircle, baseTests := files["Circles/Circle.cs"], files["Fixture.Tests/CircleTests.cs"]

	const (
		nunit        = "using NUnit.Framework;\nusing Circles;\n\nnamespace Fixture.Tests;\n\n"
		xunit        = "using Xunit;\nusing Circles;\n\nnamespace Fixture.Tests;\n\n"
		testsProject = "Fixture.Tests/Fixture.Tests.csproj"
		// sourceTests takes its cases from a member; ROW stands where the diff adds one.
		sourceTests = nunit + "public class SourceTests\n{\n    static object[] Rows = { 1.0ROW };\n\n    [TestCaseSource(nameof(Rows))]\n" +
			"    public void AreaIsPi(double r) { Assert.That(new Circle { Radius = r }.Area(), r == 1.0 ? Is.GreaterThan(3) : Is.EqualTo(System.Math.PI * r * r)); }\n}\n"
	)
	xunitProject := strings.Replace(files[testsProject], dotnetPackageReferences, dotnetXunitPackageReferences, 1)
	supportingProject := strings.Replace(files[testsProject], "    <ProjectReference Include=\"..\\Squares",
		"    <ProjectReference Include=\"..\\TestSupport\\TestSupport.csproj\" />\n    <ProjectReference Include=\"..\\Squares", 1)

	tests := []struct {
		name string
		// base and head are laid over the fixture before and after the base's commit.
		base, head map[string]string
		wantExit   int
		// extraMember is appended to Circle beside the fix.
		extraMember string
		// testMethods are added to CircleTests, each as a [Test] method.
		testMethods  []string
		wantContains []string
		// wantCounts, when set, is text the output must contain: the test counts the tier run reports.
		wantCounts string
	}{
		{
			// Each row is slow, so one row holds a test of each kind.
			// One shows the bug, one passes on the base, and one fails in every checkout since it reads a file git ignores.
			name: "OnlyTheTestThatFailsOnTheBaseForTheBugIsNamedRed",
			testMethods: []string{
				"public void AreaIsPi() { Assert.That(new Circle().Area(), Is.EqualTo(System.Math.PI)); }",
				"public void RadiusIsOne() { Assert.That(new Circle().Radius, Is.EqualTo(1)); }",
				"public void SettingsStandBesideTheTests() { Assert.That(System.IO.Path.Combine(System.IO.Path.GetDirectoryName(ThisFile())!, \"local.settings\"), Does.Exist); }\n\n" +
					"    static string ThisFile([System.Runtime.CompilerServices.CallerFilePath] string path = \"\") => path;",
			},
			wantContains: []string{
				`"red_tests":["Fixture.Tests.CircleTests.AreaIsPi"]`,
				`"tests":["Fixture.Tests.CircleTests.AreaIsPi","Fixture.Tests.CircleTests.RadiusIsOne","Fixture.Tests.CircleTests.SettingsStandBesideTheTests"]`,
				`"unjudged":["Fixture.Tests.CircleTests.SettingsStandBesideTheTests failed on the base`, "Fixture.Tests/local.settings",
			},
			wantCounts: "discovered 3 passed 1 failed 2",
		},
		{
			name:         "ATestThatReadsAMemberTheChangeAddsIsRedSinceItDoesNotBuildOnTheBase",
			extraMember:  "\n    public double Perimeter() => 2 * System.Math.PI * Radius;\n",
			testMethods:  []string{"public void PerimeterIsTwoPi() { Assert.That(new Circle().Perimeter(), Is.EqualTo(2 * System.Math.PI)); }"},
			wantContains: []string{`"red_tests":["Fixture.Tests.CircleTests.PerimeterIsTwoPi"]`, `"build_errors"`, "Perimeter"},
		},
		{
			name: "PassingTestsOfAFixtureWithArgumentsAndOfNewHelpersAreGreen",
			base: map[string]string{
				testsProject:                     supportingProject,
				"TestSupport/TestSupport.csproj": files["Circles/Circles.csproj"],
				"TestSupport/Numbers.cs":         "namespace TestSupport;\n\npublic static class Numbers { public static int One() => 1; }\n",
			},
			head: map[string]string{
				"TestSupport/Numbers.cs":      "namespace TestSupport;\n\npublic static class Numbers { public static int One() => 1; public static int Two() => 2; }\n",
				"Fixture.Tests/NewTests.cs":   nunit + "public class NewTests { [Test] public void Passes() { Assert.That(TestSupport.Numbers.Two(), Is.EqualTo(2)); } }\n",
				"Fixture.Tests/SizedTests.cs": nunit + "[TestFixture(1)] public class SizedTests { public SizedTests(int x) { } [Test] public void Passes() { } }\n",
			},
			wantExit: gateslot.RedFirstGreenExit, wantContains: []string{"does not show the bug"}, wantCounts: "discovered 2 passed 2",
		},
		{
			name: "FailingXunitTestsWithADisplayNameOrTypeArgumentsAreRed",
			base: map[string]string{
				testsProject:                   xunitProject,
				"Fixture.Tests/CircleTests.cs": xunit + "public class CircleTests { [Fact] public void Positive() { Assert.True(new Circle().Area() > 0); } }\n",
				"Fixture.Tests/SquareTests.cs": "",
			},
			head: map[string]string{"Fixture.Tests/NewTests.cs": xunit + "public class NewTests\n{\n" +
				"    [Fact(DisplayName = \"area is pi\")] public void AreaIsPi() { Assert.Equal(System.Math.PI, new Circle().Area()); }\n" +
				"    [Theory] [InlineData(1)] public void AreaIsPiFor<T>(T value) { Assert.NotNull(value); Assert.Equal(System.Math.PI, new Circle().Area()); }\n}\n"},
			wantContains: []string{`"red_tests":["Fixture.Tests.NewTests.AreaIsPi","Fixture.Tests.NewTests.AreaIsPiFor"]`},
			wantCounts:   "discovered 2 passed 0 failed 2",
		},
		{
			name: "TestsOfCodeInTheirOwnProjectOfAnAddedRowAndOfAFixtureWithArgumentsAreRed",
			base: map[string]string{
				"Fixture.Tests/Cube.cs":        "namespace Fixture;\n\npublic class Cube { public int Sides() => 5; }\n",
				"Fixture.Tests/SourceTests.cs": strings.Replace(sourceTests, "ROW", "", 1),
			},
			head: map[string]string{
				"Fixture.Tests/Cube.cs":      "namespace Fixture;\n\npublic class Cube { public int Sides() => 6; }\n",
				"Fixture.Tests/CubeTests.cs": nunit + "[TestFixture(6)] public class CubeTests { int sides; public CubeTests(int sides) { this.sides = sides; } [Test] public void HasSixSides() { Assert.That(new Fixture.Cube().Sides(), Is.EqualTo(sides)); } }\n",
				// The case that fails on the base runs under a name of its own, in a fixture that has one too.
				"Fixture.Tests/NamedTests.cs": nunit + "[TestFixture(6, TestName = \"cube\")] public class NamedTests { int sides; public NamedTests(int sides) { this.sides = sides; } " +
					"[TestCase(false)] [TestCase(true, TestName = \"six of them\")] public void CountsSixSides(bool exact) { Assert.That(new Fixture.Cube().Sides(), exact ? Is.EqualTo(sides) : Is.GreaterThan(0)); } }\n",
				"Fixture.Tests/SourceTests.cs": strings.Replace(sourceTests, "ROW", ", 2.0", 1),
				// The second case runs under a name that is not its method's.
				"Fixture.Tests/RenamedTests.cs": nunit + "public class RenamedTests { [TestCase(1.0)] [TestCase(2.0, TestName = \"radius two\")] " +
					"public void AreaIsPi(double r) { Assert.That(new Circle { Radius = r }.Area(), r == 1.0 ? Is.GreaterThan(3) : Is.EqualTo(System.Math.PI * r * r)); } }\n",
			},
			wantContains: []string{`"red_tests":["Fixture.Tests.CubeTests.HasSixSides","Fixture.Tests.NamedTests.CountsSixSides","Fixture.Tests.RenamedTests.AreaIsPi","Fixture.Tests.SourceTests.AreaIsPi"]`},
			wantCounts:   "discovered 7 passed 3 failed 4",
		},
	}
	// The gate caps the memory that one test binary's processes hold together, builds and test hosts included.
	building := make(chan struct{}, 2)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			building <- struct{}{}
			defer func() { <-building }()
			// Each build is cold and slow, so every row has its own hub and two run at a time.
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), []byte(gateYAML), 0o644); err != nil {
				t.Fatal(err)
			}
			prime := h.PrimeWorktree()
			plankit.WriteTree(t, prime, files)
			plankit.WriteTree(t, prime, tt.base)
			added := []string{"add", "Fixture.sln", "Circles", "Squares", "Fixture.Tests"}
			if tt.base["TestSupport/TestSupport.csproj"] != "" {
				added = append(added, "TestSupport")
			}
			gitkit.Git(t, prime, added...)
			gitkit.Git(t, prime, "commit", "-q", "-m", "the .NET fixture")
			base := gitkit.RevParse(t, prime, "HEAD")

			circle := strings.Replace(baseCircle, "3.14 * Radius", "System.Math.PI * Radius", 1)
			circle = strings.TrimSuffix(circle, "}\n") + tt.extraMember + "}\n"
			circleTests := strings.TrimSuffix(baseTests, "}\n")
			for _, method := range tt.testMethods {
				circleTests += "\n    [Test]\n    " + method + "\n"
			}
			plankit.WriteTree(t, prime, map[string]string{
				"Circles/Circle.cs":        circle,
				"Fixture.Tests/.gitignore": "local.settings\n", "Fixture.Tests/local.settings": "local\n",
			})
			if len(tt.testMethods) > 0 {
				plankit.WriteTree(t, prime, map[string]string{"Fixture.Tests/CircleTests.cs": circleTests + "}\n"})
			}
			plankit.WriteTree(t, prime, tt.head)

			// The build leaves an MSBuild node running until the SDK's idle timeout.
			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), prime, &out, []string{"red-first", "--gate", "rf", "--base", base})
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			envelope := lines[len(lines)-1]
			if !json.Valid([]byte(envelope)) {
				t.Fatalf("red-first printed %q; want the envelope on its last line", out.String())
			}
			unjudged, _ := gateslot.FindUnjudged(out.String())
			if code != 0 && (strings.Contains(envelope, "as its toolchain crashed") || unjudged.Cause == gateslot.CauseRunnerCrash) {
				t.Fatalf("red-first = exit %d, envelope %q; the host's dotnet crashed in the build, or in the test run and its rerun, which is no red-first verdict", code, envelope)
			}
			if code != tt.wantExit {
				t.Errorf("red-first = exit %d, envelope %q; want exit %d", code, envelope, tt.wantExit)
			}
			if !strings.Contains(out.String(), tt.wantCounts) {
				t.Errorf("red-first printed %q; want the tier run to report %q", out.String(), tt.wantCounts)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(envelope, want) {
					t.Errorf("red-first envelope = %q; want it to hold %q", envelope, want)
				}
			}
		})
	}
}
