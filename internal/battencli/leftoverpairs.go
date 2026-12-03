// leftoverpairs.go reads, for the dobby, the pairs no run's own teardown takes.

package battencli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/prreview"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// unreadableOrphanTip keeps one failure episode per orphan candidate whose last commit does not read.
// It is keyed by slug, so a persistent failure logs one Warn, not one line per dobby probe tick.
var unreadableOrphanTip logger.EpisodeSet

// claudeAgentWorktreesDir is the directory below a session's working directory that holds subagent worktrees.
// Claude Code makes one there for each subagent it runs in isolation.
var claudeAgentWorktreesDir = filepath.Join(".claude", "worktrees")

// madeForClaudeSubagent reports whether the worktree at path sits directly in a Claude Code subagent worktree directory.
func madeForClaudeSubagent(path string) bool {
	return strings.HasSuffix(filepath.Dir(filepath.Clean(path)), string(filepath.Separator)+claudeAgentWorktreesDir)
}

// DobbyOrphans lists the hub's orphan pairs.
// An orphan is a task pair on disk that no board entry at boardDir and no batten run directory on the prime names.
// The prime is no pair, and a beam's pair is named by its board entry.
// A worktree Claude Code made for a subagent is no pair either, wherever a session made it.
// A review pair whose pull request GitHub does not report closed or merged is no orphan either;
// once its pull request closes, it is one.
// Each carries the newer commit time of its two branch tips and whether a process registered under its slug lives.
// A worktree that does not resolve, or whose last commit does not read, is left out with one Warn.
func DobbyOrphans(prime *lymcwd.Location, boardDir string) ([]dobbyengine.OrphanView, error) {
	return dobbyOrphans(prime, boardDir, func() (prreview.HeadReader, error) { return prreview.OriginHeads(prime) })
}

// dobbyOrphans is DobbyOrphans over the reader of pull requests heads opens.
// An entry of the review-pair record whose pair does not stand is dropped before any pull request is read.
func dobbyOrphans(prime *lymcwd.Location, boardDir string, heads func() (prreview.HeadReader, error)) ([]dobbyengine.OrphanView, error) {
	worktrees, err := fabricengine.List(prime.WorktreePath())
	if err != nil {
		return nil, err
	}
	tasks, err := boardengine.ReadTasks(boardDir)
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	onBoard := make(map[string]bool, len(tasks))
	for _, task := range tasks {
		onBoard[task.Slug] = true
	}
	var pairs []*lymcwd.Location
	standing := map[string]bool{}
	for _, worktree := range worktrees {
		if worktree.Main || worktree.Prunable || madeForClaudeSubagent(worktree.Path) {
			continue
		}
		pair, err := lymcwd.ResolveWorktree(worktree.Path)
		if err != nil {
			logger.Warn("battencli: a worktree that does not resolve is left out of the orphan pairs", "worktree", worktree.Path, "error", err)
			continue
		}
		pairs = append(pairs, pair)
		standing[pair.WorktreeName] = true
	}
	reviews, err := prreview.ReadRecord(prime.HubPath)
	if err != nil {
		return nil, fmt.Errorf("read the review pairs: %w", err)
	}
	for slug := range reviews.Pairs {
		if !standing[slug] {
			delete(reviews.Pairs, slug)
		}
	}
	for slug := range prreview.OpenReviews(context.Background(), reviews, heads) {
		onBoard[slug] = true
	}
	var orphans []dobbyengine.OrphanView
	for _, pair := range pairs {
		slug := pair.WorktreeName
		if onBoard[slug] {
			continue
		}
		if _, err := os.Stat(shedrun.RunDir(prime, slug)); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read the batten run directory of %s: %w", slug, err)
		}
		lastCommit, err := fabricengine.PairLastCommit(pair)
		if err != nil {
			unreadableOrphanTip.Fail(slug, "battencli: a pair whose last commit does not read is left out of the orphan pairs", "slug", slug, "error", err)
			continue
		}
		unreadableOrphanTip.Recover(slug, "battencli: a pair's last commit reads again and it is listed as an orphan again", "slug", slug)
		live, err := runproc.List(fabriclayout.RunProcDir(prime.HubPath), slug)
		if err != nil {
			return nil, fmt.Errorf("read the processes of %s: %w", slug, err)
		}
		orphans = append(orphans, dobbyengine.OrphanView{Slug: slug, LastCommit: lastCommit, ProcessLive: len(live) > 0, ReviewPullRequest: reviews.Pairs[slug].Number})
	}
	return orphans, nil
}
