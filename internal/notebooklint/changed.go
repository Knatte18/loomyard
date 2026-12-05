// changed.go declares LintCommitRange and StripChanged over the notebooks a change touches, and their Finding.

package notebooklint

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// notebookExtension is the file extension of a Jupyter notebook.
const notebookExtension = ".ipynb"

// notebookPathspec matches every notebook at any depth of a repository.
const notebookPathspec = "*" + notebookExtension

// keepAllButDeleted is the diff filter that lists every change but a deletion, as git's --diff-filter=d does.
const keepAllButDeleted = "d"

// StripVerb is the command that clears the outputs of the notebooks a change touches since the base it is given.
const StripVerb = "lym loom strip-notebooks"

// Finding is one notebook a change touches that holds outputs, is no notebook's JSON, or is older than nbformat 4.
type Finding struct {
	// File is the slash-separated path relative to the worktree.
	File string
	// Problem says what is wrong with the notebook.
	Problem string
}

// String renders the finding as `file: problem`.
func (f Finding) String() string {
	return f.File + ": " + f.Problem
}

// holdsOutputsProblem is the problem of a notebook whose code cells hold outputs or execution counts.
const holdsOutputsProblem = "holds outputs or execution counts"

// WayForward returns the fix a finding calls for, naming the strip command over base.
func WayForward(base string) string {
	return fmt.Sprintf("first repair or restore a notebook named as not a notebook's JSON, or as an old nbformat, since the strip refuses it; then clear the outputs with `%s --base %s`, which clears every notebook changed since that commit and leaves every other notebook alone, then commit the cleared notebooks", StripVerb, base)
}

// LintCommitRange returns a finding for each notebook that the commits from base to HEAD add or change in worktree.
// A notebook is a finding when it holds outputs at HEAD, is no notebook's JSON there, or is older than nbformat 4.
// It reads HEAD with the repository's filters applied, never the working tree,
// so it checks the committed tree a gate verifies.
// Findings are ordered by path.
func LintCommitRange(worktree, base string) ([]Finding, error) {
	repo := gitrepo.New(worktree)
	paths, err := repo.ChangedPaths(base, "HEAD", gitrepo.DiffQuery{Filter: keepAllButDeleted, Pathspec: []string{notebookPathspec}})
	if err != nil {
		return nil, fmt.Errorf("notebooklint: list the changed notebooks: %w", err)
	}
	slices.Sort(paths)
	var findings []Finding
	for _, path := range paths {
		content, found, err := repo.FilteredFileAt("HEAD", path)
		if err != nil {
			return nil, fmt.Errorf("notebooklint: read %s at HEAD: %w", path, err)
		}
		if !found {
			continue
		}
		holds, err := holdsOutputs(content)
		switch {
		case err != nil:
			findings = append(findings, Finding{File: path, Problem: err.Error()})
		case holds:
			findings = append(findings, Finding{File: path, Problem: holdsOutputsProblem})
		}
	}
	return findings, nil
}

// StripChanged clears the outputs and execution counts of every notebook in worktree that differs from base.
// It covers committed and uncommitted changes and untracked files.
// An empty base is HEAD, so only the uncommitted notebooks are cleared.
// It rewrites only a notebook that held outputs, and returns the slash-separated paths it rewrote, sorted.
// A notebook that is no notebook's JSON, or is older than nbformat 4, fails the call before any notebook is rewritten.
func StripChanged(worktree, base string) ([]string, error) {
	if base == "" {
		base = "HEAD"
	}
	repo := gitrepo.New(worktree)
	committed, err := repo.ChangedPaths(base, "HEAD", gitrepo.DiffQuery{Filter: keepAllButDeleted, Pathspec: []string{notebookPathspec}})
	if err != nil {
		return nil, fmt.Errorf("notebooklint: list the changed notebooks: %w", err)
	}
	uncommitted, err := repo.WorktreeChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("notebooklint: list the uncommitted notebooks: %w", err)
	}
	paths := append(committed, uncommitted...)
	slices.Sort(paths)
	paths = slices.Compact(paths)

	type rewrite struct {
		path    string
		content []byte
		mode    fs.FileMode
	}
	var rewrites []rewrite
	for _, path := range paths {
		if !strings.HasSuffix(path, notebookExtension) {
			continue
		}
		file := filepath.Join(worktree, filepath.FromSlash(path))
		info, err := os.Stat(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("notebooklint: %w", err)
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("notebooklint: %w", err)
		}
		stripped, changed, err := stripOutputs(content)
		if err != nil {
			return nil, fmt.Errorf("notebooklint: %s: %w", path, err)
		}
		if changed {
			rewrites = append(rewrites, rewrite{path: path, content: stripped, mode: info.Mode().Perm()})
		}
	}

	rewritten := []string{}
	for _, r := range rewrites {
		if err := os.WriteFile(filepath.Join(worktree, filepath.FromSlash(r.path)), r.content, r.mode); err != nil {
			return rewritten, fmt.Errorf("notebooklint: write %s: %w", r.path, err)
		}
		rewritten = append(rewritten, r.path)
	}
	return rewritten, nil
}
