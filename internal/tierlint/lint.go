// lint.go checks one test file's source against the tier rule, and lints the test files a working tree changes.

package tierlint

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// WayForward is the fix a tier finding calls for.
const WayForward = "open each test function with tiergate.Require naming its tier, keep one tier per test file, " +
	"and drop every tier tag from the file's build constraint; " +
	"a test of the network module opens with tiercheck.Require instead"

// tierTagNames are the build tags a test file must not name in its constraint.
// `tiergate.Require`, or `tiercheck.Require` in the network module, selects the tier at run time, so no file names one.
var tierTagNames = []string{"tier0", "tier1", "tier2", "tier3"}

// retiredTierSpellings maps each old build tag, superseded by the `tierN` tags, to the tier it named.
var retiredTierSpellings = map[string]string{"integration": "tier1", "tmux": "tier2", "llm": "tier3"}

// skippedDirNames are the directory names, besides any holding `testdata`, whose files Lint does not check.
// They are the directories the whole-tree source scans never enter.
var skippedDirNames = []string{".git", lymdirs.LymDirName, lymdirs.DotLymDirName, "_mill", ".scratch", ".wiki", "_raddle"}

// holdsTestFunction reports whether the name is a `Test`, `Benchmark`, `Fuzz` or `Example` function that go test runs;
// `TestMain` is not one.
func holdsTestFunction(name string) bool {
	if name == "TestMain" {
		return false
	}
	for _, prefix := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		rest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		r, _ := utf8.DecodeRuneInString(rest)
		return rest == "" || !unicode.IsLower(r)
	}
	return false
}

// TestFunctions returns the file's top-level functions that go test runs:
// its `Test`, `Benchmark`, `Fuzz` and `Example` functions, but not `TestMain` or a method.
func TestFunctions(file *ast.File) []*ast.FuncDecl {
	var tests []*ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && holdsTestFunction(fn.Name.Name) {
			tests = append(tests, fn)
		}
	}
	return tests
}

// firstTierTerm returns the first tier tag or retired tier spelling the constraint names, left to right.
// A negated term counts too; it returns "" when the constraint names none.
// It walks the expression tree because Eval short-circuits, which would skip an operand to the right of a false term.
func firstTierTerm(expr constraint.Expr) string {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		if _, retired := retiredTierSpellings[e.Tag]; retired || slices.Contains(tierTagNames, e.Tag) {
			return e.Tag
		}
	case *constraint.NotExpr:
		return firstTierTerm(e.X)
	case *constraint.AndExpr:
		if found := firstTierTerm(e.X); found != "" {
			return found
		}
		return firstTierTerm(e.Y)
	case *constraint.OrExpr:
		if found := firstTierTerm(e.X); found != "" {
			return found
		}
		return firstTierTerm(e.Y)
	}
	return ""
}

// FileFailure returns the failure line of a test file, or "" when the file keeps the tier rule.
// rel is the file's slash-separated path and data its source.
// The line opens with rel and names the first break found and its fix.
// A file that does not parse fails with the parse error.
func FileFailure(rel string, data []byte) string {
	file, err := parser.ParseFile(token.NewFileSet(), rel, data, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return fmt.Sprintf("%s: does not parse: %v", rel, err)
	}
	if term := firstTierTerm(impactset.BuildConstraint(file)); term != "" {
		if tier, retired := retiredTierSpellings[term]; retired {
			return fmt.Sprintf("%s: its constraint names the retired tier tag `%s`; drop the term and open each test function with tiergate.Require for %s", rel, term, tier)
		}
		return fmt.Sprintf("%s: its constraint names the tier tag `%s`, which splits the package's test binary by tier; drop the term and open each test function with tiergate.Require", rel, term)
	}
	tiers := map[int]bool{}
	for _, fn := range TestFunctions(file) {
		if strings.HasPrefix(fn.Name.Name, "Example") {
			return fmt.Sprintf("%s: %s is an Example function, which cannot select its tier; write it as a Test function", rel, fn.Name.Name)
		}
		tier, ok := impactset.RequiredTier(file, fn)
		if !ok {
			return fmt.Sprintf("%s: %s does not open with tiergate.Require(t, N) naming its tier", rel, fn.Name.Name)
		}
		tiers[tier] = true
	}
	if len(tiers) > 1 {
		var named []string
		for tier := range tiers {
			named = append(named, fmt.Sprintf("tier%d", tier))
		}
		sort.Strings(named)
		return fmt.Sprintf("%s: its test functions name %s; keep one tier per file and move the others to a file of their own", rel, strings.Join(named, " and "))
	}
	return ""
}

// Lint returns the failure lines of the `_test.go` files in worktree's working tree that differ from base.
// It returns one line per file that breaks the tier rule, ordered by path.
// It reads the working tree, uncommitted edits and untracked files included,
// so a fix is checked before it is committed.
// An empty base is HEAD.
func Lint(worktree, base string) ([]string, error) {
	if base == "" {
		base = "HEAD"
	}
	paths, err := impactset.ChangedPaths(context.Background(), worktree, base)
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	var failures []string
	for _, rel := range slices.Compact(paths) {
		if !strings.HasSuffix(rel, "_test.go") || underSkippedDir(rel) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(worktree, filepath.FromSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("tierlint: read %s: %w", rel, err)
		}
		if failure := FileFailure(rel, data); failure != "" {
			failures = append(failures, failure)
		}
	}
	return failures, nil
}

// underSkippedDir reports whether a directory of the slash-separated path rel is one whose files are not checked.
func underSkippedDir(rel string) bool {
	return slices.ContainsFunc(strings.Split(path.Dir(rel), "/"), func(dir string) bool {
		return strings.Contains(dir, "testdata") || slices.Contains(skippedDirNames, dir)
	})
}
