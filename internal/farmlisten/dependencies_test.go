// dependencies_test.go covers reading the dependencies a worktree names, per language.

package farmlisten_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWorktreeDependencies(t *testing.T) {
	tiergate.Require(t, 0)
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
	tests := []struct {
		name     string
		language farmwire.Language
		files    map[string]string
		want     []farmwire.Dependency
		// wantErr is what the error holds; empty means the read succeeds.
		wantErr string
		// toolchainVersion is the version of the worktree's toolchain this machine reads; empty names no version.
		toolchainVersion string
	}{
		{"GoNamesEachModuleVersionOnceInTheFilesOrder", farmwire.LanguageGo, map[string]string{"go.sum": goSum}, []farmwire.Dependency{
			{Name: "a.com/x", Version: "v1.0.0"},
			{Name: "b.com/y", Version: "v2.0.0", MetadataOnly: true},
			{Name: "c.com/z", Version: "v3.0.0"},
		}, "", ""},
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
		}, "", ""},
		{"GoWithNoGoSumNamesNone", farmwire.LanguageGo, map[string]string{"main.go": "package main"}, nil, "", ""},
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
		}, "", ""},
		{"DotnetWithNoProjectNamesNone", farmwire.Language("dotnet"), map[string]string{"README.md": "text"}, nil, "", ""},
		{"DotnetAProjectWithALockFileBesideItIsNamedByIt", farmwire.Language("dotnet"), map[string]string{
			"App.csproj": "<Project />", "packages.lock.json": otherLock,
			"obj/project.assets.json": `{"targets":{"net8.0":{"Serilog/2.0.0":{"dependencies":{"Unlocked.Bound":"1.0.0"}}}}}`,
		}, []farmwire.Dependency{
			{Name: "newtonsoft.json", Version: "13.0.3"},
			{Name: "Serilog", Version: "2.0.0"},
		}, "", ""},
		{"DotnetAProjectNeverRestoredIsRefused", farmwire.Language("dotnet"), map[string]string{"src/App/App.csproj": "<Project />"},
			nil, "run `dotnet restore` in the worktree", ""},
		{"PythonBesideAnotherHubsLanguageNamesNone", farmwire.Language("python"), map[string]string{"uv.lock": string(uvLock)}, nil, "", ""},
		{"APythonHubWithNoUVLockIsRefused", farmwire.Language("python"), nil, nil, "the worktree holds no readable uv.lock", "3.12.7+uv0.13.9"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, content := range tt.files {
				file := filepath.Join(root, filepath.FromSlash(name))
				mustDo(t, os.MkdirAll(filepath.Dir(file), 0o755))
				mustDo(t, os.WriteFile(file, []byte(content), 0o644))
			}

			// A toolchain with no version is what a language the farm runs beside the hub's own reads as.
			toolchain := func() (farmwire.Toolchain, error) {
				return farmwire.Toolchain{Language: tt.language, Version: tt.toolchainVersion}, nil
			}
			got, err := farmlisten.WorktreeDependencies(langtable.Shipped(), tt.language, root, toolchain)

			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("WorktreeDependencies(%q) error = %v; want one holding %q", tt.language, err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("WorktreeDependencies(%q) = %+v; want %+v", tt.language, got, tt.want)
			}
		})
	}
}
