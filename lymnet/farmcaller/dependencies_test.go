// dependencies_test.go covers reading the dependencies a worktree names, per language.

package farmcaller_test

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// uvLockNaming returns the text of a uv.lock whose project needs version 1.0 of the package name.
// The package's one wheel fits every CPython and architecture.
func uvLockNaming(name string) string {
	return "version = 1\n\n" +
		"[[package]]\nname = \"app\"\nversion = \"0.1.0\"\nsource = { virtual = \".\" }\ndependencies = [{ name = \"" + name + "\" }]\n\n" +
		"[[package]]\nname = \"" + name + "\"\nversion = \"1.0\"\nsource = { registry = \"https://pypi.example/simple\" }\n" +
		"wheels = [{ url = \"https://files.example/" + name + "-1.0-py3-none-any.whl\", hash = \"sha256:" + lockChecksum + "\" }]\n"
}

// npmLockNaming returns the text of a package-lock.json that installs version 1.0.0 of the package name.
// Its integrity is a SHA-512 of zero bytes alone.
func npmLockNaming(name string) string {
	return `{"lockfileVersion":3,"packages":{"":{},"node_modules/` + name + `":{"version":"1.0.0",` +
		`"resolved":"https://registry.example/` + name + `-1.0.0.tgz","integrity":"sha512-` + base64.StdEncoding.EncodeToString(make([]byte, 64)) + `"}}}`
}

// nuspecOn returns the text of a NuGet package's manifest whose dependencies element holds the elements dependencies.
func nuspecOn(dependencies string) string {
	return "\ufeff" + `<?xml version="1.0" encoding="utf-8"?>
<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd"><metadata><dependencies>` +
		dependencies + `</dependencies></metadata></package>`
}

func TestWorktreeDependencies(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	goSum := "a.com/x v1.0.0 h1:zip\n" +
		"a.com/x v1.0.0/go.mod h1:mod\n" +
		"b.com/y v2.0.0/go.mod h1:mod\n" +
		"c.com/z v3.0.0/go.mod h1:mod\n" +
		"c.com/z v3.0.0 h1:zip\n" +
		"not a go.sum line\n"
	rootLock := `{"version":1,"dependencies":{"net8.0":{
		"Newtonsoft.Json":{"type":"Direct","resolved":"13.0.3"},
		"System.Memory":{"type":"Transitive","resolved":"4.5.5"},
		"App.Lib":{"type":"Project"}}}}`
	otherLock := `{"version":1,"dependencies":{"net8.0":{
		"newtonsoft.json":{"type":"Direct","resolved":"13.0.3"},
		"Serilog":{"type":"Direct","resolved":"2.0.0"}}}}`
	binLock := `{"version":1,"dependencies":{"net8.0":{"Ignored.Pkg":{"type":"Direct","resolved":"1.0.0"}}}}`
	assets := `{
		"libraries":{"Serilog/3.1.1":{"type":"package"},"App.Lib/1.0.0":{"type":"project"},"Other.Lib/1.0.0":{"type":"project"}},
		"targets":{"net8.0":{
			"Serilog/3.1.1":{"type":"package","dependencies":{
				"System.Memory":"4.5.5",
				"Eclipsed.Dep":"1.2.0",
				"Bounded.Dep":"[2.0.0, 3.0.0)",
				"Pinned.Dep":"[4.0.0]",
				"Exclusive.Dep":"(1.0.0, )",
				"Floating.Dep":"1.*"}},
			"App.Lib/1.0.0":{"type":"project","dependencies":{"Project.Dep":"[5.0.0, )","Other.Lib":"1.0.0"}},
			"Other.Lib/1.0.0":{"type":"project"}},
		"net9.0":{"Serilog/3.1.1":{"type":"package","dependencies":{"Other.Lib":"0.9.0"}}}},
		"project":{"frameworks":{"net8.0":{"downloadDependencies":[
			{"name":"Microsoft.NETCore.App.Ref","version":"[8.0.0, 8.0.0]"},
			{"name":"Exact.Pack","version":"[6.0.36,6.0.36]"},
			{"name":"Range.Pack","version":"[1.0, 2.0)"},
			{"name":"Differing.Pack","version":"[1.0, 2.0]"},
			{"name":"Bare.Pack","version":"6.0.36"},
			{"name":"NoComma.Pack","version":"[6.0.36]"},
			{"name":"NoBounds.Pack","version":"[, ]"}]}}}}`
	uvLock, err := os.ReadFile(recordedLock)
	mustDo(t, err)
	// The entry is transitive, so the lock file fits a project that references no package.
	lockOf := func(name string) string {
		return `{"version":1,"dependencies":{"net8.0":{"` + name + `":{"type":"Transitive","resolved":"1.0.0"}}}}`
	}
	// floatingAssets is a restore result that took Floating.Pkg, for a project that names lockFile, or none when empty.
	floatingAssets := func(lockFile string) string {
		return `{"libraries":{"Floating.Pkg/2.9.3":{"type":"package"}},"targets":{"net8.0":{}},
			"project":{"restore":{"packagesPath":"{root}/cache/","restoreLockProperties":{"nuGetLockFilePath":"` + lockFile + `"}},
			"frameworks":{"net8.0":{"dependencies":{"Floating.Pkg":{"target":"Package","version":"[2.9.*, )"}}}}}}`
	}
	// The solution reaches Tests and, through it, Lib.
	// Outside was never restored, and Old holds a restore result that names a package.
	withOutsiders := func(files map[string]string) map[string]string {
		for name, content := range map[string]string{
			"src/Tests/packages.lock.json": lockOf("Tests.Pkg"),
			"Lib/Lib.csproj":               "<Project />",
			"Lib/packages.lock.json":       lockOf("Lib.Pkg"),
			"Outside/Outside.csproj":       "<Project />",
			"Old/Old.csproj":               "<Project />",
			"Old/obj/project.assets.json":  `{"libraries":{"Old.Pkg/1.0.0":{"type":"package"}}}`,
		} {
			files[name] = content
		}
		return files
	}
	testsProject := `<Project><ItemGroup><ProjectReference Include="..\..\Lib\Lib.csproj" /></ItemGroup></Project>`
	// The reference to Lib stands in a shared build file that the nearer one imports.
	outerProps := `<Project><ItemGroup><ProjectReference Include="$(MSBuildThisFileDirectory)..\Lib\Lib.csproj" /></ItemGroup></Project>`
	innerProps := `<Project><Import Project="$([MSBuild]::GetPathOfFileAbove('Directory.Build.props', '$(MSBuildThisFileDirectory)../'))" /></Project>`
	reachedPackages := []farmwire.Dependency{{Name: "Lib.Pkg", Version: "1.0.0"}, {Name: "Tests.Pkg", Version: "1.0.0"}}
	tests := []struct {
		name     string
		language farmwire.Language
		// files are the worktree's files, in which {root} stands for its path.
		// A name that ends with " (edited)" is a file written after the last restore.
		files map[string]string
		want  []farmwire.Dependency
		// wantErr is what the error holds;
		// empty means the read succeeds.
		wantErr string
		// toolchainVersion is the version of the run's toolchain this machine reads;
		// empty names no version.
		toolchainVersion string
		// command is the run's one command, opened by `<folder>$ ` when it runs below the worktree's root;
		// empty names none.
		command string
	}{
		{"GoNamesEachModuleVersionOnceInTheFilesOrder", farmwire.LanguageGo, map[string]string{"go.sum": goSum}, []farmwire.Dependency{
			{Name: "a.com/x", Version: "v1.0.0"},
			{Name: "b.com/y", Version: "v2.0.0", MetadataOnly: true},
			{Name: "c.com/z", Version: "v3.0.0"},
		}, "", "", ""},
		{"GoNamesTheVersionsOfSiblingModulesWithNoModuleAtTheRoot", farmwire.LanguageGo, map[string]string{
			"services/api/go.mod":     "module example.com/api\n",
			"services/api/go.sum":     "api.com/a v1.0.0 h1:zip\n",
			"snake/game/go.mod":       "module example.com/game\n",
			"snake/game/go.sum":       "game.com/g v2.0.0 h1:zip\n",
			"snake/testdata/x/go.mod": "module example.com/fixture\n",
			"snake/testdata/x/go.sum": "fixture.com/f v1.0.0 h1:zip\n",
		}, []farmwire.Dependency{
			{Name: "api.com/a", Version: "v1.0.0"},
			{Name: "game.com/g", Version: "v2.0.0"},
		}, "", "", ""},
		{"GoNamesTheVersionsOfAReplacedNestedModuleToo", farmwire.LanguageGo, map[string]string{
			"go.mod": "module app\n\nrequire example.com/net v0.0.0\n\nreplace example.com/net => ./net\n",
			"go.sum": "a.com/x v1.0.0 h1:zip\n" +
				"both.com/b v1.0.0 h1:zip\n" +
				"m.com/m v1.0.0/go.mod h1:mod\n",
			"net/go.mod": "module example.com/net\n",
			"net/go.sum": "both.com/b v1.0.0 h1:zip\n" +
				"n.com/n v1.0.0 h1:zip\n" +
				"m.com/m v1.0.0 h1:zip\n",
		}, []farmwire.Dependency{
			{Name: "a.com/x", Version: "v1.0.0"},
			{Name: "both.com/b", Version: "v1.0.0"},
			{Name: "m.com/m", Version: "v1.0.0"},
			{Name: "n.com/n", Version: "v1.0.0"},
		}, "", "", ""},
		{"GoWithNoGoSumNamesNone", farmwire.LanguageGo, map[string]string{"main.go": "package main"}, nil, "", "", ""},
		{"DotnetReadsLockAndAssetsFilesAndSkipsBinAndTestdata", farmwire.Language("dotnet"), map[string]string{
			"packages.lock.json":              rootLock,
			"src/Other/packages.lock.json":    otherLock,
			"bin/packages.lock.json":          binLock,
			"testdata/packages.lock.json":     "not json",
			"src/App/obj/project.assets.json": assets,
			"src/App/bin/packages.lock.json":  binLock,
			"src/App/project.assets.json":     `{"libraries":{"Outside.Obj/1.0.0":{"type":"package"}}}`,
		}, []farmwire.Dependency{
			{Name: "Bounded.Dep", Version: "2.0.0"},
			{Name: "Eclipsed.Dep", Version: "1.2.0"},
			{Name: "Exact.Pack", Version: "6.0.36"},
			{Name: "Microsoft.NETCore.App.Ref", Version: "8.0.0"},
			{Name: "Newtonsoft.Json", Version: "13.0.3"},
			{Name: "Other.Lib", Version: "0.9.0"},
			{Name: "Pinned.Dep", Version: "4.0.0"},
			{Name: "Project.Dep", Version: "5.0.0"},
			{Name: "Serilog", Version: "2.0.0"},
			{Name: "Serilog", Version: "3.1.1"},
			{Name: "System.Memory", Version: "4.5.5"},
		}, "", "", ""},
		{"DotnetWithNoProjectNamesNone", farmwire.Language("dotnet"), map[string]string{"README.md": "text"}, nil, "", "", ""},
		{"DotnetACommandOnASolutionNamesThePackagesOfTheProjectsItReaches", farmwire.Language("dotnet"), withOutsiders(map[string]string{
			"src/Tests.sln":                   `Project("{FAE04EC0}") = "Tests", "Tests\Tests.csproj", "{11111111}"` + "\r\nEndProject\r\n",
			"src/Tests/Tests.csproj":          "<Project />",
			"src/Tests/Directory.Build.props": innerProps,
			"src/Directory.Build.props":       outerProps,
		}), reachedPackages, "", "", `dotnet test src/Tests.sln --logger "trx;LogFileName=tests.trx"`},
		{"DotnetACommandOnAnXMLSolutionNamesThePackagesOfTheProjectsItReaches", farmwire.Language("dotnet"), withOutsiders(map[string]string{
			"src/Tests.slnx":         `<Solution><Folder Name="/t/"><Project Path="Tests/Tests.csproj" /></Folder></Solution>`,
			"src/Tests/Tests.csproj": testsProject,
		}), reachedPackages, "", "", "dotnet test src/Tests.slnx"},
		{"DotnetAReferenceOnlyMSBuildCanReadTakesEveryProject", farmwire.Language("dotnet"), withOutsiders(map[string]string{
			"src/Tests/Tests.csproj": `<Project><ItemGroup><ProjectReference Include="$(LibDir)Lib.csproj" /></ItemGroup></Project>`,
		}), nil, "Outside.csproj", "", "dotnet test src/Tests/Tests.csproj"},
		{"DotnetAToolReferenceNamesThePackagesOfTheToolsOwnRestore", farmwire.Language("dotnet"), map[string]string{
			"App.csproj": `<Project><ItemGroup><DotNetCliToolReference Include="Dotnet-Tool" Version="2.3" />` +
				`<DotNetCliToolReference Include="Dropped.Tool" Version="1.0.0" /></ItemGroup></Project>`,
			"packages.lock.json":                      lockOf("App.Pkg"),
			"obj/project.assets.json":                 `{"project":{"restore":{"packagesPath":"{root}/cache/"}}}`,
			"cache/dotnet-tool/2.3.0/.nupkg.metadata": "{}",
			"cache/.tools/dotnet-tool/2.3.0/netcoreapp2.2/project.assets.json": `{
				"libraries":{"Dotnet-Tool/2.3.0":{"type":"package"},"Tool.Dep/1.1.0":{"type":"package"}},
				"targets":{"net":{"Dotnet-Tool/2.3.0":{"type":"package","dependencies":{"Tool.Dep":"1.0.0"}}}}}`,
			"cache/tool.dep/1.0.0/tool.dep.nuspec":  nuspecOn(`<dependency id="Tool.Deep" version="1.0.0" />`),
			"cache/tool.deep/1.0.0/.nupkg.metadata": "{}",
		}, []farmwire.Dependency{
			{Name: "App.Pkg", Version: "1.0.0"},
			{Name: "Dotnet-Tool", Version: "2.3.0"},
			{Name: "Tool.Deep", Version: "1.0.0"},
			{Name: "Tool.Dep", Version: "1.0.0"},
			{Name: "Tool.Dep", Version: "1.1.0"},
		}, "", "", ""},
		// Shared 1.0.0 lost to 2.0.0, and the packages folder lacks Top, Lost.Other and Absent.
		{"DotnetALosingVersionBringsWhatItDependsOnAsFarAsThePackagesFolderHoldsIt", farmwire.Language("dotnet"), map[string]string{
			"App.csproj": "<Project />",
			"obj/project.assets.json": `{
				"libraries":{"Top/1.0.0":{"type":"package"},"Shared/2.0.0":{"type":"package"}},
				"targets":{"net8.0":{"Top/1.0.0":{"type":"package","dependencies":{"Shared":"1.0.0","Lost.Other":"1.0.0"}}}},
				"project":{"restore":{"packagesPath":"{root}/cache/"}}}`,
			"cache/shared/1.0.0/shared.nuspec": nuspecOn(`<group targetFramework="net8.0"><dependency id="Deep" version="[2.1, 3.0)" /></group>` +
				`<group targetFramework="net472"><dependency id="Absent" version="1.0.0" /></group>`),
			"cache/deep/2.1.0/.nupkg.metadata":    "{}",
			"cache/deep/2.1.0/deep.nuspec":        nuspecOn(`<dependency id="Deeper" version="1.0.0" /><dependency id="Shared" version="1.0.0" />`),
			"cache/deeper/1.0.0/.nupkg.metadata":  "{}",
			"cache/deeper/1.0.0/deeper.nuspec":    "not a manifest <",
			"cache/unasked/1.0.0/.nupkg.metadata": "{}",
		}, []farmwire.Dependency{
			{Name: "Deep", Version: "2.1.0"},
			{Name: "Deeper", Version: "1.0.0"},
			{Name: "Lost.Other", Version: "1.0.0"},
			{Name: "Shared", Version: "1.0.0"},
			{Name: "Shared", Version: "2.0.0"},
			{Name: "Top", Version: "1.0.0"},
		}, "", "", ""},
		{"DotnetAProjectWithALockFileBesideItIsNamedByIt", farmwire.Language("dotnet"), map[string]string{
			"App.csproj": "<Project />", "packages.lock.json": otherLock,
			"obj/project.assets.json": `{"targets":{"net8.0":{"Serilog/2.0.0":{"dependencies":{"Unlocked.Bound":"1.0.0"}}}},
				"project":{"restore":{"packagesPath":"{root}/cache/"}}}`,
			"cache/serilog/2.0.0/serilog.nuspec":         nuspecOn(`<dependency id="Unlocked.Bound" version="1.0.0" />`),
			"cache/unlocked.bound/1.0.0/.nupkg.metadata": "{}",
		}, []farmwire.Dependency{
			{Name: "newtonsoft.json", Version: "13.0.3"},
			{Name: "Serilog", Version: "2.0.0"},
		}, "", "", ""},
		{"DotnetAProjectNeverRestoredIsRefused", farmwire.Language("dotnet"), map[string]string{"src/App/App.csproj": "<Project />"},
			nil, "run `dotnet restore` in the worktree", "", ""},
		// The packages folder lacks Absent.Sdk, and Microsoft.NET.Sdk is the SDK's own.
		{"DotnetTheProjectSDKsAndToolsFromNuGetAreNamed", farmwire.Language("dotnet"), map[string]string{
			"src/Tests/Tests.csproj": `<Project Sdk="MSTest.Sdk/3.10.4"><Sdk Name="Element.Sdk" Version="1.0" />` +
				`<Import Project="Sdk.props" Sdk="Imported.Sdk" Version="2.0.0" /></Project>`,
			"src/Tests/packages.lock.json":      lockOf("Tests.Pkg"),
			"src/Tests/obj/project.assets.json": `{"project":{"restore":{"packagesPath":"{root}/cache/"}}}`,
			"global.json": "// The test SDKs.\n" + `{"$schema":"https://json.schemastore.org/global",` +
				`"msbuild-sdks":{"Global.Sdk":"1.2.0", /* not restored */ "Absent.Sdk":"1.0.0"}}`,
			".config/dotnet-tools.json":                `{"version":1,"isRoot":true,"tools":{"dotnet-ef":{"version":"9.0.1","commands":["dotnet-ef"]}}}`,
			"cache/mstest.sdk/3.10.4/.nupkg.metadata":  "{}",
			"cache/element.sdk/1.0.0/.nupkg.metadata":  "{}",
			"cache/imported.sdk/2.0.0/.nupkg.metadata": "{}",
			"cache/global.sdk/1.2.0/.nupkg.metadata":   "{}",
			"cache/dotnet-ef/9.0.1/.nupkg.metadata":    "{}",
		}, []farmwire.Dependency{
			{Name: "dotnet-ef", Version: "9.0.1"},
			{Name: "Element.Sdk", Version: "1.0.0"},
			{Name: "Global.Sdk", Version: "1.2.0"},
			{Name: "Imported.Sdk", Version: "2.0.0"},
			{Name: "MSTest.Sdk", Version: "3.10.4"},
			{Name: "Tests.Pkg", Version: "1.0.0"},
		}, "", "", ""},
		{"DotnetTheLockFileARestoreResultNamesHoldsForItsProject", farmwire.Language("dotnet"), map[string]string{
			"App/App.csproj":              "<Project />",
			"App/obj/project.assets.json": floatingAssets("locks/app.json"),
			"App/locks/app.json":          lockOf("App.Pkg"),
			"Lib/Lib.csproj":              "<Project />",
			"Lib/packages.Lib.lock.json":  lockOf("Lib.Pkg"),
		}, []farmwire.Dependency{
			{Name: "App.Pkg", Version: "1.0.0"},
			{Name: "Floating.Pkg", Version: "2.9.3"},
			{Name: "Lib.Pkg", Version: "1.0.0"},
		}, "", "", ""},
		{"DotnetALockFileForAnotherFrameworkThanTheSDKsNamesNoTargetingPack", farmwire.Language("dotnet"), map[string]string{
			"App.csproj": "<Project />", "packages.lock.json": lockOf("App.Pkg"),
		}, nil, "run `dotnet restore` in the worktree", "10.0.116", ""},
		{"DotnetALockFileForTheSDKsOwnFrameworkNeedsNoRestore", farmwire.Language("dotnet"), map[string]string{
			"App.csproj": "<Project />", "packages.lock.json": lockOf("App.Pkg"),
		}, []farmwire.Dependency{{Name: "App.Pkg", Version: "1.0.0"}}, "", "8.0.420", ""},
		{"DotnetARestoreOlderThanTheCentralVersionsIsRefused", farmwire.Language("dotnet"), map[string]string{
			"Directory.Packages.props (edited)": "<Project />",
			"src/App/App.csproj":                "<Project />",
			"src/App/obj/project.assets.json":   assets,
		}, nil, "run `dotnet restore` in the worktree", "", ""},
		{"DotnetARestoreOlderThanAnImportOfTheSharedBuildFileIsRefused", farmwire.Language("dotnet"), map[string]string{
			"Directory.Build.props":           `<Project><Import Project="eng\Packages.props" /></Project>`,
			"eng/Packages.props (edited)":     "<Project />",
			"src/App/App.csproj":              "<Project />",
			"src/App/obj/project.assets.json": assets,
		}, nil, "run `dotnet restore` in the worktree", "", ""},
		{"DotnetARestoreOlderThanAnOuterCentralFileIsRefused", farmwire.Language("dotnet"), map[string]string{
			"Directory.Packages.props (edited)": "<Project />",
			"src/Directory.Packages.props":      `<Project><Import Project="$([MSBuild]::GetPathOfFileAbove(Directory.Packages.props, $(MSBuildThisFileDirectory)..))" /></Project>`,
			"src/App/App.csproj":                "<Project />",
			"src/App/obj/project.assets.json":   assets,
		}, nil, "run `dotnet restore` in the worktree", "", ""},
		{"DotnetAProjectWithAnImportOnlyMSBuildCanTellIsRefused", farmwire.Language("dotnet"), map[string]string{
			"App.csproj":              `<Project><Import Project="$(EngDir)Packages.props" /></Project>`,
			"obj/project.assets.json": assets,
		}, nil, "run `dotnet restore` in the worktree", "", ""},
		{"DotnetARestoreOlderThanTheNuGetSettingsIsRefused", farmwire.Language("dotnet"), map[string]string{
			"NuGet.Config (edited)":           "<configuration />",
			"src/App/App.csproj":              "<Project />",
			"src/App/obj/project.assets.json": assets,
		}, nil, "run `dotnet restore` in the worktree", "", ""},
		// Checked out together, the project and its lock file tell nothing by their age.
		{"DotnetALockFileAtAnotherVersionThanTheCentralOneIsRefused", farmwire.Language("dotnet"), map[string]string{
			"Directory.Packages.props": `<Project><ItemGroup><PackageVersion Include="App.Pkg" Version="2.0.0" /></ItemGroup></Project>`,
			"App.csproj":               `<Project><ItemGroup><PackageReference Include="App.Pkg" /></ItemGroup></Project>`,
			"packages.lock.json":       `{"version":2,"dependencies":{"net8.0":{"App.Pkg":{"type":"Direct","requested":"[1.0.0, )","resolved":"1.0.0"}}}}`,
		}, nil, "run `dotnet restore` in the worktree", "8.0.420", ""},
		{"DotnetALockFileThatFitsTheReferencesHoldsWhateverItsAge", farmwire.Language("dotnet"), map[string]string{
			"App.csproj (edited)": `<Project><ItemGroup><PackageReference Include="app.pkg"><Version>1.0</Version></PackageReference></ItemGroup></Project>`,
			"packages.lock.json":  `{"version":1,"dependencies":{"net8.0":{"App.Pkg":{"type":"Direct","requested":"[1.0.0, )","resolved":"1.0.0"}}}}`,
		}, []farmwire.Dependency{{Name: "App.Pkg", Version: "1.0.0"}}, "", "8.0.420", ""},
		{"DotnetALockFileOfAVersionOnlyMSBuildKnowsIsRefused", farmwire.Language("dotnet"), map[string]string{
			"App.csproj":         `<Project><ItemGroup><PackageReference Include="App.Pkg" Version="$(AppVersion)" /></ItemGroup></Project>`,
			"packages.lock.json": `{"version":1,"dependencies":{"net8.0":{"App.Pkg":{"type":"Direct","requested":"[1.0.0, )","resolved":"1.0.0"}}}}`,
		}, nil, "run `dotnet restore` in the worktree", "8.0.420", ""},
		{"DotnetALockFileOfAReferenceIdInAPropertyIsRefused", farmwire.Language("dotnet"), map[string]string{
			"App.csproj":         `<Project><ItemGroup><PackageReference Include="$(PkgName)" Version="1.0.0" /></ItemGroup></Project>`,
			"packages.lock.json": `{"version":1,"dependencies":{"net8.0":{"App.Pkg":{"type":"Direct","requested":"[1.0.0, )","resolved":"1.0.0"}}}}`,
		}, nil, "run `dotnet restore` in the worktree", "8.0.420", ""},
		{"DotnetALockFileWithoutAWrittenFrameworkIsRefused", farmwire.Language("dotnet"), map[string]string{
			"App.csproj": `<Project><PropertyGroup><TargetFrameworks>net8.0;net9.0</TargetFrameworks></PropertyGroup>` +
				`<ItemGroup><PackageReference Include="App.Pkg" Version="1.0.0" /></ItemGroup></Project>`,
			"packages.lock.json": `{"version":1,"dependencies":{"net8.0":{"App.Pkg":{"type":"Direct","requested":"[1.0.0, )","resolved":"1.0.0"}}}}`,
		}, nil, "run `dotnet restore` in the worktree", "8.0.420", ""},
		{"DotnetALockFileNamingItsFrameworksOtherwiseHoldsWhateverItsAge", farmwire.Language("dotnet"), map[string]string{
			"App.csproj (edited)": `<Project><PropertyGroup><TargetFrameworks>netstandard2.0;net8.0-windows</TargetFrameworks></PropertyGroup>` +
				`<ItemGroup><PackageReference Include="App.Pkg" Version="1.0.0" /></ItemGroup></Project>`,
			"packages.lock.json": `{"version":1,"dependencies":{` +
				`".NETStandard,Version=v2.0":{"App.Pkg":{"type":"Direct","requested":"[1.0.0, )","resolved":"1.0.0"}},` +
				`"net8.0-windows7.0":{"App.Pkg":{"type":"Direct","requested":"[1.0.0, )","resolved":"1.0.0"}}}}`,
		}, []farmwire.Dependency{{Name: "App.Pkg", Version: "1.0.0"}}, "", "", ""},
		{"PythonBesideAnotherHubsLanguageNamesNone", farmwire.Language("python"), map[string]string{"uv.lock": string(uvLock)}, nil, "", "", ""},
		{"APythonHubWithNoUVLockIsRefused", farmwire.Language("python"), nil, nil, "the worktree holds no readable uv.lock", "3.12.7+uv0.13.9", ""},
		{"PythonReadsTheLockOfTheFolderTheCommandRunsIn", farmwire.Language("python"), map[string]string{
			"work/api/uv.lock": uvLockNaming("idna"),
			"work/web/uv.lock": uvLockNaming("attrs"),
		}, []farmwire.Dependency{{Name: "idna", Version: "1.0/cp312"}}, "", "3.12.7+uv0.13.9", "work/api$ pytest"},
		{"TypeScriptReadsTheLockOfTheFolderTheCommandRunsIn", farmwire.Language("typescript"), map[string]string{
			"work/api/package-lock.json": npmLockNaming("lodash"),
			"work/web/package-lock.json": npmLockNaming("react"),
		}, []farmwire.Dependency{{Name: "lodash", Version: "1.0.0/" + strings.Repeat("00", 64)}}, "", "", "work/api$ npx vitest run"},
		{"RustReadsTheNearestLockAboveTheFolderTheCommandRunsIn", farmwire.Language("rust"), map[string]string{
			"Cargo.lock":           lockPackage("anyhow", "1.0.0", sparseCratesIndex, lockChecksum),
			"work/rust/Cargo.lock": lockPackage("serde", "1.0.0", sparseCratesIndex, lockChecksum),
		}, []farmwire.Dependency{{Name: "serde", Version: "1.0.0"}}, "", "", "work/rust/crates/core$ cargo nextest run"},
		{"RustTheWorkspacesLockHoldsInAMemberWithAnOldLock", farmwire.Language("rust"), map[string]string{
			"Cargo.toml":             "[workspace]\nmembers = [\"crates/*\"]\n",
			"Cargo.lock":             lockPackage("anyhow", "1.0.0", sparseCratesIndex, lockChecksum),
			"crates/core/Cargo.toml": "[package]\nname = \"core\"\n",
			"crates/core/Cargo.lock": lockPackage("serde", "1.0.0", sparseCratesIndex, lockChecksum),
		}, []farmwire.Dependency{{Name: "anyhow", Version: "1.0.0"}}, "", "", "crates/core/tests$ cargo nextest run"},
		{"RustACrateTheWorkspaceExcludesKeepsItsOwnLock", farmwire.Language("rust"), map[string]string{
			"Cargo.toml":            "[workspace]\nmembers = [\"crates/*\"]\nexclude = [\"tools\"]\n",
			"Cargo.lock":            lockPackage("anyhow", "1.0.0", sparseCratesIndex, lockChecksum),
			"tools/make/Cargo.toml": "[package]\nname = \"make\"\n",
			"tools/make/Cargo.lock": lockPackage("serde", "1.0.0", sparseCratesIndex, lockChecksum),
		}, []farmwire.Dependency{{Name: "serde", Version: "1.0.0"}}, "", "", "tools/make$ cargo nextest run"},
		{"TypeScriptTheWorkspacesLockHoldsInAMemberWithAnOldLock", farmwire.Language("typescript"), map[string]string{
			"package.json":                       `{"workspaces":{"packages":["./packages/**"]}}`,
			"package-lock.json":                  npmLockNaming("react"),
			"packages/web/app/package.json":      "{}",
			"packages/web/app/package-lock.json": npmLockNaming("lodash"),
		}, []farmwire.Dependency{{Name: "react", Version: "1.0.0/" + strings.Repeat("00", 64)}}, "", "", "packages/web/app$ npx vitest run"},
		{"TypeScriptAPackageTheWorkspaceLeavesOutKeepsItsOwnLock", farmwire.Language("typescript"), map[string]string{
			"package.json":                   `{"workspaces":["packages/*","!packages/web"]}`,
			"package-lock.json":              npmLockNaming("react"),
			"packages/web/package.json":      "{}",
			"packages/web/package-lock.json": npmLockNaming("lodash"),
		}, []farmwire.Dependency{{Name: "lodash", Version: "1.0.0/" + strings.Repeat("00", 64)}}, "", "", "packages/web$ npx vitest run"},
		{"PythonTheWorkspacesLockHoldsInAMemberWithAnOldLock", farmwire.Language("python"), map[string]string{
			"pyproject.toml":              "[tool.uv.workspace]\nmembers = [\"packages/*\"]\n",
			"uv.lock":                     uvLockNaming("attrs"),
			"packages/api/pyproject.toml": "[project]\nname = \"api\"\n",
			"packages/api/uv.lock":        uvLockNaming("idna"),
		}, []farmwire.Dependency{{Name: "attrs", Version: "1.0/cp312"}}, "", "3.12.7+uv0.13.9", "packages/api$ pytest"},
		{"PythonAProjectTheWorkspaceExcludesKeepsItsOwnLock", farmwire.Language("python"), map[string]string{
			"pyproject.toml":                    "[tool.uv.workspace]\nmembers = [\"packages/*/api\"]\nexclude = [\"packages/g*\"]\n",
			"uv.lock":                           uvLockNaming("attrs"),
			"packages/group/api/pyproject.toml": "[project]\nname = \"api\"\n",
			"packages/group/api/uv.lock":        uvLockNaming("idna"),
		}, []farmwire.Dependency{{Name: "idna", Version: "1.0/cp312"}}, "", "3.12.7+uv0.13.9", "packages/group/api$ pytest"},
		{"TypeScriptTheOuterWorkspaceHoldsOverAMembersOwn", farmwire.Language("typescript"), map[string]string{
			"package.json":                 `{"workspaces":["packages/*"]}`,
			"package-lock.json":            npmLockNaming("react"),
			"packages/a/package.json":      `{"workspaces":["sub/*"]}`,
			"packages/a/package-lock.json": npmLockNaming("lodash"),
		}, []farmwire.Dependency{{Name: "react", Version: "1.0.0/" + strings.Repeat("00", 64)}}, "", "", "packages/a$ npx vitest run"},
		{"TypeScriptABraceGlobNamesItsMembers", farmwire.Language("typescript"), map[string]string{
			"package.json":                 `{"workspaces":["packages/{a,b}"]}`,
			"package-lock.json":            npmLockNaming("react"),
			"packages/b/package.json":      "{}",
			"packages/b/package-lock.json": npmLockNaming("lodash"),
		}, []farmwire.Dependency{{Name: "react", Version: "1.0.0/" + strings.Repeat("00", 64)}}, "", "", "packages/b$ npx vitest run"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, content := range tt.files {
				name, edited := strings.CutSuffix(name, " (edited)")
				file := filepath.Join(root, filepath.FromSlash(name))
				mustDo(t, os.MkdirAll(filepath.Dir(file), 0o755))
				content = strings.ReplaceAll(content, "{root}", filepath.ToSlash(root))
				mustDo(t, os.WriteFile(file, []byte(content), 0o644))
				// A restore is newer than the files it read.
				written := time.Unix(1_000_000_000, 0)
				if strings.Contains(name, "obj/") {
					written = written.Add(time.Hour)
				}
				if edited {
					written = written.Add(2 * time.Hour)
				}
				mustDo(t, os.Chtimes(file, written, written))
			}
			var commands []farmcaller.RunCommand
			if tt.command != "" {
				folder, words, found := strings.Cut(tt.command, "$ ")
				if !found {
					folder, words = "", tt.command
				}
				commands = []farmcaller.RunCommand{{Dir: filepath.Join(root, filepath.FromSlash(folder)), Words: strings.Fields(words)}}
			}

			// A toolchain with no version is what a language the farm runs beside the hub's own reads as.
			toolchain := func() (farmwire.Toolchain, error) {
				return farmwire.Toolchain{Language: tt.language, Version: tt.toolchainVersion}, nil
			}
			got, err := farmcaller.WorktreeDependencies(netkit.ShippedFarmLanguages(), tt.language, root, commands, toolchain, nil)

			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("WorktreeDependencies(%q) error = %v; want one holding %q", tt.language, err, tt.wantErr)
			}
			// A caller continues the advice, so nothing may follow it.
			advice := "; way forward: run `dotnet restore` in the worktree"
			var unrestored *farmcaller.UnrestoredError
			if errors.As(err, &unrestored) && !strings.HasSuffix(err.Error(), advice) {
				t.Errorf("WorktreeDependencies(%q) error = %v; want it to end with %q", tt.language, err, advice)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("WorktreeDependencies(%q) = %+v; want %+v", tt.language, got, tt.want)
			}
		})
	}
}
