// farmdotnet_integration_linux_test.go runs a vstest tier of a C# fixture on a farm started under umask 077.
// The fixture's own NuGet packages come from the folder feed under testdata/nugetfeed,
// and its test packages from this machine's global packages folder.

package gatecli

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// farmDotnetDir is the directory of the prime that holds the C# fixture.
const farmDotnetDir = "dotnet"

// farmDotnetTestProject is the fixture's test project, relative to farmDotnetDir.
const farmDotnetTestProject = "Library.Tests/Library.Tests.csproj"

// farmProvisionBound bounds the wait for a farm to meet the hub's provisioning, which sends it the hub's .NET SDK.
const farmProvisionBound = 3 * time.Minute

// farmDotnetFixture returns the files of the C# fixture by slash path under farmDotnetDir.
// A library project references the feed's Fixture.Greeting, which depends on Fixture.Words, and Fixture.Numbers;
// an NUnit test project references the library and holds two passing tests.
// Every project writes a packages.lock.json at its restore and builds with no compiler server.
// The one package source nuget.config names is absent, the path absentFeed, so a restore that needs a feed fails.
func farmDotnetFixture(framework, absentFeed string) map[string]string {
	return map[string]string{
		".gitignore": "bin/\nobj/\n",
		"Directory.Build.props": `<Project>
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
    <RestorePackagesWithLockFile>true</RestorePackagesWithLockFile>
    <NuGetAudit>false</NuGetAudit>
    <UseSharedCompilation>false</UseSharedCompilation>
  </PropertyGroup>
</Project>
`,
		"nuget.config": `<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <packageSources>
    <clear />
    <add key="absent" value="` + absentFeed + `" />
  </packageSources>
</configuration>
`,
		"Library/Library.csproj": `<Project Sdk="Microsoft.NET.Sdk">
  <ItemGroup>
    <PackageReference Include="Fixture.Greeting" Version="1.0.0" />
    <PackageReference Include="Fixture.Numbers" Version="1.0.0" />
  </ItemGroup>
</Project>
`,
		"Library/Greeter.cs": `namespace Library;

public static class Greeter
{
    public static string Greet(string name) => global::Fixture.Greeting.Greeting.For(name);

    public static int Twice(int value) => global::Fixture.Numbers.Numbers.Twice(value);
}
`,
		farmDotnetTestProject: `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <IsPackable>false</IsPackable>
  </PropertyGroup>
  <ItemGroup>
` + dotnetPackageReferences + `  </ItemGroup>
  <ItemGroup>
    <ProjectReference Include="..\Library\Library.csproj" />
  </ItemGroup>
</Project>
`,
		"Library.Tests/GreeterTests.cs": `using NUnit.Framework;

namespace Library.Tests;

[TestFixture]
public class GreeterTests
{
    [Test]
    public void GreetsByName() { Assert.That(Greeter.Greet("farm"), Is.EqualTo("Hello, farm")); }

    [Test]
    public void DoublesANumber() { Assert.That(Greeter.Twice(21), Is.EqualTo(42)); }
}
`,
	}
}

// farmDotnetPackages are the packages a restore of the fixture resolves, each lower-case `<id>@<version>`, sorted:
// the feed's three and the closure of the test packages dotnetPackageReferences names.
// A restore may fetch more into its global packages folder, such as a lower version it read while resolving.
var farmDotnetPackages = []string{
	"fixture.greeting@1.0.0",
	"fixture.numbers@1.0.0",
	"fixture.words@1.0.0",
	"microsoft.applicationinsights@2.22.0",
	"microsoft.codecoverage@17.14.1",
	"microsoft.net.test.sdk@17.14.1",
	"microsoft.testing.extensions.telemetry@1.5.3",
	"microsoft.testing.extensions.trxreport.abstractions@1.5.3",
	"microsoft.testing.extensions.vstestbridge@1.5.3",
	"microsoft.testing.platform.msbuild@1.5.3",
	"microsoft.testing.platform@1.5.3",
	"microsoft.testplatform.objectmodel@17.14.1",
	"microsoft.testplatform.testhost@17.14.1",
	"newtonsoft.json@13.0.3",
	"nunit3testadapter@5.0.0",
	"nunit@4.3.2",
}

// cachedPackages returns the packages the NuGet global packages folder at dir holds.
// Each is a lower-case `<id>@<version>`, and the result is sorted.
func cachedPackages(t *testing.T, dir string) []string {
	t.Helper()
	ids, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var packages []string
	for _, id := range ids {
		versions, err := os.ReadDir(filepath.Join(dir, id.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, version := range versions {
			packages = append(packages, id.Name()+"@"+version.Name())
		}
	}
	slices.Sort(packages)
	return packages
}

// lowerSorted returns names lower-cased and sorted.
func lowerSorted(names []string) []string {
	lowered := make([]string, len(names))
	for i, name := range names {
		lowered[i] = strings.ToLower(name)
	}
	slices.Sort(lowered)
	return lowered
}

// dotnetFarmRig is a farm rig whose prime holds the C# fixture, with the calls that restore and gate it.
type dotnetFarmRig struct {
	*farmRig
	// hubCache is this machine's global packages folder for every dotnet the rig runs, so the operator's stays untouched.
	hubCache string
	// restore restores the fixture from the feed and the test packages into hubCache, which writes its lock files.
	restore func(t *testing.T)
	// gate runs tier0 with args, wants it to exit with want, and returns its output and the run records of the call.
	// The records are those sharing the call id of the hub's latest, in the order they were written.
	// There are none while the hub holds no record, as after a call refused before any run.
	gate func(t *testing.T, want int, args ...string) (string, []gateslot.RunRecord)
}

// farmRunOf returns the record of the farm attempt among call, one gate call's run records,
// and the record that holds the tier's verdict.
// The verdict is the farm attempt's, unless that attempt crashed its test runner with no failing test.
// Such an attempt judges no code, so the gate ran the tier once more on this machine,
// and that rerun's record holds the verdict.
// The crash is logged rather than failed: the .NET runtime crashes now and then under load, on a farm or off it.
// It fails the test, naming out, the call's output, when the call made no farm attempt or a crashed attempt had no rerun.
func (r *dotnetFarmRig) farmRunOf(t *testing.T, call []gateslot.RunRecord, out string) (attempt, verdict gateslot.RunRecord) {
	t.Helper()
	index := slices.IndexFunc(call, func(record gateslot.RunRecord) bool { return record.Host == r.machine })
	if index < 0 {
		t.Fatalf("the gate call's records are %+v; want one of an attempt on the farm %s; the gate call printed:\n%s",
			call, r.machine, out)
	}
	attempt = call[index]
	if attempt.RunnerCrash == "" {
		return attempt, attempt
	}
	if last := call[len(call)-1]; index == len(call)-1 || !last.Rerun {
		t.Fatalf("the gate call's records are %+v; want a rerun after the farm attempt that crashed its test runner (%s); "+
			"the gate call printed:\n%s", call, attempt.RunnerCrash, out)
	}
	t.Logf("the farm attempt crashed its test runner (%s), which judges no code; the rerun on this machine holds the verdict",
		attempt.RunnerCrash)
	return attempt, call[len(call)-1]
}

// newDotnetFarmRig builds a farm rig holding the C# fixture and a tier0 over its test project, with no farm started.
// It skips the test when dotnet is not on PATH.
func newDotnetFarmRig(t *testing.T) *dotnetFarmRig {
	t.Helper()
	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}
	framework, machinePackages := requireDotnetTestPackages(t, dotnet)
	feed, err := filepath.Abs(filepath.Join("testdata", "nugetfeed"))
	if err != nil {
		t.Fatal(err)
	}
	rig := newFarmRig(t)
	for name, content := range farmDotnetFixture(framework, filepath.Join(t.TempDir(), "absent")) {
		rig.write(t, farmDotnetDir+"/"+name, content)
	}
	setGateKey(t, rig.hub, configengine.LayerDefault, "scoper", "dotnet")
	setGateKey(t, rig.hub, configengine.LayerDefault, "tiers.tier0",
		`{command: "dotnet test {targets}", all_targets: `+farmDotnetTestProject+`, dir: `+farmDotnetDir+`, counter: vstest, timeout_min: 5}`)
	hubCache := t.TempDir()
	dotnetCallEnv := append(dotnetEnv(), "NUGET_PACKAGES="+hubCache)
	for _, off := range proc.BuildServerOffEnv {
		dotnetCallEnv = append(dotnetCallEnv, off.Name+"="+off.Value)
	}
	return &dotnetFarmRig{
		farmRig:  rig,
		hubCache: hubCache,
		restore: func(t *testing.T) {
			t.Helper()
			cmd := execkit.Command(dotnet, "restore", farmDotnetTestProject, "--source", feed, "--source", machinePackages)
			cmd.Dir, cmd.Env = filepath.Join(rig.prime, farmDotnetDir), append(os.Environ(), dotnetCallEnv...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("dotnet restore of the fixture: %v\n%s", err, out)
			}
		},
		gate: func(t *testing.T, want int, args ...string) (string, []gateslot.RunRecord) {
			t.Helper()
			out, code, err := rig.gate(callEnv(dotnetCallEnv...), append([]string{"--tier", "0"}, args...)...)
			if err != nil || code != want {
				t.Fatalf("gate test %q = exit %d, %v, %s; want exit %d; the run records are %+v", args, code, err, out, want, rig.records(t))
			}
			records := rig.records(t)
			if len(records) == 0 {
				return out, nil
			}
			callID := records[len(records)-1].CallID
			return out, slices.DeleteFunc(records, func(record gateslot.RunRecord) bool { return record.CallID != callID })
		},
	}
}

// awaitProvisioned waits until the farm the listener holds has met the hub's provisioning or refused it.
// A refusal fails the test at once, naming the farm's cause,
// so no gate call waits out its timeout on a farm that is down.
func (r *farmRig) awaitProvisioned(t *testing.T) {
	t.Helper()
	state := awaitListenerState(t, "the farm to meet or refuse the hub's provisioning", r.paths, farmProvisionBound,
		func(s farmlisten.State) bool {
			return len(s.Farms) == 1 && (s.Farms[0].Down != "" || s.Farms[0].Provisioned)
		})
	if down := state.Farms[0].Down; down != "" {
		t.Fatalf("the farm refused the hub's provisioning: %s", down)
	}
}

// TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks runs the fixture's tier on a farm whose caches are its own.
// A call refuses a package this machine lacks, and the farm is sent the packages it lacks once.
// The farm server starts under umask 077, which a server started over SSH inherits from its start program,
// and the .NET toolchain it keeps must still run.
// Only the farm server starts under the umask, so the test process keeps its own and the test runs in parallel.
//
//lym:only upkeep
func TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	rig := newDotnetFarmRig(t)
	// The test reads what the farm lacks, which packages another server's run left in shared caches would hide.
	rig.ownCaches = true
	rig.serverUmask = "077"
	rig.restore(t)
	rig.startFarm(t)
	rig.awaitProvisioned(t)
	farmHost := []string{"--host", beamsetting.GateHostFarm}

	// The subtests share the rig's one farm and run in order.
	t.Run("APackageThisMachineLacksFailsTheRunNamingIt", func(t *testing.T) {
		words := filepath.Join(rig.hubCache, "fixture.words")
		aside := filepath.Join(t.TempDir(), "fixture.words")
		if err := os.Rename(words, aside); err != nil {
			t.Fatal(err)
		}
		// Registered after TempDir, so the package is back in place for the next subtest before its copy is removed.
		t.Cleanup(func() {
			if err := os.Rename(aside, words); err != nil {
				t.Errorf("put the package back: %v", err)
			}
		})

		recorded := len(rig.records(t))

		out, _ := rig.gate(t, 1, farmHost...)

		for _, want := range []string{
			"lacks Fixture.Words@1.0.0; way forward: run `dotnet restore` in the worktree",
			"pass --host local to run the tier on this machine",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("gate test = %s; want it to hold %q", out, want)
			}
		}
		if unwanted := "runs on this machine, not the farm"; strings.Contains(out, unwanted) {
			t.Errorf("gate test = %s; want it not to hold %q", out, unwanted)
		}
		// A refusal runs no command on either machine, so it records no run.
		if got := len(rig.records(t)); got != recorded {
			t.Errorf("the hub holds %d run records after the refusal; want the %d it held before", got, recorded)
		}
	})

	t.Run("TheFarmGetsWhatItLacksOnceAndPassesBothTests", func(t *testing.T) {
		// A restore's obj directories name the packages too; without them the lock files alone name what is sent.
		for _, project := range []string{"Library", "Library.Tests"} {
			if err := os.RemoveAll(filepath.Join(rig.prime, farmDotnetDir, project, "obj")); err != nil {
				t.Fatal(err)
			}
		}

		for run, wantSent := range [][]string{farmDotnetPackages, nil} {
			out, call := rig.gate(t, 0, farmHost...)
			attempt, verdict := rig.farmRunOf(t, call, out)

			if got := lowerSorted(attempt.SentDependencies); !slices.Equal(got, wantSent) {
				t.Errorf("run %d sent %q; want %q", run+1, got, wantSent)
			}
			if verdict.Outcome != "passed" || verdict.Command != "dotnet test '"+farmDotnetTestProject+"'" ||
				verdict.RunDir != filepath.Join(rig.prime, farmDotnetDir) ||
				verdict.Discovered != 2 || verdict.Passed != 2 || verdict.Failed != 0 || len(verdict.Failures) != 0 {
				t.Errorf("run %d verdict record = %+v; want both tests passed; the gate call printed:\n%s", run+1, verdict, out)
			}
		}
		// The farm's restore names no source it can reach, so its global packages folder holds what it was sent alone.
		farmCache := filepath.Join("/proc", strconv.Itoa(rig.server.Process.Pid), "root", rig.ramRoot,
			lymdirs.FarmPeersDirName, farmkit.Peer, lymdirs.FarmNuGetPackagesDirName)
		if got := cachedPackages(t, farmCache); !slices.Equal(got, farmDotnetPackages) {
			t.Errorf("the farm's global packages folder holds %q; want the %q it was sent", got, farmDotnetPackages)
		}
	})
}
