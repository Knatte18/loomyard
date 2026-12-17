// networkmodule_test.go holds the nested network module's go.mod to the bounds the root go.mod sets.
// The bounds cover its path, requirements, versions and go line.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
