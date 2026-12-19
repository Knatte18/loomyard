// ownerset_integration_test.go covers SetOwners against a real board repository, a bare origin and a second clone of it.
// It covers what only git shows: the write's commit and push, and a pull or push origin turns away.
// It also covers a competing write that wins at origin, a deferred push and the BOARD_SKIP_GIT bypass.

package boardengine

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// unreachableOrigin is an origin URL nothing answers.
const unreachableOrigin = "http://127.0.0.1:1/board.git"

// installReplayers registers the board's and the event record's Bolt replayers once per process.
// A test binary never runs the lym root pre-run that registers the replayers a rejected push is retried through.
// The registrations are never restored, so parallel tests share them.
var installReplayers = sync.OnceFunc(func() {
	fabricengine.RegisterBoltReplayer(FabricReplay{})
	fabricengine.RegisterBoltReplayer(hubevents.Replayer{})
})

// ownerFixture is a board seeded with a few entries and pushed to a bare origin, beside a second clone of that origin.
// The board is the hub's Bolt checkout worktree of a weft repository, the shape a rejected push's replay requires.
// The seed holds alpha and beta, root tasks;
// boxed, a beam project owned by box, with away and held, run-held, as its members.
// It also holds grouping, a project, and beamer, an unowned beam project.
type ownerFixture struct {
	bare     string
	boardDir string
	otherDir string
	seedHead string
}

// ownerTemplate is one built owner fixture that later fixtures of the same prime owner are copied from.
type ownerTemplate struct {
	once    sync.Once
	root    string
	fixture *ownerFixture
}

// ownerTemplates holds an *ownerTemplate per prime owner, built once per test binary.
var ownerTemplates sync.Map

// newOwnerFixture returns a fixture of its own, with primeOwner as the prime owner the seed records, empty for none.
// It copies a template and repoints the copy's absolute git paths, so a copy starts no git process.
func newOwnerFixture(t *testing.T, primeOwner string) *ownerFixture {
	t.Helper()
	cached, _ := ownerTemplates.LoadOrStore(primeOwner, &ownerTemplate{})
	template := cached.(*ownerTemplate)
	template.once.Do(func() {
		dir, err := lymtemp.MkdirTemp("boardengine-owner-*")
		if err != nil {
			t.Fatalf("make the owner template's directory: %v", err)
		}
		// git records resolved paths, which the copies replace.
		root, err := filepath.EvalSymlinks(dir)
		if err != nil {
			t.Fatalf("resolve the owner template's directory: %v", err)
		}
		template.fixture = buildOwnerFixture(t, root, primeOwner)
		template.root = root
	})
	if template.root == "" {
		t.Fatalf("the owner template of prime owner %q failed to build", primeOwner)
	}

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve the temp directory: %v", err)
	}
	if err := os.CopyFS(root, os.DirFS(template.root)); err != nil {
		t.Fatalf("copy the owner template: %v", err)
	}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		// A repository's config, a worktree's .git file and its gitdir back-pointer hold absolute paths.
		if err != nil || entry.IsDir() || !slices.Contains([]string{"config", ".git", "gitdir"}, entry.Name()) {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		repointed := strings.ReplaceAll(string(content), filepath.ToSlash(template.root), filepath.ToSlash(root))
		return os.WriteFile(path, []byte(repointed), 0o644)
	})
	if err != nil {
		t.Fatalf("repoint the copied owner fixture: %v", err)
	}

	// inCopy returns the copy's path for a path of the template.
	inCopy := func(path string) string {
		relative, err := filepath.Rel(template.root, path)
		if err != nil {
			t.Fatalf("locate %s in the owner template: %v", path, err)
		}
		return filepath.Join(root, relative)
	}
	return &ownerFixture{
		bare:     inCopy(template.fixture.bare),
		boardDir: inCopy(template.fixture.boardDir),
		otherDir: inCopy(template.fixture.otherDir),
		seedHead: template.fixture.seedHead,
	}
}

// buildOwnerFixture builds the owner fixture's repositories under root and returns the fixture over them.
func buildOwnerFixture(t *testing.T, root, primeOwner string) *ownerFixture {
	t.Helper()
	hub := filepath.Join(root, "hub")
	side := filepath.Join(root, "side")
	for _, dir := range []string{hub, side} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	bare := newBareRemote(t, side)
	// git escapes a backslash in a config value, so only a forward-slash URL is one a copy can repoint.
	originURL := filepath.ToSlash(bare)
	// The hub's records repository sits beside the Bolt checkout under a name that pairs with a warp branch;
	// fabric alone composes that name.
	weftDir := newBoardRepo(t, hub, fabriclayout.RecordsBranchName("hub"), originURL)

	store := NewStore(weftDir)
	for _, fields := range []map[string]any{
		{"slug": "alpha", "title": "Alpha", "kind": "task", "labels": []string{"bug"}},
		{"slug": "beta", "title": "Beta", "kind": "task", "labels": []string{"bug"}},
		{"slug": "away", "title": "Away", "kind": "task", "labels": []string{"bug"}},
		{"slug": "held", "title": "Held", "kind": "task", "labels": []string{"bug"}, "status": RunStatus("running", "Webster")},
		{"slug": "grouping", "title": "Grouping", "kind": "project", "labels": []string{"bug"}},
		{"slug": "beamer", "title": "Beamer", "kind": "project", "labels": []string{"bug"}},
		{"slug": "boxed", "title": "Boxed", "kind": "project", "labels": []string{"bug"}},
	} {
		if _, err := store.UpsertTask(fields); err != nil {
			t.Fatalf("seed %v: %v", fields["slug"], err)
		}
	}
	for i := range store.tasks {
		// The beam flag is written by no upsert key.
		// The seed therefore sets it, with the membership and the owner it carries, on the entries directly.
		switch store.tasks[i].Slug {
		case "away", "held":
			store.tasks[i].Project = "boxed"
		case "beamer":
			store.tasks[i].Beam = true
		case "boxed":
			store.tasks[i].Beam = true
			store.tasks[i].OwnerMachine = "box"
			store.tasks[i].BeamColor = "#7d2d6b"
		}
	}
	store.primeOwner = primeOwner
	if err := store.Save(); err != nil {
		t.Fatalf("save seed board: %v", err)
	}
	writeBoardFile(t, weftDir, ".gitignore", "*.lock\n*.swaplock\n"+renderManifestFile+"\n")
	// The board config is tracked, since a replay of a rejected push validates the entries against it.
	configFile := configengine.ConfigFile(weftDir, "board")
	if err := os.MkdirAll(filepath.Dir(configFile), 0o755); err != nil {
		t.Fatalf("mkdir board config dir: %v", err)
	}
	if err := os.WriteFile(configFile, []byte(ConfigTemplate()), 0o644); err != nil {
		t.Fatalf("write board config: %v", err)
	}
	if err := os.Mkdir(filepath.Join(weftDir, "notes"), 0o755); err != nil {
		t.Fatalf("mkdir notes: %v", err)
	}
	writeBoardFile(t, weftDir, "notes/x.md", "one\n")
	gitkit.Git(t, weftDir, "add", "-A")
	gitkit.Git(t, weftDir, "commit", "-m", "seed board")
	gitkit.Git(t, weftDir, "push", "-u", "origin", "main")

	// The weft repository's own checkout moves off main, which the hub's Bolt checkout worktree then holds.
	boardDir := fabriclayout.BoltDir(hub)
	gitkit.Git(t, weftDir, "checkout", "-b", "home")
	gitkit.Git(t, weftDir, "worktree", "add", boardDir, "main")
	otherDir := filepath.Join(side, "other")
	gitkit.MustRun(t, side, "git", "clone", originURL, otherDir)

	return &ownerFixture{bare: bare, boardDir: boardDir, otherDir: otherDir, seedHead: gitkit.RevParse(t, boardDir, "HEAD")}
}

// originOwners returns the owners the bare origin's board.json records.
func (f *ownerFixture) originOwners(t *testing.T) Owners {
	t.Helper()
	owners, err := ParseOwners([]byte(gitkit.Git(t, f.bare, "show", "main:board.json")))
	if err != nil {
		t.Fatalf("parse origin board.json: %v", err)
	}
	return owners
}

// pushFromOther changes the second clone's board through mutate and pushes the result to origin.
func (f *ownerFixture) pushFromOther(t *testing.T, mutate func(store *Store)) {
	t.Helper()
	store := NewStore(f.otherDir)
	if err := store.Load(); err != nil {
		t.Fatalf("load second clone: %v", err)
	}
	mutate(store)
	if err := store.Save(); err != nil {
		t.Fatalf("save second clone: %v", err)
	}
	gitkit.Git(t, f.otherDir, "add", "board.json")
	gitkit.Git(t, f.otherDir, "commit", "-m", "other machine writes")
	gitkit.Git(t, f.otherDir, "push", "origin", "main")
}

// failOnSleep is a Sleep that fails the test, for a row that must not wait.
func failOnSleep(t *testing.T) func(time.Duration) {
	return func(d time.Duration) { t.Errorf("SetOwners slept %v; want no wait", d) }
}

// TestSetOwners drives the owner write through its pull, commit and push.
// The write's decisions, its refusals of a bad request and its push outcomes are tested over in-memory stores.
func TestSetOwners(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	installReplayers()

	t.Run("ABeamOwnerIsCommittedWithTheRenderAndPushed", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "neve")

		got, err := SetOwners(f.boardDir, OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, Sleep: failOnSleep(t)})
		if err != nil {
			t.Fatalf("SetOwners() error = %v; want nil", err)
		}
		if !slices.Equal(got.Recorded, []string{"beamer"}) || got.Lost != nil {
			t.Errorf("SetOwners() = %+v; want beamer recorded and nothing lost", got)
		}
		origin := f.originOwners(t)
		if origin.Entries["beamer"].Owner != "neve" || origin.Prime != "neve" {
			t.Errorf("origin owner of beamer = %q, prime %q; want neve for both", origin.Entries["beamer"].Owner, origin.Prime)
		}
		readme, err := os.ReadFile(filepath.Join(f.boardDir, "README.md"))
		if err != nil {
			t.Fatalf("read README.md: %v", err)
		}
		if want := "Prime owner: `neve`.\n"; !strings.Contains(string(readme), want) {
			t.Errorf("README.md = %q; want it to contain %q", readme, want)
		}
		committed := strings.Fields(gitkit.Git(t, f.bare, "show", "--name-only", "--format=", "main"))
		for _, name := range []string{boardFile, "README.md", BoardDataFile, BoardPageFile} {
			if !slices.Contains(committed, name) {
				t.Errorf("origin's newest commit holds %v; want it to hold %s", committed, name)
			}
		}
		if subject, want := gitkit.Git(t, f.bare, "log", "-1", "--format=%s", "main"), "board: owner neve for beamer"; subject != want {
			t.Errorf("origin head subject = %q; want %q", subject, want)
		}
	})

	refusals := []struct {
		name string
		// setup runs after the fixture is built and before SetOwners, and may return a BeforePush.
		setup      func(t *testing.T, f *ownerFixture) (beforePush func())
		wantIs     error
		wantSubstr string
		// wantKept requires the owner commit to stay in the local board, ahead of origin.
		wantKept bool
		// wantBackoff is the delays the push to origin waits out between its attempts.
		wantBackoff []time.Duration
	}{
		{
			name: "UnreachableOriginAtPull",
			setup: func(t *testing.T, f *ownerFixture) func() {
				gitkit.AllowHTTPTransport(t, f.boardDir)
				gitkit.Git(t, f.boardDir, "remote", "set-url", "origin", unreachableOrigin)
				return nil
			},
			wantIs: ErrOwnerOriginUnreachable,
		},
		{
			name: "TransportFailureAtPush",
			setup: func(t *testing.T, f *ownerFixture) func() {
				gitkit.AllowHTTPTransport(t, f.boardDir)
				return func() { gitkit.Git(t, f.boardDir, "remote", "set-url", "origin", unreachableOrigin) }
			},
			wantIs:      ErrOwnerOriginUnreachable,
			wantKept:    true,
			wantBackoff: []time.Duration{time.Second, 2 * time.Second, 4 * time.Second},
		},
		{
			name: "DirtyPull",
			setup: func(t *testing.T, f *ownerFixture) func() {
				writeBoardFile(t, f.boardDir, "notes/x.md", "mine\n")
				gitkit.CommitFile(t, f.otherDir, "notes/x.md", "theirs\n", "other edit")
				gitkit.Git(t, f.otherDir, "push", "origin", "main")
				return nil
			},
			wantSubstr: "lym board sync",
		},
	}
	for _, tt := range refusals {
		t.Run("Refusal_"+tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOwnerFixture(t, "neve")
			beforePush := tt.setup(t, f)
			headBefore := gitkit.RevParse(t, f.boardDir, "HEAD")
			boardBefore, err := os.ReadFile(filepath.Join(f.boardDir, boardFile))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}

			var delays []time.Duration
			recordDelay := func(delay time.Duration) { delays = append(delays, delay) }
			got, err := SetOwners(f.boardDir, OwnerRequest{Machine: "neve", Slugs: []string{"beamer"}, BeforePush: beforePush, Sleep: failOnSleep(t), BackoffSleep: recordDelay})
			if !slices.Equal(delays, tt.wantBackoff) {
				t.Errorf("SetOwners() backoff delays = %v; want %v", delays, tt.wantBackoff)
			}
			if err == nil {
				t.Fatalf("SetOwners() error = nil; want a refusal")
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("SetOwners() error = %v; want it to match %v", err, tt.wantIs)
			}
			if tt.wantSubstr != "" && !strings.Contains(err.Error(), tt.wantSubstr) {
				t.Errorf("SetOwners() error = %v; want it to name %q", err, tt.wantSubstr)
			}
			if len(got.Recorded) != 0 {
				t.Errorf("SetOwners() Recorded = %v; want none", got.Recorded)
			}

			headAfter := gitkit.RevParse(t, f.boardDir, "HEAD")
			boardAfter, err := os.ReadFile(filepath.Join(f.boardDir, boardFile))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			if tt.wantKept {
				if headAfter == headBefore {
					t.Errorf("local head = %s; want the owner commit kept on top of it", headAfter)
				}
				if origin := gitkit.RevParse(t, f.bare, "main"); origin != f.seedHead {
					t.Errorf("origin head = %s; want the seed %s, since the push failed", origin, f.seedHead)
				}
				return
			}
			if headAfter != headBefore || string(boardAfter) != string(boardBefore) {
				t.Errorf("a refused write changed the local board: head %s -> %s", headBefore, headAfter)
			}
		})
	}

	t.Run("CompetingWriteLosesToOrigins", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "neve")

		got, err := SetOwners(f.boardDir, OwnerRequest{
			Machine: "neve", Slugs: []string{"beamer"}, Sleep: failOnSleep(t),
			BeforePush: func() {
				f.pushFromOther(t, func(store *Store) {
					for i := range store.tasks {
						if store.tasks[i].Slug == "beamer" {
							store.tasks[i].OwnerMachine = "box"
						}
					}
				})
			},
		})
		if err != nil {
			t.Fatalf("SetOwners() error = %v; want nil", err)
		}
		if len(got.Recorded) != 0 || !maps.Equal(got.Lost, map[string]string{"beamer": "box"}) {
			t.Errorf("SetOwners() = Recorded %v, Lost %v; want none recorded and beamer lost to box", got.Recorded, got.Lost)
		}
		if owner := f.originOwners(t).Entries["beamer"].Owner; owner != "box" {
			t.Errorf("origin owner of beamer = %q; want origin's own value box to stand", owner)
		}
	})

	t.Run("ReplaceSetSelectsAfterThePull", func(t *testing.T) {
		t.Parallel()
		f := newOwnerFixture(t, "box")
		f.pushFromOther(t, func(store *Store) {
			if _, err := store.UpsertTask(map[string]any{"slug": "oldbeam", "title": "oldbeam", "kind": "project", "labels": []string{"bug"}}); err != nil {
				t.Fatalf("upsert oldbeam: %v", err)
			}
			for i := range store.tasks {
				if store.tasks[i].Slug == "oldbeam" {
					store.tasks[i].Beam = true
					store.tasks[i].OwnerMachine = "box"
				}
			}
		})

		got, err := SetOwners(f.boardDir, OwnerRequest{Machine: "neve", Replace: []string{"box", "", "old"}, Sleep: failOnSleep(t)})
		if err != nil {
			t.Fatalf("SetOwners() error = %v; want nil", err)
		}
		if recorded, want := slices.Sorted(slices.Values(got.Recorded)), []string{"boxed", "oldbeam", OwnerWritePrime}; !slices.Equal(recorded, want) {
			t.Errorf("SetOwners() Recorded = %v; want %v", recorded, want)
		}
		origin := f.originOwners(t)
		if origin.Entries["oldbeam"].Owner != "neve" || origin.Prime != "neve" {
			t.Errorf("origin owner of oldbeam = %q, prime %q; want neve for both", origin.Entries["oldbeam"].Owner, origin.Prime)
		}
		if subject, want := gitkit.Git(t, f.bare, "log", "-1", "--format=%s", "main"), "board: owner neve replacing box, old"; subject != want {
			t.Errorf("origin head subject = %q; want %q", subject, want)
		}
	})

	// The other clone moves origin by a change to another entry, so the first push is rejected,
	// and the held board lock defers the replay that would retry it.
	deferrals := []struct {
		name string
		// releaseOnWait is the wait, counted from one, that releases the held board lock, so the next push lands.
		// Zero keeps the lock held, and the push is still deferred after the retry.
		releaseOnWait int
		// claim makes the write a claim, which a push still deferred after its retry leaves committed for the board pusher.
		claim bool
		// wantWaits is the count of retry waits the write makes.
		wantWaits int
	}{
		{name: "RetriedPushLands", releaseOnWait: 1, wantWaits: 1},
		{name: "OwnerPushHeldPastItsRetryLandsThroughABoardSync", releaseOnWait: 2, wantWaits: 2},
		{name: "OwnerSyncWhoseLockStaysHeldIsRetried", releaseOnWait: 3, wantWaits: 3},
		{name: "ClaimPushStillAheadIsKeptForTheBoardPusher", claim: true, wantWaits: 1},
	}
	for _, tt := range deferrals {
		t.Run("DeferredPush_"+tt.name, func(t *testing.T) {
			t.Parallel()
			f := newOwnerFixture(t, "neve")

			var held *lock.FileLock
			release := func() {
				if held != nil {
					_ = held.Release()
					held = nil
				}
			}
			t.Cleanup(release)
			var waits []time.Duration
			req := OwnerRequest{
				Machine: "neve", Slugs: []string{"beamer"},
				BeforePush: func() {
					f.pushFromOther(t, func(store *Store) {
						for i := range store.tasks {
							if store.tasks[i].Slug == "beta" {
								store.tasks[i].Brief = "changed elsewhere"
							}
						}
					})
					boardLockPath, err := fabricengine.BoltLockPath(f.boardDir, fabriclayout.BoardWriteLockFile)
					if err != nil {
						t.Fatalf("locate the board write lock: %v", err)
					}
					lockHeld, acquired, err := lock.TryAcquireWriteLock(boardLockPath)
					if err != nil || !acquired {
						t.Fatalf("take the board write lock: acquired %v, error %v", acquired, err)
					}
					held = lockHeld
				},
				Sleep: func(d time.Duration) {
					waits = append(waits, d)
					if len(waits) == tt.releaseOnWait {
						release()
					}
				},
			}
			claim := RunStatus("running", "Worktree-Create")
			if tt.claim {
				req.Claim = claim
			}

			got, err := SetOwners(f.boardDir, req)
			if err != nil {
				t.Fatalf("SetOwners() error = %v; want nil", err)
			}
			if len(waits) != tt.wantWaits || slices.ContainsFunc(waits, func(d time.Duration) bool { return d != time.Second }) {
				t.Errorf("SetOwners() waited %v; want %d waits of %v", waits, tt.wantWaits, time.Second)
			}
			if !slices.Equal(got.Recorded, []string{"beamer"}) {
				t.Errorf("SetOwners() Recorded = %v; want [beamer]", got.Recorded)
			}
			if !tt.claim {
				if owner := f.originOwners(t).Entries["beamer"].Owner; owner != "neve" {
					t.Errorf("origin owner of beamer = %q; want neve", owner)
				}
				return
			}
			// The claim stands committed in the local board, and origin holds none until the board pusher carries it.
			for _, side := range []struct{ name, board, want string }{
				{"local", gitkit.Git(t, f.boardDir, "show", "HEAD:"+boardFile), claim},
				{"origin", gitkit.Git(t, f.bare, "show", "main:"+boardFile), ""},
			} {
				tasks, err := ParseBoardTasks([]byte(side.board))
				if err != nil {
					t.Fatalf("parse %s tasks: %v", side.name, err)
				}
				i := slices.IndexFunc(tasks, func(task Task) bool { return task.Slug == "beamer" })
				if i < 0 {
					t.Fatalf("%s board.json holds no entry beamer", side.name)
				}
				if got := statusText(tasks[i].Status); got != side.want {
					t.Errorf("%s status of beamer = %q; want %q", side.name, got, side.want)
				}
			}
		})
	}
}
