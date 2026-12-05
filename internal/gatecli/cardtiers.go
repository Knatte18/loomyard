// cardtiers.go picks the tiers a --card scope's files bring into a call beyond its listed tiers.
// One kind is the tiers whose build tag adds a file to a scope package, which the vet step compiles.
// The other is tier1, which runs over the scope packages that hold tier1 tests where the change edits a test file.

package gatecli

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
)

// tagTiers returns the tiers cfg declares, ascending, whose build tag `tierN` alone adds a `.go` file to a package.
// A file counts only if a build without tags leaves it out,
// and the match uses the host's GOOS and GOARCH.
// Package directories resolve against root.
// A directory or file that cannot be read or matched is left out, since the listed tiers' own compiles report it.
func tagTiers(cfg gateslot.Config, root string, modules []moduleTargets) []int {
	var dirs []string
	for _, module := range modules {
		for _, target := range module.targets {
			dirs = append(dirs, filepath.Join(root, filepath.FromSlash(module.dir), filepath.FromSlash(target)))
		}
	}
	var numbers []int
	for key := range cfg.Tiers {
		number, err := strconv.Atoi(strings.TrimPrefix(key, "tier"))
		if err != nil {
			continue
		}
		tagged := build.Default
		tagged.BuildTags = []string{tierName(number)}
		if slices.ContainsFunc(dirs, func(dir string) bool { return tagAddsFile(tagged, dir) }) {
			numbers = append(numbers, number)
		}
	}
	slices.Sort(numbers)
	return numbers
}

// tagAddsFile reports whether dir directly holds a `.go` file that matches the build tags of tagged.
// Only a file that a build without tags leaves out counts.
func tagAddsFile(tagged build.Context, dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	plain := build.Default
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		withTag, err := tagged.MatchFile(dir, name)
		if err != nil || !withTag {
			continue
		}
		if withoutTag, err := plain.MatchFile(dir, name); err == nil && !withoutTag {
			return true
		}
	}
	return false
}

// scopePackage is one package of a narrower scope: the index of its module and its module-relative target.
type scopePackage struct {
	module int
	target string
}

// editedTier is the integration tier that a --card scope runs over the packages where the change edits a test file.
const editedTier = 1

// withEditedTiers returns the --card scope sc with a share for tier1 over the packages that hold tier1 tests.
// Only a package where the change edits a test file counts.
// So a card that edits a package's tests, support files included, runs the package's tier1 tests.
// A test of theirs it breaks then fails there.
// Tier1 must be declared, not manual, and neither listed by request nor covered by a listed tier.
// Its run must narrow to packages: its command takes targets, it sets no `carry: false`, the call has no --no-carry,
// and its command holds {args} when the call has words after `--`.
// Its share is those packages in scope order, with the watch skip of sc.
// A line on request.stderr names tier1 and its packages.
// sc is returned as it is when its changes were not read.
func withEditedTiers(cfg gateslot.Config, request testRequest, root string, sc scope) scope {
	if !sc.changesRead {
		return sc
	}
	listed := runTiers(cfg, keptTiers(cfg, request))
	tier, declared := cfg.Tiers[tierName(editedTier)]
	eligible := declared && !slices.Contains(listed, editedTier) && !tier.Manual && !tier.NoCarry && !request.noCarry &&
		gateslot.HoldsTargets(tier.Command) && (len(request.args) == 0 || strings.Contains(tier.Command, "{args}"))
	if !eligible {
		return sc
	}

	packages := map[string]scopePackage{}
	for i, module := range sc.modules {
		for _, target := range module.targets {
			packages[path.Join(module.dir, strings.TrimPrefix(target, "./"))] = scopePackage{module: i, target: target}
		}
	}
	edited := map[scopePackage]bool{}
	visited := map[scopePackage]bool{}
	for _, changed := range sc.changed {
		pkg, inScope := packages[path.Dir(changed)]
		if !inScope || visited[pkg] || !strings.HasSuffix(changed, "_test.go") {
			continue
		}
		visited[pkg] = true
		if slices.Contains(packageTestTiers(filepath.Join(root, filepath.FromSlash(path.Dir(changed)))), editedTier) {
			edited[pkg] = true
		}
	}
	if len(edited) == 0 {
		return sc
	}

	share := tierScope{skip: sc.skip}
	var dirs []string
	for i, module := range sc.modules {
		var targets []string
		for _, target := range module.targets {
			if edited[scopePackage{module: i, target: target}] {
				targets = append(targets, target)
				dirs = append(dirs, path.Join(module.dir, strings.TrimPrefix(target, "./")))
			}
		}
		if len(targets) > 0 {
			share.modules = append(share.modules, moduleTargets{dir: module.dir, targets: targets})
		}
	}
	if sc.tiers == nil {
		sc.tiers = map[int]tierScope{}
	}
	sc.tiers[editedTier] = share
	sc.editedTiers = append(sc.editedTiers, editedTier)
	printLine(request.stderr, fmt.Sprintf("gate test: the change edits test files in %s, so %s runs over those packages too", renderTargetList(dirs, ", ", "packages"), tierName(editedTier)))
	return sc
}

// packageTestTiers returns the tiers, ascending, of the `_test.go` files directly in dir.
// A directory that cannot be read has none.
func packageTestTiers(dir string) []int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var tiers []int
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), "_test.go") {
			tiers = append(tiers, testFileTiers(filepath.Join(dir, entry.Name()))...)
		}
	}
	slices.Sort(tiers)
	return slices.Compact(tiers)
}

// testFileTiers returns the tiers of the test file at file, ascending.
// They are the tiers its functions name in an opening `tiergate.Require` call.
// A file with no such call has the one tier its build constraint names, 0 when it names none.
// A file that is gone or does not parse has none, since the listed tiers' compile reports it.
func testFileTiers(file string) []int {
	parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ParseComments)
	if err != nil {
		return nil
	}
	var tiers []int
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			if tier, ok := impactset.RequiredTier(parsed, fn); ok {
				tiers = append(tiers, tier)
			}
		}
	}
	if len(tiers) == 0 {
		return []int{impactset.FileTier(parsed)}
	}
	slices.Sort(tiers)
	return slices.Compact(tiers)
}
