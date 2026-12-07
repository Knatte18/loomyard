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
// dir is the tier's directory, relative to worktree, and row the hub's language row.
// inert reports whether a worktree-relative path is inert.
// A fallback is the Whole Scope with its reason and is no error;
// the one error is a cancelled context, checked before each git read.
func DeriveDiff(ctx context.Context, worktree, dir, base string, row langtable.Row, inert func(rel string) bool) (Scope, error) {
	return importimpact.DeriveDiff(ctx, worktree, dir, base, row, Reader{}, inert)
}

// DeriveCards derives the Scope of the card targets in seeds.
// dir is the tier's directory, relative to worktree, and row the hub's language row.
// inert reports whether a worktree-relative path is inert; a seed whose file is inert is dropped.
// A seed's module names every scanned file whose module path ends in it, as an absolute import of it does.
// The closure then starts from the seeds' files as it does from a diff's changed files.
// It reads no git;
// a seed list that is empty, or whose seeds are all dropped as inert, is the empty scope.
// It returns the Whole Scope, naming the reason, when a seed names neither a file nor a module.
// It does so too when a seed's file is not a `.py` file or lies outside dir.
// It does so too when a seed's module names no scanned file, or when the scan of dir fails.
// The one error is a cancelled context.
func DeriveCards(ctx context.Context, worktree, dir string, seeds []planparser.PythonSeed, row langtable.Row, inert func(rel string) bool) (Scope, error) {
	dir = path.Clean(filepath.ToSlash(dir))
	shared := make([]importimpact.Seed, len(seeds))
	for i, seed := range seeds {
		shared[i] = importimpact.Seed{Ref: seed.Ref, File: seed.File, Name: seed.Module}
	}
	return importimpact.DeriveSeeds(ctx, worktree, dir, shared, row, Reader{}, inert, func(module string, scanned []string) ([]string, string) {
		named := newModuleIndex(dir, scanned).bySuffix[strings.ReplaceAll(module, ".", "/")]
		if len(named) == 0 {
			return nil, fmt.Sprintf("module %s names no .py file under %s", module, dir)
		}
		return named, ""
	})
}
