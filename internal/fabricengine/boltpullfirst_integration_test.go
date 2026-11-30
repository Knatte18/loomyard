// boltpullfirst_integration_test.go proves Bolt.PullThenCommitWritten and the gated seed-commit drop it performs.
// The hub is a hubforge hub whose records upstream a second clone moves.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const boltTestLabel = "(0123456789ab production /bin/lym)"

// boltFixture is a hub, its board as a Bolt and the board's branch.
type boltFixture struct {
	t      *testing.T
	hub    *hubforge.Hub
	board  string
	branch string
	bolt   *fabricengine.Bolt
}

func newBoltFixture(t *testing.T) *boltFixture {
	t.Helper()

	hub := hubforge.NewHub(t, ".")
	board := hub.BoardDir()
	return &boltFixture{t: t, hub: hub, board: board, branch: gitkit.CurrentBranch(t, board), bolt: fabricengine.NewBolt(board)}
}

// moveUpstream commits rel on the records upstream from a second clone and returns the new upstream tip.
func (f *boltFixture) moveUpstream(rel, content string) string {
	f.t.Helper()

	other := filepath.Join(f.t.TempDir(), "other")
	gitkit.Git(f.t, filepath.Dir(other), "clone", "--branch", f.branch, f.hub.RecordsBare, other)
	sha := gitkit.CommitFile(f.t, other, rel, content, "upstream: "+rel)
	gitkit.Git(f.t, other, "push", "origin", f.branch)
	return sha
}

// seedCommitLocal commits rel on the board under a labelled seed subject.
func (f *boltFixture) seedCommitLocal(rel, content string) string {
	f.t.Helper()
	return gitkit.CommitFile(f.t, f.board, rel, content, fabriclayout.SeedCommitMessage("stencils", boltTestLabel))
}

func (f *boltFixture) head() string {
	f.t.Helper()
	return gitkit.RevParse(f.t, f.board, "HEAD")
}

// requireCleanBoard fails the test when the board has uncommitted changes or a rebase in progress.
func (f *boltFixture) requireCleanBoard() {
	f.t.Helper()

	if status := gitkit.GitStatusPorcelain(f.t, f.board); status != "" {
		f.t.Errorf("board status = %q, want a clean tree", status)
	}
	for _, state := range []string{"rebase-merge", "rebase-apply"} {
		path := gitkit.Git(f.t, f.board, "rev-parse", "--path-format=absolute", "--git-path", state)
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			f.t.Errorf("stat %s = %v, want no rebase in progress", path, err)
		}
	}
}

// writeOf returns a BoltWrite that writes rel under the board and counts its runs.
func (f *boltFixture) writeOf(rel, content, message string, runs *int) fabricengine.BoltWrite {
	return fabricengine.BoltWrite{
		Message: message,
		Write: func() ([]string, error) {
			*runs++
			path := filepath.Join(f.board, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return nil, err
			}
			return []string{rel}, os.WriteFile(path, []byte(content), 0o644)
		},
	}
}

func kindsOf(rec *fabricengine.Mutations) []fabriclayout.Kind {
	var kinds []fabriclayout.Kind
	for _, m := range rec.Snapshot().Entries() {
		kinds = append(kinds, m.Kind)
	}
	return kinds
}

// TestBolt_PullHeldByAPauseWithoutTheBoardWriteLock covers a pull a pause holds.
// While the pause holds the call, the board write lock is free for another writer.
// Once the pause lifts, the call takes the lock and does its normal work after one wait.
// Serial: it installs the process's network gate.
func TestBolt_PullHeldByAPauseWithoutTheBoardWriteLock(t *testing.T) {
	tiergate.Require(t, 1)
	tests := []struct {
		name string
		run  func(t *testing.T, f *boltFixture)
	}{
		{"Pull", func(t *testing.T, f *boltFixture) {
			skip, detail, err := f.bolt.Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(f.hub.Path))
			if skip != "" || detail != "" || err != nil {
				t.Errorf("Pull() = (%q, %q, %v); want (\"\", \"\", nil)", skip, detail, err)
			}
		}},
		{"PullThenCommitWritten", func(t *testing.T, f *boltFixture) {
			runs := 0
			write := f.writeOf("notes/a.md", "a\n", "write a", &runs)
			res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{write}, fabricengine.NewMutations(f.hub.Path))
			if err != nil || res.Skipped != "" || !res.Committed || runs != 1 {
				t.Errorf("PullThenCommitWritten() = (%+v, %v) with %d writes; want one committed write", res, err, runs)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newBoltFixture(t)
			writeLockPath, err := fabricengine.BoltLockPath(f.board, fabriclayout.BoardWriteLockFile)
			if err != nil {
				t.Fatalf("BoltLockPath: %v", err)
			}
			cover, waits := fabricengine.PauseGateForTest(t, func() {
				held, acquired, err := lock.TryAcquireWriteLock(writeLockPath)
				if err != nil || !acquired {
					t.Errorf("TryAcquireWriteLock while the pause held the call = (%v, %v); want the board write lock free", acquired, err)
					return
				}
				_ = held.Release()
			})
			cover()

			tt.run(t, f)

			if *waits != 1 {
				t.Errorf("gate waits = %d; want 1, before the board write lock", *waits)
			}
		})
	}
}

// TestBolt_PushRecordedRetryHeldByAPauseWithoutTheBoardLocks covers a rejected board push whose replay a pause holds.
// At every wait the pause makes, the board write lock and the board push lock are free for another holder.
// The push then lands the board's commit on top of origin's.
// Serial: it installs the process's network gate.
func TestBolt_PushRecordedRetryHeldByAPauseWithoutTheBoardLocks(t *testing.T) {
	tiergate.Require(t, 1)
	boardkit.InstallReplay(t)
	f := newBoltFixture(t)
	gitkit.CommitFile(t, f.board, "notes/a.md", "a\n", "board change")
	upstream := f.moveUpstream("notes/up.md", "up\n")
	writeLockPath, err := fabricengine.BoltLockPath(f.board, fabriclayout.BoardWriteLockFile)
	if err != nil {
		t.Fatalf("BoltLockPath: %v", err)
	}
	pushLockPath, err := gitrepo.New(f.board).PushLockPath()
	if err != nil {
		t.Fatalf("PushLockPath: %v", err)
	}
	waits := fabricengine.PassingPauseGateForTest(t, func() {
		for name, path := range map[string]string{"board write lock": writeLockPath, "board push lock": pushLockPath} {
			if !fabricengine.LockFreeForTest(t, path) {
				t.Errorf("the %s was held while the pause held a call of the push; want it free", name)
			}
		}
	})

	if err := f.bolt.PushRecorded(fabricengine.SyncOptions{}, fabricengine.NewMutations(f.hub.Path)); err != nil {
		t.Fatalf("PushRecorded: %v", err)
	}

	if *waits == 0 {
		t.Errorf("the pause held no call of the push; want at least one")
	}
	if !gitkit.IsAncestor(t, f.board, upstream, "HEAD") {
		t.Errorf("upstream %s missing under HEAD; want the board commit replayed onto it", upstream)
	}
	if got, want := gitkit.RevParse(t, f.hub.RecordsBare, "refs/heads/"+f.branch), f.head(); got != want {
		t.Errorf("origin tip = %s; want the pushed board tip %s", got, want)
	}
}

// TestBolt_PushRecordedRetryHoldsTheBoardWriteLockForTheReplayAlone covers a rejected board push.
// The retry fetches and waits on a held push lock with the board write lock free.
// The push that follows the replay runs with that lock free too, and lands.
func TestBolt_PushRecordedRetryHoldsTheBoardWriteLockForTheReplayAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	boardkit.InstallReplay(t)
	f := newBoltFixture(t)
	gitkit.CommitFile(t, f.board, "notes/a.md", "a\n", "board change")
	upstream := f.moveUpstream("notes/up.md", "up\n")
	writeLockPath, err := fabricengine.BoltLockPath(f.board, fabriclayout.BoardWriteLockFile)
	if err != nil {
		t.Fatalf("BoltLockPath: %v", err)
	}
	pushLockPath, err := gitrepo.New(f.board).PushLockPath()
	if err != nil {
		t.Fatalf("PushLockPath: %v", err)
	}
	pushLock, err := lock.AcquireWriteLock(pushLockPath)
	if err != nil {
		t.Fatalf("take the push lock: %v", err)
	}
	releasePush := sync.OnceValue(pushLock.Release)
	waiting := fabricengine.AwaitLockWaitForTest(t, pushLockPath)
	// The first push is rejected before the hook, so the hook holds the push that follows the replay.
	held, release := holdPushInPreReceive(t, f.hub.RecordsBare)
	var pushErr error
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		pushErr = f.bolt.PushRecorded(fabricengine.SyncOptions{BackoffSleep: func(time.Duration) {}}, fabricengine.NewMutations(f.hub.Path))
	}()
	t.Cleanup(func() {
		_ = releasePush()
		release()
		<-finished
	})

	select {
	case <-waiting:
	case <-finished:
		t.Fatalf("PushRecorded() = %v with the push lock held; want the retry waiting on it", pushErr)
	case <-time.After(30 * time.Second):
		// The deadline only bounds a failing test.
		t.Fatal("the retry never reached its wait on the push lock")
	}
	if got := gitkit.RevParse(t, f.board, "@{u}"); got != upstream {
		t.Errorf("tracking ref = %s when the retry waited on the push lock; want origin's %s, fetched before the wait", got, upstream)
	}
	if !fabricengine.LockFreeForTest(t, writeLockPath) {
		t.Errorf("the board write lock was held while the retry waited on the push lock; want it free for every board write")
	}
	if err := releasePush(); err != nil {
		t.Fatalf("release the push lock: %v", err)
	}
	requireReachedBefore(t, finished, "the replayed push reached origin's hook", held)
	if !fabricengine.LockFreeForTest(t, writeLockPath) {
		t.Errorf("the board write lock was held while the replayed commits were pushed; want it free for every board write")
	}
	release()
	<-finished

	if pushErr != nil {
		t.Fatalf("PushRecorded: %v", pushErr)
	}
	if got, want := gitkit.RevParse(t, f.hub.RecordsBare, "refs/heads/"+f.branch), f.head(); got != want {
		t.Errorf("origin tip = %s; want the pushed board tip %s", got, want)
	}
}

// entriesOfKind returns the entries of rec's snapshot of the given kind, in order.
func entriesOfKind(rec *fabricengine.Mutations, kind fabriclayout.Kind) []fabriclayout.Mutation {
	var entries []fabriclayout.Mutation
	for _, m := range rec.Snapshot().Entries() {
		if m.Kind == kind {
			entries = append(entries, m)
		}
	}
	return entries
}

func TestBolt_PullThenCommitWritten(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	boardkit.InstallReplay(t)

	stencilPath := fabriclayout.StencilsSubtreeRel() + "/loom/s.md"

	t.Run("a board only behind fast-forwards, then lands each write as its own commit", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// writes names each write: write n puts notes/n.md under the message "write n".
			writes []string
			check  func(t *testing.T, f *boltFixture, res fabriclayout.BoltWriteResult, rec *fabricengine.Mutations)
		}{
			{
				name:   "one write records the advance, the file and the commit",
				writes: []string{"a"},
				check: func(t *testing.T, f *boltFixture, res fabriclayout.BoltWriteResult, rec *fabricengine.Mutations) {
					want := []fabriclayout.Kind{fabriclayout.KindRepoAdvanced, fabriclayout.KindFileWritten, fabriclayout.KindCommitCreated}
					if got := kindsOf(rec); !slices.Equal(got, want) {
						t.Errorf("record kinds = %v, want %v", got, want)
					}
					if got := res.Mutations.Len(); got != len(want) {
						t.Errorf("result record holds %d entries, want %d", got, len(want))
					}
				},
			},
			{
				name:   "two writes land as two commits behind one pull",
				writes: []string{"a", "b"},
				check: func(t *testing.T, f *boltFixture, res fabriclayout.BoltWriteResult, rec *fabricengine.Mutations) {
					if got := gitkit.Git(t, f.board, "log", "--format=%s", "-2"); strings.TrimSpace(got) != "write b\nwrite a" {
						t.Errorf("commit subjects = %q, want write b over write a", got)
					}
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newBoltFixture(t)
				upstream := f.moveUpstream("notes/up.md", "up\n")
				var runs int
				var writes []fabricengine.BoltWrite
				for _, name := range tt.writes {
					writes = append(writes, f.writeOf("notes/"+name+".md", name+"\n", "write "+name, &runs))
				}
				rec := fabricengine.NewMutations(f.hub.Path)

				res, err := f.bolt.PullThenCommitWritten(writes, rec)
				if err != nil {
					t.Fatalf("PullThenCommitWritten: %v", err)
				}
				if res.Skipped != "" || !res.Committed || len(res.SHAs) != len(tt.writes) || runs != len(tt.writes) {
					t.Fatalf("result = %+v after %d write runs, want %d landed commits and no skip", res, runs, len(tt.writes))
				}
				if last := res.SHAs[len(res.SHAs)-1]; last != f.head() {
					t.Errorf("last landed commit = %s, want it at head %s", last, f.head())
				}
				if !gitkit.IsAncestor(t, f.board, upstream, "HEAD") {
					t.Errorf("upstream %s is not under the board's HEAD", upstream)
				}
				tt.check(t, f, res, rec)
			})
		}
	})

	t.Run("seed commits ahead of a moved upstream are dropped and the write runs on the pulled copy", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// arrange commits what the row adds on the board over the old seed commit.
			arrange func(f *boltFixture)
			// write is the row's one write.
			write func(f *boltFixture, runs *int) fabricengine.BoltWrite
			check func(t *testing.T, f *boltFixture, res fabriclayout.BoltWriteResult, rec *fabricengine.Mutations, oldSeed, upstream string)
		}{
			{
				name:    "a rewritten seed path lands as the one commit past upstream and the drop is recorded",
				arrange: func(*boltFixture) {},
				write: func(f *boltFixture, runs *int) fabricengine.BoltWrite {
					return f.writeOf(stencilPath, "new\n", fabriclayout.SeedCommitMessage("stencils", boltTestLabel), runs)
				},
				check: func(t *testing.T, f *boltFixture, res fabriclayout.BoltWriteResult, rec *fabricengine.Mutations, oldSeed, upstream string) {
					if len(res.SHAs) != 1 {
						t.Errorf("result = %+v, want one landed commit", res)
					}
					if got := gitkit.RevListCount(t, f.board, upstream+"..HEAD"); got != 1 {
						t.Errorf("board is %d commits past upstream, want only the rewritten seed commit", got)
					}
					var dropped []string
					for _, m := range rec.Snapshot().Entries() {
						if m.Kind == fabriclayout.KindCommitsDropped {
							dropped = append(dropped, m.Detail)
						}
					}
					if !slices.Equal(dropped, []string{oldSeed}) {
						t.Errorf("commits_dropped details = %v, want [%s]", dropped, oldSeed)
					}
				},
			},
			{
				name: "a labelled seed message touching a path outside the subtrees is kept and replayed",
				arrange: func(f *boltFixture) {
					gitkit.CommitFile(f.t, f.board, "notes/x.md", "x\n", fabriclayout.SeedCommitMessage("stencils", boltTestLabel))
				},
				write: func(f *boltFixture, runs *int) fabricengine.BoltWrite {
					return f.writeOf("notes/a.md", "a\n", "write a", runs)
				},
				check: func(t *testing.T, f *boltFixture, res fabriclayout.BoltWriteResult, rec *fabricengine.Mutations, oldSeed, upstream string) {
					if got := gitkit.Git(t, f.board, "log", "--format=%s", upstream+"..HEAD"); !strings.Contains(got, fabriclayout.SeedCommitMessage("stencils", boltTestLabel)) {
						t.Errorf("commits past upstream = %q, want the out-of-subtree commit replayed under its message", got)
					}
					if got, _ := os.ReadFile(filepath.Join(f.board, "notes", "x.md")); string(got) != "x\n" {
						t.Errorf("notes/x.md = %q, want the replayed commit's content", got)
					}
				},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newBoltFixture(t)
				oldSeed := f.seedCommitLocal(stencilPath, "old\n")
				tt.arrange(f)
				upstream := f.moveUpstream("notes/up.md", "up\n")
				var runs int
				rec := fabricengine.NewMutations(f.hub.Path)

				res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{tt.write(f, &runs)}, rec)
				if err != nil {
					t.Fatalf("PullThenCommitWritten: %v", err)
				}
				if res.Skipped != "" || runs != 1 {
					t.Fatalf("result = %+v after %d write runs, want the seed commit dropped, one write run and no skip", res, runs)
				}
				if gitkit.IsAncestor(t, f.board, oldSeed, "HEAD") {
					t.Errorf("the old seed commit %s survived the drop", oldSeed)
				}
				tt.check(t, f, res, rec, oldSeed, upstream)
			})
		}
	})

	t.Run("a commit of an unrelated path over a moved upstream replays and the write runs", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		gitkit.CommitFile(t, f.board, "notes/local.md", "local\n", "local work")
		upstream := f.moveUpstream("notes/up.md", "up\n")
		var runs int

		res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, fabricengine.NewMutations(f.hub.Path))
		if err != nil {
			t.Fatalf("PullThenCommitWritten: %v", err)
		}
		if res.Skipped != "" || runs != 1 || len(res.SHAs) != 1 {
			t.Fatalf("skipped %q after %d write runs with %d landed commits, want one write and no skip", res.Skipped, runs, len(res.SHAs))
		}
		if got := gitkit.RevListCount(t, f.board, upstream+"..HEAD"); got != 2 {
			t.Errorf("board is %d commits past upstream, want the replayed commit and the write", got)
		}
		if got, _ := os.ReadFile(filepath.Join(f.board, "notes", "local.md")); string(got) != "local\n" {
			t.Errorf("notes/local.md = %q, want the replayed commit's content", got)
		}
	})

	t.Run("a board commit of an unrelated entry over a moved upstream replays and the write runs", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		gitkit.CommitFile(t, f.board, "board.json", boardFileOf(t, boardEntry("a", withBoardTitle("A")), boardEntry("b", withBoardTitle("B"))), "base board")
		gitkit.Git(t, f.board, "push", "origin", f.branch)
		gitkit.CommitFile(t, f.board, "board.json", boardFileOf(t, boardEntry("a", withBoardTitle("A2")), boardEntry("b", withBoardTitle("B"))), "retitle a")
		f.moveUpstream("board.json", boardFileOf(t, boardEntry("a", withBoardTitle("A")), boardEntry("b", withBoardTitle("B2"))))
		var runs int

		res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, fabricengine.NewMutations(f.hub.Path))
		if err != nil {
			t.Fatalf("PullThenCommitWritten: %v", err)
		}
		if res.Skipped != "" || runs != 1 {
			t.Fatalf("skipped %q after %d write runs, want one write and no skip", res.Skipped, runs)
		}
		if got := boardTitles(t, f.board); got["a"] != "A2" || got["b"] != "B2" {
			t.Errorf("board titles = %v, want a=A2 and b=B2", got)
		}
	})

	t.Run("a local commit conflicting with origin skips diverged with the board restored at its tip", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// seed puts a seed commit under the conflicting commit, so the replay drops it and must restore it.
			seed bool
			// wantWayForward reports that the row checks the detail's way forward, which names every commit ahead.
			wantWayForward bool
		}{
			{name: "a non-board commit names the path and the way forward", wantWayForward: true},
			{name: "a replay over a seed commit restores the original tip", seed: true},
		}
		// One capture serves both rows: the logger's sink is global, so a capture per parallel row would replace the other's.
		logs := logcapture.Capture(t)
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				f := newBoltFixture(t)
				if tt.seed {
					f.seedCommitLocal(stencilPath, "seed\n")
				}
				tip := gitkit.CommitFile(t, f.board, "notes/c.md", "local\n", "local work")
				f.moveUpstream("notes/c.md", "remote\n")
				var runs int
				rec := fabricengine.NewMutations(f.hub.Path)

				res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, rec)
				if err != nil {
					t.Fatalf("PullThenCommitWritten: %v", err)
				}
				if res.Skipped != fabriclayout.BoltSkipDiverged || runs != 0 || f.head() != tip {
					t.Errorf("skipped %q, %d writes run, head %s; want diverged, none run, head %s", res.Skipped, runs, f.head(), tip)
				}
				if status := gitkit.GitStatusPorcelain(t, f.board); strings.TrimSpace(status) != "" {
					t.Errorf("board is left dirty after the restore: %q", status)
				}
				if rec.Snapshot().Len() != 0 {
					t.Errorf("a restored replay recorded %v", kindsOf(rec))
				}
				if !tt.wantWayForward {
					return
				}
				// Other parallel tests write to the same sink, so the count is of this board's own detail.
				if got := strings.Count(logs.String(), res.SkipDetail); got != 1 {
					t.Errorf("detail logged %d times, want once", got)
				}
				wayForward := fabricengine.RecordsConflictWayForwardForTest(f.board, f.branch, []string{"notes/c.md"}, []string{tip}, fabricengine.PushStepForTest(fabriclayout.FailedPush{Repo: "bolt"}))
				if !strings.Contains(res.SkipDetail, wayForward) {
					t.Errorf("detail %q does not carry the way forward %q", res.SkipDetail, wayForward)
				}
				if strings.Contains(res.SkipDetail, "pull --rebase") {
					t.Errorf("detail %q still names pull --rebase", res.SkipDetail)
				}
			})
		}
	})

	t.Run("fetch failure skips with nothing written", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		gitkit.Git(t, f.board, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
		var runs int

		res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, fabricengine.NewMutations(f.hub.Path))
		if err != nil {
			t.Fatalf("PullThenCommitWritten: %v", err)
		}
		if res.Skipped != fabriclayout.BoltSkipFetchFailed || runs != 0 || !strings.Contains(res.SkipDetail, "origin") {
			t.Errorf("skipped %q, %d writes run, detail %q; want fetch_failed naming origin and no write", res.Skipped, runs, res.SkipDetail)
		}
	})

	t.Run("a deleted path is committed but not recorded as written, and one HEAD never held is left out", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		gitkit.CommitFile(t, f.board, "notes/old.md", "old\n", "add old")
		write := fabricengine.BoltWrite{
			Message: "replace old",
			Write: func() ([]string, error) {
				if err := os.Remove(filepath.Join(f.board, "notes", "old.md")); err != nil {
					return nil, err
				}
				return []string{"notes/gone.md", "notes/new.md", "notes/old.md"}, os.WriteFile(filepath.Join(f.board, "notes", "new.md"), []byte("new\n"), 0o644)
			},
		}
		rec := fabricengine.NewMutations(f.hub.Path)

		if _, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{write}, rec); err != nil {
			t.Fatalf("PullThenCommitWritten: %v", err)
		}
		if got := gitkit.Git(t, f.board, "show", "--name-status", "--format=", "HEAD"); strings.TrimSpace(got) != "A\tnotes/new.md\nD\tnotes/old.md" {
			t.Errorf("HEAD's changes = %q, want notes/new.md added and notes/old.md deleted", got)
		}
		var written []string
		for _, m := range rec.Snapshot().Entries() {
			if m.Kind == fabriclayout.KindFileWritten {
				written = append(written, m.Target)
			}
		}
		boardRel, err := filepath.Rel(f.hub.Path, f.board)
		if err != nil {
			t.Fatalf("board relative to hub: %v", err)
		}
		if want := []string{filepath.ToSlash(filepath.Join(boardRel, "notes", "new.md"))}; !slices.Equal(written, want) {
			t.Errorf("file_written targets = %v, want %v", written, want)
		}
	})

	t.Run("a write of only a path neither on disk nor in HEAD commits nothing", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		headBefore := f.head()
		write := fabricengine.BoltWrite{
			Message: "write ghost",
			Write:   func() ([]string, error) { return []string{"notes/ghost.md"}, nil },
		}
		rec := fabricengine.NewMutations(f.hub.Path)

		res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{write}, rec)
		if err != nil {
			t.Fatalf("PullThenCommitWritten: %v", err)
		}
		if res.Committed || len(res.SHAs) != 0 || res.Skipped != "" {
			t.Errorf("result = %+v; want no commit and no skip", res)
		}
		if got := f.head(); got != headBefore {
			t.Errorf("HEAD = %q; want it unchanged at %q", got, headBefore)
		}
	})

	t.Run("a board with no upstream writes and commits", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name       string
			fetchFails bool
		}{
			{name: "fetch succeeds"},
			{name: "fetch fails", fetchFails: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				f := newBoltFixture(t)
				gitkit.Git(t, f.board, "branch", "--unset-upstream")
				if tc.fetchFails {
					gitkit.Git(t, f.board, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone"))
				}
				var runs int
				rec := fabricengine.NewMutations(f.hub.Path)

				res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, rec)
				if err != nil {
					t.Fatalf("PullThenCommitWritten: %v", err)
				}
				if res.Skipped != "" || runs != 1 || len(res.SHAs) != 1 || res.SHAs[0] != f.head() {
					t.Errorf("result = %+v after %d write runs, head %s; want one landed commit at head and no skip", res, runs, f.head())
				}
				want := []fabriclayout.Kind{fabriclayout.KindFileWritten, fabriclayout.KindCommitCreated}
				if got := kindsOf(rec); !slices.Equal(got, want) {
					t.Errorf("record kinds = %v, want %v", got, want)
				}
			})
		}
	})

	t.Run("a dirty file outside the touched paths is carried across the drop", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		f.moveUpstream("notes/d.md", "v1\n")
		gitkit.Git(t, f.board, "pull", "--ff-only")
		f.seedCommitLocal(stencilPath, "seed\n")
		f.moveUpstream("notes/up.md", "up\n")
		dirtyPath := filepath.Join(f.board, "notes", "d.md")
		if err := os.WriteFile(dirtyPath, []byte("dirty\n"), 0o644); err != nil {
			t.Fatalf("dirty the file: %v", err)
		}
		var runs int

		res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, fabricengine.NewMutations(f.hub.Path))
		if err != nil {
			t.Fatalf("PullThenCommitWritten: %v", err)
		}
		if res.Skipped != "" || runs != 1 {
			t.Fatalf("skipped %q after %d write runs, want a run", res.Skipped, runs)
		}
		if got, _ := os.ReadFile(dirtyPath); string(got) != "dirty\n" {
			t.Errorf("dirty file = %q, want it carried across the drop", got)
		}
	})

	t.Run("a dirty file on a touched path skips dirty with Bolt unmoved", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		f.seedCommitLocal(stencilPath, "seed\n")
		tip := f.head()
		f.moveUpstream("notes/up.md", "up\n")
		if err := os.WriteFile(filepath.Join(f.board, filepath.FromSlash(stencilPath)), []byte("dirty\n"), 0o644); err != nil {
			t.Fatalf("dirty the file: %v", err)
		}
		var runs int

		res, err := f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, fabricengine.NewMutations(f.hub.Path))
		if err != nil {
			t.Fatalf("PullThenCommitWritten: %v", err)
		}
		if res.Skipped != fabriclayout.BoltSkipDirty || runs != 0 || f.head() != tip {
			t.Errorf("skipped %q, %d writes run, head %s; want dirty, none run, head %s", res.Skipped, runs, f.head(), tip)
		}
		if !strings.Contains(res.SkipDetail, "lym board sync") {
			t.Errorf("detail %q does not name lym board sync", res.SkipDetail)
		}
	})

	t.Run("a held push lock delays the drop and the write, with the fetch done and the board write lock free", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		f.seedCommitLocal(stencilPath, "old\n")
		tip := f.head()
		upstream := f.moveUpstream("notes/up.md", "up\n")
		pushLockPath, err := gitrepo.New(f.board).PushLockPath()
		if err != nil {
			t.Fatalf("locate the push lock: %v", err)
		}
		writeLockPath, err := fabricengine.BoltLockPath(f.board, fabriclayout.BoardWriteLockFile)
		if err != nil {
			t.Fatalf("locate the board write lock: %v", err)
		}
		pushLock, err := lock.AcquireWriteLock(pushLockPath)
		if err != nil {
			t.Fatalf("take the push lock: %v", err)
		}
		releasePush := sync.OnceValue(pushLock.Release)
		var runs int
		var pullErr error
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			_, pullErr = f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, fabricengine.NewMutations(f.hub.Path))
		}()
		t.Cleanup(func() {
			_ = releasePush()
			<-finished
		})

		// The pull fetches before it waits on the push lock, so the moved tracking ref is the signal that it waits.
		// A pull that waited on the lock before fetching never moves the ref while the lock is held.
		deadline := time.Now().Add(10 * time.Second)
		for gitkit.RevParse(t, f.board, "@{u}") != upstream {
			if time.Now().After(deadline) {
				t.Fatalf("the tracking ref never reached upstream %s while the push lock was held; want the fetch done before the wait on the lock", upstream)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !fabricengine.LockFreeForTest(t, writeLockPath) {
			t.Errorf("the board write lock was held while the pull waited on the push lock; want it free for every board write")
		}
		if f.head() != tip {
			t.Errorf("head moved to %s while the push lock was held, want %s", f.head(), tip)
		}
		if err := releasePush(); err != nil {
			t.Fatalf("release the push lock: %v", err)
		}
		<-finished
		if pullErr != nil {
			t.Fatalf("PullThenCommitWritten: %v", pullErr)
		}
		if !gitkit.IsAncestor(t, f.board, upstream, "HEAD") || runs != 1 {
			t.Errorf("after release: upstream under HEAD = false or %d write runs, want the drop and one write", runs)
		}
	})

	t.Run("a held board write lock delays the write, with the push lock free", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		upstream := f.moveUpstream("notes/up.md", "up\n")
		pushLockPath, err := gitrepo.New(f.board).PushLockPath()
		if err != nil {
			t.Fatalf("locate the push lock: %v", err)
		}
		writeLockPath, err := fabricengine.BoltLockPath(f.board, fabriclayout.BoardWriteLockFile)
		if err != nil {
			t.Fatalf("locate the board write lock: %v", err)
		}
		writeLock, err := lock.AcquireWriteLock(writeLockPath)
		if err != nil {
			t.Fatalf("take the board write lock: %v", err)
		}
		releaseWrite := sync.OnceValue(writeLock.Release)
		waiting := fabricengine.AwaitLockWaitForTest(t, writeLockPath)
		var runs int
		var pullErr error
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			_, pullErr = f.bolt.PullThenCommitWritten([]fabricengine.BoltWrite{f.writeOf("notes/a.md", "a\n", "write a", &runs)}, fabricengine.NewMutations(f.hub.Path))
		}()
		t.Cleanup(func() {
			_ = releaseWrite()
			<-finished
		})

		select {
		case <-waiting:
		case <-finished:
			t.Fatalf("PullThenCommitWritten() = %v with the board write lock held; want it waiting on the lock", pullErr)
		case <-time.After(30 * time.Second):
			// The deadline only bounds a failing test.
			t.Fatal("the pull never reached its wait on the board write lock")
		}
		if !fabricengine.LockFreeForTest(t, pushLockPath) {
			t.Errorf("the push lock was held while the pull waited on the board write lock; want it free for its holder to take")
		}
		if err := releaseWrite(); err != nil {
			t.Fatalf("release the board write lock: %v", err)
		}
		<-finished
		if pullErr != nil {
			t.Fatalf("PullThenCommitWritten: %v", pullErr)
		}
		if !gitkit.IsAncestor(t, f.board, upstream, "HEAD") || runs != 1 {
			t.Errorf("after release: upstream under HEAD = false or %d write runs, want the pull and one write", runs)
		}
	})
}

// TestBolt_PullThenCommitWritten_RefusesARecordsStoreWithNoNamespacedFetchRefspec covers a one-repository hub's board.
// Its records store has lost its fetch refspecs.
// The pull fails with the command that restores them, in place of an upstream that does not resolve, and no write runs.
func TestBolt_PullThenCommitWritten_RefusesARecordsStoreWithNoNamespacedFetchRefspec(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{})
	board := h.BoardDir()
	gitkit.Git(t, board, "config", "--unset-all", "remote.origin.fetch")
	fabricengine.ForgetOriginNamespaceForTest(board)
	runs := 0
	write := fabricengine.BoltWrite{Message: "write a", Write: func() ([]string, error) {
		runs++
		return nil, nil
	}}

	_, err := fabricengine.NewBolt(board).PullThenCommitWritten([]fabricengine.BoltWrite{write}, fabricengine.NewMutations(h.Path))

	want := "`git -C " + board + " config --replace-all remote.origin.fetch"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("PullThenCommitWritten() error = %v; want one naming %q", err, want)
	}
	if strings.Contains(err.Error(), "resolve upstream") {
		t.Errorf("PullThenCommitWritten() error = %q; want no unresolved-upstream text", err)
	}
	if runs != 0 {
		t.Errorf("write runs = %d; want none on a store whose layout cannot be read", runs)
	}
}

func TestBolt_PushRecorded_DropsSeedCommitsOnRebaseConflict(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	boardkit.InstallReplay(t)

	stencilPath := fabriclayout.StencilsSubtreeRel() + "/loom/s.md"

	t.Run("a conflicting seed commit is dropped and the board commit lands", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		seed := f.seedCommitLocal(stencilPath, "local\n")
		gitkit.CommitFile(t, f.board, "notes/a.md", "a\n", "board change")
		upstream := f.moveUpstream(stencilPath, "upstream\n")
		rec := fabricengine.NewMutations(f.hub.Path)

		if err := f.bolt.PushRecorded(fabricengine.SyncOptions{}, rec); err != nil {
			t.Fatalf("PushRecorded: %v", err)
		}

		if gitkit.IsAncestor(t, f.board, seed, "HEAD") || !gitkit.IsAncestor(t, f.board, upstream, "HEAD") {
			t.Errorf("seed %s under HEAD or upstream %s missing from it; want the seed dropped and the board commit on top of upstream", seed, upstream)
		}
		if got, want := gitkit.RevParse(t, f.hub.RecordsBare, "refs/heads/"+f.branch), f.head(); got != want {
			t.Errorf("origin tip = %s, want the pushed board tip %s", got, want)
		}
		entries := entriesOfKind(rec, fabriclayout.KindCommitsDropped)
		if len(entries) != 1 || !strings.Contains(entries[0].Detail, seed) {
			t.Errorf("record = %+v, want one commits_dropped entry naming %s", rec.Snapshot().Entries(), seed)
		}
	})

	t.Run("a conflicting board commit leaves the board at its tip with the error and no record", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		f.seedCommitLocal(stencilPath, "local\n")
		gitkit.CommitFile(t, f.board, "notes/a.md", "mine\n", "board change")
		tip := f.head()
		f.moveUpstream(stencilPath, "upstream\n")
		other := filepath.Join(t.TempDir(), "other")
		gitkit.Git(t, filepath.Dir(other), "clone", "--branch", f.branch, f.hub.RecordsBare, other)
		gitkit.CommitFile(t, other, "notes/a.md", "theirs\n", "upstream: notes/a.md")
		gitkit.Git(t, other, "push", "origin", f.branch)
		rec := fabricengine.NewMutations(f.hub.Path)

		err := f.bolt.PushRecorded(fabricengine.SyncOptions{}, rec)

		var failed *fabricengine.PushFailedError
		if !errors.As(err, &failed) || failed.Record.Class != fabriclayout.PushFailureNotFastForward || !errors.Is(err, gitrepo.ErrPushRejected) {
			t.Errorf("PushRecorded error = %v, want a not-fast-forward *PushFailedError satisfying ErrPushRejected", err)
		}
		if f.head() != tip {
			t.Errorf("head = %s, want the original tip %s", f.head(), tip)
		}
		f.requireCleanBoard()
		if n := rec.Snapshot().Len(); n != 0 {
			t.Errorf("record holds %d entries, want none", n)
		}
	})

	t.Run("a conflict with no seed commits ahead returns the error without a drop", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		gitkit.CommitFile(t, f.board, "notes/a.md", "mine\n", "board change")
		tip := f.head()
		f.moveUpstream("notes/a.md", "theirs\n")
		rec := fabricengine.NewMutations(f.hub.Path)

		err := f.bolt.PushRecorded(fabricengine.SyncOptions{}, rec)

		var failed *fabricengine.PushFailedError
		if !errors.As(err, &failed) || failed.Record.Class != fabriclayout.PushFailureNotFastForward || !errors.Is(err, gitrepo.ErrPushRejected) {
			t.Errorf("PushRecorded error = %v, want a not-fast-forward *PushFailedError satisfying ErrPushRejected", err)
		}
		if f.head() != tip {
			t.Errorf("head = %s, want the original tip %s", f.head(), tip)
		}
		f.requireCleanBoard()
		if n := rec.Snapshot().Len(); n != 0 {
			t.Errorf("record holds %d entries, want none", n)
		}
	})

	t.Run("a retry that also fails returns its error and leaves the dropped board clean", func(t *testing.T) {
		t.Parallel()
		f := newBoltFixture(t)
		seed := f.seedCommitLocal(stencilPath, "local\n")
		gitkit.CommitFile(t, f.board, "notes/a.md", "a\n", "board change")
		upstream := f.moveUpstream(stencilPath, "upstream\n")
		rejectPushes := filepath.Join(f.hub.RecordsBare, "hooks", "pre-receive")
		if err := os.WriteFile(rejectPushes, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatalf("write pre-receive hook: %v", err)
		}
		rec := fabricengine.NewMutations(f.hub.Path)
		sleeps := 0

		err := f.bolt.PushRecorded(fabricengine.SyncOptions{BackoffSleep: func(time.Duration) { sleeps++ }}, rec)

		if !errors.Is(err, gitrepo.ErrPushRejected) {
			t.Errorf("PushRecorded error = %v, want the retry's own push rejection", err)
		}
		if want := len(gitrepo.PushBackoffDelays()); sleeps < want {
			t.Errorf("backoff sleeps = %d, want at least %d, the whole backoff waited out before the record", sleeps, want)
		}
		requireOneFailedPush(t, f.hub.Path, "bolt", fabriclayout.PushFailureOther)
		if gitkit.IsAncestor(t, f.board, seed, "HEAD") || !gitkit.IsAncestor(t, f.board, upstream, "HEAD") {
			t.Errorf("seed %s under HEAD or upstream %s missing from it; want the drop kept", seed, upstream)
		}
		f.requireCleanBoard()
		entries := entriesOfKind(rec, fabriclayout.KindCommitsDropped)
		if len(entries) != 1 || !strings.Contains(entries[0].Detail, seed) {
			t.Errorf("record = %+v, want one commits_dropped entry naming %s", rec.Snapshot().Entries(), seed)
		}
	})
}
