// pusherfamily_integration_test.go holds the pusher family's parallel broad test over one copy of the one-pair hub.
// It covers the pusher verb at a held lock, the target a resume's pusher start hands over and the rescue seam's branches.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// holdPusherLock takes the pusher lock of target for the rest of the test.
func holdPusherLock(t *testing.T, target runpusher.Target) {
	t.Helper()
	path := runpusher.LockPath(target)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("create the pusher lock directory: %v", err)
	}
	held, acquired, err := lock.TryAcquireWriteLock(path)
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(%s) = %v, %v; want the lock", path, acquired, err)
	}
	t.Cleanup(func() { _ = held.Release() })
}

// TestPusher_SeamsOverAHubWithOnePair drives the pusher seams of loomcli over one copy of the one-pair hub.
// The steps run in order over the one copy:
// the target a resume's pusher start hands over, which branch the rescue seam pushes for each attempt,
// and the pusher verb's exit at a held lock.
// The verb step runs last, since it commits to the pair's records.
func TestPusher_SeamsOverAHubWithOnePair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = hubforge.TemplatePairSlug
	h := hubforge.CopyHub(t, pairHubShape)
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s) = %v; want nil", slug, err)
	}

	t.Run("RunStartHandsOverThePairAndThePrimeTargets", func(t *testing.T) {
		var started []runpusher.Target
		start := func(target runpusher.Target) (bool, error) {
			started = append(started, target)
			return false, nil
		}
		startRunPusher(pair, slug, start)
		startRunPusher(h.Location, slug, start)

		want := []runpusher.Target{{Location: pair, Slug: slug, Pair: true}, {Location: h.Location}}
		if !slices.Equal(started, want) {
			t.Errorf("targets = %+v; want %+v", started, want)
		}
	})

	t.Run("RescueKeepsOneBranchUntilTheTipIsRewritten", func(t *testing.T) {
		code := pair.WorktreePath()
		now := time.Date(2026, 12, 7, 10, 15, 0, 0, time.UTC)
		rescue := rescueRunTips(pair, func() time.Time { return now })
		attempt := func() rescued {
			t.Helper()
			pushed, err := rescue([]string{fabriclayout.RepoCode})
			if err != nil || len(pushed) != 1 {
				t.Fatalf("rescue(code) = %+v, %v; want one rescue branch", pushed, err)
			}
			now = now.Add(time.Hour)
			return pushed[0]
		}

		gitkit.CommitFile(t, code, "work.txt", "work\n", "work")
		first := attempt()
		gitkit.CommitFile(t, code, "more.txt", "more\n", "more")
		second := attempt()
		gitkit.Git(t, code, "commit", "--quiet", "--amend", "-m", "amended")
		third := attempt()

		if !first.opened || second.opened || !third.opened {
			t.Errorf("opened = %t, %t, %t; want true, false, true", first.opened, second.opened, third.opened)
		}
		if second.Name != first.Name || third.Name == first.Name {
			t.Errorf("rescue branches = %s, %s, %s; want the first kept and a new one over the rewrite", first.Name, second.Name, third.Name)
		}
		entry, _, err := pushledger.Read(pair.HubPath, pushledger.RecordsKey(fabricengine.RecordsWorktree(pair)))
		if err != nil || len(entry.Rescues) != 1 || entry.Rescues[0] != third.Rescue {
			t.Errorf("ledger rescues = %+v, %v; want %+v alone", entry.Rescues, err, third.Rescue)
		}
	})

	t.Run("PushNowWakesAndExitsAtAHeldLock", func(t *testing.T) {
		target, err := runpusher.TargetOf(pair, slug)
		if err != nil {
			t.Fatalf("TargetOf(%s) = %v; want nil", slug, err)
		}
		holdPusherLock(t, target)
		holdPusherLock(t, runpusher.BoardTarget(h.Location))
		boardDir := fabriclayout.BoardDir(h.Location.HubPath)

		// heldLockOutput is what the pusher prints when it leaves the push to the pusher holding the lock.
		const heldLockOutput = `{"declined":"another pusher holds the target's lock and pushes it","ok":true}` + "\n"
		run := func(flags fabriclayout.PusherFlags) {
			t.Helper()
			var out bytes.Buffer
			line := fabriclayout.PusherCommand(flags)
			// The loom command is the root here, so the line's leading "loom" is dropped.
			if code := clihelp.ExecuteIn(Command(), boardDir, &out, line[1:]); code != 0 || out.String() != heldLockOutput {
				t.Fatalf("lym %q = %d, %q; want 0, %q", line, code, out.String(), heldLockOutput)
			}
		}

		records := fabricengine.RecordsWorktree(pair)
		if err := os.WriteFile(filepath.Join(records, "_lym", "unpushed.txt"), []byte("unpushed\n"), 0o644); err != nil {
			t.Fatalf("write a records file: %v", err)
		}
		if _, committed, err := fabricengine.NewBolt(records).Commit("unpushed", fabricengine.SyncOptions{}); err != nil || !committed {
			t.Fatalf("commit the records = %v, %v; want a commit", committed, err)
		}

		run(fabriclayout.PusherFlags{Worktree: pair.WorktreePath(), Slug: slug, PushNow: true})
		entry, found, err := pushledger.Read(h.Location.HubPath, pushledger.RecordsKey(records))
		if err != nil || !found || !entry.PushNow || entry.Worktree != pair.WorktreePath() || entry.Slug != slug {
			t.Errorf("entry = %+v, %v, %v; want the push-now mark on the pair's entry", entry, found, err)
		}
		if unpushed, err := gitrepo.New(records).HasUnpushed(); err != nil || !unpushed {
			t.Errorf("HasUnpushed() = %v, %v; want the commit still unpushed", unpushed, err)
		}

		run(fabriclayout.PusherFlags{Worktree: boardDir, Board: true})
		if entry, found, err := pushledger.Read(h.Location.HubPath, pushledger.BoardKey); err != nil || found {
			t.Errorf("board entry = %+v, %v, %v; want none", entry, found, err)
		}
	})
}
