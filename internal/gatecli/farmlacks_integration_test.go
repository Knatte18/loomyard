// farmlacks_integration_test.go reads what real npm, cargo, uv and dotnet print when an offline install lacks a package.

package gatecli

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

// unreachableNuGetConfig is a nuget.config with one package source, on which no server listens.
// A farm reaches no feed either.
const unreachableNuGetConfig = `<?xml version="1.0" encoding="utf-8"?>
<configuration>
  <packageSources>
    <clear />
    <add key="absent" value="http://127.0.0.1:9/index.json" allowInsecureConnections="true" />
  </packageSources>
</configuration>
`

// emptyWheel returns the content of a wheel of the package name at version, which holds no module.
func emptyWheel(t *testing.T, name, version string) string {
	t.Helper()
	var packed bytes.Buffer
	writer := zip.NewWriter(&packed)
	info := name + "-" + version + ".dist-info/"
	for file, content := range map[string]string{
		"METADATA": "Metadata-Version: 2.1\nName: " + name + "\nVersion: " + version + "\n",
		"WHEEL":    "Wheel-Version: 1.0\nGenerator: test\nRoot-Is-Purelib: true\nTag: py3-none-any\n",
		"RECORD":   "",
	} {
		entry, err := writer.Create(info + file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return packed.String()
}

//lym:watch internal/gatecli/farmlacks.go internal/gatecli/farmattempt.go internal/langtable/*
//lym:watch internal/gatecli/dotnetfixture_integration_test.go internal/gatecli/restoreerror.go
func TestFarmLacksNamesWhatARealOfflineInstallMisses(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const (
		tarball    = "https://registry.example/absent/-/absent-1.0.0.tgz"
		longPython = "an-absent-package-whose-name-is-long-enough-to-wrap-the-line"
	)
	manifest := "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\n"
	lock := "version = 4\n\n[[package]]\nname = \"app\"\nversion = \"0.1.0\"\ndependencies = [\"absent\"]\n\n[[package]]\nname = \"absent\"\nversion = \"1.0.0\"\n"
	registry := "source = \"registry+https://github.com/rust-lang/crates.io-index\"\nchecksum = \"" + strings.Repeat("ab", 32) + "\"\n"
	cargoTest := []string{"cargo", "test", "--locked", "--no-run"}
	tests := []struct {
		name    string
		command []string
		files   map[string]string
		// want holds a part of each dependency named, one per line.
		want string
	}{
		{"DotnetAProjectSDKItsSourceDoesNotGive", []string{"dotnet", "restore"}, map[string]string{
			"nuget.config": unreachableNuGetConfig, "App.csproj": `<Project Sdk="Absent.Sdk/1.0.0" />`,
		}, "Unable to find package Absent.Sdk\nMSB4236: The SDK 'Absent.Sdk/1.0.0'"},
		{"DotnetAToolItsSourceDoesNotGive", []string{"dotnet", "tool", "restore"}, map[string]string{
			"nuget.config":              unreachableNuGetConfig,
			".config/dotnet-tools.json": `{"version":1,"isRoot":true,"tools":{"absent.tool":{"version":"1.0.0","commands":["absent"]}}}`,
		}, "Unable to load the service index"},
		{"NPMATarballItsCacheLacks", []string{"npm", "ci", "--ignore-scripts"}, map[string]string{
			"package.json": `{"name":"app","version":"1.0.0","dependencies":{"absent":"1.0.0"}}`,
			"package-lock.json": `{"name":"app","version":"1.0.0","lockfileVersion":3,"requires":true,"packages":{
				"":{"name":"app","version":"1.0.0","dependencies":{"absent":"1.0.0"}},
				"node_modules/absent":{"version":"1.0.0","resolved":"` + tarball + `","integrity":"sha512-` + strings.Repeat("A", 86) + `=="}}}`,
		}, tarball},
		{"CargoACrateItsSourceLacks", cargoTest, map[string]string{
			"Cargo.toml": manifest + "absent = \"1\"\n", "Cargo.lock": lock + registry, "src/lib.rs": "",
		}, "absent"},
		{"CargoAPathThatIsNotThere", cargoTest, map[string]string{
			"Cargo.toml": manifest + "absent = { path = \"../absent\" }\n", "Cargo.lock": lock, "src/lib.rs": "",
		}, "absent"},
		{"UVAPackageItsFolderLacks", []string{"uv", "pip", "install", "--target", "installed", "-r", "requirements.txt"}, map[string]string{
			"requirements.txt": "absent==1.0\n",
		}, "absent"},
		{"UVAPackageWhoseErrorWraps", []string{"uv", "pip", "install", "--target", "installed", "-r", "requirements.txt"}, map[string]string{
			"requirements.txt": longPython + "==1.0\n",
		}, longPython},
		// uv reads its wheels from the folder empty beside the project.
		{"UVAPackageItsFolderHoldsInAnotherVersion", []string{"uv", "pip", "install", "--target", "installed", "-r", "requirements.txt"}, map[string]string{
			"requirements.txt":                     "absent==2.0\n",
			"../empty/absent-1.0-py3-none-any.whl": emptyWheel(t, "absent", "1.0"),
		}, "absent==2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if _, err := exec.LookPath(tt.command[0]); err != nil {
				t.Skip(tt.command[0] + " is not on PATH")
			}
			work := t.TempDir()
			project, empty := filepath.Join(work, "project"), filepath.Join(work, "empty")
			files := map[string]string{
				"cargo-home/config.toml": "[source.crates-io]\nreplace-with = \"sent\"\n\n[source.sent]\ndirectory = \"" + empty + "\"\n",
				"empty/README":           "",
			}
			for name, content := range tt.files {
				files["project/"+name] = content
			}
			for name, content := range files {
				file := filepath.Join(work, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			cmd := execkit.CommandContext(ctx, tt.command[0], tt.command[1:]...)
			cmd.Dir = project
			cmd.Env = append(os.Environ(),
				"npm_config_cache="+filepath.Join(work, "npm-cache"), "npm_config_offline=true",
				"CARGO_HOME="+filepath.Join(work, "cargo-home"), "CARGO_NET_OFFLINE=true", "CARGO_TARGET_DIR="+filepath.Join(work, "target"),
				"UV_CACHE_DIR="+filepath.Join(work, "uv-cache"), "UV_OFFLINE=1", "UV_FIND_LINKS="+empty, "UV_PYTHON_DOWNLOADS=never",
				"DOTNET_CLI_HOME="+filepath.Join(work, "dotnet-home"), "NUGET_PACKAGES="+filepath.Join(work, "nuget"), "RestorePackagesPath=",
				"NUGET_HTTP_CACHE_PATH="+filepath.Join(work, "nuget-http"), "MSBUILDDISABLENODEREUSE=1")
			cmd.Env = append(cmd.Env, dotnetEnv()...)

			output, err := cmd.CombinedOutput()

			if err == nil {
				t.Fatalf("%s passed; want it to miss a package:\n%s", strings.Join(tt.command, " "), output)
			}
			lacks := farmLacks(tierResult{record: gateslot.RunRecord{ExitCode: 1}, log: output})
			want := strings.Split(tt.want, "\n")
			if !slices.EqualFunc(lacks, want, strings.Contains) {
				t.Errorf("farmLacks() = %q; want one naming each of %q, from the output:\n%s", lacks, want, output)
			}
			if failedOfItsOwn(farmwire.RunResult{ExitCode: 1}, output) {
				t.Errorf("failedOfItsOwn() = true; want false for a run that missed a package")
			}
		})
	}
}
