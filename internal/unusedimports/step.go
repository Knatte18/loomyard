// step.go implements Step, which removes unused imports, checks the removal with a build and commits or undoes it.

package unusedimports

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// CommitMessage is the message of the commit the step makes.
const CommitMessage = "Remove unused imports from the changed source files"

// removalTimeout bounds one import remover's run, which loads and restores a project.
const removalTimeout = 15 * time.Minute

// buildTailBytes bounds how much of a failed build's output is logged.
const buildTailBytes = 4096

// Step removes the unused imports of the source files a worktree's branch changed.
type Step struct {
	// Root is the worktree's absolute root.
	Root string
	// GateDir is the worktree's gate directory, which holds the formatted-trees record.
	GateDir string
	// Languages is the table whose rows pick each file's import remover.
	Languages langtable.Table
	// Confine answers the tenter each import remover runs inside, read at each run; nil runs them unconfined.
	Confine func() (tenting.Confinement, error)
	// Leave reports whether the step leaves a file, by worktree-relative slash path, as it is; nil leaves none.
	Leave func(file string) bool
	// Build builds the worktree as it stands, uncommitted edits included, and writes the build's output to out.
	// Its error says why the build did not pass.
	// Nil is a hub that declares no build step, for which the step removes nothing.
	Build func(ctx context.Context, out io.Writer) error
}

// languageFiles are the files of one language row the step works on.
type languageFiles struct {
	row   langtable.Row
	files []string
}

// Run removes the unused imports of the files that differ between base and HEAD, and commits what still builds.
// It answers one note per thing it left undone, each of which it logs.
// A dirty worktree is left alone with no note, since a commit would take in edits the step did not make.
// A change of no file with an import remover runs no program and no build.
// The build runs once, and only when an import was removed.
// A removal that does not build, or whose commit fails, is put back.
// So is any other tracked file the import removers or the build changed.
// An error is a git failure or the end of ctx.
func (s Step) Run(ctx context.Context, base string) (notes []string, err error) {
	defer func() {
		for _, note := range notes {
			logger.Warn("unusedimports: the step left work undone", "note", note)
		}
	}()
	dirty, err := verifytree.DirtyPaths(s.Root)
	if err != nil {
		return nil, fmt.Errorf("unusedimports: read the worktree's status: %w", err)
	}
	if len(dirty) > 0 {
		logger.Info("unusedimports: the worktree is dirty, so no import is removed", "paths", len(dirty))
		return nil, nil
	}
	repo := gitrepo.New(s.Root)
	changed, err := repo.ChangedFilesSince(base)
	if err != nil {
		return nil, fmt.Errorf("unusedimports: list the files changed since %s: %w", base, err)
	}
	groups := s.languageGroups(changed)
	if len(groups) == 0 {
		return nil, nil
	}
	if s.Build == nil {
		return []string{fmt.Sprintf("no unused import was removed, since the hub declares no %s to check the removal with", gateslot.BuildKeyName())}, nil
	}
	var confinement tenting.Confinement
	if s.Confine != nil {
		if confinement, err = s.Confine(); err != nil {
			return []string{fmt.Sprintf("no unused import was removed, since the import removers could not be confined: %v", err)}, nil
		}
	}

	for _, group := range groups {
		notes = append(notes, s.remove(ctx, group, confinement)...)
	}
	removed, err := s.rewritten(groups)
	if err != nil {
		return notes, errors.Join(err, s.putBack(repo, nil))
	}
	if ctx.Err() != nil {
		return notes, errors.Join(ctx.Err(), s.putBack(repo, nil))
	}
	if len(removed) > 0 {
		if buildErr := s.build(ctx); buildErr != nil {
			notes = append(notes, fmt.Sprintf("the unused imports of %s were put back, since the worktree was not built without them: %v", strings.Join(removed, ", "), buildErr))
			return notes, errors.Join(ctx.Err(), s.putBack(repo, nil))
		}
	}
	if err := s.putBack(repo, removed); err != nil {
		return notes, errors.Join(err, s.putBack(repo, nil))
	}
	if len(removed) == 0 {
		return notes, nil
	}
	_, unlanded, err := sourceformat.CommitRewrite(repo, s.GateDir, CommitMessage, removed)
	if unlanded {
		err = errors.Join(err, s.putBack(repo, nil))
	}
	return notes, err
}

// languageGroups returns the files of changed the step works on, grouped by language row in the order first met.
func (s Step) languageGroups(changed []string) []*languageFiles {
	var groups []*languageFiles
	for _, file := range changed {
		row, ok := s.Languages.RowOfSourceExtension(path.Ext(file))
		if !ok || removers[row.Plan.ImportRemover].removals == nil || sourceformat.UnderTestdata(file) || (s.Leave != nil && s.Leave(file)) {
			continue
		}
		// A deleted file and a symlink have no text of their own to rewrite.
		if info, err := os.Lstat(filepath.Join(s.Root, filepath.FromSlash(file))); err != nil || !info.Mode().IsRegular() {
			continue
		}
		at := slices.IndexFunc(groups, func(group *languageFiles) bool { return group.row.Name == row.Name })
		if at < 0 {
			groups = append(groups, &languageFiles{row: row})
			at = len(groups) - 1
		}
		groups[at].files = append(groups[at].files, file)
	}
	return groups
}

// remove makes the program runs that remove the unused imports of group's files.
// It returns a note per skip and per run that failed; what a failed run removed stands, for the build to judge.
func (s Step) remove(ctx context.Context, group *languageFiles, confinement tenting.Confinement) []string {
	runs, skips := removers[group.row.Plan.ImportRemover].removals(s.Root, group.files)
	var notes []string
	for _, skip := range skips {
		notes = append(notes, fmt.Sprintf("%s: %s, so unused imports were left", group.row.Name, skip))
	}
	for _, run := range runs {
		code, err := sourceformat.Tool{Root: s.Root, Confinement: confinement, Words: run.words, Env: run.env, Timeout: removalTimeout}.Run(ctx)
		switch {
		case err != nil:
			notes = append(notes, fmt.Sprintf("%s: %s did not run to an end: %v", group.row.Name, run.about, err))
		case code != 0:
			notes = append(notes, fmt.Sprintf("%s: %s exited %d", group.row.Name, run.about, code))
		}
	}
	return notes
}

// rewritten returns the files of groups that differ from HEAD.
func (s Step) rewritten(groups []*languageFiles) ([]string, error) {
	dirty, err := verifytree.DirtyPaths(s.Root)
	if err != nil {
		return nil, fmt.Errorf("unusedimports: read the worktree's status after the removal: %w", err)
	}
	var files []string
	for _, group := range groups {
		for _, file := range group.files {
			if slices.Contains(dirty, file) {
				files = append(files, file)
			}
		}
	}
	return files, nil
}

// build runs the hub's build over the removal and logs the end of a failed build's output.
func (s Step) build(ctx context.Context) error {
	var out bytes.Buffer
	err := s.Build(ctx, &out)
	if err != nil {
		tail := out.Bytes()
		if len(tail) > buildTailBytes {
			tail = tail[len(tail)-buildTailBytes:]
		}
		logger.Warn("unusedimports: the worktree did not build without the removed imports", "cause", err, "output", strings.TrimSpace(string(tail)))
	}
	return err
}

// putBack writes each tracked file outside keep that differs from HEAD back to its content there, and unstages it.
// It is for a worktree that was clean when the step began, so every such difference is the step's own.
// A path HEAD does not hold, such as a build output git does not ignore, is left and logged.
// The error joins every failure.
func (s Step) putBack(repo *gitrepo.Repo, keep []string) error {
	dirty, err := verifytree.DirtyPaths(s.Root)
	if err != nil {
		return fmt.Errorf("unusedimports: read the worktree's status to put files back: %w", err)
	}
	var restored []string
	var failures []error
	for _, file := range dirty {
		if slices.Contains(keep, file) {
			continue
		}
		// The filtered content is what a checkout writes, with the repository's line-ending rules applied.
		content, held, err := repo.FilteredFileAt("HEAD", file)
		if err == nil && !held {
			logger.Warn("unusedimports: left a path the import removers or the build made", "path", file)
			continue
		}
		if err == nil {
			err = os.WriteFile(filepath.Join(s.Root, filepath.FromSlash(file)), content, 0o644)
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("unusedimports: put %s back: %w", file, err))
			continue
		}
		restored = append(restored, file)
	}
	if len(restored) > 0 {
		if err := repo.UnstagePaths(restored); err != nil {
			failures = append(failures, fmt.Errorf("unusedimports: unstage the files put back: %w", err))
		}
	}
	return errors.Join(failures...)
}
