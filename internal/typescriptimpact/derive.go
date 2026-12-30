// derive.go declares the TypeScript derivations: DeriveDiff from a diff, and DeriveCards from a plan's card seeds.

package typescriptimpact

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// Scope is the answer of a derivation.
type Scope = importimpact.Scope

// DeriveDiff derives the Scope of the diff between base and the working tree in worktree, untracked files included.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// inert reports whether a worktree-relative path is inert.
// A fallback is the Whole Scope with its reason and is no error.
func DeriveDiff(ctx context.Context, worktree, dir, base string, row langtable.Row, inert func(rel string) bool) (Scope, error) {
	reader, fallback := newReader(worktree, dir, importimpact.TrackedIn(worktree), row)
	derived, err := importimpact.DeriveDiff(ctx, worktree, dir, base, row, reader, inert)
	return withTreeFallback(derived, fallback), err
}

// TestSupport returns the source files of worktree that serve tests alone though they lie outside every test directory.
// The keys are worktree-relative slash paths.
// Such a file has a path in which a word opens with `test`, and only test-side and other such files import it.
// A bare specifier resolves through the tsconfig.json at the worktree root alone.
// It returns no file for a tree in which an import may stay unresolved, since production code could be its importer.
// Such a tree has a tsconfig file setting paths or baseUrl outside the root tsconfig.json and what it extends.
// So is one whose package.json sets workspaces or imports.
// What a package's configuration sets, for a tsconfig file that extends it, is not read.
func TestSupport(worktree string, row langtable.Row) (map[string]bool, error) {
	tracked := importimpact.TrackedIn(worktree)
	reader, unresolved := worktreeReader(worktree, tracked, row)
	if unresolved != "" {
		return nil, nil
	}
	return importimpact.TestSupport(worktree, tracked, row, reader)
}

// ChangedHelpers returns the test files of worktree that reach another test-side file of changed.
// Each maps to every other test-side file it reaches, sorted.
// A test file reaches what it imports, directly or through other test-side files.
// A bare specifier resolves through the tsconfig.json at the worktree root alone.
// Every path is a worktree-relative slash path, and testSide reports whether one is test-side.
func ChangedHelpers(worktree string, changed []string, row langtable.Row, testSide func(rel string) bool) (map[string][]string, error) {
	tracked := importimpact.TrackedIn(worktree)
	reader, _ := worktreeReader(worktree, tracked, row)
	return importimpact.ChangedHelpers(worktree, changed, tracked, row, reader, testSide)
}

// worktreeReader returns the reader of the whole worktree.
// It also returns the reason an import in it may stay unresolved, empty when none may.
// What a package's configuration sets, for a tsconfig file that extends it, is not read.
func worktreeReader(worktree string, tracked importimpact.TrackedFiles, row langtable.Row) (Reader, string) {
	configs := newConfigReader(worktree)
	configs.passPackages = true
	return readSettings(configs, ".", tracked, row)
}

// DeriveCards derives the Scope of the card targets in seeds.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// inert reports whether a worktree-relative path is inert; a seed's inert file is dropped.
// A seed's file counts as a diff's changed file does.
// A seed list that is empty, or whose seeds are all dropped as inert, is the empty scope.
// It returns the Whole Scope, naming the reason, when a seed names no file, since a TypeScript unit is its file.
// It does so too when a seed's file is not a source file of the row, forces a whole run or lies outside dir.
// It does so too when the scan of dir fails.
func DeriveCards(ctx context.Context, worktree, dir string, seeds []planparser.Seed, row langtable.Row, inert func(rel string) bool) (Scope, error) {
	return deriveCards(ctx, worktree, dir, seeds, importimpact.TrackedIn(worktree), row, inert)
}

// deriveCards derives the Scope of the card targets in seeds, over a worktree whose tracked files are tracked.
func deriveCards(ctx context.Context, worktree, dir string, seeds []planparser.Seed, tracked importimpact.TrackedFiles, row langtable.Row,
	inert func(rel string) bool) (Scope, error) {
	reader, fallback := newReader(worktree, dir, tracked, row)
	derived, err := importimpact.DeriveSeeds(ctx, worktree, dir, seeds, tracked, row, reader, inert, func(name string, _ []string) ([]string, string) {
		return nil, fmt.Sprintf("%s names no file", name)
	})
	return withTreeFallback(derived, fallback), err
}

// newReader returns the reader of the tier's tree at dir in worktree.
// The reader tries row's source and runner extensions.
// It resolves through the paths and baseUrl of the tier's tsconfig.json chain.
// It also returns the reason the tree's settings make a narrowing derivation run whole, empty when they do not.
// tracked are the worktree's tracked files.
func newReader(worktree, dir string, tracked importimpact.TrackedFiles, row langtable.Row) (Reader, string) {
	return readSettings(newConfigReader(worktree), dir, tracked, row)
}

// readSettings returns the reader and the reason as newReader does, reading the tsconfig files through configs.
func readSettings(configs *configReader, dir string, tracked importimpact.TrackedFiles, row langtable.Row) (Reader, string) {
	worktree := configs.worktree
	treeRoot := filepath.Join(worktree, filepath.FromSlash(dir))
	reader := Reader{
		extensions:          slices.Concat(row.Files.SourceExtensions, row.Files.RunnerExtensions),
		componentExtensions: row.Files.ComponentExtensions,
	}
	tierConfig := filepath.Join(treeRoot, tsconfigName)
	if _, err := os.Stat(tierConfig); err == nil {
		settled, reason := configs.readChain(tierConfig)
		if reason != "" {
			return reader, reason
		}
		reader.mapping = settled.mapping(treeRoot)
	}
	if reason := configs.otherPathsReason(dir, tracked, row); reason != "" {
		return reader, reason
	}
	return reader, packageReason(worktree, dir, tracked, row)
}

// withTreeFallback returns derived, or the Whole Scope with fallback when fallback is set and derived narrows.
// A derivation narrows when it selects test files or selects none from a non-empty change.
func withTreeFallback(derived Scope, fallback string) Scope {
	if fallback == "" || derived.Whole || len(derived.Files) == 0 && !derived.NoTestFile {
		return derived
	}
	return Scope{Whole: true, Fallback: fallback}
}
