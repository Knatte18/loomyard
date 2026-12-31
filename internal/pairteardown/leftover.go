// leftover.go removes the pairs no run's own pair removal takes:
// the local pair of a run this machine handed over, an orphan pair that no board entry or batten record names,
// and the bench pairs a run's darn writer made.

package pairteardown

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// ErrSubmoduleWork is wrapped by the refusal to remove a pair whose submodules hold work found nowhere else.
var ErrSubmoduleWork = errors.New("its removal would lose work")

// submoduleWorkError says that the pair of slug stays, and names the work only its submodules hold and how to save it.
type submoduleWorkError struct {
	slug string
	work string
}

// Error implements error.
func (e *submoduleWorkError) Error() string {
	return fmt.Sprintf("pairteardown: the pair %q stays, since %v: %s", e.slug, ErrSubmoduleWork, e.work)
}

// Unwrap returns ErrSubmoduleWork.
func (e *submoduleWorkError) Unwrap() error { return ErrSubmoduleWork }

// RemoveHandedOverPair removes the local pair of slug, a run this machine handed over to the machine that owns it now.
// It ends this machine's processes for the run and the pair's session,
// which stays live when the hand-over ran inside the pair.
// The removal is local: it takes no origin step and writes no board or batten record, so a hold does not stop it.
// It removes a dirty pair too, since the hand-over archived the pair's tips.
// A pair whose submodules hold work found nowhere else is left standing, with an error naming the submodule.
// When the work is there at the start, the pair's processes and session are left untouched.
func RemoveHandedOverPair(prime *lymcwd.Location, slug string) (Result, error) {
	if err := refuseOverSubmoduleWork(prime, slug); err != nil {
		return Result{}, err
	}
	if err := EndSubjectProcesses(prime, slug, false); err != nil {
		return Result{}, fmt.Errorf("pairteardown: remove the handed-over pair %q: end its processes: %w", slug, err)
	}
	td, err := New(prime)
	if err != nil {
		return Result{}, err
	}
	request := Request{Slug: slug, Local: true, Force: true, Verdict: fabriclayout.EntryOwnedElsewhere}
	session, err := td.EndSession(context.Background(), request)
	if err != nil {
		return Result{Session: session}, err
	}
	removal, err := td.RemovePair(request)
	return Result{Session: session, Removal: removal}, err
}

// RemoveOrphanPair tears down the pair of slug.
// No board entry or batten record names the pair.
// It first archives the pair's code and records tips that origin lacks under owner archive tags pushed to origin.
// It commits the pair's uncommitted files onto the archived tip.
// With no origin remote the tags stay in the local repositories.
// It then ends the pair's session and removes the pair, leaving its branches on origin and settling no board claim.
// A failed archive removes nothing.
// A pair whose submodules hold work found nowhere else is left standing, with an error naming the submodule.
// A review pair is archived nowhere on origin:
// its uncommitted paths are kept under a local snapshot tag and its records under a local set-aside tag.
func RemoveOrphanPair(ctx context.Context, prime *lymcwd.Location, slug string) (Result, error) {
	if err := requireStillOrphan(prime, slug); err != nil {
		return Result{}, err
	}
	if err := refuseOverSubmoduleWork(prime, slug); err != nil {
		return Result{}, err
	}
	td, err := New(prime)
	if err != nil {
		return Result{}, err
	}
	request := Request{Slug: slug, Force: true, LeaveClaim: true, Verdict: fabriclayout.EntryEnded}
	review, err := IsReview(prime, slug)
	if err != nil {
		return Result{}, err
	}
	if review {
		request.Snapshot = true
		return td.Run(ctx, request)
	}
	pair, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return Result{}, fmt.Errorf("pairteardown: locate the orphan pair %q: %w", slug, err)
	}
	archive := []fabricengine.OwnerArchivePair{{Slug: slug, Pair: pair, CommitUncommitted: true}}
	if _, err := fabricengine.ArchiveOwnerTips(ctx, prime.HubPath, archive); err != nil {
		return Result{}, fmt.Errorf("pairteardown: archive the tips of the orphan pair %q: %w", slug, err)
	}
	return td.Run(ctx, request)
}

// RemoveBenchPairs tears down every bench pair of the task taskSlug in the hub and returns their slugs.
// A darn writer makes such pairs for its own bench, forked from its task worktree.
// Each pair's live processes are ended first.
// Its tips that origin lacks are then archived under owner archive tags pushed to origin.
// Its uncommitted files are committed onto the archived tip.
// With no origin remote the tags stay in the local repositories.
// The pair is then torn down with force.
// Its branches stay on origin and no board claim is settled.
// A pair whose slug a board entry or a batten run directory names is another run's and is left standing.
// A half-removed pair, one git lists as prunable or whose worktree does not resolve, is left with a warning.
// So is a pair whose submodules hold work found nowhere else, with its processes ended.
// The first failure returns with the slugs removed before it; a re-run removes the rest.
// ctx is the context of the teardowns, and the archive's calls to origin go through the network gate network carries.
func RemoveBenchPairs(ctx, network context.Context, prime *lymcwd.Location, taskSlug string) ([]string, error) {
	worktrees, err := fabricengine.List(prime.WorktreePath())
	if err != nil {
		return nil, fmt.Errorf("pairteardown: list the hub's pairs for the bench pairs of %q: %w", taskSlug, err)
	}
	var removed []string
	for _, worktree := range worktrees {
		if worktree.Main {
			continue
		}
		name := filepath.Base(worktree.Path)
		if worktree.Prunable {
			warnHalfRemovedBenchPair(taskSlug, name, "git lists it as prunable")
			continue
		}
		pair, err := lymcwd.ResolveForCleanup(worktree.Path)
		if err != nil {
			warnHalfRemovedBenchPair(taskSlug, name, err.Error())
			continue
		}
		if !darnengine.IsBenchPairSlug(taskSlug, pair.WorktreeName) {
			continue
		}
		slug := pair.WorktreeName
		reason, err := runNamingReason(prime, slug)
		if err != nil {
			return removed, err
		}
		if reason != "" {
			logger.Info("pairteardown: a pair with a bench pair slug belongs to another run and stays", "slug", slug, "task", taskSlug, "reason", reason)
			continue
		}
		td, err := New(prime)
		if err != nil {
			return removed, err
		}
		// The processes end before the archive, so nothing they commit is left out of it.
		if _, err := td.endOwned(slug); err != nil {
			return removed, fmt.Errorf("pairteardown: end the processes of the bench pair %q: %w", slug, err)
		}
		work, err := submoduleWork(prime, slug)
		if err != nil {
			return removed, err
		}
		if work != "" {
			logger.Warn("pairteardown: a bench pair is left standing, since removing it would lose work only its submodules hold", "slug", slug, "task", taskSlug, "work", work)
			continue
		}
		archive := []fabricengine.OwnerArchivePair{{Slug: slug, Pair: pair, CommitUncommitted: true}}
		if _, err := fabricengine.ArchiveOwnerTips(network, prime.HubPath, archive); err != nil {
			return removed, fmt.Errorf("pairteardown: archive the tips of the bench pair %q: %w", slug, err)
		}
		if _, err := td.Run(ctx, Request{Slug: slug, Force: true, LeaveClaim: true, Verdict: fabriclayout.EntryEnded}); err != nil {
			return removed, fmt.Errorf("pairteardown: remove the bench pair %q: %w", slug, err)
		}
		removed = append(removed, slug)
	}
	return removed, nil
}

// warnHalfRemovedBenchPair warns that the worktree name stays, when name is a bench pair slug of the task taskSlug.
func warnHalfRemovedBenchPair(taskSlug, name, reason string) {
	if !darnengine.IsBenchPairSlug(taskSlug, name) {
		return
	}
	logger.Warn("pairteardown: a half-removed bench pair is left; run `lym fabric prune --apply` to clear it", "slug", name, "task", taskSlug, "reason", reason)
}

// submoduleWork returns the work that only the submodules of the pair of slug hold, and how to save it.
// It returns "" when there is none.
func submoduleWork(prime *lymcwd.Location, slug string) (string, error) {
	work, err := fabricengine.PairSubmoduleWork(prime, slug)
	if err != nil {
		return "", fmt.Errorf("pairteardown: look for work in the submodules of the pair %q: %w", slug, err)
	}
	return work, nil
}

// refuseOverSubmoduleWork returns an error naming the work that only the submodules of the pair of slug hold, if any.
// That error is a submoduleWorkError.
func refuseOverSubmoduleWork(prime *lymcwd.Location, slug string) error {
	work, err := submoduleWork(prime, slug)
	if err != nil {
		return err
	}
	if work != "" {
		return &submoduleWorkError{slug: slug, work: work}
	}
	return nil
}

// runNamingReason returns why slug is a run's own pair: a board entry or a batten run directory names it.
// It returns "" when neither does.
func runNamingReason(prime *lymcwd.Location, slug string) (string, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return "", fmt.Errorf("pairteardown: read the board before removing the pair %q: %w", slug, err)
	}
	if slices.ContainsFunc(tasks, func(task boardengine.Task) bool { return task.Slug == slug }) {
		return "a board entry names it", nil
	}
	if _, err := os.Stat(shedrun.RunDir(prime, slug)); err == nil {
		return "a batten run directory names it", nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("pairteardown: read the batten run directory of %q: %w", slug, err)
	}
	return "", nil
}

// requireStillOrphan returns an error when the board, the batten run directory or a registered live process names slug.
func requireStillOrphan(prime *lymcwd.Location, slug string) error {
	reason, err := runNamingReason(prime, slug)
	if err != nil {
		return err
	}
	if reason != "" {
		return fmt.Errorf("pairteardown: %q is no orphan pair: %s", slug, reason)
	}
	live, err := runproc.List(fabriclayout.RunProcDir(prime.HubPath), slug)
	if err != nil {
		return fmt.Errorf("pairteardown: read the processes of %q: %w", slug, err)
	}
	if len(live) > 0 {
		return fmt.Errorf("pairteardown: %q is no idle orphan pair: a process registered under it lives", slug)
	}
	return nil
}
