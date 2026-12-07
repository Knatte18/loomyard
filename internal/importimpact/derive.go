// derive.go declares the derivations from a diff and from a plan's seeds, the path drops and the scan of the tier's tree.

package importimpact

import (
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// skippedDirs are the directory names the scan never enters, beside the row's tool paths.
var skippedDirs = []string{".git", lymdirs.LymDirName, lymdirs.DotLymDirName, ".scratch"}

// Seed is one target of a plan's card that a derivation starts from.
type Seed struct {
	// Ref is the target as the card spells it, which a fallback names.
	Ref string
	// File is the worktree-relative slash path the target names, empty for a target that names none.
	File string
	// Name is a name the language resolves to files, such as a module's, empty for a target that names none.
	Name string
}

// DeriveDiff derives the Scope of the diff between base and the working tree in worktree, untracked files included.
// dir is the tier's directory, relative to worktree, and row the hub's language row.
// inert reports whether a worktree-relative path is inert.
// A fallback is the Whole Scope with its reason and is no error;
// the one error is a cancelled context, checked before each git read.
func DeriveDiff[S any](ctx context.Context, worktree, dir, base string, row langtable.Row, reader Reader[S], inert func(rel string) bool) (Scope, error) {
	if base == "" {
		return wholeScope("no base commit to diff from"), nil
	}
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	resolved, ancestor := impactset.AncestorBase(worktree, base)
	if !ancestor {
		return wholeScope(fmt.Sprintf("base %s is not an ancestor of HEAD", base)), nil
	}
	changed, err := impactset.ChangedPaths(ctx, worktree, resolved)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Scope{}, ctxErr
		}
		return wholeScope(fmt.Sprintf("read failed: %v", err)), nil
	}
	return DeriveChanges(worktree, dir, changed, row, reader, inert), nil
}

// DeriveChanges derives the Scope of the changed worktree-relative paths over the files of worktree.
// dir is the tier's directory, relative to worktree, and row the hub's language row.
// A path that holds a deleted or renamed-away file is a change like any other.
// It drops the paths the language's tools write, then the inert paths.
// A change left empty is the empty scope, read before the scan.
// It returns the Whole Scope, naming the reason, when a path left is not a source file of the row.
// It does so too when the reader says such a file forces a whole run, when it lies outside dir, or when the scan fails.
func DeriveChanges[S any](worktree, dir string, changed []string, row langtable.Row, reader Reader[S], inert func(rel string) bool) Scope {
	dir = path.Clean(filepath.ToSlash(dir))
	var seeds []string
	for _, changedPath := range changed {
		if isToolOutput(worktree, changedPath, row, reader) || inert(changedPath) {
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
	sources, err := scanTree(filepath.Join(worktree, filepath.FromSlash(dir)), row, reader)
	if err != nil {
		return wholeScope(fmt.Sprintf("scan failed: %v", err))
	}
	return closure(dir, sources, slices.Compact(seeds), row, reader)
}

// DeriveSeeds derives the Scope of a plan's seeds.
// dir is the tier's directory, relative to worktree, and row the hub's language row.
// inert reports whether a worktree-relative path is inert; a seed whose file is inert is dropped.
// resolveName returns the files, relative to dir, that a seed's name names among the scanned files,
// or the reason the name resolves to none.
// The closure then starts from the seeds' files as it does from a diff's changed files.
// It reads no git;
// a seed list that is empty, or whose seeds are all dropped as inert, is the empty scope.
// It returns the Whole Scope, naming the reason, when a seed names neither a file nor a name;
// that reason calls a seed's name a module.
// It does so too when a seed's file is not a source file of the row, forces a whole run or lies outside dir.
// It does so too when a seed's name resolves to no file, or when the scan of dir fails.
// The one error is a cancelled context.
func DeriveSeeds[S any](ctx context.Context, worktree, dir string, seeds []Seed, row langtable.Row, reader Reader[S],
	inert func(rel string) bool, resolveName func(name string, scanned []string) ([]string, string)) (Scope, error) {
	dir = path.Clean(filepath.ToSlash(dir))
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	var files, names []string
	for _, seed := range seeds {
		switch {
		case seed.File != "":
			if inert(seed.File) {
				continue
			}
			rel, fallback := seedFile(dir, seed.File, row, reader)
			if fallback != "" {
				return wholeScope(fallback), nil
			}
			files = append(files, rel)
		case seed.Name != "":
			names = append(names, seed.Name)
		default:
			return wholeScope(fmt.Sprintf("%s names neither a file nor a module", seed.Ref)), nil
		}
	}
	if len(files) == 0 && len(names) == 0 {
		return Scope{}, nil
	}
	sources, err := scanTree(filepath.Join(worktree, filepath.FromSlash(dir)), row, reader)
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
// The reader may drop the file itself.
// It is tool output too below a directory of worktree that the row's tool paths name or the reader drops.
func isToolOutput[S any](worktree, rel string, row langtable.Row, reader Reader[S]) bool {
	if reader.DropsFile(rel) {
		return true
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts[:len(parts)-1] {
		if slices.Contains(row.Files.ToolPaths, part) {
			return true
		}
		if reader.DropsDir(filepath.Join(worktree, filepath.FromSlash(strings.Join(parts[:i+1], "/")))) {
			return true
		}
	}
	return false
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

// scanTree reads every source file of the row under dir, keyed by its slash-separated path relative to dir.
// It skips the directories named in skippedDirs or the row's tool paths, and every directory below dir the reader drops;
// an unreadable file or directory is returned as the error.
func scanTree[S any](dir string, row langtable.Row, reader Reader[S]) (map[string][]byte, error) {
	sources := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if p == dir {
				return nil
			}
			if slices.Contains(skippedDirs, entry.Name()) || slices.Contains(row.Files.ToolPaths, entry.Name()) || reader.DropsDir(p) {
				return filepath.SkipDir
			}
			return nil
		}
		if !slices.Contains(row.Files.SourceExtensions, filepath.Ext(p)) {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sources[filepath.ToSlash(rel)] = data
		return nil
	})
	return sources, err
}
