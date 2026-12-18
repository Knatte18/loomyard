// networkmodule_test.go holds the nested network module apart from the CLI and its two layers apart from each other.
// It holds the module's go.mod to the path, requirements, versions and go line the root go.mod allows,
// and its imports to the direction the layers take.

package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/mod/modfile"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The requirements the network module never takes: each links a tree-sitter grammar.
const (
	quarryModulePath = "github.com/Knatte18/quarry"
	treeSitterPrefix = "github.com/tree-sitter/"
)

// networkModuleFailures returns one failure line per break of the network module's bounds, each naming its fix.
// lym is the root go.mod and module is the network module's.
func networkModuleFailures(lym, module *modfile.File) []string {
	var failures []string
	lymPath := lym.Module.Mod.Path
	withinLym := func(path string) bool {
		return path == lymPath || strings.HasPrefix(path, lymPath+"/")
	}

	switch path := module.Module.Mod.Path; {
	case withinLym(path):
		failures = append(failures, fmt.Sprintf("the module's path %s is %s or lies under it; name the module %s", path, lymPath, scankit.NetworkModulePath))
	case path != scankit.NetworkModulePath:
		failures = append(failures, fmt.Sprintf("the module's path is %s; name the module %s", path, scankit.NetworkModulePath))
	}

	versions := map[string]string{}
	for _, require := range lym.Require {
		versions[require.Mod.Path] = require.Mod.Version
	}
	for _, require := range module.Require {
		path, version := require.Mod.Path, require.Mod.Version
		lymVersion, required := versions[path]
		switch {
		case withinLym(path):
			failures = append(failures, fmt.Sprintf("the module requires %s, a part of %s; drop the import and the requirement", path, lymPath))
		case path == quarryModulePath || strings.HasPrefix(path, treeSitterPrefix):
			failures = append(failures, fmt.Sprintf("the module requires %s, which links tree-sitter; drop the import and the requirement", path))
		case !required:
			failures = append(failures, fmt.Sprintf("the module requires %s, which %s does not; drop the import and the requirement, or require it in the root go.mod at the same version", path, lymPath))
		case version != lymVersion:
			failures = append(failures, fmt.Sprintf("the module requires %s at %s and %s requires %s; run `go get %s@%s` in %s", path, version, lymPath, lymVersion, path, lymVersion, scankit.NetworkModuleDir))
		}
	}

	if moduleGo, lymGo := goLine(module), goLine(lym); moduleGo != lymGo {
		failures = append(failures, fmt.Sprintf("the module's go line is %q and %s's is %q; set `go %s` in %s/go.mod", moduleGo, lymPath, lymGo, lymGo, scankit.NetworkModuleDir))
	}

	if versions[scankit.NetworkModulePath] != "v0.0.0" {
		failures = append(failures, fmt.Sprintf("the root go.mod does not require %s at v0.0.0; add `require %s v0.0.0`", scankit.NetworkModulePath, scankit.NetworkModulePath))
	}
	target := "./" + scankit.NetworkModuleDir
	if !slices.ContainsFunc(lym.Replace, func(r *modfile.Replace) bool {
		return r.Old.Path == scankit.NetworkModulePath && r.New.Path == target
	}) {
		failures = append(failures, fmt.Sprintf("the root go.mod does not replace %s with %s; add `replace %s => %s`", scankit.NetworkModulePath, target, scankit.NetworkModulePath, target))
	}
	return failures
}

// goLine returns the version of the file's go line, or "" when it has none.
func goLine(file *modfile.File) string {
	if file.Go == nil {
		return ""
	}
	return file.Go.Version
}

// lymImportPath is the root module's path, which no file of the network module imports from.
const lymImportPath = "github.com/Knatte18/loomyard"

// The layer of each package directory of the network module, relative to the module.
// A farm-layer package builds on the network layer, and no network-layer package builds on a farm-layer one.
var (
	networkLayerPackages = []string{
		"farmlisten", "farmwire", "lymrelease", "netdirs", "netlog", "peerengine", "peerservice", "spawn", "sshdest", "tailnet",
	}
	farmLayerPackages = []string{"farmcaller", "farmcore", "farmjob", "farmlang", "farmserve"}
)

// networkLayerFailures returns one failure line per break of the module's layering by one file, each naming its fix.
// rel is the file's slash-separated path from the repository root, and imports are the paths it imports.
// A test file is held to the ban on the root module alone.
func networkLayerFailures(rel string, imports []string) []string {
	var failures []string
	dir := strings.TrimPrefix(path.Dir(rel), scankit.NetworkModuleDir+"/")
	top, _, _ := strings.Cut(dir, "/")
	// Test support and the module's internal packages belong to neither layer by name.
	placed := top == "testkit" || top == "internal" ||
		slices.Contains(networkLayerPackages, dir) || slices.Contains(farmLayerPackages, dir)
	if !placed {
		failures = append(failures, fmt.Sprintf("%s/%s is in neither layer; add it to networkLayerPackages or farmLayerPackages",
			scankit.NetworkModuleDir, dir))
	}
	belowFarm := !strings.HasSuffix(rel, "_test.go") &&
		(top == "internal" || slices.Contains(networkLayerPackages, dir))
	for _, imported := range imports {
		if imported == lymImportPath || strings.HasPrefix(imported, lymImportPath+"/") {
			failures = append(failures, fmt.Sprintf("%s imports %s; hand the fact in or move the code", rel, imported))
		}
		if inModule, ok := strings.CutPrefix(imported, scankit.NetworkModulePath+"/"); ok && belowFarm &&
			slices.Contains(farmLayerPackages, inModule) {
			failures = append(failures, fmt.Sprintf("%s imports %s of the farm layer; move the code to the farm layer", rel, imported))
		}
	}
	return failures
}

// staleLayerFailures returns one failure line per listed package directory that holds no Go file.
// holdsGo names the directories of the module that hold one.
func staleLayerFailures(holdsGo map[string]bool) []string {
	var failures []string
	for _, dir := range slices.Concat(networkLayerPackages, farmLayerPackages) {
		if !holdsGo[dir] {
			failures = append(failures, fmt.Sprintf("%s/%s holds no Go file; drop the stale entry", scankit.NetworkModuleDir, dir))
		}
	}
	return failures
}

// TestNetworkModule_ImportsKeepTheModuleAndItsLayersApart holds the module's imports to its bounds and layering.
// It also proves from literals which breaks are found.
//
//lym:guard
func TestNetworkModule_ImportsKeepTheModuleAndItsLayersApart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("Breaks", func(t *testing.T) {
		t.Parallel()
		const (
			lymPackage  = lymImportPath + "/internal/lock"
			farmPackage = scankit.NetworkModulePath + "/farmserve"
		)
		tests := []struct {
			name, rel, imported string
			want                []string
		}{
			{"RootModule", "lymnet/farmserve/a_test.go", lymImportPath, []string{
				"lymnet/farmserve/a_test.go imports github.com/Knatte18/loomyard; hand the fact in or move the code",
			}},
			{"UnderTheRootModule", "lymnet/testkit/netkit/a.go", lymPackage, []string{
				"lymnet/testkit/netkit/a.go imports github.com/Knatte18/loomyard/internal/lock; hand the fact in or move the code",
			}},
			{"NetworkImportsFarm", "lymnet/farmlisten/a.go", farmPackage, []string{
				"lymnet/farmlisten/a.go imports github.com/Knatte18/lymnet/farmserve of the farm layer; move the code to the farm layer",
			}},
			{"InternalImportsFarm", "lymnet/internal/records/a.go", farmPackage, []string{
				"lymnet/internal/records/a.go imports github.com/Knatte18/lymnet/farmserve of the farm layer; move the code to the farm layer",
			}},
			{"Unplaced", "lymnet/newpkg/a.go", "os", []string{
				"lymnet/newpkg is in neither layer; add it to networkLayerPackages or farmLayerPackages",
			}},
			{"NetworkTestImportsFarm", "lymnet/farmlisten/a_test.go", farmPackage, nil},
			{"FarmImportsFarm", "lymnet/farmcaller/a.go", farmPackage, nil},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := networkLayerFailures(tt.rel, []string{tt.imported}); !slices.Equal(got, tt.want) {
					t.Errorf("networkLayerFailures(%q, %q) = %q; want %q", tt.rel, tt.imported, got, tt.want)
				}
			})
		}

		holdsGo := map[string]bool{}
		for _, dir := range slices.Concat(networkLayerPackages, farmLayerPackages) {
			holdsGo[dir] = dir != "spawn"
		}
		want := []string{"lymnet/spawn holds no Go file; drop the stale entry"}
		if got := staleLayerFailures(holdsGo); !slices.Equal(got, want) {
			t.Errorf("staleLayerFailures() = %q; want %q", got, want)
		}
	})

	t.Run("Tree", func(t *testing.T) {
		t.Parallel()
		var failures []string
		holdsGo := map[string]bool{}
		options := scankit.Options{Roots: []string{scankit.NetworkModuleDir}, Filter: scankit.All}
		scanned := scankit.Walk(t, options, func(f *scankit.File) {
			holdsGo[strings.TrimPrefix(path.Dir(f.Rel), scankit.NetworkModuleDir+"/")] = true
			var imports []string
			for _, spec := range f.AST(t, scankit.SharedMode).Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					t.Fatalf("unquote the import %s of %s: %v", spec.Path.Value, f.Rel, err)
				}
				imports = append(imports, imported)
			}
			failures = append(failures, networkLayerFailures(f.Rel, imports)...)
		})
		scankit.RequireFloor(t, scanned, 20, "network module layer guard")
		failures = append(failures, staleLayerFailures(holdsGo)...)
		// Every file of an unplaced directory reports the same line.
		slices.Sort(failures)
		if failures = slices.Compact(failures); len(failures) > 0 {
			t.Errorf("the network module's imports break its layering:\n%s", strings.Join(failures, "\n"))
		}
	})
}

// TestNetworkModule_GoModKeepsItsBounds holds the two go.mod files to the network module's bounds.
//
//lym:guard
//lym:watch go.mod lymnet/go.mod
func TestNetworkModule_GoModKeepsItsBounds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	parse := func(t *testing.T, name string, data []byte) *modfile.File {
		t.Helper()
		file, err := modfile.Parse(name, data, nil)
		if err != nil {
			t.Fatal(err)
		}
		return file
	}

	t.Run("RepositoryFiles", func(t *testing.T) {
		t.Parallel()
		read := func(rel string) *modfile.File {
			data, err := os.ReadFile(filepath.Join(scankit.Root(t), filepath.FromSlash(rel)))
			if err != nil {
				t.Fatal(err)
			}
			return parse(t, rel, data)
		}
		if failures := networkModuleFailures(read("go.mod"), read(scankit.NetworkModuleDir+"/go.mod")); len(failures) > 0 {
			t.Errorf("the network module breaks its bounds:\n%s", strings.Join(failures, "\n"))
		}
	})

	const (
		lymHead    = "module github.com/Knatte18/loomyard\n\ngo 1.26\n\n"
		lymRequire = "require (\n\tgithub.com/Knatte18/lymnet v0.0.0\n\tgithub.com/Knatte18/loomyard2 v1.0.0\n\tgithub.com/Knatte18/quarry v0.8.0\n\tgithub.com/tree-sitter/go-tree-sitter v0.25.0\n\tgolang.org/x/sys v0.45.0\n)\n\n"
		lymReplace = "replace github.com/Knatte18/lymnet => ./lymnet\n"
		lymMod     = lymHead + lymRequire + lymReplace
		moduleHead = "module github.com/Knatte18/lymnet\n\ngo 1.26\n\n"
	)
	tests := []struct {
		name        string
		lym, module string
		want        []string
	}{
		{"Clean", lymMod, moduleHead + "require (\n\tgithub.com/Knatte18/loomyard2 v1.0.0\n\tgolang.org/x/sys v0.45.0 // indirect\n)\n", nil},
		{"PathIsTheRoots", lymMod, "module github.com/Knatte18/loomyard\n\ngo 1.26\n", []string{
			"the module's path github.com/Knatte18/loomyard is github.com/Knatte18/loomyard or lies under it; name the module github.com/Knatte18/lymnet",
		}},
		{"PathUnderTheRoots", lymMod, "module github.com/Knatte18/loomyard/lymnet\n\ngo 1.26\n", []string{
			"the module's path github.com/Knatte18/loomyard/lymnet is github.com/Knatte18/loomyard or lies under it; name the module github.com/Knatte18/lymnet",
		}},
		{"RequiresTheRoot", lymMod, moduleHead + "require github.com/Knatte18/loomyard v0.0.0\n", []string{
			"the module requires github.com/Knatte18/loomyard, a part of github.com/Knatte18/loomyard; drop the import and the requirement",
		}},
		{"RequiresUnderTheRoot", lymMod, moduleHead + "require github.com/Knatte18/loomyard/sub v0.0.0\n", []string{
			"the module requires github.com/Knatte18/loomyard/sub, a part of github.com/Knatte18/loomyard; drop the import and the requirement",
		}},
		{"OtherIndirectVersion", lymMod, moduleHead + "require golang.org/x/sys v0.44.0 // indirect\n", []string{
			"the module requires golang.org/x/sys at v0.44.0 and github.com/Knatte18/loomyard requires v0.45.0; run `go get golang.org/x/sys@v0.45.0` in lymnet",
		}},
		{"UnknownToTheRoot", lymMod, moduleHead + "require example.com/other v1.0.0\n", []string{
			"the module requires example.com/other, which github.com/Knatte18/loomyard does not; drop the import and the requirement, or require it in the root go.mod at the same version",
		}},
		{"Quarry", lymMod, moduleHead + "require github.com/Knatte18/quarry v0.8.0\n", []string{
			"the module requires github.com/Knatte18/quarry, which links tree-sitter; drop the import and the requirement",
		}},
		{"TreeSitter", lymMod, moduleHead + "require github.com/tree-sitter/go-tree-sitter v0.25.0\n", []string{
			"the module requires github.com/tree-sitter/go-tree-sitter, which links tree-sitter; drop the import and the requirement",
		}},
		{"GoLine", lymMod, "module github.com/Knatte18/lymnet\n\ngo 1.25\n", []string{
			"the module's go line is \"1.25\" and github.com/Knatte18/loomyard's is \"1.26\"; set `go 1.26` in lymnet/go.mod",
		}},
		{"RootRequiresAnotherVersion", lymHead + "require github.com/Knatte18/lymnet v0.1.0\n\n" + lymReplace, moduleHead, []string{
			"the root go.mod does not require github.com/Knatte18/lymnet at v0.0.0; add `require github.com/Knatte18/lymnet v0.0.0`",
		}},
		{"RootReplacesElsewhere", lymHead + lymRequire + "replace github.com/Knatte18/lymnet => ../lymnet\n", moduleHead, []string{
			"the root go.mod does not replace github.com/Knatte18/lymnet with ./lymnet; add `replace github.com/Knatte18/lymnet => ./lymnet`",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := networkModuleFailures(parse(t, "go.mod", []byte(tt.lym)), parse(t, "lymnet/go.mod", []byte(tt.module)))
			if !slices.Equal(got, tt.want) {
				t.Errorf("networkModuleFailures() = %q; want %q", got, tt.want)
			}
		})
	}
}
