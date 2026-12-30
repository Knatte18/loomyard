// dotnetfixture_integration_test.go drives `lym gate test` over a real .NET solution under the dotnet scoper.
// The shared build and the test run use the real `dotnet`.

package gatecli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// dotnetPackageReferences are the test packages a .NET fixture's test project references.
// They are at the versions the offline NuGet global-packages folder is expected to hold.
const dotnetPackageReferences = `    <PackageReference Include="Microsoft.NET.Test.Sdk" Version="17.14.1" />
    <PackageReference Include="NUnit" Version="4.3.2" />
    <PackageReference Include="NUnit3TestAdapter" Version="5.0.0" />
`

// dotnetXunitPackageReferences are the test packages a .NET fixture's xUnit test project references.
// They are at the versions the offline NuGet global-packages folder is expected to hold.
const dotnetXunitPackageReferences = `    <PackageReference Include="Microsoft.NET.Test.Sdk" Version="17.14.1" />
    <PackageReference Include="xunit" Version="2.9.3" />
    <PackageReference Include="xunit.runner.visualstudio" Version="4.0.2" />
`

// TestGateTest_DotnetFixture runs `lym gate test --base` over a committed two-project .NET solution.
// It edits one production type first.
// It then asserts that the call builds the solution once, runs only the test class naming that type, and exits 0.
// It also reads the reason of an ignored test from the TRX file a real run writes.
// It reads that reason from the joined file that the command line sent to a farm leaves too.
// A call that waited on an MSBuild node or compiler server holding the build's output pipe would time out instead.
// It then commits a test project that the solution does not list.
// A narrowed call must fail on it.
// Once the solution lists it, a whole call must name it as outside the tier's targets.
// That call builds the project, and the solution then drops it again while its test comes to fail.
// A narrowed call must fail on it too, though the project's old binaries pass.
// It skips when `dotnet` is not on PATH, which keeps a machine without .NET green.
// A `dotnet` that runs and errors fails it.
//
// The build leaves an MSBuild node, and perhaps a compiler server, running until the SDK's idle timeout.
// That is process-global state that outlives the test.
// `dotnet build-server shutdown` would also end the nodes of other gate runs.
// So the test leaves them to the idle timeout.
//
//lym:only upkeep
func TestGateTest_DotnetFixture(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}
	repo, _ := writeDotnetFixture(t, dotnet)
	base := gitkit.RevParse(t, repo, "HEAD")

	circle := filepath.Join(repo, "Circles", "Circle.cs")
	if err := os.WriteFile(circle, []byte("namespace Circles;\n\npublic class Circle\n{\n    public double Radius = 2;\n\n    public double Area() => 3.14 * Radius * Radius;\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	circleTests := filepath.Join(repo, "Fixture.Tests", "CircleTests.cs")
	written, err := os.ReadFile(circleTests)
	if err != nil {
		t.Fatal(err)
	}
	ignoring := strings.TrimSuffix(string(written), "}\n") + "\n    [Test]\n    public void NeedsATool() { Assert.Ignore(\"farmtool is not on PATH\"); }\n}\n"
	if err := os.WriteFile(circleTests, []byte(ignoring), 0o644); err != nil {
		t.Fatal(err)
	}

	g := startGate(t, gateRun{cwd: repo, args: []string{"test", "--wait", "--base", base}, env: dotnetEnv()})
	if code := g.wait(t); code != 0 {
		t.Fatalf("gate = exit %d, stdout %q; want 0, not a timeout on an MSBuild node holding the output", code, g.stdout.String())
	}

	build, _ := buildRunRecordOf(t, g.stdout.String(), 0)
	if !build.Build || build.ScopeForm != "build" || build.ExitCode != 0 {
		t.Errorf("build run record = %+v; want a passed build", build)
	}
	run, _ := runRecordOf(t, g.stdout.String(), 0)
	if run.ScopeForm != "base" || run.ExitCode != 0 || run.Discovered != 3 || run.Passed != 2 || run.Failed != 0 || run.Skipped != 1 {
		t.Errorf("tier0 run record = %+v; want the base scope and CircleTests' two passing tests and one ignored test alone", run)
	}
	for _, want := range []string{"Fixture.Tests/Fixture.Tests.csproj", "--filter", "CircleTests"} {
		if !strings.Contains(run.Command, want) {
			t.Errorf("tier0 command = %q; want it to hold %q", run.Command, want)
		}
	}
	if strings.Contains(run.Command, "SquareTests") {
		t.Errorf("tier0 command = %q; want SquareTests left out of the filter", run.Command)
	}

	resultsDir := t.TempDir()
	words := slices.Concat([]string{"test", "Fixture.Tests/Fixture.Tests.csproj", "--no-build"}, vstestResultsArgs(resultsDir))
	if out, err := runDotnetProbe(dotnet, repo, words...); err != nil {
		t.Fatalf("dotnet %q: %v\n%s", words, err, out)
	}
	results, _ := readTRXResults(resultsDir)
	if len(results.toolSkips) != 1 || results.toolSkips[0].test != "NeedsATool" || results.toolSkips[0].reason != "farmtool is not on PATH" {
		t.Errorf("tool skips of the TRX file = %+v; want NeedsATool with its reason alone", results.toolSkips)
	}
	joined := filepath.Join(t.TempDir(), "joined.xml")
	line := joiningTRX("dotnet test Fixture.Tests/Fixture.Tests.csproj --no-build " + farmTRXWords)
	if out, err := runDotnetProbe("sh", repo, "-c", "LYM_JUNIT_FILE='"+joined+"'\n"+line); err != nil {
		t.Fatalf("sh -c %q: %v\n%s", line, err, out)
	}
	if fromFarm, _ := readJoinedTRX(joined); fromFarm.counts != results.counts || !slices.Equal(fromFarm.toolSkips, results.toolSkips) {
		t.Errorf("the joined TRX files of a farm's command line = %+v; want the counts and tool skips of %+v", fromFarm, results)
	}

	project, err := os.ReadFile(filepath.Join(repo, "Fixture.Tests", "Fixture.Tests.csproj"))
	if err != nil {
		t.Fatal(err)
	}
	const (
		extraProject = "Extra.Tests/Extra.Tests.csproj"
		extraFile    = "Extra.Tests/ExtraCircleTests.cs"
		extraTests   = "using NUnit.Framework;\nusing Circles;\n\nnamespace Extra.Tests;\n\npublic class ExtraCircleTests\n{\n    [Test]\n    public void AreaIsPositive() { Assert.That(new Circle().Area(), Is.GreaterThan(0)); }\n}\n"
	)
	plankit.WriteTree(t, repo, map[string]string{extraProject: string(project), extraFile: extraTests})
	gitkit.Git(t, repo, "add", "Extra.Tests")
	gitkit.Git(t, repo, "commit", "-q", "-m", "a test project outside the solution")
	args := []string{"test", "--wait", "--base", gitkit.RevParse(t, repo, "HEAD")}

	unbuilt := startGate(t, gateRun{cwd: repo, args: args, env: dotnetEnv()})
	if code := unbuilt.wait(t); code != 1 || !strings.Contains(unbuilt.stdout.String(), "dotnet sln add "+extraProject) {
		t.Fatalf("gate over a test project outside the solution = exit %d, stdout %q; want 1 and the call that adds %s", code, unbuilt.stdout.String(), extraProject)
	}

	if out, err := runDotnetProbe(dotnet, repo, "sln", "Fixture.sln", "add", extraProject); err != nil {
		t.Fatalf("dotnet sln add: %v\n%s", err, out)
	}
	// A changed solution file makes the scope whole, so the tier runs its own all_targets.
	unreached := startGate(t, gateRun{cwd: repo, args: args, env: dotnetEnv()})
	wantCall := "tiers.tier0.all_targets=Fixture.Tests/Fixture.Tests.csproj " + extraProject
	if code := unreached.wait(t); code != 0 || !strings.Contains(unreached.stdout.String(), wantCall) {
		t.Fatalf("whole gate over a test project outside all_targets = exit %d, stdout %q; want 0 and %q", code, unreached.stdout.String(), wantCall)
	}

	gitkit.Git(t, repo, "checkout", "-q", "--", "Fixture.sln")
	plankit.WriteTree(t, repo, map[string]string{extraFile: strings.Replace(extraTests, "Is.GreaterThan(0)", "Is.LessThan(0)", 1)})
	stale := startGate(t, gateRun{cwd: repo, args: args, env: dotnetEnv()})
	if code := stale.wait(t); code != 1 || !strings.Contains(stale.stdout.String(), "dotnet sln add "+extraProject) {
		t.Fatalf("gate over a changed test project with old binaries outside the solution = exit %d, stdout %q; want 1 and the call that adds %s", code, stale.stdout.String(), extraProject)
	}
}

// dotnetEnv returns the entries that keep the SDK's telemetry, banner and first-run setup out of a gate run.
// They also turn off the background workload update check; the SDK ignores any value but `true`.
func dotnetEnv() []string {
	return []string{
		"DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1", "DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
		"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true",
	}
}

// dotnetProbe is this test binary's one probe of the .NET SDK and its NuGet global-packages folder.
var dotnetProbe struct {
	once                sync.Once
	framework, packages string
	// failure, when not empty, is why the probe failed, which fails every test that asks for it.
	failure string
}

// requireDotnetTestPackages returns the target framework of this machine's .NET SDK and its NuGet global-packages folder.
// When the probe fails, it fails the test rather than skipping it:
// a skip covers only a missing program, which the caller checks for.
// The test binary probes once, with the dotnet of its first call.
func requireDotnetTestPackages(t *testing.T, dotnet string) (framework, packages string) {
	t.Helper()
	dotnetProbe.once.Do(func() {
		dotnetProbe.framework, dotnetProbe.packages, dotnetProbe.failure = probeDotnetTestPackages(dotnet)
	})
	if dotnetProbe.failure != "" {
		t.Fatal(dotnetProbe.failure)
	}
	return dotnetProbe.framework, dotnetProbe.packages
}

// probeDotnetTestPackages returns the target framework of the .NET SDK dotnet runs and its NuGet global-packages folder.
// Its failure result is empty when the probe succeeds.
func probeDotnetTestPackages(dotnet string) (framework, packages, failure string) {
	probeDir, err := lymtemp.MkdirTemp("dotnet-probe-")
	if err != nil {
		return "", "", fmt.Sprintf("make the dotnet probe's directory: %v", err)
	}
	defer os.RemoveAll(probeDir)

	versionOut, err := runDotnetProbe(dotnet, probeDir, "--version")
	if err != nil {
		return "", "", fmt.Sprintf("dotnet --version failed, so no .NET SDK runs: %v\n%s", err, versionOut)
	}
	major, _, found := strings.Cut(strings.TrimSpace(string(versionOut)), ".")
	if !found || major == "" {
		return "", "", fmt.Sprintf("dotnet --version printed %q; want a dotted SDK version", versionOut)
	}
	framework = "net" + major + ".0"

	listing, err := runDotnetProbe(dotnet, probeDir, "nuget", "locals", "global-packages", "--list")
	if err != nil {
		return "", "", fmt.Sprintf("dotnet nuget locals failed: %v\n%s", err, listing)
	}
	_, packages, found = strings.Cut(strings.TrimSpace(string(listing)), "global-packages:")
	if packages = strings.TrimSpace(packages); !found || packages == "" {
		return "", "", fmt.Sprintf("dotnet nuget locals printed %q; want the global-packages folder", listing)
	}

	// Restoring inside a fixture would leave an obj/ in a tree the gate diffs when a package is missing.
	for dir, references := range map[string]string{"nunit": dotnetPackageReferences, "xunit": dotnetXunitPackageReferences} {
		probeProject := `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
  </PropertyGroup>
  <ItemGroup>
` + references + `  </ItemGroup>
</Project>
`
		if err := os.Mkdir(filepath.Join(probeDir, dir), 0o755); err != nil {
			return "", "", fmt.Sprintf("make the probe project's directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(probeDir, dir, "Probe.csproj"), []byte(probeProject), 0o644); err != nil {
			return "", "", fmt.Sprintf("write the probe project: %v", err)
		}
		if out, err := runDotnetProbe(dotnet, probeDir, "restore", filepath.Join(dir, "Probe.csproj"), "--source", packages); err != nil {
			return "", "", fmt.Sprintf("the global-packages folder %s lacks the test packages: %v\n%s", packages, err, out)
		}
	}
	return framework, packages, ""
}

// dotnetSolution is the classic solution file of the fixture's three projects.
// Every configuration builds every project.
const dotnetSolution = `Microsoft Visual Studio Solution File, Format Version 12.00
# Visual Studio Version 17
Project("{9A19103F-16F7-4668-BE54-9A1E7A4F7556}") = "Circles", "Circles\Circles.csproj", "{11111111-1111-1111-1111-111111111111}"
EndProject
Project("{9A19103F-16F7-4668-BE54-9A1E7A4F7556}") = "Squares", "Squares\Squares.csproj", "{22222222-2222-2222-2222-222222222222}"
EndProject
Project("{9A19103F-16F7-4668-BE54-9A1E7A4F7556}") = "Fixture.Tests", "Fixture.Tests\Fixture.Tests.csproj", "{33333333-3333-3333-3333-333333333333}"
EndProject
Global
	GlobalSection(SolutionConfigurationPlatforms) = preSolution
		Debug|Any CPU = Debug|Any CPU
		Release|Any CPU = Release|Any CPU
	EndGlobalSection
	GlobalSection(ProjectConfigurationPlatforms) = postSolution
		{11111111-1111-1111-1111-111111111111}.Debug|Any CPU.ActiveCfg = Debug|Any CPU
		{11111111-1111-1111-1111-111111111111}.Debug|Any CPU.Build.0 = Debug|Any CPU
		{11111111-1111-1111-1111-111111111111}.Release|Any CPU.ActiveCfg = Release|Any CPU
		{11111111-1111-1111-1111-111111111111}.Release|Any CPU.Build.0 = Release|Any CPU
		{22222222-2222-2222-2222-222222222222}.Debug|Any CPU.ActiveCfg = Debug|Any CPU
		{22222222-2222-2222-2222-222222222222}.Debug|Any CPU.Build.0 = Debug|Any CPU
		{22222222-2222-2222-2222-222222222222}.Release|Any CPU.ActiveCfg = Release|Any CPU
		{22222222-2222-2222-2222-222222222222}.Release|Any CPU.Build.0 = Release|Any CPU
		{33333333-3333-3333-3333-333333333333}.Debug|Any CPU.ActiveCfg = Debug|Any CPU
		{33333333-3333-3333-3333-333333333333}.Debug|Any CPU.Build.0 = Debug|Any CPU
		{33333333-3333-3333-3333-333333333333}.Release|Any CPU.ActiveCfg = Release|Any CPU
		{33333333-3333-3333-3333-333333333333}.Release|Any CPU.Build.0 = Release|Any CPU
	EndGlobalSection
EndGlobal
`
