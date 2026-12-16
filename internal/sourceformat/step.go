// step.go implements Step, the format step that formats a branch's changed files and commits the rewrite.

package sourceformat

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// CommitMessage is the message of the commit the format step makes.
const CommitMessage = "Format the changed source files"

// Step formats the source files a worktree's branch changed and commits the rewrite.
type Step struct {
	// Root is the worktree's absolute root.
	Root string
	// GateDir is the worktree's gate directory, which holds the formatted-trees record.
	GateDir string
	// Languages is the table whose rows pick each file's formatter.
	Languages langtable.Table
	// Confine answers the tenter each formatting program runs inside, read at each run; nil runs them unconfined.
	Confine func() (tenting.Confinement, error)
}

// Report is what one run of the step did.
type Report struct {
	// Commit is the commit that holds the rewrite, empty when nothing was rewritten.
	Commit string
	// Rewritten are the files the commit holds.
	Rewritten []string
	// Notes name each file, group of files or program run whose formatting was skipped or failed,
	// and each source file a program changed without being asked that was not put back.
	Notes []string
}

// Run formats the files that differ between base and HEAD, then commits the rewritten ones.
// A dirty worktree formats nothing, since a commit would take in edits the step did not make.
// A Confine error formats nothing and becomes the report's one note.
// A commit records the tree before it and the tree it made in the formatted-trees record;
// a failed record write is logged and costs only a re-run of a carried pass.
// Every note is logged.
// A tracked source file a program rewrote without being asked is written back to its content at HEAD;
// one that cannot be written back gets a note.
// A rewrite that is not committed is put back, so the step leaves the worktree as it found it.
// An error is a git read or commit failure.
func (s Step) Run(ctx context.Context, base string) (Report, error) {
	dirty, err := verifytree.DirtyPaths(s.Root)
	if err != nil {
		return Report{}, fmt.Errorf("sourceformat: read the worktree's status: %w", err)
	}
	if len(dirty) > 0 {
		logger.Info("sourceformat: the worktree is dirty, so the format step formats nothing", "paths", len(dirty))
		return Report{}, nil
	}
	repo := gitrepo.New(s.Root)
	files, err := repo.ChangedFilesSince(base)
	if err != nil {
		return Report{}, fmt.Errorf("sourceformat: list the files changed since %s: %w", base, err)
	}
	var confinement tenting.Confinement
	if s.Confine != nil {
		confinement, err = s.Confine()
		if err != nil {
			note := fmt.Sprintf("no file was formatted, since the formatters could not be confined: %v", err)
			logger.Warn("sourceformat: the format step skipped a language", "note", note)
			return Report{Notes: []string{note}}, nil
		}
	}
	outcome := Format(ctx, Request{Root: s.Root, Files: files, Languages: s.Languages, Confinement: confinement})
	for _, note := range outcome.Notes {
		logger.Warn("sourceformat: the format step skipped a language", "note", note)
	}
	report := Report{Notes: outcome.Notes}
	unasked, err := s.putBackUnasked(repo, outcome.Rewritten)
	if err != nil {
		s.putBack(repo, outcome)
		return report, err
	}
	report.Notes = append(report.Notes, unasked...)
	if len(outcome.Rewritten) == 0 {
		return report, nil
	}
	commit, unlanded, err := CommitRewrite(repo, s.GateDir, CommitMessage, outcome.Rewritten)
	if unlanded {
		s.putBack(repo, outcome)
	}
	if commit != "" {
		report.Commit, report.Rewritten = commit, outcome.Rewritten
	}
	return report, err
}

// CommitRewrite commits files, rewritten in repo's worktree since HEAD by a step that keeps behaviour, under message.
// It adds the tree before the commit and the tree it made to the formatted-trees record in gateDir,
// so a gate carries a pass of the earlier tree to the later one.
// A failed record write is logged and costs only a re-run of a carried pass.
// unlanded reports that HEAD holds none of the rewrite, so the caller puts the files back.
// It is true with a nil error when git saw no change to commit.
func CommitRewrite(repo *gitrepo.Repo, gateDir, message string, files []string) (commit string, unlanded bool, err error) {
	from, err := headTree(repo)
	if err != nil {
		return "", true, err
	}
	commit, committed, err := repo.StageAndCommit(message, files)
	if err != nil {
		// The error can follow a commit that landed, and writing the old bytes over that one would dirty the tree.
		tree, headErr := headTree(repo)
		return "", headErr == nil && tree == from, fmt.Errorf("sourceformat: commit the rewritten files: %w", err)
	}
	if !committed {
		logger.Warn("sourceformat: git saw no change to commit in the rewritten files", "files", len(files))
		return "", true, nil
	}
	logger.Info("sourceformat: committed the rewritten files", "commit", commit, "message", message, "files", len(files))
	to, err := repo.CommitTree(commit)
	if err != nil {
		return commit, false, fmt.Errorf("sourceformat: read the rewriting commit's tree: %w", err)
	}
	if err := RecordFormatted(gateDir, from, to, time.Now()); err != nil {
		logger.Warn("sourceformat: could not write the formatted-trees record; a carried pass runs again", "cause", err)
	}
	return commit, false, nil
}

// putBack writes each rewritten file of outcome back to its bytes from before the formatting and unstages it.
// A failure is logged: the files it leaves changed are for the worktree's owner to commit or discard.
func (s Step) putBack(repo *gitrepo.Repo, outcome Outcome) {
	for _, file := range outcome.Rewritten {
		if err := os.WriteFile(filepath.Join(s.Root, filepath.FromSlash(file)), outcome.originals[file], 0o644); err != nil {
			logger.Warn("sourceformat: could not put a rewritten file back", "file", file, "cause", err)
		}
	}
	if err := repo.UnstagePaths(outcome.Rewritten); err != nil {
		logger.Warn("sourceformat: could not unstage the rewritten files", "cause", err)
	}
}

// putBackUnasked writes each dirty source file outside rewritten back to its content at HEAD.
// It is for a worktree that was clean before the formatting, where such a file is one a program changed unasked.
// A source file is one a formatter's language holds; any other dirty file is left, since no formatter writes it.
// It returns a note per file it left changed: one HEAD does not hold, or one that cannot be written back.
func (s Step) putBackUnasked(repo *gitrepo.Repo, rewritten []string) ([]string, error) {
	dirty, err := verifytree.DirtyPaths(s.Root)
	if err != nil {
		return nil, fmt.Errorf("sourceformat: read the worktree's status after formatting: %w", err)
	}
	var notes []string
	for _, file := range dirty {
		row, ok := s.Languages.RowOfSourceExtension(path.Ext(file))
		if !ok || row.Plan.Formatter == langtable.FormatterNone || slices.Contains(rewritten, file) {
			continue
		}
		// The filtered content is what a checkout writes, with the repository's line-ending rules applied.
		content, held, err := repo.FilteredFileAt("HEAD", file)
		if err == nil && held {
			err = os.WriteFile(filepath.Join(s.Root, filepath.FromSlash(file)), content, 0o644)
		}
		var outcome string
		switch {
		case err != nil:
			logger.Warn("sourceformat: could not put a file rewritten unasked back", "file", file, "cause", err)
			outcome = "and it could not be put back"
		case !held:
			outcome = "and HEAD holds no such file, so it was left"
		default:
			logger.Info("sourceformat: put back a file a formatter rewrote without being asked", "language", row.Name, "file", file)
			continue
		}
		note := fmt.Sprintf("%s: %s changed %s without being asked, %s", row.Name, row.Plan.Formatter, file, outcome)
		logger.Warn("sourceformat: a formatter changed a file it was not given", "note", note)
		notes = append(notes, note)
	}
	return notes, nil
}

// headTree returns HEAD's tree in repo.
func headTree(repo *gitrepo.Repo) (string, error) {
	head, err := repo.CurrentSHA()
	if err != nil {
		return "", fmt.Errorf("sourceformat: read HEAD: %w", err)
	}
	tree, err := repo.CommitTree(head)
	if err != nil {
		return "", fmt.Errorf("sourceformat: read HEAD's tree: %w", err)
	}
	return tree, nil
}
