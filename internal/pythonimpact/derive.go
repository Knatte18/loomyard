// derive.go declares DeriveDiff, which reads a diff from git, and the derivation over the worktree's files.

package pythonimpact

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/impactset"
)

// toolOutputDirs are the names of the directories a Python tool writes; no test reads them and the scan skips them.
var toolOutputDirs = []string{".venv", "__pycache__", ".pytest_cache"}

// skippedDirs are the directory names the tree scan never enters.
var skippedDirs = append(slices.Clone(toolOutputDirs), ".git", "_lym", ".lym", ".scratch")

// venvMarker is the file whose presence makes a directory a virtual environment.
const venvMarker = "pyvenv.cfg"

// compiledExtension is the extension of a compiled Python module, which the interpreter writes.
const compiledExtension = ".pyc"

// DeriveDiff derives the Scope of the diff between base and the working tree in worktree, untracked files included.
// dir is the tier's directory, relative to worktree.
// inert reports whether a worktree-relative path is inert.
// A fallback is the Whole Scope with its reason and is no error;
// the one error is a cancelled context, checked before each git read.
func DeriveDiff(ctx context.Context, worktree, dir, base string, inert func(rel string) bool) (Scope, error) {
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
	return deriveChanges(worktree, dir, changed, inert), nil
}

// deriveChanges derives the Scope of the changed worktree-relative paths over the files of worktree.
// A path that holds a deleted or renamed-away file is a change like any other.
// It drops the paths a Python tool writes, then the inert paths.
// A change left empty is the empty scope, read before the scan.
// It returns the Whole Scope, naming the reason, in three cases.
// A path left is not a `.py` file, a `.py` file lies outside dir, or the scan of dir fails.
func deriveChanges(worktree, dir string, changed []string, inert func(rel string) bool) Scope {
	dir = path.Clean(filepath.ToSlash(dir))
	var seeds []string
	for _, changedPath := range changed {
		if isToolOutput(worktree, changedPath) || inert(changedPath) {
			continue
		}
		if path.Ext(changedPath) != ".py" {
			return wholeScope(fmt.Sprintf("%s is neither inert nor a .py file", changedPath))
		}
		rel, inside := relativeToDir(dir, changedPath)
		if !inside {
			return wholeScope(fmt.Sprintf("%s lies outside %s", changedPath, dir))
		}
		seeds = append(seeds, rel)
	}
	if len(seeds) == 0 {
		return Scope{}
	}
	slices.Sort(seeds)
	sources, err := scanTree(filepath.Join(worktree, filepath.FromSlash(dir)))
	if err != nil {
		return wholeScope(fmt.Sprintf("scan failed: %v", err))
	}
	return narrow(dir, sources, slices.Compact(seeds))
}

// isToolOutput reports whether the worktree-relative path is a file a Python tool writes.
// Such a file is a compiled module or lies below a tool output directory or a virtual environment of worktree.
func isToolOutput(worktree, rel string) bool {
	if path.Ext(rel) == compiledExtension {
		return true
	}
	parts := strings.Split(rel, "/")
	for i, part := range parts[:len(parts)-1] {
		if slices.Contains(toolOutputDirs, part) {
			return true
		}
		if _, err := os.Stat(filepath.Join(worktree, filepath.FromSlash(strings.Join(parts[:i+1], "/")), venvMarker)); err == nil {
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

// scanTree reads every `.py` file under dir, keyed by its slash-separated path relative to dir.
// It skips the directories named in skippedDirs and every directory below dir that holds a virtual environment's marker;
// an unreadable file or directory is returned as the error.
func scanTree(dir string) (map[string][]byte, error) {
	sources := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if p == dir {
				return nil
			}
			if slices.Contains(skippedDirs, entry.Name()) {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, venvMarker)); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.Ext(p) != ".py" {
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
