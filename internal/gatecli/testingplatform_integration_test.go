// testingplatform_integration_test.go holds the recordings of `dotnet test` to what the real `dotnet` prints.
// It runs each recorded command over a fixture on VSTest or on Microsoft.Testing.Platform, under a German locale.

package gatecli

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordDotnetTest makes the contract test write the fresh output over the recordings and their sources.
// It then restores MSTest from nuget.org into a temporary packages folder.
var recordDotnetTest = flag.Bool("record-dotnet-test", false, "rewrite the dotnet test recordings and their sources from real runs")

const (
	// mstestVersion is the MSTest version of the fixtures that need a newer testing platform than the NUnit adapter brings.
	mstestVersion = "3.11.1"
	nugetOrg      = "https://api.nuget.org/v3/index.json"
)

// dotnetTestFixture is a directory of .NET projects the recorded commands run in.
type dotnetTestFixture struct {
	files map[string]string
	// restores are the projects and solutions to restore, and builds those to build.
	restores, builds []string
	// mstest is set for a fixture that needs MSTest, which the tests' package lock does not name.
	mstest bool
}

// dotnetTestFixtures returns the fixtures by name, for projects that target framework.
func dotnetTestFixtures(framework string) map[string]dotnetTestFixture {
	project := func(references, properties string) string {
		return `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
` + properties + `  </PropertyGroup>
  <ItemGroup>
` + references + `  </ItemGroup>
</Project>
`
	}
	solution := func(projects ...string) string {
		text := "<Solution>\n"
		for _, project := range projects {
			text += `  <Project Path="` + project + `" />` + "\n"
		}
		return text + "</Solution>\n"
	}
	const (
		mstestReferences = `    <PackageReference Include="MSTest" Version="` + mstestVersion + `" />` + "\n"
		onPlatform       = "    <OutputType>Exe</OutputType>\n    <EnableNUnitRunner>true</EnableNUnitRunner>\n    <EnableMSTestRunner>true</EnableMSTestRunner>\n"
		byProperty       = onPlatform + "    <TestingPlatformDotnetTestSupport>true</TestingPlatformDotnetTestSupport>\n"
		nunitTests       = `using NUnit.Framework;

namespace Ns;

public class Pass { [Test] public void Ok() { } }

public class Fail { [Test] public void Breaks() { Assert.That(1, Is.EqualTo(2), "first line\nsecond line"); } [TestCase(3)] public void Case(int x) { Assert.Fail("out: error CS1002: printed by the test"); } }

public class Skip { [Test] [Ignore("later")] public void Later() { } }
`
		mstestTests = `using Microsoft.VisualStudio.TestTools.UnitTesting;

namespace Ns;

[TestClass] public class Pass { [TestMethod] public void Ok() { } }

[TestClass] public class Fail { [TestMethod] public void Breaks() { Assert.AreEqual(2, 1, "first line\nsecond line"); } [TestMethod] [DataRow(3)] public void Case(int x) { Assert.Fail("case"); } }

[TestClass] public class Skip { [TestMethod] [Ignore("later")] public void Later() { } }
`
	)
	nunit := project(dotnetPackageReferences, "")
	return map[string]dotnetTestFixture{
		"vstest": {
			files: map[string]string{
				"P/P.csproj": nunit, "P/Tests.cs": nunitTests,
				"G/G.csproj": nunit, "G/Tests.cs": "using NUnit.Framework;\n\nnamespace Ns;\n\npublic class Pass { [Test] public void Ok() { } }\n",
				// The plural property makes MSBuild name the framework beside the project on its error lines.
				"U/U.csproj": strings.ReplaceAll(nunit, "TargetFramework>", "TargetFrameworks>"), "U/Broken.cs": "using NUnit.Framework;\n\nnamespace Ns;\n\npublic class Broken { [Test] public void Third() { string.Third(); } }\n",
				"Green.slnx": solution("G/G.csproj", "U/U.csproj"), "Failing.slnx": solution("P/P.csproj", "U/U.csproj"),
			},
			restores: []string{"Green.slnx", "Failing.slnx"}, builds: []string{"P/P.csproj"},
		},
		// A build of this project fails with the mixed-case code of an analyzer's rule.
		"analyzer": {
			files: map[string]string{"P.csproj": strings.Replace(nunit, "</Project>", `  <Target Name="Refuse" BeforeTargets="CoreCompile">
    <Error Code="xUnit1013" Text="Public method should be marked as test." />
  </Target>
</Project>`, 1)},
			restores: []string{"P.csproj"},
		},
		"property": {
			files:    map[string]string{"P.csproj": project(dotnetPackageReferences, byProperty), "Tests.cs": nunitTests},
			restores: []string{"P.csproj"}, builds: []string{"P.csproj"},
		},
		// The one test of this project ends the test process with exit code 0.
		"property-exit": {
			files: map[string]string{
				"P.csproj": project(dotnetPackageReferences, byProperty),
				"Tests.cs": "using NUnit.Framework;\n\nnamespace Ns;\n\npublic class Leaves { [Test] public void Quits() { System.Environment.Exit(0); } }\n",
			},
			restores: []string{"P.csproj"}, builds: []string{"P.csproj"},
		},
		"mstest-property": {
			files:    map[string]string{"P.csproj": project(mstestReferences, byProperty), "Tests.cs": mstestTests},
			restores: []string{"P.csproj"}, builds: []string{"P.csproj"}, mstest: true,
		},
		"mstest-global": {
			files: map[string]string{
				"P.csproj": project(mstestReferences, onPlatform), "Tests.cs": mstestTests,
				"global.json": `{"test": {"runner": "Microsoft.Testing.Platform"}}` + "\n",
			},
			restores: []string{"P.csproj"}, builds: []string{"P.csproj"}, mstest: true,
		},
	}
}

// checkDotnetCrashes runs the commands of the crash recordings over a fixture whose two tests end their test host.
// One ends it by a stack overflow and one by exiting.
// It holds the tests read as running from each real run and from its recording to the same names.
func checkDotnetCrashes(t *testing.T, dotnet, framework, packages string) {
	t.Helper()
	dir := t.TempDir()
	plankit.WriteTree(t, dir, map[string]string{
		"P.csproj": `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>` + framework + `</TargetFramework></PropertyGroup><ItemGroup>
` + dotnetPackageReferences + `</ItemGroup></Project>
`,
		"Tests.cs": `using NUnit.Framework;

namespace Ns;

public class Circle
{
    [Test] public void Overflows() => Grow(0);

    static int Grow(int size) => Grow(size + 1) + 1;
}

public class Quits
{
    [Test] public void Leaves() { System.Threading.Thread.Sleep(500); System.Environment.Exit(3); }
}
`,
	})
	run := func(args ...string) ([]byte, int) {
		cmd := execkit.Command(dotnet, args...)
		cmd.Dir, cmd.Env = dir, withDotnetSwitches(append(slices.Concat(os.Environ(), dotnetEnv()), "LANG=de_DE.UTF-8", "LC_ALL=de_DE.UTF-8"))
		output, err := cmd.CombinedOutput()
		return output, exitCodeOf(err)
	}
	for _, args := range [][]string{{"restore", "P.csproj", "--source", packages}, {"build", "P.csproj", "--no-restore"}} {
		if output, exit := run(args...); exit != 0 {
			t.Fatalf("dotnet %q exited %d:\n%s", args, exit, output)
		}
	}
	// A stack overflow may leave a sequence file or not, and only the trace gives a name its argument list.
	bare := func(names []string) []string {
		for i, name := range names {
			names[i], _, _ = strings.Cut(name, "(")
		}
		return names
	}
	crashes := []struct {
		filter, recording string
		want              []string
	}{
		{"FullyQualifiedName~Overflows", "gate.trx", []string{"Ns.Circle.Overflows"}},
		{"FullyQualifiedName~Leaves", "Sequence_1.xml", []string{"Ns.Quits.Leaves"}},
	}
	for _, crash := range crashes {
		results := t.TempDir()
		args := []string{"test", "P.csproj", "--no-build", "--filter", crash.filter, "--logger", "trx;LogFilePrefix=" + trxLogFilePrefix, "--blame", "--results-directory", results}
		output, exit := run(args...)
		if exit != 1 {
			t.Errorf("dotnet %q exited %d; want 1; output:\n%s", args, exit, output)
		}
		if diff := cmp.Diff(crash.want, bare(testsRunningAtCrash(results))); diff != "" {
			t.Errorf("testsRunningAtCrash of dotnet %q mismatch (-want +got):\n%s\noutput:\n%s", args, diff, output)
		}
		recorded, err := os.ReadFile(filepath.Join("testdata", "dotnetcrash", crash.recording))
		if err != nil {
			t.Fatal(err)
		}
		alone := t.TempDir()
		plankit.WriteTree(t, alone, map[string]string{crash.recording: string(recorded)})
		if diff := cmp.Diff(crash.want, bare(testsRunningAtCrash(alone))); diff != "" {
			t.Errorf("testsRunningAtCrash of the recording %s mismatch (-want +got):\n%s", crash.recording, diff)
		}
	}
}

//lym:only upkeep
func TestDotnetTestOutputContract(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}
	framework, packages := requireDotnetTestPackages(t, dotnet)
	version, err := runDotnetProbe(dotnet, t.TempDir(), "--version")
	if err != nil {
		t.Fatalf("dotnet --version: %v\n%s", err, version)
	}

	checkDotnetCrashes(t, dotnet, framework, packages)

	sources := make([]string, len(dotnetTestRecordings))
	t.Run("fixtures", func(t *testing.T) {
		for name, fixture := range dotnetTestFixtures(framework) {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				source, library := packages, "NUnit 4.3.2, NUnit3TestAdapter 5.0.0"
				env := append(slices.Concat(os.Environ(), dotnetEnv()), "LANG=de_DE.UTF-8", "LC_ALL=de_DE.UTF-8")
				if fixture.mstest {
					library = "MSTest " + mstestVersion
					if *recordDotnetTest {
						source = nugetOrg
						env = append(env, "NUGET_PACKAGES="+t.TempDir())
					} else if _, err := os.Stat(filepath.Join(packages, "mstest", mstestVersion)); err != nil {
						t.Skip("the NuGet global-packages folder holds no MSTest " + mstestVersion)
					}
				}
				dir := t.TempDir()
				plankit.WriteTree(t, dir, fixture.files)
				run := func(args ...string) ([]byte, int) {
					cmd := execkit.Command(dotnet, args...)
					cmd.Dir, cmd.Env = dir, withDotnetSwitches(env)
					output, err := cmd.CombinedOutput()
					return output, exitCodeOf(err)
				}
				prepare := func(args ...string) {
					t.Helper()
					if output, exit := run(args...); exit != 0 {
						t.Fatalf("dotnet %q exited %d:\n%s", args, exit, output)
					}
				}
				for _, target := range fixture.restores {
					prepare("restore", target, "--source", source)
				}
				for _, target := range fixture.builds {
					prepare("build", target, "--no-restore")
				}
				for i, recording := range dotnetTestRecordings {
					if recording.fixture != name {
						continue
					}
					results := t.TempDir()
					args := slices.Clone(recording.args)
					for j, arg := range args {
						args[j] = strings.ReplaceAll(arg, "RESULTS", results)
					}
					output, exit := run(args...)
					if exit != recording.exit {
						t.Errorf("dotnet %q exited %d; want %d; output:\n%s", args, exit, recording.exit, output)
					}
					got := readDotnetTest(t, output)
					if diff := cmp.Diff(recording.want, got, cmp.AllowUnexported(dotnetTestReading{}, tierCounts{})); diff != "" {
						t.Errorf("reading of dotnet %q mismatch (-want +got):\n%s\noutput:\n%s", args, diff, output)
					}
					if slices.Contains(args, "--report-trx") {
						if read, _ := readTRXResults(results); read.counts != recording.want.counts {
							t.Errorf("counts of the TRX files of dotnet %q = %+v; want %+v", args, read.counts, recording.want.counts)
						}
					}
					if *recordDotnetTest {
						host, err := os.Hostname()
						if err != nil {
							t.Fatal(err)
						}
						// The testing platform puts the machine's name into the name of a TRX file.
						output = bytes.ReplaceAll(output, []byte("_"+host+"_"), []byte("_host_"))
						if err := os.WriteFile(filepath.Join(dotnetTestRecordingsDir, recording.file), output, 0o644); err != nil {
							t.Fatal(err)
						}
						sources[i] = fmt.Sprintf("%s | dotnet %s | exit %d | %s | .NET SDK %s, %s\n", recording.file, strings.Join(recording.args, " "),
							exit, time.Now().Format(time.DateOnly), strings.TrimSpace(string(version)), library)
					}
				}
			})
		}
	})
	if *recordDotnetTest && !t.Failed() {
		if err := os.WriteFile(filepath.Join(dotnetTestRecordingsDir, "sources.txt"), []byte(strings.Join(sources, "")), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
