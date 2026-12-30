// farmdotnet_integration_linux_test.go runs a vstest tier of the C# fixture on a farm started under umask 077.

package gatecli

import (
	"archive/zip"
	"bytes"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

// farmDotnetDir is the directory of the prime that holds the C# fixture.
const farmDotnetDir = "dotnet"

// farmDotnetTestProject is the fixture's test project, relative to farmDotnetDir.
const farmDotnetTestProject = "Library.Tests/Library.Tests.csproj"

// farmDotnetToolManifest is the fixture's tool manifest, whose one tool its test project's build restores.
const farmDotnetToolManifest = `{"version":1,"isRoot":true,"tools":{"fixture.localtool":{"version":"1.0.0","commands":["fixture-localtool"]}}}`

// farmProvisionBound bounds the wait for a farm to be provisioned with the hub's .NET SDK.
const farmProvisionBound = 3 * time.Minute

// farmDotnetFixture returns the files of the C# fixture, keyed by slash path under farmDotnetDir.
// framework is the target framework of every project, and no machine reaches the only package source.
// Every project asks for a vulnerability audit, which fails its restore when that source cannot be read.
func farmDotnetFixture(framework string) map[string]string {
	return map[string]string{
		".gitignore": "bin/\nobj/\npackages/\n",
		"Directory.Build.props": `<Project>
  <PropertyGroup>
    <TargetFramework>` + framework + `</TargetFramework>
    <RestorePackagesWithLockFile>true</RestorePackagesWithLockFile>
    <NuGetAudit>true</NuGetAudit>
    <TreatWarningsAsErrors>true</TreatWarningsAsErrors>
    <UseSharedCompilation>false</UseSharedCompilation>
  </PropertyGroup>
</Project>
`,
		"nuget.config":              unreachableNuGetConfig,
		".config/dotnet-tools.json": farmDotnetToolManifest,
		"Library/Library.csproj": `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <NuGetLockFilePath>Library.lock.json</NuGetLockFilePath>
  </PropertyGroup>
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
` + dotnetPackageReferences + `    <DotNetCliToolReference Include="Fixture.Tool" Version="1.0.0" />
  </ItemGroup>
  <ItemGroup>
    <ProjectReference Include="..\Library\Library.csproj" />
    <ProjectReference Include="..\Unlocked\Unlocked.csproj" />
  </ItemGroup>
  <Target Name="RestoreLocalTools" BeforeTargets="CoreCompile">
    <Exec Command="dotnet tool restore" WorkingDirectory="$(MSBuildThisFileDirectory).." />
  </Target>
</Project>
`,
		// With no lock file, each restore of this project resolves its packages anew.
		// It names a packages folder of its own, which git ignores.
		"Unlocked/Unlocked.csproj": `<Project Sdk="Microsoft.NET.Sdk">
  <Sdk Name="Fixture.Sdk" Version="1.0.0" />
  <PropertyGroup>
    <RestorePackagesWithLockFile>false</RestorePackagesWithLockFile>
    <RestorePackagesPath>../packages</RestorePackagesPath>
  </PropertyGroup>
  <ItemGroup>
    <PackageReference Include="Fixture.Plain.Older" Version="1.0.0" />
    <PackageReference Include="Fixture.Plain.Newer" Version="1.0.0" />
    <PackageReference Include="Fixture.Release" Version="1.0.0" Condition="'$(Configuration)' == 'Release'" />
  </ItemGroup>
</Project>
`,
		// No machine can restore this project, and no test needs it.
		"Outside/Outside.csproj": `<Project Sdk="Microsoft.NET.Sdk">
  <Import Project="$(MSBuildThisFileDirectory)absent.targets" />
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

    [Test]
    public void KeepsTheCallersLineEndingsAndCulture()
    {
        Assert.That(@"first
second", Is.EqualTo("first\nsecond"));
        Assert.That(1.5.ToString(), Is.EqualTo("1,5"));
    }
}
`,
		// The sources are written with LF, which git does not call a change.
		".gitattributes": "*.cs text eol=crlf\n",
	}
}

// farmDotnetBesideTest is a test that reads beside.txt in the folder of its own source file.
// The compiler stores that file's path in the build.
const farmDotnetBesideTest = `using NUnit.Framework;

namespace Library.Tests;

[TestFixture]
public class BesideTests
{
    [Test]
    public void ReadsAFileBesideItsSource() { Assert.That(System.IO.File.ReadAllText(Beside("beside.txt")).Trim(), Is.EqualTo("beside")); }

    private static string Beside(string name, [System.Runtime.CompilerServices.CallerFilePath] string source = "") =>
        System.IO.Path.Combine(System.IO.Path.GetDirectoryName(source), name);
}
`

// farmDotnetPackages are the packages a restore of the fixture reads, each lower-case `<id>@<version>`, sorted.
// Version 1.0.0 of a family's shared package loses to 2.0.0, and only that losing version depends on the deep one.
// A restore may fetch more into its global packages folder, such as a lower version a project with a lock file admits.
var farmDotnetPackages = []string{
	"fixture.gear.bridge@1.0.0",
	"fixture.gear.deep@1.0.0",
	"fixture.gear.newer@1.0.0",
	"fixture.gear.older@1.0.0",
	"fixture.gear.shared@1.0.0",
	"fixture.gear.shared@2.0.0",
	"fixture.greeting@1.0.0",
	"fixture.localtool@1.0.0",
	"fixture.numbers@1.0.0",
	"fixture.plain.bridge@1.0.0",
	"fixture.plain.deep@1.0.0",
	"fixture.plain.newer@1.0.0",
	"fixture.plain.older@1.0.0",
	"fixture.plain.shared@1.0.0",
	"fixture.plain.shared@2.0.0",
	"fixture.release@1.0.0",
	"fixture.sdk@1.0.0",
	"fixture.tool@1.0.0",
	"fixture.toolkit@1.0.0",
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

// writeResolvingFeed writes a NuGet folder feed and returns its directory.
// It holds Fixture.Tool 1.0.0, a command-line tool, and Fixture.Toolkit 1.0.0, which that tool alone depends on.
// It also holds two families of packages, Fixture.Plain and Fixture.Gear, of which the tool depends on the second.
// In a family, Older asks for Shared 1.0.0, which depends on Deep, and Newer asks through Bridge for Shared 2.0.0.
// So a restore of Older and Newer reads Deep while it resolves, and then leaves it out of its result.
// It also holds version 1.0.0 of three packages more.
// Fixture.Release is empty, Fixture.Sdk is a project SDK, and Fixture.LocalTool is a tool for a tool manifest.
func writeResolvingFeed(t *testing.T) string {
	t.Helper()
	feed := t.TempDir()
	dependsOn := func(packages ...string) string {
		var elements strings.Builder
		for _, pkg := range packages {
			id, version, _ := strings.Cut(pkg, "@")
			elements.WriteString(`<dependency id="` + id + `" version="` + version + `" />`)
		}
		return "<dependencies>" + elements.String() + "</dependencies>"
	}
	packages := map[string]string{
		"Fixture.Tool@1.0.0": `<packageTypes><packageType name="DotnetCliTool" /></packageTypes>` +
			dependsOn("Fixture.Toolkit@1.0.0", "Fixture.Gear.Older@1.0.0", "Fixture.Gear.Newer@1.0.0"),
		"Fixture.Toolkit@1.0.0":   "",
		"Fixture.Release@1.0.0":   "",
		"Fixture.Sdk@1.0.0":       `<packageTypes><packageType name="MSBuildSdk" /></packageTypes>`,
		"Fixture.LocalTool@1.0.0": `<packageTypes><packageType name="DotnetTool" /></packageTypes>`,
	}
	contents := map[string]map[string]string{
		"Fixture.Sdk@1.0.0": {"Sdk/Sdk.props": "<Project />", "Sdk/Sdk.targets": "<Project />"},
		"Fixture.LocalTool@1.0.0": {
			"tools/net8.0/any/DotnetToolSettings.xml": `<?xml version="1.0" encoding="utf-8"?>
<DotNetCliTool Version="1"><Commands><Command Name="fixture-localtool" EntryPoint="fixture.dll" Runner="dotnet" /></Commands></DotNetCliTool>`,
			"tools/net8.0/any/fixture.dll": "no test runs the tool",
		},
	}
	for _, family := range []string{"Fixture.Plain", "Fixture.Gear"} {
		packages[family+".Older@1.0.0"] = dependsOn(family + ".Shared@1.0.0")
		packages[family+".Newer@1.0.0"] = dependsOn(family + ".Bridge@1.0.0")
		packages[family+".Bridge@1.0.0"] = dependsOn(family + ".Shared@2.0.0")
		packages[family+".Shared@1.0.0"] = dependsOn(family + ".Deep@1.0.0")
		packages[family+".Shared@2.0.0"] = ""
		packages[family+".Deep@1.0.0"] = ""
	}
	for pkg, extra := range packages {
		id, version, _ := strings.Cut(pkg, "@")
		var content bytes.Buffer
		archive := zip.NewWriter(&content)
		files := map[string]string{
			id + ".nuspec": `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd"><metadata>` +
				`<id>` + id + `</id><version>` + version + `</version><authors>fixture</authors><description>A test fixture package.</description>` + extra +
				`</metadata></package>`,
			"[Content_Types].xml": `<?xml version="1.0" encoding="utf-8"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="nuspec" ContentType="application/octet" /></Types>`,
		}
		maps.Copy(files, contents[pkg])
		for name, text := range files {
			entry, err := archive.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(entry, text); err != nil {
				t.Fatal(err)
			}
		}
		if err := archive.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(feed, id+"."+version+".nupkg"), content.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return feed
}

// cachedPackages returns the packages the NuGet global packages folder at dir holds,
// each as a lower-case `<id>@<version>`, sorted.
// dir holds one directory per package id, and one directory per version inside it.
// Its dot directories, such as that of the tools' restore results, hold no package.
func cachedPackages(t *testing.T, dir string) []string {
	t.Helper()
	ids, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var packages []string
	for _, id := range ids {
		if strings.HasPrefix(id.Name(), ".") {
			continue
		}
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

// farmRunOf returns the record of the farm attempt among call, one gate call's run records,
// and the record that holds the tier's verdict.
// call must hold an attempt on the farm,
// and, after an attempt that crashed its test runner, a rerun as its last record.
// The verdict is the farm attempt's, unless that attempt crashed its test runner with no failing test.
// Such an attempt judges no code, so that rerun's record holds the verdict.
// A crash is only logged, since the test runner crashes now and then under load, on a farm or off it.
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
	t.Logf("the farm attempt crashed its test runner (%s), which judges no code; the rerun holds the verdict",
		attempt.RunnerCrash)
	return attempt, call[len(call)-1]
}

//lym:only upkeep
func TestFarmRunOfADotnetFixtureGetsOnlyThePackagesItLacks(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	rig := newDotnetFarmRig(t)
	// The test reads what the farm lacks, which packages another server's run left in shared caches would hide.
	rig.ownCaches = true
	// The farm server starts under umask 077, which a server started over SSH inherits.
	// The .NET toolchain the farm keeps must still run under it.
	// Only the farm server starts under the umask, so the test process keeps its own and the test runs in parallel.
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
			"remove the obj directory that still names the package",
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

		// With no file naming Library's packages the call restores it, which cannot find the package either.
		library := filepath.Join(rig.prime, farmDotnetDir, "Library")
		if err := os.RemoveAll(filepath.Join(library, "obj")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(library, "Library.lock.json")); err != nil {
			t.Fatal(err)
		}

		out, _ = rig.gate(t, 1, farmHost...)

		for _, want := range []string{"Library.csproj; way forward: run `dotnet restore` in the worktree, and fix what stops it", "error NU"} {
			if !strings.Contains(out, want) {
				t.Errorf("gate test of an unrestored project = %s; want it to hold %q", out, want)
			}
		}
		if got := len(rig.records(t)); got != recorded {
			t.Errorf("the hub holds %d run records after the failed restore; want the %d it held before", got, recorded)
		}
	})

	t.Run("TheFarmGetsWhatItLacksOnceAndPassesEveryTest", func(t *testing.T) {
		// A restore's obj directory names the packages too; without it the lock file alone names what is sent.
		// Library has no lock file and at most the result of a failed restore, so the first call restores it.
		if err := os.RemoveAll(filepath.Join(rig.prime, farmDotnetDir, "Library.Tests", "obj")); err != nil {
			t.Fatal(err)
		}
		// Only this configuration takes Fixture.Release, which no restore result names yet.
		rig.declareDotnetTier(t, "dotnet test {targets} -c Release")

		for run, wantSent := range [][]string{farmDotnetPackages, nil} {
			out, call := rig.gate(t, 0, farmHost...)
			attempt, verdict := rig.farmRunOf(t, call, out)

			if got := lowerSorted(attempt.SentDependencies); !slices.Equal(got, wantSent) {
				t.Errorf("run %d sent %q; want %q", run+1, got, wantSent)
			}
			if verdict.Outcome != "passed" || verdict.Command != "dotnet test '"+farmDotnetTestProject+"' -c Release" ||
				verdict.RunDir != filepath.Join(rig.prime, farmDotnetDir) ||
				verdict.Discovered != 3 || verdict.Passed != 3 || verdict.Failed != 0 || len(verdict.Failures) != 0 {
				t.Errorf("run %d verdict record = %+v; want all three tests passed; the gate call printed:\n%s", run+1, verdict, out)
			}
		}
		// The farm's restore names no source it can reach, so its global packages folder holds what it was sent alone.
		farmCache := filepath.Join(rig.diskPeers, farmkit.Peer, netdirs.FarmNuGetPackagesDirName)
		if got := cachedPackages(t, farmCache); !slices.Equal(got, farmDotnetPackages) {
			t.Errorf("the farm's global packages folder holds %q; want the %q it was sent", got, farmDotnetPackages)
		}
	})

	t.Run("ASecondTierFindsTheSourceFilesOfTheKeptBuild", func(t *testing.T) {
		rig.write(t, farmDotnetDir+"/Library.Tests/beside.txt", "beside\n")
		rig.write(t, farmDotnetDir+"/Library.Tests/BesideTests.cs", farmDotnetBesideTest)
		setGateKey(t, rig.hub, configengine.LayerDefault, gateslot.LanguagesKey,
			`{dotnet: {build: {command: "dotnet build `+farmDotnetTestProject+`", dir: `+farmDotnetDir+`, timeout_min: 5}}}`)
		for _, tier := range []string{"tiers.tier0", "tiers.tier1"} {
			setGateKey(t, rig.hub, configengine.LayerDefault, tier, `{command: "dotnet test {targets} --no-build", all_targets: `+
				farmDotnetTestProject+`, dir: `+farmDotnetDir+`, counter: vstest, shared_build: true, timeout_min: 5}`)
		}
		rig.awaitIdleFarm(t)

		out, _ := rig.gate(t, 0, append(farmHost, "--tier", "1")...)

		requireReusedBuild(t, out, 1)
	})
}
