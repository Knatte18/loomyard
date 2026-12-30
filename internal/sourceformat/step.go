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
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// CommitMessage is the message of a commit that holds only formatting.
const CommitMessage = "Format the changed source files"

// Step formats the source files a worktree's branch changed and commits the rewrite.
type Step struct {
	// Root is the worktree's absolute root.
	Root string
	// GateDir is the worktree's gate directory, which holds the formatted-trees record.
	GateDir string
	// Languages is the table whose rows pick each file's formatter.
	Languages langtable.Table
	// Tent is where a formatting program runs; nil runs it outside a tent.
	Tent *tentrun.Tent
}

// Report is what one run of the step did.
type Report struct {
	// Commit is the commit that holds the rewrite, empty when nothing was rewritten.
	Commit string
	// Rewritten are the files the commit holds.
	Rewritten []string
	// Notes name each file, group of files or program whose formatting was skipped or failed,
	// and each source file a program changed without being asked that was not put back.
	Notes []string
}

// Run formats the files that differ between base and HEAD, then commits the rewritten ones.
// A dirty worktree formats nothing, since a commit would take in edits the step did not make.
// A commit records the tree before it and the tree it made in the formatted-trees record.
// It records neither when the formatting changed a string literal of a file.
// A failed record write is logged and costs only a re-run of a carried pass.
// Every note is logged.
// A tracked source file a program rewrote without being asked is written back to its content at HEAD;
// one that cannot be written back gets a note.
// A rewrite that is not committed is put back, so the step leaves the worktree as it found it.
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
	outcome := Format(ctx, Request{Root: s.Root, Files: files, Languages: s.Languages, Tent: s.Tent})
	for _, note := range outcome.Notes {
		logger.Warn("sourceformat: the format step skipped a language", "note", note)
	}
	report := Report{Notes: outcome.Notes}
	unasked, err := s.PutBackUnasked(repo, outcome.Rewritten)
	if err != nil {
		outcome.PutBack(repo, s.Root, outcome.Rewritten)
		return report, err
	}
	report.Notes = append(report.Notes, unasked...)
	if len(outcome.Rewritten) == 0 {
		return report, nil
	}
	commit, unlanded, err := Rewrite{
		Root: s.Root, GateDir: s.GateDir, Languages: s.Languages,
		Message: CommitMessage, Files: outcome.Rewritten, Before: outcome.Originals,
	}.Commit(repo)
	if unlanded {
		outcome.PutBack(repo, s.Root, outcome.Rewritten)
	}
	if commit != "" {
		report.Commit, report.Rewritten = commit, outcome.Rewritten
	}
	return report, err
}

// Rewrite is an uncommitted rewrite of source files since HEAD, made by a step that keeps behaviour.
// It may still have changed the line breaks inside a string literal.
type Rewrite struct {
	// Root is the worktree's absolute root.
	Root string
	// GateDir is the worktree's gate directory, which holds the formatted-trees record.
	GateDir string
	// Languages is the table whose rows tell each file's language.
	Languages langtable.Table
	// Message is the message of the commit.
	Message string
	// Files are the rewritten files, slash paths relative to Root.
	Files []string
	// Before holds the bytes each of Files had in the worktree before the rewrite.
	Before map[string][]byte
}

// Commit commits the rewrite in repo, the repository of its worktree.
// It adds the tree before the commit and the tree it made to the formatted-trees record,
// so a pass of the earlier tree carries to the later one.
// A rewrite that changed a string literal is committed and not recorded, so the later tree is tested anew.
// A failed record write is logged and costs only a re-run of a carried pass.
// unlanded reports that HEAD holds none of the rewrite, so the caller puts the files back.
// It is true with a nil error when git saw no change to commit.
func (r Rewrite) Commit(repo *gitrepo.Repo) (commit string, unlanded bool, err error) {
	from, err := headTree(repo)
	if err != nil {
		return "", true, err
	}
	keepsLiterals := r.keepsLiterals()
	commit, committed, err := repo.StageAndCommit(r.Message, r.Files)
	if err != nil {
		// The error can follow a commit that landed, and writing the old bytes over that one would dirty the tree.
		tree, headErr := headTree(repo)
		return "", headErr == nil && tree == from, fmt.Errorf("sourceformat: commit the rewritten files: %w", err)
	}
	if !committed {
		logger.Warn("sourceformat: git saw no change to commit in the rewritten files", "files", len(r.Files))
		return "", true, nil
	}
	logger.Info("sourceformat: committed the rewritten files", "commit", commit, "message", r.Message, "files", len(r.Files))
	if !keepsLiterals {
		logger.Info("sourceformat: the rewrite changed a string literal, or a file's string literals could not be compared, so no pass carries over it", "commit", commit)
		return commit, false, nil
	}
	to, err := repo.CommitTree(commit)
	if err != nil {
		return commit, false, fmt.Errorf("sourceformat: read the rewriting commit's tree: %w", err)
	}
	if err := RecordFormatted(r.GateDir, from, to, time.Now()); err != nil {
		logger.Warn("sourceformat: could not write the formatted-trees record; a carried pass runs again", "cause", err)
	}
	return commit, false, nil
}

// PutBack writes each of files back under root to its bytes from before the formatting and unstages it.
// Each of files is one of the rewritten files.
// A failure is logged: the files it leaves changed are for the worktree's owner to commit or discard.
func (o Outcome) PutBack(repo *gitrepo.Repo, root string, files []string) {
	for _, file := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(file)), o.Originals[file], 0o644); err != nil {
			logger.Warn("sourceformat: could not put a rewritten file back", "file", file, "cause", err)
		}
	}
	if err := repo.UnstagePaths(files); err != nil {
		logger.Warn("sourceformat: could not unstage the rewritten files", "cause", err)
	}
}

// PutBackUnasked writes each dirty source file outside leave back to its content at HEAD.
// leave holds the rewritten files and every other file that may differ from HEAD for a reason of its own.
// A source file is one a formatter's language holds; any other dirty file is left, since no formatter writes it.
// It returns a note per file it left changed: one HEAD does not hold, or one that cannot be written back.
func (s Step) PutBackUnasked(repo *gitrepo.Repo, leave []string) ([]string, error) {
	dirty, err := verifytree.DirtyPaths(s.Root)
	if err != nil {
		return nil, fmt.Errorf("sourceformat: read the worktree's status after formatting: %w", err)
	}
	var notes []string
	for _, file := range dirty {
		row, ok := s.Languages.RowOfSourceExtension(path.Ext(file))
		if !ok || row.Plan.Formatter == langtable.FormatterNone || slices.Contains(leave, file) {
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
