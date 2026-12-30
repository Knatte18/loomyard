// fixerformat.go formats the source files a card gate's cold fixer left, before the gate is run again over them.

package gatecli

import (
	"context"
	"slices"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// settledTree returns two identities of the worktree.
// left is the tree as the fixer left it.
// settled is the tree once the fixer's files are formatted, when the kit formats.
// The two are equal when the formatting changes nothing.
// before is the tree the red run judged.
func (k cardFixerKit) settledTree(ctx context.Context, treeIdentity func(dir string) treeRecord, before treeRecord) (left, settled treeRecord) {
	left = treeIdentity(k.worktreeRoot)
	if k.format != nil && k.format(ctx, before, left) {
		return left, treeIdentity(k.worktreeRoot)
	}
	return left, left
}

// formatFixerEdits formats the source files a cold fixer left.
// It reports whether it rewrote any, or left changed a file a program rewrote without being asked.
// The files are those the fixer's commits changed and every file the worktree holds uncommitted.
// before is the tree the red run judged and after the tree the fixer left, both of the worktree at root.
// A rewritten file that was committed gets a formatting commit of its own, recorded in gateDir;
// when HEAD takes none of that commit, those files are put back.
// A rewritten file with uncommitted changes stays uncommitted.
// A source file a program changed without being asked is written back to HEAD, unless it was already uncommitted.
// The formatting programs run in tent, or outside for a nil one.
// Every failure is logged.
func formatFixerEdits(ctx context.Context, tent *tentrun.Tent, root, gateDir string, before, after treeRecord) bool {
	if before.Tree == "" || after.Tree == "" {
		return false
	}
	repo := gitrepo.New(root)
	files, err := repo.ChangedPaths(before.Tree, after.Tree, gitrepo.DiffQuery{})
	if err != nil {
		logger.Warn("gate run-detached: could not list the files the cold fixer committed, so none is formatted", "root", root, "cause", err)
		return false
	}
	entries, err := repo.Status(gitrepo.StatusQuery{Untracked: gitrepo.UntrackedAll})
	if err != nil {
		logger.Warn("gate run-detached: could not list the uncommitted files, so none the cold fixer left is formatted", "root", root, "cause", err)
		return false
	}
	var uncommitted []string
	for _, entry := range entries {
		uncommitted = append(uncommitted, entry.Path)
	}
	files = append(files, uncommitted...)
	slices.Sort(files)

	languages := langtable.Shipped()
	outcome := sourceformat.Format(ctx, sourceformat.Request{Root: root, Files: slices.Compact(files), Languages: languages, Tent: tent})
	for _, note := range outcome.Notes {
		logger.Warn("gate run-detached: a file the cold fixer left was not formatted", "note", note)
	}
	step := sourceformat.Step{Root: root, Languages: languages}
	unasked, err := step.PutBackUnasked(repo, slices.Concat(outcome.Rewritten, uncommitted))
	if err != nil {
		logger.Warn("gate run-detached: could not look for files a formatter changed unasked", "root", root, "cause", err)
	}
	committed := slices.DeleteFunc(slices.Clone(outcome.Rewritten), func(file string) bool { return slices.Contains(uncommitted, file) })
	if len(committed) > 0 {
		_, unlanded, err := sourceformat.Rewrite{
			Root: root, GateDir: gateDir, Languages: languages,
			Message: sourceformat.CommitMessage, Files: committed, Before: outcome.Originals,
		}.Commit(repo)
		if err != nil {
			logger.Warn("gate run-detached: could not commit the formatting of the files the cold fixer committed", "root", root, "cause", err)
		}
		if unlanded {
			logger.Warn("gate run-detached: HEAD holds no formatting commit, so the files the cold fixer committed are put back", "root", root)
			outcome.PutBack(repo, root, committed)
		}
	}
	return len(outcome.Rewritten) > 0 || len(unasked) > 0
}
