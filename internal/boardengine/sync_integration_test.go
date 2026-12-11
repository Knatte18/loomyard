// sync_integration_test.go covers Sync.
// Sync pushes through Bolt.Push, whose absorbing-lock coalescing loop lives in fabricengine.
// A dirty board still commits and pushes.
// A sync that leaves the board level removes the board's owed push from the hub's push ledger.
// .gitignore ignores the render manifest.
// The absorbing push lock lives in the board checkout's lock directory.
// No lock file is left beside the board's files.
// skipPush still commits locally without advancing the remote.
// The background pusher's sync waits on a held push lock or board write lock only for a bounded time.
// The board and bare-origin fixture is built inline with gitkit.MustRun.
// Test helpers in another package cannot be imported, so the fixture is local.

package boardengine

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newBareRemote creates a bare git repository for testing.
func newBareRemote(t *testing.T, dir string) string {
	t.Helper()

	bare := filepath.Join(dir, "remote.git")
	if err := os.Mkdir(bare, 0o755); err != nil {
		t.Fatalf("mkdir bare remote: %v", err)
	}
	gitkit.MustRun(t, bare, "git", "init", "--bare", "-b", "main")
	return bare
}

// newBoardRepo creates a fresh board repository whose origin is bareRemote, before any sync has run.
func newBoardRepo(t *testing.T, dir, name, bareRemote string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", name, err)
	}
	gitkit.MustRun(t, path, "git", "init", "-b", "main")
	gitkit.MustRun(t, path, "git", "remote", "add", "origin", bareRemote)
	return path
}

// writeBoardFile creates or overwrites a file to dirty the working tree for Sync.
func writeBoardFile(t *testing.T, dir, name, content string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// bareRemoteHead returns the bare remote's main branch SHA, or "" if nothing was pushed.
func bareRemoteHead(t *testing.T, bareRemote string) string {
	t.Helper()

	stdout, _, code, err := gitexec.RunGit([]string{"--git-dir=.", "rev-parse", "main"}, bareRemote)
	if err != nil {
		t.Fatalf("git rev-parse main (bare) error = %v", err)
	}
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

// syncFixture is the one bare remote and board repository the steps of TestSync_Scenario share.
type syncFixture struct {
	bareRemote string
	boardPath  string
}

// TestSync_Scenario runs Sync's contract against one board repository and bare remote, in the order below.
// It calls t.Parallel and no step does: the steps share the one repository, so they run serially.
// The skip-push step runs first because it asserts the remote is still empty.
// Each later step relies on the repository the earlier steps left behind.
// The board-write step runs last because it replaces the files the earlier steps wrote.
func TestSync_Scenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	container := t.TempDir()
	bareRemote := newBareRemote(t, container)
	fixture := &syncFixture{bareRemote: bareRemote, boardPath: newBoardRepo(t, container, "board", bareRemote)}

	steps := []struct {
		name string
		run  func(t *testing.T, f *syncFixture)
	}{
		{"SkipPush_CommitsLocallyButDoesNotPush", stepSyncSkipPushCommitsLocallyButDoesNotPush},
		{"DirtyBoard_CommitsAndPushes", stepSyncDirtyBoardCommitsAndPushes},
		{"GitignoreIgnoresManifest", stepSyncGitignoreIgnoresManifest},
		{"ConcurrentCallSerializesOnBoardPushLock", stepSyncConcurrentCallSerializesOnBoardPushLock},
		{"PusherSyncLeavesThePushOwedWhileThePushLockStaysHeld", stepPusherSyncLeavesThePushOwedWhileThePushLockStaysHeld},
		{"PusherSyncLeavesThePushOwedWhileTheWriteLockStaysHeld", stepPusherSyncLeavesThePushOwedWhileTheWriteLockStaysHeld},
		{"BoardWrite_CommitsBoardJSONWithNoLockFile", stepSyncBoardWriteCommitsBoardJSONWithNoLockFile},
	}
	for _, step := range steps {
		if !t.Run(step.name, func(t *testing.T) { step.run(t, fixture) }) {
			return
		}
	}
}

// TestSync_CommitsEveryFileTheRenderOfABoardWriteMade asserts what the sync commit after a board write holds.
// It holds the files the render made: the README, board-data.js and board.html.
func TestSync_CommitsEveryFileTheRenderOfABoardWriteMade(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	container := t.TempDir()
	boardPath := newBoardRepo(t, container, "board", newBareRemote(t, container))
	board := New(Config{Path: boardPath, Readme: "README.md", DesignPrefix: "design-", Types: []Label{{Name: "bug"}}, SkipGit: true})
	if _, err := board.UpsertTask(map[string]any{"slug": "alpha", "title": "Alpha", "kind": "task", "labels": []any{"bug"}}); err != nil {
		t.Fatalf("UpsertTask: %v", err)
	}

	if err := Sync(boardPath, false, true); err != nil {
		t.Fatalf("Sync: %v", err)
	}

	committed := strings.Fields(gitkit.Git(t, boardPath, "show", "--name-only", "--format=", "HEAD"))
	for _, name := range []string{"README.md", BoardDataFile, BoardPageFile} {
		if !slices.Contains(committed, name) {
			t.Errorf("sync commit holds %v; want it to hold %s", committed, name)
		}
	}
}

// stepSyncSkipPushCommitsLocallyButDoesNotPush asserts skipPush commits locally but doesn't push.
func stepSyncSkipPushCommitsLocallyButDoesNotPush(t *testing.T, f *syncFixture) {
	writeBoardFile(t, f.boardPath, "tasks.json", `{"tasks":[]}`)

	if err := Sync(f.boardPath, false, true); err != nil {
		t.Fatalf("Sync() (skipPush) error = %v; want nil", err)
	}

	if got := bareRemoteHead(t, f.bareRemote); got != "" {
		t.Errorf("bare remote main after skipPush Sync() = %q; want \"\" (nothing pushed)", got)
	}

	stdout, stderr, code, err := gitexec.RunGit([]string{"log", "--oneline"}, f.boardPath)
	if err != nil {
		t.Fatalf("git log error = %v", err)
	}
	if code != 0 {
		t.Fatalf("git log exited %d: %s", code, stderr)
	}
	if strings.TrimSpace(stdout) == "" {
		t.Fatal("git log --oneline after skipPush Sync() = \"\"; want a local commit")
	}
}

// stepSyncDirtyBoardCommitsAndPushes asserts a dirty board commits and pushes.
// The push leaves the board level, so it also removes the board's entry from the hub's push ledger.
// The entry stands as a pusher that never pushed leaves it.
func stepSyncDirtyBoardCommitsAndPushes(t *testing.T, f *syncFixture) {
	hubPath := filepath.Dir(f.boardPath)
	owedSince := time.Date(2026, 12, 9, 9, 13, 0, 0, time.UTC)
	err := pushledger.Update(hubPath, pushledger.BoardKey, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		return pushledger.Entry{FirstOwed: owedSince, IntervalS: 60}, true, nil
	})
	if err != nil {
		t.Fatalf("seed the board's ledger entry: %v", err)
	}
	writeBoardFile(t, f.boardPath, "tasks.json", `{"tasks":["dirty"]}`)

	if err := Sync(f.boardPath, false, false); err != nil {
		t.Fatalf("Sync() error = %v; want nil", err)
	}

	if got := bareRemoteHead(t, f.bareRemote); got == "" {
		t.Fatal("bare remote main after Sync() = \"\"; want the dirty commit pushed")
	}
	if entry, found, err := pushledger.Read(hubPath, pushledger.BoardKey); err != nil || found {
		t.Errorf("board ledger entry after Sync() = %+v, %v, %v; want none", entry, found, err)
	}
}

// stepSyncGitignoreIgnoresManifest asserts Sync appends the render manifest entry to a .gitignore that lacks it.
func stepSyncGitignoreIgnoresManifest(t *testing.T, f *syncFixture) {
	gitignorePath := filepath.Join(f.boardPath, ".gitignore")
	writeBoardFile(t, f.boardPath, ".gitignore", "other\n")

	if err := Sync(f.boardPath, false, false); err != nil {
		t.Fatalf("Sync() error = %v; want nil", err)
	}

	got, err := os.ReadFile(gitignorePath)
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	if want := "other\n" + renderManifestFile + "\n"; string(got) != want {
		t.Errorf(".gitignore = %q; want %q", got, want)
	}
}

// stepSyncConcurrentCallSerializesOnBoardPushLock asserts concurrent Sync calls serialize on the board push lock.
func stepSyncConcurrentCallSerializesOnBoardPushLock(t *testing.T, f *syncFixture) {
	pushLockPath, err := fabricengine.BoltLockPath(f.boardPath, fabriclayout.BoardPushLockFile)
	if err != nil {
		t.Fatalf("BoltLockPath() error = %v", err)
	}
	held, err := lock.AcquireWriteLock(pushLockPath)
	if err != nil {
		t.Fatalf("AcquireWriteLock() error = %v", err)
	}

	done := make(chan error, 1)
	go func() {
		writeBoardFile(t, f.boardPath, "tasks.json", `{"tasks":["one"]}`)
		done <- Sync(f.boardPath, false, false)
	}()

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
}

// stepPusherSyncLeavesThePushOwedWhileThePushLockStaysHeld asserts the background pusher's sync waits on a held lock.
// It waits only for its bounded wait, then returns an owed failure with nothing pushed.
func stepPusherSyncLeavesThePushOwedWhileThePushLockStaysHeld(t *testing.T, f *syncFixture) {
	pushLockPath, err := fabricengine.BoltLockPath(f.boardPath, fabriclayout.BoardPushLockFile)
	if err != nil {
		t.Fatalf("BoltLockPath() error = %v", err)
	}
	held, err := lock.AcquireWriteLock(pushLockPath)
	if err != nil {
		t.Fatalf("AcquireWriteLock() error = %v", err)
	}
	t.Cleanup(func() { _ = held.Release() })
	writeBoardFile(t, f.boardPath, "tasks.json", `{"tasks":["held"]}`)
	remoteBefore := bareRemoteHead(t, f.bareRemote)

	err = New(Config{Path: f.boardPath, PushLockWait: 50 * time.Millisecond}).PusherSync()

	if !errors.Is(err, fabricengine.ErrPushLockBusy) || !fabricengine.IsPushOwed(err) {
		t.Errorf("PusherSync() with the push lock held = %v; want an owed failure wrapping ErrPushLockBusy", err)
	}
	if got := bareRemoteHead(t, f.bareRemote); got != remoteBefore {
		t.Errorf("bare remote main after PusherSync() = %q; want it unchanged at %q", got, remoteBefore)
	}
}

// stepPusherSyncLeavesThePushOwedWhileTheWriteLockStaysHeld asserts the pusher's sync waits on a held board write lock.
// It waits only for its bounded wait, then returns an owed failure with nothing pushed.
func stepPusherSyncLeavesThePushOwedWhileTheWriteLockStaysHeld(t *testing.T, f *syncFixture) {
	writeLockPath, err := fabricengine.BoltLockPath(f.boardPath, writeLockFile)
	if err != nil {
		t.Fatalf("BoltLockPath() error = %v", err)
	}
	held, err := lock.AcquireWriteLock(writeLockPath)
	if err != nil {
		t.Fatalf("AcquireWriteLock() error = %v", err)
	}
	t.Cleanup(func() { _ = held.Release() })
	writeBoardFile(t, f.boardPath, "tasks.json", `{"tasks":["write lock held"]}`)
	remoteBefore := bareRemoteHead(t, f.bareRemote)

	err = New(Config{Path: f.boardPath, PushLockWait: 50 * time.Millisecond}).PusherSync()

	if !errors.Is(err, fabricengine.ErrPushLockBusy) || !fabricengine.IsPushOwed(err) {
		t.Errorf("PusherSync() with the board write lock held = %v; want an owed failure wrapping ErrPushLockBusy", err)
	}
	if got := bareRemoteHead(t, f.bareRemote); got != remoteBefore {
		t.Errorf("bare remote main after PusherSync() = %q; want it unchanged at %q", got, remoteBefore)
	}
}

// stepSyncBoardWriteCommitsBoardJSONWithNoLockFile asserts Sync commits the board.json a board write made.
// It then checks the tree is clean, with no lock file beside the board's files.
func stepSyncBoardWriteCommitsBoardJSONWithNoLockFile(t *testing.T, f *syncFixture) {
	b := New(Config{Path: f.boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: []Label{{Name: "bug"}}, SkipGit: true})
	if _, err := b.UpsertTask(map[string]any{"slug": "alpha", "title": "Alpha", "kind": "task", "labels": []any{"bug"}}); err != nil {
		t.Fatalf("UpsertTask() error = %v", err)
	}
	if err := Sync(f.boardPath, false, false); err != nil {
		t.Fatalf("Sync() after the write error = %v", err)
	}

	tracked, _, _, err := gitexec.RunGit([]string{"ls-files"}, f.boardPath)
	if err != nil {
		t.Fatalf("git ls-files error = %v", err)
	}
	if !strings.Contains(tracked, boardFile) {
		t.Errorf("tracked files = %q; want %s committed", tracked, boardFile)
	}
	status, _, _, err := gitexec.RunGit([]string{"status", "--porcelain"}, f.boardPath)
	if err != nil {
		t.Fatalf("git status error = %v", err)
	}
	if strings.TrimSpace(status) != "" {
		t.Errorf("working tree not clean after Sync: %q", status)
	}
	entries, err := os.ReadDir(f.boardPath)
	if err != nil {
		t.Fatalf("ReadDir(%q) error = %v", f.boardPath, err)
	}
	for _, entry := range entries {
		if name := entry.Name(); strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, swapLockSuffix) {
			t.Errorf("board root holds lock file %q after a write and a sync; want every lock under the checkout's lock directory", name)
		}
	}
}
