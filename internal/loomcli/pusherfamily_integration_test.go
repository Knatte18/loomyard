// pusherfamily_integration_test.go holds the pusher family's parallel broad test over one copy of the pair hub.
// It covers the board target's push, the pusher verb at a held lock and the rescue seam's branches.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// TestPusher_SeamsOverAHubWithOnePair drives the pusher seams of loomcli over one copy of the pair hub.
// The steps run in order over the one copy:
// the board target's level read and push, which branch the rescue seam pushes for each attempt,
// and the pusher verb's exit at a held lock.
// The verb step runs last, since it commits to the pair's records and holds the board's pusher lock.
func TestPusher_SeamsOverAHubWithOnePair(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = hubforge.TemplatePairSlug
	h := copyHubTemplate(t, pairHubRegistration)
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s) = %v; want nil", slug, err)
	}

	// The push commits an uncommitted board write, and an unreachable origin leaves it owed with no failed-push record.
	// The step puts the board's origin back for the steps after it.
	t.Run("BoardPushCommitsTheBoardWrite", func(t *testing.T) {
		boardDir := fabriclayout.BoardDir(h.Location.HubPath)
		board := gitrepo.New(boardDir)
		deps := pusherDeps(h.Location, runpusher.BoardTarget(h.Location), prePushCheck{}, nil)

		write := func(name string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(boardDir, name), []byte(name+"\n"), 0o644); err != nil {
				t.Fatalf("write %s to the board: %v", name, err)
			}
		}
		requireAhead := func(want bool, when string) {
			t.Helper()
			if ahead, err := deps.Ahead(); ahead != want || err != nil {
				t.Fatalf("Ahead() %s = %v, %v; want %v, nil", when, ahead, err, want)
			}
		}

		write("first.txt")
		requireAhead(true, "with an uncommitted write")
		if err := deps.Push(); err != nil {
			t.Fatalf("Push() = %v; want nil", err)
		}
		requireAhead(false, "after the push")
		head, err := board.CurrentSHA()
		if err != nil {
			t.Fatalf("CurrentSHA() = %v; want nil", err)
		}
		branch, err := board.CurrentBranch()
		if err != nil {
			t.Fatalf("CurrentBranch() = %v; want nil", err)
		}
		if got, err := gitrepo.NewBare(h.RecordsBare).ResolveSHA("refs/heads/" + branch); err != nil || got != head {
			t.Errorf("origin's board = %q, %v; want the pushed commit %q", got, err, head)
		}

		// git refuses this URL with `connection refused`, which reads as a transport failure.
		originURL := strings.TrimSpace(gitkit.Git(t, boardDir, "config", "--get", "remote.origin.url"))
		t.Cleanup(func() { gitkit.Git(t, boardDir, "remote", "set-url", "origin", originURL) })
		gitkit.AllowHTTPTransport(t, boardDir)
		gitkit.Git(t, boardDir, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
		write("second.txt")
		if err := deps.Push(); !fabricengine.IsPushOwed(err) {
			t.Fatalf("Push() over an unreachable origin = %v; want an owed failure", err)
		}
		if uncommitted, err := fabricengine.NewBolt(boardDir).HasUncommitted(); err != nil || uncommitted {
			t.Errorf("HasUncommitted() = %v, %v; want the write committed", uncommitted, err)
		}
		failed, err := fabricengine.ListFailedPushes(h.Location.HubPath)
		if err != nil || slices.ContainsFunc(failed, func(record fabriclayout.FailedPush) bool { return record.Repo == fabriclayout.RepoBolt }) {
			t.Errorf("failed-push records = %+v, %v; want none of the board", failed, err)
		}
		requireAhead(true, "with the commit owed")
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
