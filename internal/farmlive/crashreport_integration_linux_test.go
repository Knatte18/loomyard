// crashreport_integration_linux_test.go drives the built farm server's commands mode over a .NET run that crashes.

package farmlive_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

// TestRunnerCopiesTheCrashReportOfACrashedDotnetRuntime runs a C# program that fails fast in a .NET run.
// The runtime writes a crash report, and the run copies it into its output and names it in the result.
// The run builds the program offline, with the SDK's own targeting pack.
//
//lym:only upkeep
func TestRunnerCopiesTheCrashReportOfACrashedDotnetRuntime(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	dotnet, err := exec.LookPath("dotnet")
	if err != nil {
		t.Skip("dotnet is not on PATH")
	}
	probe := execkit.Command(dotnet, "--version")
	probe.Env = append(os.Environ(), "DOTNET_CLI_HOME="+t.TempDir(), "DOTNET_NOLOGO=1", "DOTNET_CLI_TELEMETRY_OPTOUT=1")
	version, err := probe.Output()
	if err != nil {
		t.Fatalf("dotnet --version: %v", err)
	}
	major, _, _ := strings.Cut(strings.TrimSpace(string(version)), ".")
	bin := lymbin.Build(t)
	runDir := newRunDirectory(t, t.TempDir(), "ab12")
	for file, content := range map[string]string{
		".gitignore":   "bin/\nobj/\nout/\n",
		"nuget.config": "<configuration><packageSources><clear /></packageSources></configuration>\n",
		"probe.csproj": `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType>` +
			`<TargetFramework>net` + major + `.0</TargetFramework><UseAppHost>false</UseAppHost>` +
			`<UseSharedCompilation>false</UseSharedCompilation></PropertyGroup></Project>` + "\n",
		"Program.cs": "System.Environment.FailFast(\"farm crash report probe\");\n",
	} {
		if err := os.WriteFile(filepath.Join(runDir, lymdirs.FarmRunTreeName, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	request := runRequestOf(runDir, "dotnet build -nologo -v q -o out && dotnet out/probe.dll")
	request.Toolchain = farmwire.Toolchain{Language: "dotnet"}

	run := completedRun(t, bin, runDir, request)

	if run.result.ExitCode != 134 || len(run.result.CrashReports) != 1 {
		t.Fatalf("run = %+v; want exit 134 and one crash report\n%s", run.result, run.output)
	}
	report := run.result.CrashReports[0]
	if !strings.HasPrefix(report, "dotnet-crash-") || !strings.HasSuffix(report, ".crashreport.json") {
		t.Errorf("crash report = %q; want dotnet-crash-<pid>.crashreport.json", report)
	}
	opening := "farm runner: the crash report " + report + " a crashed runtime of the run wrote:\n"
	closing := "farm runner: end of the crash report " + report + "\n"
	_, afterOpening, opened := strings.Cut(run.output, opening)
	text, _, closed := strings.Cut(afterOpening, closing)
	if !opened || !closed {
		t.Fatalf("output holds no %q followed by %q:\n%s", opening, closing, run.output)
	}
	// The probe's report is far below the bound on a copy, so the copy holds it whole.
	if !json.Valid([]byte(text)) {
		t.Errorf("the copied report = %q; want the report's JSON", text)
	}
}
