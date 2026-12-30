// derive.go declares the Python derivations: DeriveDiff from a diff git reads, and DeriveCards from a plan's card seeds.

package pythonimpact

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// VenvDirName is the directory a Python worktree keeps its virtual environment in, at its root or in a tier's directory.
const VenvDirName = ".venv"

// Scope is the answer of a derivation.
type Scope = importimpact.Scope

// DeriveDiff derives the Scope of the diff between base and the working tree in worktree, untracked files included.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// inert reports whether a worktree-relative path is inert.
// A fallback is the Whole Scope with its reason and is no error.
func DeriveDiff(ctx context.Context, worktree, dir, base string, row langtable.Row, inert func(rel string) bool) (Scope, error) {
	return importimpact.DeriveDiff(ctx, worktree, dir, base, row, Reader{}, inert)
}

// TestSupport returns the `.py` files of worktree that serve tests alone though they lie outside every test directory.
// The keys are worktree-relative slash paths.
// Such a file has a path in which a word opens with `test`, and only test-side and other such files import it.
func TestSupport(worktree string, row langtable.Row) (map[string]bool, error) {
	return importimpact.TestSupport(worktree, importimpact.TrackedIn(worktree), row, Reader{})
}

// ChangedHelpers returns the test files of worktree that reach another test-side file of changed.
// Each maps to every other test-side file it reaches, sorted.
// A test file reaches what it imports, directly or through other test-side files, and the `conftest.py` files above it.
// Every path is a worktree-relative slash path, and testSide reports whether one is test-side.
func ChangedHelpers(worktree string, changed []string, row langtable.Row, testSide func(rel string) bool) (map[string][]string, error) {
	return importimpact.ChangedHelpers(worktree, changed, importimpact.TrackedIn(worktree), row, Reader{}, testSide)
}

// DeriveCards derives the Scope of the card targets in seeds.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// inert reports whether a worktree-relative path is inert; a seed's inert file is dropped.
// Each of a seed's names is a dotted module.
// It names every scanned file whose module path ends in it, as an absolute import of it does.
// The seeds' files count as a diff's changed files do.
// A seed list that is empty, or whose seeds are all dropped as inert, is the empty scope.
// It returns the Whole Scope, naming the reason, when a seed names neither a file nor a module.
// It does so too when a seed's file is not a `.py` file or lies outside dir.
// It does so too when a seed's module names no scanned file, or when the scan of dir fails.
func DeriveCards(ctx context.Context, worktree, dir string, seeds []planparser.Seed, row langtable.Row, inert func(rel string) bool) (Scope, error) {
	return deriveCards(ctx, worktree, dir, seeds, importimpact.TrackedIn(worktree), row, inert)
}

// deriveCards derives the Scope of the card targets in seeds, over a worktree whose tracked files are tracked.
func deriveCards(ctx context.Context, worktree, dir string, seeds []planparser.Seed, tracked importimpact.TrackedFiles, row langtable.Row,
	inert func(rel string) bool) (Scope, error) {
	dir = path.Clean(filepath.ToSlash(dir))
	return importimpact.DeriveSeeds(ctx, worktree, dir, seeds, tracked, row, Reader{}, inert, func(module string, scanned []string) ([]string, string) {
		named := newModuleIndex(dir, scanned).bySuffix[strings.ReplaceAll(module, ".", "/")]
		if len(named) == 0 {
			return nil, fmt.Sprintf("module %s names no .py file under %s", module, dir)
		}
		return named, ""
	})
}
