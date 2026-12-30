// syncflow_test.go drives the board's sync end to end on one hub.
// It covers the commit, the push and push ledger, the skip flags, the locks and the files kept out of the commit.

package boardengine_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSyncFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	work := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."}).PrimeRecords()
	hubPath := filepath.Dir(work)
	// The template's records repository stays unpushed, so this copy has no upstream of its own yet.
	gitkit.Git(t, work, "push", "-u", "origin", "HEAD")

	sync := func(t *testing.T, skipGit, skipPush bool) {
		t.Helper()
		if err := boardengine.Sync(context.Background(), work, skipGit, skipPush); err != nil {
			t.Fatalf("Sync(skipGit=%v, skipPush=%v) error = %v; want nil", skipGit, skipPush, err)
		}
	}
	// wantCounts asserts how many commits the clone and its origin gained since the counts before.
	wantCounts := func(t *testing.T, localBefore, remoteBefore, localGain, remoteGain int) {
		t.Helper()
		if got := commitCount(t, work, "HEAD"); got != localBefore+localGain {
			t.Errorf("local commits = %d -> %d; want a gain of %d", localBefore, got, localGain)
		}
		if got := commitCount(t, work, "@{u}"); got != remoteBefore+remoteGain {
			t.Errorf("origin commits = %d -> %d; want a gain of %d", remoteBefore, got, remoteGain)
		}
	}
	counts := func(t *testing.T) (local, remote int) {
		t.Helper()
		return commitCount(t, work, "HEAD"), commitCount(t, work, "@{u}")
	}
	wantCleanTree := func(t *testing.T) {
		t.Helper()
		if status := strings.TrimSpace(gitkit.Git(t, work, "status", "--porcelain")); status != "" {
			t.Errorf("working tree not clean after Sync: %q", status)
		}
	}
	holdLock := func(t *testing.T, name string) *lock.FileLock {
		t.Helper()
		path, err := fabricengine.BoltLockPath(work, name)
		if err != nil {
			t.Fatalf("BoltLockPath(%s) error = %v", name, err)
		}
		held, err := lock.AcquireWriteLock(path)
		if err != nil {
			t.Fatalf("AcquireWriteLock(%s) error = %v", path, err)
		}
		return held
	}

	// The steps share one checkout and its origin, so they run serially.
	// Keep the unreachable-origin step last: it leaves origin at a path that does not exist.
	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"ADirtyBoardCommitsPushesAndClearsItsOwedPush", func(t *testing.T) {
			err := pushledger.Update(hubPath, pushledger.BoardKey, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
				return pushledger.Entry{FirstOwed: time.Date(2026, 12, 9, 9, 13, 0, 0, time.UTC), IntervalS: 60}, true, nil
			})
			if err != nil {
				t.Fatalf("seed the board's ledger entry: %v", err)
			}
			local, remote := counts(t)
			dirtyBoardFile(t, work, "tasks.json", `{"tasks":["dirty"]}`)

			sync(t, false, false)

			wantCounts(t, local, remote, 1, 1)
			wantCleanTree(t)
			if entry, found := boardLedgerEntry(t, hubPath); found {
				t.Errorf("board ledger entry after Sync() = %+v; want none", entry)
			}
		}},
		{"ABurstOfWritesCoalescesIntoOneCommit", func(t *testing.T) {
			local, remote := counts(t)
			for i := range 5 {
				dirtyBoardFile(t, work, "tasks.json", `{"tasks":["v`+strconv.Itoa(i)+`"]}`)
			}

			sync(t, false, false)

			wantCounts(t, local, remote, 1, 1)
		}},
		{"ACleanTreeIsANoOp", func(t *testing.T) {
			local, remote := counts(t)

			sync(t, false, false)

			wantCounts(t, local, remote, 0, 0)
		}},
		{"LockFilesAndTheRenderManifestStayUncommitted", func(t *testing.T) {
			dirtyBoardFile(t, work, ".gitignore", "other\n")
			// A write in place would show through the second name, and a stop in the middle of it would lose the lines.
			before := filepath.Join(hubPath, "gitignore-before")
			if err := os.Link(filepath.Join(work, ".gitignore"), before); err != nil {
				t.Fatalf("link .gitignore: %v", err)
			}
			sync(t, false, false)
			if got, err := os.ReadFile(before); err != nil || string(got) != "other\n" {
				t.Errorf("the former .gitignore = %q, %v; want it replaced whole, never written in place", got, err)
			}
			// A second sync must not append the manifest line again.
			dirtyBoardFile(t, work, "tasks.json", `{"tasks":["again"]}`)
			sync(t, false, false)

			got, err := os.ReadFile(filepath.Join(work, ".gitignore"))
			if err != nil {
				t.Fatalf("read .gitignore: %v", err)
			}
			if want := "other\n" + fabriclayout.BoardRenderManifestFile + "\n"; string(got) != want {
				t.Errorf(".gitignore = %q; want %q", got, want)
			}
			tracked := gitkit.Git(t, work, "ls-files")
			if !strings.Contains(tracked, ".gitignore") {
				t.Errorf("tracked files hold no .gitignore:\n%s", tracked)
			}
			if strings.Contains(tracked, ".lock") || strings.Contains(tracked, ".swaplock") {
				t.Errorf("lock files were committed:\n%s", tracked)
			}
		}},
		{"SkipGitIsANoOp", func(t *testing.T) {
			local, remote := counts(t)
			dirtyBoardFile(t, work, "tasks.json", `{"tasks":["skip git"]}`)

			sync(t, true, false)

			wantCounts(t, local, remote, 0, 0)
		}},
		{"SkipPushCommitsLocallyOnly", func(t *testing.T) {
			local, remote := counts(t)
			dirtyBoardFile(t, work, "tasks.json", `{"tasks":["skip push"]}`)

			sync(t, false, true)

			wantCounts(t, local, remote, 1, 0)
		}},
		{"AConcurrentSyncSerializesOnTheBoardPushLock", func(t *testing.T) {
			held := holdLock(t, fabriclayout.BoardPushLockFile)
			dirtyBoardFile(t, work, "tasks.json", `{"tasks":["one"]}`)
			done := make(chan error, 1)
			go func() { done <- boardengine.Sync(context.Background(), work, false, false) }()

			select {
			case err := <-done:
				_ = held.Release()
				t.Fatalf("Sync() returned (err=%v) while the board push lock was externally held; want it to block", err)
			case <-time.After(200 * time.Millisecond):
			}
			if err := held.Release(); err != nil {
				t.Fatalf("Release() error = %v", err)
			}
			if err := <-done; err != nil {
				t.Fatalf("Sync() error = %v; want nil once the external hold releases", err)
			}
		}},
		{"PusherSyncLeavesThePushOwedWhileALockStaysHeld", func(t *testing.T) {
			pusher := boardengine.New(boardengine.Config{Path: work, PushLockWait: 50 * time.Millisecond})
			for _, name := range []string{fabriclayout.BoardPushLockFile, fabriclayout.BoardWriteLockFile} {
				held := holdLock(t, name)
				dirtyBoardFile(t, work, "tasks.json", `{"tasks":["`+name+`"]}`)
				_, remote := counts(t)

				err := pusher.PusherSync(t.Context())

				if !errors.Is(err, fabricengine.ErrPushLockBusy) || !fabricengine.IsPushOwed(err) {
					t.Errorf("PusherSync() with %s held = %v; want an owed failure wrapping ErrPushLockBusy", name, err)
				}
				if got := commitCount(t, work, "@{u}"); got != remote {
					t.Errorf("origin commits after PusherSync() with %s held = %d; want %d", name, got, remote)
				}
				if err := held.Release(); err != nil {
					t.Fatalf("Release(%s) error = %v", name, err)
				}
			}
		}},
		{"ABoardWriteCommitsEveryFileItMadeWithNoLockFile", func(t *testing.T) {
			b := boardengine.New(boardengine.Config{Path: work, Readme: "Home.md", DesignPrefix: "proposal-", Types: []boardengine.Label{{Name: "bug"}}, SkipGit: true})
			if _, err := b.UpsertTask(map[string]any{"slug": "alpha", "title": "Alpha", "kind": "task", "labels": []any{"bug"}}); err != nil {
				t.Fatalf("UpsertTask() error = %v", err)
			}

			sync(t, false, false)

			committed := strings.Fields(gitkit.Git(t, work, "show", "--name-only", "--format=", "HEAD"))
			for _, name := range []string{"board.json", "Home.md", boardengine.BoardDataFile, boardengine.BoardPageFile} {
				if !slices.Contains(committed, name) {
					t.Errorf("sync commit holds %v; want it to hold %s", committed, name)
				}
			}
			wantCleanTree(t)
			entries, err := os.ReadDir(work)
			if err != nil {
				t.Fatalf("ReadDir(%q) error = %v", work, err)
			}
			for _, entry := range entries {
				if name := entry.Name(); strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, ".swaplock") {
					t.Errorf("board root holds lock file %q after a write and a sync; want every lock under the checkout's lock directory", name)
				}
			}
		}},
		{"NothingPendingNeverContactsOrigin", func(t *testing.T) {
			gitkit.Git(t, work, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))

			sync(t, false, false)

			dirtyBoardFile(t, work, "tasks.json", `{"tasks":["offline"]}`)
			if err := boardengine.Sync(context.Background(), work, false, false); err == nil {
				t.Error("Sync() with a pending commit and an unreachable origin = nil; want an error")
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}
