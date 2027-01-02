// guardscan.go finds the `//lym:guard` tests of a module that a run leaves out.
// It drops the watched ones a change leaves alone.
// It also finds the tests that replay a recording and joins the `//lym:seam` tests a change concerns;
// both run as guards too.

package gatecli

import (
	"cmp"
	"context"
	"errors"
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
// A change to what the code sends that program leaves the recording stale.
// Only a replay shows it.
var recordingKits = []string{"internal/testkit/tmuxrec", "internal/testkit/ghrec"}

// recordingTests returns, per module-relative package directory, the tests of packages that replay a recording.
// packages are module-relative package arguments of the module at moduleDir.
// A test replays a recording when it is in a guard tier and either its file imports a recording kit,
// or it calls a function of the directory's test files that reaches a recording kit.
// Each directory's tests are sorted by name.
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
				if tier > impactset.GuardTierCap {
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

// parseTestFiles returns the parsed `_test.go` files directly in dir.
// What cannot be read or parsed is left out.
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

// guardScanDir returns the module directory the guard scan lists, relative to the worktree root unless absolute:
// the scope's own guard directory, else the -C directory of explicit targets, else the directory of tier 0.
// The lowest tier of the language that takes Go's extras stands in for a tier 0 of another one.
func guardScanDir(cfg gateslot.Config, request testRequest, sc scope) (string, error) {
	switch {
	case sc.guardDir != "":
		return sc.guardDir, nil
	case request.dir != "":
		return request.dir, nil
	}
	moduleTier, err := hubModuleTier(cfg.ExtrasView())
	return moduleTier.Dir, err
}

// scanGuards fills sc.guards with the guard tests the scope's listed runs leave out, grouped by their file's tier.
// Those are the guard tests outside every package in which a listed run runs tests of their tier.
// It scans the module at sc.guardDir.
// For a whole scope and for an explicit-targets scope, every guard test counts as left out,
// since neither holds a package of that module.
// A guard test of a tier outside sc.guardTiers is dropped, when the scope names those tiers.
// The tests of sc.recordings join them.
// So do the `//lym:seam` tests over a struct of a package with a Go file in sc.changed or sc.seamChanged.
// A scope that names its guard tiers takes no seam test.
// A watched guard test is one that a `//lym:watch` marker covers.
// When a narrower scope read its changes, it drops each watched guard test those changes leave alone.
// A whole scope keeps them all, bar those sc.unwatched names, which no scope keeps.
// ctx bounds the listing of the module's packages.
func scanGuards(ctx context.Context, sc scope, root string) (scope, error) {
	moduleDir := resolveRunDir(root, sc.guardDir)
	all, err := impactset.ModuleGuardTests(ctx, moduleDir)
	if err != nil {
		return scope{}, errors.New(guardScanRefusal(moduleDir, err))
	}
	changed := moduleRelative(root, sc.guardDir, sc.changed)
	// A plan may leave the seam test of a card's struct to a later card, so a single card's gate does not run it.
	if sc.guardTiers == nil {
		touched := slices.Concat(sc.changed, sc.seamChanged)
		if all, err = impactset.WithSeamGuards(moduleDir, all, touched); err != nil {
			return scope{}, errors.New(guardScanRefusal(moduleDir, err))
		}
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
	dropUnconcernedWatched(leftOut, watched, changed, sc.changesRead && !sc.whole)
	for dir, tests := range leftOut {
		names := sc.unwatched[path.Join(moduleKey(root, sc.guardDir), dir)]
		leftOut[dir] = slices.DeleteFunc(tests, func(test gatecore.GuardTest) bool { return slices.Contains(names, test.Name) })
	}
	sc.guards = gatecore.GuardsByTier(leftOut)
	return sc, nil
}

// dropUnconcernedWatched removes from guards, per package directory, each watched test that changes leave alone.
// changes are slash-separated and relative to the module the guards were scanned in.
// A guard test that no watch marker covers stays.
// Nothing is dropped when the changes were not read.
func dropUnconcernedWatched(guards map[string][]gatecore.GuardTest, watched map[string][]impactset.WatchedTest, changes []string, changesRead bool) {
	if !changesRead {
		return
	}
	for dir, names := range impactset.UnwatchedTests(watched, changes) {
		guards[dir] = slices.DeleteFunc(guards[dir], func(test gatecore.GuardTest) bool { return slices.Contains(names, test.Name) })
	}
}
