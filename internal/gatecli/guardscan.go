// guardscan.go finds the //lym:guard tests a call's guard step runs:
// the module it scans, the guard tests its listed runs leave out, and the watched ones its changes leave alone.
// It also finds the tests that replay a recording, which the guard step runs beside them.

package gatecli

import (
	"cmp"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
)

// recordingKits are the module-relative import paths of the kits whose tests replay a recording of an outside program.
// A change to what the code sends that program leaves the recording stale, and only a replay shows it.
var recordingKits = []string{"internal/testkit/tmuxrec", "internal/testkit/ghrec"}

// guardTierCap is the highest tier whose tests the guard step runs as guards; a higher tier's test drives a real program.
const guardTierCap = 1

// recordingTests returns, per module-relative package directory, the tests of packages that replay a recording.
// packages are module-relative package arguments of the module at moduleDir.
// A test replays one when its tier is at most guardTierCap and its file imports a recording kit,
// or it calls a helper of the directory's test files that reaches a kit.
// Each directory's tests are sorted by name.
// A directory or test file that cannot be read or parsed adds none.
func recordingTests(moduleDir string, packages []string) map[string][]gatecore.GuardTest {
	recordings := map[string][]gatecore.GuardTest{}
	for _, pkg := range packages {
		dir := path.Clean(pkg)
		files := parseTestFiles(filepath.Join(moduleDir, filepath.FromSlash(dir)))
		helpers := kitReachingHelpers(files)
		var tests []gatecore.GuardTest
		for _, parsed := range files {
			imports := len(recordingKitNames(parsed)) > 0
			replaying := map[string]bool{}
			for _, decl := range parsed.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Body != nil && (imports || callsAny(fn.Body, helpers)) {
					replaying[fn.Name.Name] = true
				}
			}
			for tier, names := range parsedTestTiers(parsed) {
				if tier > guardTierCap {
					continue
				}
				for _, name := range names {
					if replaying[name] {
						tests = append(tests, gatecore.GuardTest{Name: name, Tier: tier})
					}
				}
			}
		}
		if len(tests) > 0 {
			slices.SortFunc(tests, func(a, b gatecore.GuardTest) int { return cmp.Or(strings.Compare(a.Name, b.Name), a.Tier-b.Tier) })
			recordings[dir] = tests
		}
	}
	return recordings
}

// parseTestFiles parses the `_test.go` files directly in dir, leaving out what cannot be read or parsed.
func parseTestFiles(dir string) []*ast.File {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []*ast.File
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		if parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, entry.Name()), nil, parser.ParseComments); err == nil {
			files = append(files, parsed)
		}
	}
	return files
}

// kitReachingHelpers returns the names of the top-level non-test functions of files that reach a recording kit.
// A function reaches one when its body names a kit's package, or calls a function that reaches one.
func kitReachingHelpers(files []*ast.File) map[string]bool {
	helpers := map[string]*ast.BlockStmt{}
	reaching := map[string]bool{}
	for _, parsed := range files {
		kits := recordingKitNames(parsed)
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Body == nil || strings.HasPrefix(fn.Name.Name, "Test") {
				continue
			}
			helpers[fn.Name.Name] = fn.Body
			if selectsFrom(fn.Body, kits) {
				reaching[fn.Name.Name] = true
			}
		}
	}
	for grew := true; grew; {
		grew = false
		for name, body := range helpers {
			if !reaching[name] && callsAny(body, reaching) {
				reaching[name], grew = true, true
			}
		}
	}
	return reaching
}

// recordingKitNames returns the names under which the parsed file imports recording kits.
func recordingKitNames(parsed *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, spec := range parsed.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if !slices.ContainsFunc(recordingKits, func(kit string) bool { return imported == kit || strings.HasSuffix(imported, "/"+kit) }) {
			continue
		}
		name := path.Base(imported)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		names[name] = true
	}
	return names
}

// selectsFrom reports whether body selects a member of one of the packages named.
func selectsFrom(body *ast.BlockStmt, packages map[string]bool) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok {
			if operand, ok := selector.X.(*ast.Ident); ok && packages[operand.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

// callsAny reports whether body calls one of the functions named by their plain name.
func callsAny(body *ast.BlockStmt, functions map[string]bool) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if callee, ok := call.Fun.(*ast.Ident); ok && functions[callee.Name] {
				found = true
			}
		}
		return !found
	})
	return found
}

// guardScanDir returns the directory of the module the guard scan lists, relative to the worktree root unless absolute:
// the scope's own guard directory, else the -C directory of explicit targets, else tier0's dir.
func guardScanDir(cfg gateslot.Config, request testRequest, sc scope) (string, error) {
	switch {
	case sc.guardDir != "":
		return sc.guardDir, nil
	case request.dir != "":
		return request.dir, nil
	}
	tier0, err := cfg.Tier(0)
	if err != nil {
		return "", fmt.Errorf("gate test: %w", err)
	}
	return tier0.Dir, nil
}

// scanGuards fills sc.guards with the guard tests the scope's listed runs leave out, grouped by their file's tier.
// Those are the guard tests outside every package in which a listed run runs tests of their tier.
// It scans the module at sc.guardDir.
// A whole scope and an explicit-targets scope hold no package of that module, so every guard test counts as left out.
// A guard test of a tier outside sc.guardTiers is dropped, when the scope names those tiers.
// The tests of sc.recordings join them.
// It scans the guard packages for `//lym:watch` markers too.
// When a narrower scope read its changes, it drops each watched guard test those changes leave alone.
// A whole scope keeps them all, since it runs whole for want of knowing what the change reaches.
// A scan error is returned as the refusal.
func scanGuards(sc scope, root string) (scope, error) {
	moduleDir := resolveRunDir(root, sc.guardDir)
	all, err := impactset.ModuleGuardTests(moduleDir)
	if err != nil {
		return scope{}, errors.New(guardScanRefusal(moduleDir, err))
	}
	leftOut := gatecore.GuardsLeftOut(sc.guardTiers, sc.listedPackages, coreGuards(all))
	for dir, tests := range sc.recordings {
		for _, test := range tests {
			if !slices.Contains(leftOut[dir], test) {
				leftOut[dir] = append(leftOut[dir], test)
			}
		}
	}
	watched, err := impactset.FindWatchedTests(moduleDir, slices.Sorted(maps.Keys(leftOut)))
	if err != nil {
		return scope{}, errors.New(guardScanRefusal(moduleDir, err))
	}
	dropUnconcernedWatched(leftOut, watched, moduleRelative(root, sc.guardDir, sc.changed), sc.changesRead && !sc.whole)
	sc.guards = gatecore.GuardsByTier(leftOut)
	return sc, nil
}

// dropUnconcernedWatched removes from guards, per package directory, each watched test that changes leave alone.
// changes are slash-separated and relative to the module the guards were scanned in.
// A guard test that no watch marker covers stays, and nothing is dropped when the changes were not read.
func dropUnconcernedWatched(guards map[string][]gatecore.GuardTest, watched map[string][]impactset.WatchedTest, changes []string, changesRead bool) {
	if !changesRead {
		return
	}
	for dir, names := range impactset.UnwatchedTests(watched, changes) {
		guards[dir] = slices.DeleteFunc(guards[dir], func(test gatecore.GuardTest) bool { return slices.Contains(names, test.Name) })
	}
}
