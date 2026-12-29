// derive.go declares the derivations from a diff and from a plan's seeds, the path drops and the scan of the tier's tree.

package importimpact

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// DeriveDiff derives the Scope of the diff between base and the working tree in worktree, untracked files included.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// inert reports whether a worktree-relative path is inert.
// A fallback is the Whole Scope with its reason and is no error.
func DeriveDiff[S any](ctx context.Context, worktree, dir, base string, row langtable.Row, reader Reader[S], inert func(rel string) bool) (Scope, error) {
	diff, fallback, err := impactset.DiffFrom(ctx, worktree, base)
	if err != nil {
		return Scope{}, err
	}
	if fallback != "" {
		return wholeScope(fallback), nil
	}
	return DeriveChanges(worktree, dir, diff.Changed, TrackedIn(worktree, diff.Tracked...), row, reader, inert), nil
}

// DeriveChanges derives the Scope of the changed worktree-relative paths over the files of worktree.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// A path that holds a deleted or renamed-away file is a change like any other.
// The paths the language's tools write and the inert paths do not count.
// tracked must hold a deleted or renamed-away file too, since a file it lacks may count as one the tools write.
// A change with no path that counts is the empty scope, even when the scan would fail.
// It returns the Whole Scope, naming the reason, when a path that counts is not a source file of the row.
// It does so too when the reader says such a file forces a whole run, when it lies outside dir, or when the scan fails.
func DeriveChanges[S any](worktree, dir string, changed []string, tracked TrackedFiles, row langtable.Row, reader Reader[S], inert func(rel string) bool) Scope {
	dir = path.Clean(filepath.ToSlash(dir))
	var seeds []string
	for _, changedPath := range changed {
		if inert(changedPath) {
			continue
		}
		toolOutput, err := isToolOutput(worktree, changedPath, tracked, row, reader)
		if err != nil {
			return wholeScope(fmt.Sprintf("read failed: %v", err))
		}
		if toolOutput {
			continue
		}
		rel, fallback := seedFile(dir, changedPath, row, reader)
		if fallback != "" {
			return wholeScope(fallback)
		}
		seeds = append(seeds, rel)
	}
	if len(seeds) == 0 {
		return Scope{}
	}
	slices.Sort(seeds)
	sources, err := scanTree(worktree, dir, tracked, row, reader)
	if err != nil {
		return wholeScope(fmt.Sprintf("scan failed: %v", err))
	}
	return closure(dir, sources, slices.Compact(seeds), row, reader)
}

// DeriveSeeds derives the Scope of a plan's seeds.
// dir is the tier's directory, relative to worktree, and row the tier's language row.
// inert reports whether a worktree-relative path is inert; a seed's inert file is dropped.
// resolveName returns the files, relative to dir, that a seed's name names among the scanned files,
// or the reason the name resolves to none.
// The seeds' files select test files as a diff's changed files do.
// A seed's file counts as a file git tracks, so one not yet added to git is scanned in any directory.
// A seed list that is empty, or whose seeds are all dropped as inert, is the empty scope.
// It returns the Whole Scope, naming the reason, when a seed names neither a file nor a name;
// that reason calls a seed's name a module.
// It does so too when a seed's file is not a source file of the row, forces a whole run or lies outside dir.
// It does so too when a seed's name resolves to no file, or when the scan of dir fails.
func DeriveSeeds[S any](ctx context.Context, worktree, dir string, seeds []planparser.Seed, tracked TrackedFiles, row langtable.Row, reader Reader[S],
	inert func(rel string) bool, resolveName func(name string, scanned []string) ([]string, string)) (Scope, error) {
	dir = path.Clean(filepath.ToSlash(dir))
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	var files, names, seedPaths []string
	for _, seed := range seeds {
		if seed.File == "" && len(seed.Names) == 0 {
			return wholeScope(fmt.Sprintf("%s names neither a file nor a module", seed.Ref)), nil
		}
		if seed.File != "" && !inert(seed.File) {
			rel, fallback := seedFile(dir, seed.File, row, reader)
			if fallback != "" {
				return wholeScope(fallback), nil
			}
			files = append(files, rel)
			seedPaths = append(seedPaths, seed.File)
		}
		names = append(names, seed.Names...)
	}
	if len(files) == 0 && len(names) == 0 {
		return Scope{}, nil
	}
	sources, err := scanTree(worktree, dir, trackedWith(tracked, seedPaths), row, reader)
	if err != nil {
		return wholeScope(fmt.Sprintf("scan failed: %v", err)), nil
	}
	scanned := slices.Sorted(maps.Keys(sources))
	for _, name := range names {
		named, fallback := resolveName(name, scanned)
		if fallback != "" {
			return wholeScope(fallback), nil
		}
		files = append(files, named...)
	}
	slices.Sort(files)
	return closure(dir, sources, slices.Compact(files), row, reader), nil
}

// seedFile returns the changed or seeded worktree-relative path rel relative to the tier's dir.
// It returns the reason the derivation runs whole instead when rel is not a source file of the row.
// It does so too when the reader says rel forces a whole run, or when rel lies outside dir.
func seedFile[S any](dir, rel string, row langtable.Row, reader Reader[S]) (string, string) {
	if !slices.Contains(row.Files.SourceExtensions, path.Ext(rel)) {
		return "", fmt.Sprintf("%s is neither inert nor a %s file", rel, strings.Join(row.Files.SourceExtensions, " or "))
	}
	if reader.ForcesWhole(rel) {
		return "", fmt.Sprintf("%s forces a whole run", rel)
	}
	inDir, inside := relativeToDir(dir, rel)
	if !inside {
		return "", fmt.Sprintf("%s lies outside %s", rel, dir)
	}
	return inDir, ""
}

// isToolOutput reports whether the worktree-relative path is a file the language's tools write.
// The reader may drop the file itself or a directory of worktree above it.
// A file tracked lacks is tool output too below a directory the row's tool paths name.
func isToolOutput[S any](worktree, rel string, tracked TrackedFiles, row langtable.Row, reader Reader[S]) (bool, error) {
	if reader.DropsFile(rel) {
		return true, nil
	}
	inToolDir := false
	parts := strings.Split(rel, "/")
	for i, part := range parts[:len(parts)-1] {
		if reader.DropsDir(filepath.Join(worktree, filepath.FromSlash(strings.Join(parts[:i+1], "/")))) {
			return true, nil
		}
		inToolDir = inToolDir || slices.Contains(row.Files.ToolPaths, part)
	}
	if !inToolDir {
		return false, nil
	}
	files, err := tracked()
	return !files[rel], err
}

// relativeToDir returns the path relative to the tier's dir, and whether the path lies inside it.
func relativeToDir(dir, rel string) (string, bool) {
	if dir == "." {
		return rel, true
	}
	return strings.CutPrefix(rel, dir+"/")
}

// wholeScope returns the Whole Scope with its reason.
func wholeScope(reason string) Scope {
	return Scope{Whole: true, Fallback: reason}
}

// scanTree reads every file of the row under dir that may import, keyed by its slash-separated path relative to dir.
// Such a file has one of the row's source, runner or component extensions.
// dir is relative to worktree.
// Below a directory the row's tool paths name, only a file of tracked is read.
// None is below a directory every scan skips, such as `.git`, or one the reader drops.
func scanTree[S any](worktree, dir string, tracked TrackedFiles, row langtable.Row, reader Reader[S]) (map[string][]byte, error) {
	root := filepath.Join(worktree, filepath.FromSlash(dir))
	extensions := slices.Concat(row.Files.SourceExtensions, row.Files.RunnerExtensions, row.Files.ComponentExtensions)
	sources := map[string][]byte{}
	err := WalkFiles(worktree, dir, row, tracked, reader.DropsDir, func(file string) error {
		if !slices.Contains(extensions, filepath.Ext(file)) {
			return nil
		}
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		sources[filepath.ToSlash(rel)] = data
		return nil
	})
	return sources, err
}
