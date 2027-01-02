// nugetrestore_integration_test.go restores small .NET projects with the real dotnet from a folder feed:
// the packages of a build configuration, a floating version, a fallback folder and an older framework.
// Others are a lowest version the feed lacks, a package only to download and a solution with a space in its name.
// It also covers the packages this machine lacks when a farm asks for them,
// and those that a file outside the project or a property of the command decides.

package farmcaller_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// writeNuGetPackage writes version of an empty NuGet package id, which depends on dependencies, into the folder feed.
func writeNuGetPackage(t *testing.T, feed, id, version string, dependencies ...farmwire.Dependency) {
	t.Helper()
	var elements strings.Builder
	for _, dep := range dependencies {
		elements.WriteString(`<dependency id="` + dep.Name + `" version="` + dep.Version + `" />`)
	}
	var packed bytes.Buffer
	writer := zip.NewWriter(&packed)
	entry, err := writer.Create(id + ".nuspec")
	mustDo(t, err)
	_, err = entry.Write([]byte(`<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd"><metadata><id>` + id +
		`</id><version>` + version + `</version><authors>fixture</authors><description>A test fixture package.</description><dependencies>` +
		elements.String() + `</dependencies></metadata></package>`))
	mustDo(t, err)
	mustDo(t, writer.Close())
	mustDo(t, os.MkdirAll(feed, 0o755))
	mustDo(t, os.WriteFile(filepath.Join(feed, id+"."+version+".nupkg"), packed.Bytes(), 0o644))
}

// ownProject writes the worktree dir with one project, App, which takes Fixture.Always at version from the folder feed.
// The project targets framework.
// properties are further elements of its property group, and settings further ones of its nuget.config.
// It returns source set to that worktree, with no command, and the project file's path.
func ownProject(t *testing.T, source farmcaller.DependencySource, dir, feed, framework, version, properties, settings string) (farmcaller.DependencySource, string) {
	t.Helper()
	project := filepath.Join(dir, "App", "App.csproj")
	mustDo(t, os.MkdirAll(filepath.Dir(project), 0o755))
	mustDo(t, os.WriteFile(filepath.Join(dir, "nuget.config"),
		[]byte(`<configuration><packageSources><clear /><add key="feed" value="`+feed+`" /></packageSources>`+settings+`</configuration>`), 0o644))
	mustDo(t, os.WriteFile(project, []byte(`<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup><TargetFramework>`+framework+`</TargetFramework><UseAppHost>false</UseAppHost>`+properties+`</PropertyGroup>
  <ItemGroup><PackageReference Include="Fixture.Always" Version="`+version+`" /></ItemGroup>
</Project>
`), 0o644))
	source.Dir, source.Commands = dir, nil
	return source, project
}

// checkVersionOnlyAFeedTellsStaysHere checks that the restored project of source is refused to a farm.
// The project takes a version of the package id that only its feed tells.
func checkVersionOnlyAFeedTellsStaysHere(ctx context.Context, t *testing.T, source farmcaller.DependencySource, project, id string) {
	t.Helper()
	mustDo(t, source.RestoreProjects(ctx, []string{project}))
	if _, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, source.Dir, nil, source.Toolchain, nil); !errors.Is(err, farmcaller.ErrOnlyHere) {
		t.Errorf("WorktreeDependencies() of a version of %s only the feed tells: %v; want ErrOnlyHere", id, err)
	}
	cause := farmcaller.LocalCause(source.Languages, source.Language, source.Dir, nil, source.Toolchain)
	for _, want := range []string{id, "set RestorePackagesWithLockFile to true"} {
		if !strings.Contains(cause, want) {
			t.Errorf("LocalCause() of a version of %s only the feed tells = %q; want it to hold %q", id, cause, want)
		}
	}
}

// checkQuotedSolutionNameIsRestored checks the packages of a command on a solution whose name holds a space.
// source is a worktree of the one project project, which takes Fixture.Always 1.0.0.
func checkQuotedSolutionNameIsRestored(ctx context.Context, t *testing.T, source farmcaller.DependencySource, project string) {
	t.Helper()
	relative, err := filepath.Rel(source.Dir, project)
	mustDo(t, err)
	mustDo(t, os.WriteFile(filepath.Join(source.Dir, "Env App.slnx"),
		[]byte(`<Solution><Project Path="`+filepath.ToSlash(relative)+`" /></Solution>`), 0o644))
	// No machine can restore this project, and the solution does not hold it.
	outside := filepath.Join(source.Dir, "Outside", "Outside.csproj")
	mustDo(t, os.MkdirAll(filepath.Dir(outside), 0o755))
	mustDo(t, os.WriteFile(outside, []byte(`<Project Sdk="Microsoft.NET.Sdk"><Import Project="absent.targets" /></Project>`), 0o644))
	source.Commands = []farmcaller.RunCommand{{Dir: source.Dir, Words: strings.Fields(`dotnet test "Env App.slnx" -c Release`)}}
	want := []farmwire.Dependency{{Name: "Fixture.Always", Version: "1.0.0"}}
	if got, err := source.ConfiguredDependencies(ctx); err != nil || !slices.Equal(got, want) {
		t.Errorf("ConfiguredDependencies() of a solution with a space in its name = %+v, %v; want %+v", got, err, want)
	}
}

// checkFallbackFolderIsRead checks that a package only a fallback folder of the project holds is named and sent.
func checkFallbackFolderIsRead(ctx context.Context, t *testing.T, source farmcaller.DependencySource, project string) {
	t.Helper()
	mustDo(t, source.RestoreProjects(ctx, []string{project}))
	want := []farmwire.Dependency{{Name: "Fixture.Always", Version: "1.0.0"}}
	got, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, source.Dir, nil, source.Toolchain, nil)
	mustDo(t, err)
	if !slices.Equal(got, want) {
		t.Errorf("WorktreeDependencies() of a package in a fallback folder = %+v; want Fixture.Always", got)
	}
	if archive, err := source.Archive(ctx, want); err != nil || archive.Size() == 0 {
		t.Errorf("Archive() of a package in a fallback folder = %+v, %v; want it sent", archive, err)
	}
}

// checkPackagesDecidedOutsideTheProjectAreNamed checks the packages of a worktree of two projects below work.
// A central file gives their versions, and a property of the run's command adds one of the packages.
// The projects target framework.
func checkPackagesDecidedOutsideTheProjectAreNamed(ctx context.Context, t *testing.T, source farmcaller.DependencySource, work, framework string) {
	t.Helper()
	root, feed := filepath.Join(work, "central"), filepath.Join(work, "central-feed")
	writeNuGetPackage(t, feed, "Fixture.Always", "1.0.0")
	writeNuGetPackage(t, feed, "Fixture.Always", "2.0.0")
	writeNuGetPackage(t, feed, "Fixture.Extra", "1.0.0")
	write := func(name, content string) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(name))
		mustDo(t, os.MkdirAll(filepath.Dir(file), 0o755))
		mustDo(t, os.WriteFile(file, []byte(content), 0o644))
	}
	central := func(version string) string {
		return `<Project><PropertyGroup><ManagePackageVersionsCentrally>true</ManagePackageVersionsCentrally></PropertyGroup><ItemGroup>
  <PackageVersion Include="Fixture.Always" Version="` + version + `" /><PackageVersion Include="Fixture.Extra" Version="1.0.0" />
</ItemGroup></Project>`
	}
	projectOf := func(items string) string {
		return `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>` + framework + `</TargetFramework><UseAppHost>false</UseAppHost></PropertyGroup>
<ItemGroup><PackageReference Include="Fixture.Always" />` + items + `</ItemGroup></Project>`
	}
	write("nuget.config", `<configuration><packageSources><clear /><add key="feed" value="`+feed+`" /></packageSources></configuration>`)
	write("Directory.Packages.props", central("1.0.0"))
	write("ALib/ALib.csproj", projectOf(""))
	write("App/App.csproj", projectOf(`<ProjectReference Include="..\ALib\ALib.csproj" />`+
		`<PackageReference Include="Fixture.Extra" Condition="'$(RunSlowTests)' == 'true' And '$(Kinds)' == 'a;b'" />`))
	source.Dir = root
	source.Commands = []farmcaller.RunCommand{{Dir: root,
		Words: strings.Fields(`dotnet test App/App.csproj "-p:Note=a b;RunSlowTests=true" '-p:Kinds="a;b"' 2>&1`)}}
	projects := []string{filepath.Join(root, "ALib", "ALib.csproj"), filepath.Join(root, "App", "App.csproj")}
	mustDo(t, source.RestoreProjects(ctx, projects))

	// The second edit changes no version, so its restore leaves the results untouched.
	for range 2 {
		write("Directory.Packages.props", central("2.0.0"))
		_, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, root, source.Commands, source.Toolchain, nil)
		var unrestored *farmcaller.UnrestoredError
		if !errors.As(err, &unrestored) || !slices.Equal(unrestored.Projects, projects) {
			t.Fatalf("WorktreeDependencies() after an edit of the central versions: %v; want an UnrestoredError of both projects", err)
		}
		mustDo(t, source.RestoreProjects(ctx, unrestored.Projects))
		always := farmwire.Dependency{Name: "Fixture.Always", Version: "2.0.0"}
		got, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, root, source.Commands, source.Toolchain, nil)
		if err != nil || !slices.Equal(got, []farmwire.Dependency{always}) {
			t.Errorf("WorktreeDependencies() after the restore = %+v, %v; want Fixture.Always 2.0.0 alone", got, err)
		}
	}

	want := []farmwire.Dependency{{Name: "Fixture.Always", Version: "2.0.0"}, {Name: "Fixture.Extra", Version: "1.0.0"}}
	if got, err := source.ConfiguredDependencies(ctx); err != nil || !slices.Equal(got, want) {
		t.Errorf("ConfiguredDependencies() under a property = %+v, %v; want %+v", got, err, want)
	}
}

// checkLockFileHoldsWithItsResultElsewhere checks a locked project whose restore writes its result away from it.
// The project's version stands in a property, so only the restore tells that the lock file fits.
// It also imports a file only MSBuild can tell, which at last names a package to download.
func checkLockFileHoldsWithItsResultElsewhere(ctx context.Context, t *testing.T, source farmcaller.DependencySource, project string) {
	t.Helper()
	imported := filepath.Join(source.Dir, "hidden.props")
	mustDo(t, os.WriteFile(imported, []byte(`<Project />`), 0o644))
	mustDo(t, os.WriteFile(filepath.Join(source.Dir, "Directory.Build.props"), []byte(`<Project>
  <PropertyGroup><UseArtifactsOutput>true</UseArtifactsOutput><HiddenDir>$(MSBuildThisFileDirectory)</HiddenDir></PropertyGroup>
  <Import Project="$(HiddenDir)hidden.props" />
</Project>`), 0o644))
	source.Restored = &farmcaller.RestoreRecord{}
	mustDo(t, source.RestoreProjects(ctx, []string{project}))
	edited := time.Now()
	mustDo(t, os.Chtimes(project, edited, edited))
	_, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, source.Dir, nil, source.Toolchain, source.Restored)
	var unrestored *farmcaller.UnrestoredError
	if !errors.As(err, &unrestored) {
		t.Errorf("WorktreeDependencies() of a project edited since its restore: %v; want an UnrestoredError", err)
	}
	mustDo(t, source.RestoreProjects(ctx, []string{project}))
	want := []farmwire.Dependency{{Name: "Fixture.Always", Version: "1.0.0"}}
	got, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, source.Dir, nil, source.Toolchain, source.Restored)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("WorktreeDependencies() of a lock file a restore found right = %+v, %v; want %+v", got, err, want)
	}

	mustDo(t, os.WriteFile(imported,
		[]byte(`<Project><ItemGroup><PackageDownload Include="Fixture.Always" Version="[1.0.0]" /></ItemGroup></Project>`), 0o644))
	source.Restored = &farmcaller.RestoreRecord{}
	if err := source.RestoreProjects(ctx, []string{project}); !errors.Is(err, farmcaller.ErrOnlyHere) {
		t.Errorf("RestoreProjects() of a download only a hidden import names, with the result elsewhere: %v; want ErrOnlyHere", err)
	}
}

// writeTargetingPacks writes into feed each targeting pack that project asks for to target framework.
func writeTargetingPacks(ctx context.Context, t *testing.T, source farmcaller.DependencySource, project, feed, framework string) []farmwire.Dependency {
	t.Helper()
	cmd := exec.CommandContext(ctx, source.Program, "msbuild", project, "-getItem:KnownFrameworkReference")
	cmd.Dir, cmd.Env = source.Dir, source.Env
	printed, err := cmd.Output()
	mustDo(t, err)
	var evaluated struct {
		Items struct {
			KnownFrameworkReference []struct {
				Identity             string
				TargetFramework      string
				TargetingPackName    string
				TargetingPackVersion string
			}
		}
	}
	mustDo(t, json.Unmarshal(printed, &evaluated))
	var packs []farmwire.Dependency
	for _, reference := range evaluated.Items.KnownFrameworkReference {
		if reference.TargetFramework != framework || reference.Identity != "Microsoft.NETCore.App" && reference.Identity != "Microsoft.AspNetCore.App" {
			continue
		}
		writeNuGetPackage(t, feed, reference.TargetingPackName, reference.TargetingPackVersion)
		packs = append(packs, farmwire.Dependency{Name: reference.TargetingPackName, Version: reference.TargetingPackVersion})
	}
	if len(packs) != 2 {
		t.Fatalf("the SDK names the targeting packs %+v for %s; want two", packs, framework)
	}
	return packs
}

// checkPackagesNoLockFileNamesAreRestored checks that a locked project is restored before its packages are named.
// unlocked are those of its packages that no lock file names.
func checkPackagesNoLockFileNamesAreRestored(ctx context.Context, t *testing.T, source farmcaller.DependencySource, project string, unlocked []farmwire.Dependency) {
	t.Helper()
	mustDo(t, source.RestoreProjects(ctx, []string{project}))
	mustDo(t, os.RemoveAll(filepath.Join(filepath.Dir(project), "obj")))

	_, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, source.Dir, nil, source.Toolchain, nil)
	var unrestored *farmcaller.UnrestoredError
	if !errors.As(err, &unrestored) {
		t.Errorf("WorktreeDependencies() of a lock file without %+v: %v; want an UnrestoredError", unlocked, err)
	}

	mustDo(t, source.RestoreProjects(ctx, []string{project}))
	got, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, source.Dir, nil, source.Toolchain, nil)
	mustDo(t, err)
	for _, pkg := range unlocked {
		if !slices.Contains(got, pkg) {
			t.Errorf("WorktreeDependencies() after the restore = %+v; want it to name %+v", got, pkg)
		}
	}
}

func TestARealRestoreNamesAndFetchesWhatARunsCommandsNeed(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	work := t.TempDir()
	root, feed, packages := filepath.Join(work, "tree"), filepath.Join(work, "feed"), filepath.Join(work, "packages")
	writeNuGetPackage(t, feed, "Fixture.Always", "1.0.0")
	writeNuGetPackage(t, feed, "Fixture.Release", "1.0.0")
	printed, err := exec.CommandContext(ctx, dotnet, "--version").Output()
	mustDo(t, err)
	version := strings.TrimSpace(string(printed))
	major, _, _ := strings.Cut(version, ".")
	project, lock := filepath.Join(root, "App", "App.csproj"), filepath.Join(root, "App", "App.lock.json")
	for file, content := range map[string]string{
		filepath.Join(root, "nuget.config"): `<configuration><packageSources><clear /><add key="feed" value="` + feed + `" /></packageSources></configuration>`,
		project: `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net` + major + `.0</TargetFramework>
    <RestorePackagesWithLockFile>true</RestorePackagesWithLockFile>
    <NuGetLockFilePath>App.lock.json</NuGetLockFilePath>
    <UseAppHost>false</UseAppHost>
  </PropertyGroup>
  <ItemGroup>
    <PackageReference Include="Fixture.Always" Version="1.0.0" />
    <PackageReference Include="Fixture.Release" Version="1.0.0" Condition="'$(Configuration)' == 'Release'" />
  </ItemGroup>
</Project>
`,
	} {
		mustDo(t, os.MkdirAll(filepath.Dir(file), 0o755))
		mustDo(t, os.WriteFile(file, []byte(content), 0o644))
	}
	source := farmcaller.DependencySource{
		Language: "dotnet", Languages: netkit.ShippedFarmLanguages(), Program: dotnet, Dir: root,
		Commands: []farmcaller.RunCommand{{Dir: root, Words: strings.Fields("dotnet test App/App.csproj -c Release")}},
		Env: append(os.Environ(), "NUGET_PACKAGES="+packages, "RestorePackagesPath=", "DOTNET_CLI_HOME="+filepath.Join(work, "home"),
			"DOTNET_CLI_TELEMETRY_OPTOUT=1", "DOTNET_NOLOGO=1", "DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true", "MSBUILDDISABLENODEREUSE=1"),
		Toolchain: func() (farmwire.Toolchain, error) {
			return farmwire.Toolchain{Language: "dotnet", Version: version}, nil
		},
	}
	always := farmwire.Dependency{Name: "Fixture.Always", Version: "1.0.0"}
	release := farmwire.Dependency{Name: "Fixture.Release", Version: "1.0.0"}
	named := func() []farmwire.Dependency {
		t.Helper()
		found, err := farmcaller.WorktreeDependencies(source.Languages, source.Language, root, source.Commands, source.Toolchain, nil)
		mustDo(t, err)
		return found
	}

	mustDo(t, source.RestoreProjects(ctx, []string{project}))
	if got := named(); !slices.Equal(got, []farmwire.Dependency{always}) {
		t.Fatalf("WorktreeDependencies() after a restore = %+v; want Fixture.Always alone", got)
	}
	locked, err := os.ReadFile(lock)
	mustDo(t, err)

	configured, err := source.ConfiguredDependencies(ctx)
	mustDo(t, err)

	if !slices.Equal(configured, []farmwire.Dependency{always, release}) {
		t.Errorf("ConfiguredDependencies() = %+v; want Fixture.Always and Fixture.Release", configured)
	}
	if after, err := os.ReadFile(lock); err != nil || !bytes.Equal(after, locked) {
		t.Errorf("the lock file after ConfiguredDependencies() = %q, %v; want it unchanged, %q", after, err, locked)
	}
	if got := named(); !slices.Equal(got, []farmwire.Dependency{always}) {
		t.Errorf("WorktreeDependencies() after ConfiguredDependencies() = %+v; want Fixture.Always alone", got)
	}

	// A lock file made with a build configuration may stand beside the result of a plain restore, as after a checkout.
	restore := func(options ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, dotnet, append([]string{"restore", project}, options...)...)
		cmd.Dir, cmd.Env = root, source.Env
		if printed, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("dotnet restore %q: %v\n%s", options, err, printed)
		}
	}
	restore("-p:Configuration=Release")
	releaseLocked, err := os.ReadFile(lock)
	mustDo(t, err)
	restore()
	mustDo(t, os.WriteFile(lock, releaseLocked, 0o644))
	_, err = source.ConfiguredDependencies(ctx)
	mustDo(t, err)
	if after, err := os.ReadFile(lock); err != nil || !bytes.Equal(after, releaseLocked) {
		t.Errorf("the Release lock file after ConfiguredDependencies() = %q, %v; want it unchanged, %q", after, err, releaseLocked)
	}
	mustDo(t, os.WriteFile(lock, locked, 0o644))

	missing := []farmwire.Dependency{always, release}
	mustDo(t, os.RemoveAll(packages))
	if archive, err := source.Archive(ctx, missing); err != nil || archive.Size() == 0 {
		t.Errorf("Archive() of packages this machine lacks and its feed holds = %+v, %v; want them fetched", archive, err)
	}
	unnamed := []farmwire.Dependency{{Name: "Fixture.Gone", Version: "1.0.0"}}
	if _, err := source.Archive(ctx, unnamed); !errors.Is(err, farmcaller.ErrOnlyHere) || !strings.Contains(err.Error(), "Fixture.Gone@1.0.0") {
		t.Errorf("Archive() of a package a restore does not fetch: %v; want ErrOnlyHere naming it", err)
	}
	mustDo(t, os.RemoveAll(packages))
	mustDo(t, os.Remove(filepath.Join(feed, "Fixture.Always.1.0.0.nupkg")))
	if _, err := source.Archive(ctx, missing); !errors.Is(err, farmcaller.ErrPackagesLacking) || !strings.Contains(err.Error(), "NU1101") {
		t.Errorf("Archive() of a package no feed holds: %v; want ErrPackagesLacking with the restore's NU1101", err)
	}
	if after, err := os.ReadFile(lock); err != nil || !bytes.Equal(after, locked) {
		t.Errorf("the lock file after a failed restore = %q, %v; want it unchanged, %q", after, err, locked)
	}

	// A lock file the restore rewrites is written back when the restore then fails.
	stale := []byte(`{"version":1,"dependencies":{}}`)
	mustDo(t, os.WriteFile(lock, stale, 0o644))
	if err := source.RestoreProjects(ctx, []string{project}); err == nil {
		t.Errorf("RestoreProjects() of an out-of-date lock file with a package no feed holds passed; want it to fail")
	}
	if after, err := os.ReadFile(lock); err != nil || !bytes.Equal(after, stale) {
		t.Errorf("the out-of-date lock file after a failed restore = %q, %v; want it unchanged, %q", after, err, stale)
	}

	// The obj directory alone names this lock file, so without it no reader knows the file for one.
	obj, unknown := filepath.Join(root, "App", "obj"), []byte("{}")
	for _, held := range [][]byte{nil, unknown} {
		mustDo(t, os.RemoveAll(obj))
		mustDo(t, os.RemoveAll(lock))
		if held != nil {
			mustDo(t, os.WriteFile(lock, held, 0o644))
		}
		if err := source.RestoreProjects(ctx, []string{project}); err == nil {
			t.Errorf("RestoreProjects() of a package no feed holds passed; want it to fail")
		}
		if _, err := os.Stat(lock); (err == nil) != (held != nil) {
			t.Errorf("the lock file after a failed restore: %v; want it there only when it was before, as %q", err, held)
		}
	}

	writeNuGetPackage(t, feed, "Fixture.Always", "1.0.0")
	own := "net" + major + ".0"
	floating, floatingProject := ownProject(t, source, filepath.Join(work, "floating"), feed, own, "1.0.*", "", "")
	checkVersionOnlyAFeedTellsStaysHere(ctx, t, floating, floatingProject, "Fixture.Always")

	// This feed holds no Fixture.Child 1.0.0, which its Fixture.Always asks for, so NuGet takes 1.0.1.
	raisedFeed := filepath.Join(work, "raised-feed")
	writeNuGetPackage(t, raisedFeed, "Fixture.Always", "1.0.0", farmwire.Dependency{Name: "Fixture.Child", Version: "1.0.0"})
	writeNuGetPackage(t, raisedFeed, "Fixture.Child", "1.0.1")
	raised, raisedProject := ownProject(t, source, filepath.Join(work, "raised"), raisedFeed, own, "1.0.0", "", "")
	raised.Env = append(slices.Clone(source.Env), "NUGET_PACKAGES="+filepath.Join(work, "raised-packages"))
	checkVersionOnlyAFeedTellsStaysHere(ctx, t, raised, raisedProject, "Fixture.Child")

	spaced, spacedProject := ownProject(t, source, filepath.Join(work, "spaced"), feed, own, "1.0.0", "", "")
	checkQuotedSolutionNameIsRestored(ctx, t, spaced, spacedProject)

	fallback := filepath.Join(work, "fallback-folder")
	filling, fillingProject := ownProject(t, source, filepath.Join(work, "filling"), feed, own, "1.0.0", "", "")
	filling.Env = append(slices.Clone(source.Env), "NUGET_PACKAGES="+fallback)
	mustDo(t, filling.RestoreProjects(ctx, []string{fillingProject}))
	reading, readingProject := ownProject(t, source, filepath.Join(work, "fallback"), feed, own, "1.0.0", "",
		`<fallbackPackageFolders><add key="fallback" value="`+fallback+`" /></fallbackPackageFolders>`)
	reading.Env = append(slices.Clone(source.Env), "NUGET_PACKAGES="+filepath.Join(work, "fallback-packages"))
	checkFallbackFolderIsRead(ctx, t, reading, readingProject)

	checkPackagesDecidedOutsideTheProjectAreNamed(ctx, t, source, work, own)
	artifacts, artifactsProject := ownProject(t, source, filepath.Join(work, "artifacts"), feed, own, "$(AlwaysVersion)",
		"<AlwaysVersion>1.0.0</AlwaysVersion><RestorePackagesWithLockFile>true</RestorePackagesWithLockFile>", "")
	checkLockFileHoldsWithItsResultElsewhere(ctx, t, artifacts, artifactsProject)

	const withLockFile = "<RestorePackagesWithLockFile>true</RestorePackagesWithLockFile>"
	words := []farmwire.Dependency{{Name: "Fixture.Words", Version: "1.0.0"}, {Name: "Fixture.Words", Version: "2.0.0"}}
	for _, pkg := range words {
		writeNuGetPackage(t, feed, pkg.Name, pkg.Version)
	}
	downloading, downloadingProject := ownProject(t, source, filepath.Join(work, "downloading"), feed, own, "1.0.0", withLockFile, "")
	mustDo(t, os.WriteFile(filepath.Join(downloading.Dir, "Directory.Build.props"),
		[]byte(`<Project><ItemGroup><PackageDownload Include="Fixture.Words" Version="[1.0.0];[2.0.0]" /></ItemGroup></Project>`), 0o644))
	checkPackagesNoLockFileNamesAreRestored(ctx, t, downloading, downloadingProject, words)

	number, err := strconv.Atoi(major)
	mustDo(t, err)
	older := "net" + strconv.Itoa(number-2) + ".0"
	foreign, foreignProject := ownProject(t, source, filepath.Join(work, "foreign"), feed, older, "1.0.0", withLockFile, "")
	packs := writeTargetingPacks(ctx, t, foreign, foreignProject, feed, older)
	checkPackagesNoLockFileNamesAreRestored(ctx, t, foreign, foreignProject, packs)
}
