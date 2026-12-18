// csharpfixtures_integration_test.go compiles every C# fixture under a `testdata/` directory with `dotnet build`.
// Quarry's tree-sitter parse accepts invalid C#, so it cannot prove a fixture is valid.

package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// csharpFixtureSkipDirs are directories the fixture scan never enters: version control and lym state hold no fixture.
var csharpFixtureSkipDirs = map[string]bool{
	".git":     true,
	"_lym":     true,
	".lym":     true,
	"_mill":    true,
	".scratch": true,
	".wiki":    true,
	"_raddle":  true,
}

// csharpFixtureProject is the throwaway class library one fixture directory compiles in.
// Its compile items are the directory's `.cs` files by absolute path, so the build writes nothing into the repository.
const csharpFixtureProject = `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>%s</TargetFramework>
    <OutputType>Library</OutputType>
    <EnableDefaultCompileItems>false</EnableDefaultCompileItems>
  </PropertyGroup>
  <ItemGroup>
    <Compile Include="%s" />
  </ItemGroup>
</Project>
`

// TestCSharpFixtures_CompileWithDotnet builds each `testdata/` directory of `.cs` files as one C# project.
// It fails on a compiler error.
// It skips when `dotnet` is not on PATH, so a machine without .NET stays green, and fails when `dotnet` runs and errors.
// Only the upkeep gate key runs it.
//
//lym:watch *.cs
//lym:guard
//lym:only upkeep
func TestCSharpFixtures_CompileWithDotnet(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}

	fixtureDirs := csharpFixtureDirs(t, scankit.Root(t))
	scankit.RequireFloor(t, len(fixtureDirs), 1, "C# fixture compile")
	targetFramework := dotnetTargetFramework(t, dotnet)

	for _, dir := range slices.Sorted(maps.Keys(fixtureDirs)) {
		t.Run(dir, func(t *testing.T) {
			t.Parallel()
			project := filepath.Join(t.TempDir(), "Fixtures.csproj")
			include := strings.Join(fixtureDirs[dir], ";")
			if err := os.WriteFile(project, fmt.Appendf(nil, csharpFixtureProject, targetFramework, include), 0o644); err != nil {
				t.Fatalf("write %s: %v", project, err)
			}
			output, err := runDotnet(dotnet, filepath.Dir(project), "build", project, "--disable-build-servers", "-maxcpucount:1", "-nologo", "-v:q")
			if err != nil {
				t.Errorf("dotnet build of the C# fixtures in %s failed: %v\n%s", dir, err, output)
			}
		})
	}
}

// csharpFixtureDirs returns the absolute paths of the `.cs` files under a `testdata/` directory of root.
// It keys each list by the slash-separated directory relative to root.
func csharpFixtureDirs(t *testing.T, root string) map[string][]string {
	t.Helper()
	dirs := map[string][]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if csharpFixtureSkipDirs[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(path) != ".cs" {
			return nil
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if slices.Contains(strings.Split(rel, "/"), "testdata") {
			dirs[rel] = append(dirs[rel], path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("scan %s for C# fixtures: %v", root, err)
	}
	return dirs
}

// dotnetTargetFramework returns the target framework moniker for the major version of the installed .NET SDK.
// For SDK major version 10 it returns `net10.0`.
// It fails the test when `dotnet --version` fails: a skip covers only a missing program, which the caller checks for.
func dotnetTargetFramework(t *testing.T, dotnet string) string {
	t.Helper()
	output, err := runDotnet(dotnet, t.TempDir(), "--version")
	if err != nil {
		t.Fatalf("dotnet --version failed, so no .NET SDK runs: %v\n%s", err, output)
	}
	version := strings.TrimSpace(string(output))
	major, _, found := strings.Cut(version, ".")
	if !found || major == "" {
		t.Fatalf("dotnet --version printed %q; want a dotted SDK version", version)
	}
	return "net" + major + ".0"
}

// runDotnet runs dotnet with args in dir, with telemetry, the banner and the first-run setup off.
// It turns off the background workload update check too, whose switch the SDK ignores unless it is `true`.
// The SDK's csc runtimeconfig asks for the server garbage collector.
// The memory of every process the test starts counts toward the test binary's limit.
// DOTNET_gcServer=0 therefore runs each .NET one under the leaner workstation collector.
// It returns the combined output.
func runDotnet(dotnet, dir string, args ...string) ([]byte, error) {
	cmd := execkit.Command(dotnet, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"DOTNET_CLI_TELEMETRY_OPTOUT=1",
		"DOTNET_NOLOGO=1",
		"DOTNET_SKIP_FIRST_TIME_EXPERIENCE=1",
		"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true",
		"DOTNET_gcServer=0",
	)
	logger.Info("cmd/lym test: spawning dotnet for the C# fixture compile", "args", args, "dir", dir)
	output, err := cmd.CombinedOutput()
	logger.Info("cmd/lym test: dotnet for the C# fixture compile exited", "err", err)
	return output, err
}
