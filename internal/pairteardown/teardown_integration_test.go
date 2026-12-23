//go:build !windows

// teardown_integration_test.go drives the composite on real hub pairs with real reed sessions and a stub driver strand.
// One test refuses a single pair's teardown in turn, and two end and remove pairs in turn;
// each runs over its own hub and tmux server, so the three run in parallel.

package pairteardown_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

// livePair is a hub pair with a reed session in its task worktree and a stub driver strand in it.
type livePair struct {
	h     *hubforge.Hub
	td    *pairteardown.Teardown
	slug  string
	eng   *reedengine.Engine
	guid  string
	tmux  string
	sess  string
	socky string
}

// liveHub copies a hub holding the template pair for the calling test.
// It returns the hub with the multiplexer binary its reed config names.
// The hub's tmux server is killed when the test ends.
func liveHub(t *testing.T) (*hubforge.Hub, string) {
	t.Helper()
	h := hubforge.CopyHub(t, plainPairShape)
	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("reedengine.LoadConfig: %v", err)
	}
	if _, err := exec.LookPath(cfg.Tmux); err != nil {
		t.Skipf("configured multiplexer binary %q not found: %v", cfg.Tmux, err)
	}
	tmuxkit.KillOnCleanup(t, cfg.Tmux, reedengine.ServerName(h.Path))
	return h, cfg.Tmux
}

// addLivePair adds a pair to h and starts a session with a stub strand named by the driver role.
func addLivePair(t *testing.T, h *hubforge.Hub, tmuxBinary, slug string) *livePair {
	t.Helper()

	hubforge.AddPair(t, h, slug)
	return startLivePair(t, h, tmuxBinary, slug)
}

// startLivePair starts a session with a stub strand named by the driver role in the pair slug that h already holds.
// Each pair gets its own Teardown and reed engine; the session ends when the calling test finishes.
func startLivePair(t *testing.T, h *hubforge.Hub, tmuxBinary, slug string) *livePair {
	t.Helper()

	td, err := pairteardown.New(h.Location)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	eng, err := td.ReedEngineForTest(slug)
	if err != nil {
		t.Fatalf("ReedEngineForTest: %v", err)
	}
	t.Cleanup(func() { _, _ = eng.Down() })

	strand, err := eng.AddStrand(reedengine.AddSpec{Role: "driver", Cmd: "sleep 300", Display: render.Display{Anchor: render.AnchorOwnWindow}})
	if err != nil {
		t.Fatalf("AddStrand: %v", err)
	}
	return &livePair{
		h: h, td: td, slug: slug, eng: eng, guid: strand.GUID, tmux: tmuxBinary,
		sess:  reedengine.SessionName(fabricengine.WorktreePath(h.Location, slug)),
		socky: reedengine.ServerName(h.Path),
	}
}

// sessionUp reports whether the pair's session exists on the hub's socket.
func (p *livePair) sessionUp(t *testing.T) bool {
	t.Helper()
	sessions, err := reedengine.ListSessions(p.tmux, p.socky)
	if err != nil {
		return false
	}
	for _, s := range sessions {
		if s == p.sess {
			return true
		}
	}
	return false
}

// requireUntouched fails the test unless the pair's session is up and its stub driver strand is still live.
func (p *livePair) requireUntouched(t *testing.T) {
	t.Helper()
	if !p.sessionUp(t) {
		t.Error("session is gone after a refusal")
	}
	res, err := p.eng.Status()
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	for _, s := range res.Strands {
		if s.GUID == p.guid && s.Live {
			return
		}
	}
	t.Fatalf("stub driver strand %s is not live: %+v", p.guid, res.Strands)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func removeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove %s: %v", path, err)
	}
}

// holdBoardEntry upserts a board entry named slug at a run status, as a run holds it, and returns the board.
func holdBoardEntry(t *testing.T, h *hubforge.Hub, slug string) *boardengine.Board {
	t.Helper()
	boardConfig, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	boardConfig.Path = h.BoardDir()
	board := boardengine.New(boardConfig)
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("seed board entry %q: %v", slug, err)
	}
	status := boardengine.RunStatus("running", "Run-Shed")
	if err := board.SetStatus(slug, &status); err != nil {
		t.Fatalf("hold board entry %q at a run status: %v", slug, err)
	}
	return board
}

// writeStatus writes a shed status file and the directory its lock sits in.
func writeStatus(t *testing.T, l *lymcwd.Location, runID string, status shedengine.Status) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(shedrun.StatusLock(l, runID)), 0o755); err != nil {
		t.Fatalf("create the status lock directory: %v", err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(l, runID), shedrun.StatusLock(l, runID), status); err != nil {
		t.Fatalf("write the status of run %q: %v", runID, err)
	}
}

// setLedgerEntry makes entry the push ledger entry of h under key, or removes that entry when keep is false.
func setLedgerEntry(t *testing.T, h *hubforge.Hub, key pushledger.Key, entry pushledger.Entry, keep bool) {
	t.Helper()
	if err := pushledger.Update(h.Path, key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) { return entry, keep, nil }); err != nil {
		t.Fatalf("set the push ledger entry: %v", err)
	}
}

// startAndReap starts cmd and reaps it in the background, returning a channel closed once it has exited.
func startAndReap(t *testing.T, cmd *exec.Cmd) <-chan struct{} {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %v: %v", cmd.Args, err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return done
}

// waitUntil polls cond until it holds, failing the test with what after a few seconds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitForPID waits for the file at path to hold a pid and returns it.
func waitForPID(t *testing.T, path string) int {
	t.Helper()
	var pid int
	waitUntil(t, "the pid file "+path, func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
		return err == nil
	})
	return pid
}

// processGone reports whether pid names no process, or one that has exited and awaits its reaper.
func processGone(pid int) bool {
	state, ok := testmain.ProcState(pid)
	return !ok || state == "Z"
}

// runSteps runs each step as a subtest in order and stops at the first that fails.
func runSteps(t *testing.T, steps []struct {
	name string
	run  func(t *testing.T)
}) {
	t.Helper()
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

// TestRun_RefusalsLeaveTheSessionAndStrandsLive refuses one live pair's teardown for each refusal in turn.
// Each refusal leaves the pair as it was, so the next step reuses it once the step has undone its own setup.
// Steps run serially, since they share the pair; the step that re-anchors the pair comes last.
func TestRun_RefusalsLeaveTheSessionAndStrandsLive(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	h, tmux := liveHub(t)
	p := startLivePair(t, h, tmux, hubforge.TemplatePairSlug)

	runSteps(t, []struct {
		name string
		run  func(t *testing.T)
	}{
		{"TaskSideDirtiness", func(t *testing.T) {
			dirty := filepath.Join(p.h.PairCodeWorktree(p.slug), "dirty.txt")
			writeFile(t, dirty, "uncommitted\n")

			_, err := p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug})
			if err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
				t.Fatalf("Run error = %v, want the task-side dirtiness refusal", err)
			}
			p.requireUntouched(t)
			removeFile(t, dirty)
		}},
		{"SiblingChangesOutsidePathspecLeaveTheSiblingUntouched", func(t *testing.T) {
			sibling := p.h.PairRecordsSibling(p.slug)
			stray := filepath.Join(sibling, "stray.txt")
			writeFile(t, stray, "not a record\n")
			tip := gitkit.RevParse(t, sibling, "HEAD")

			_, err := p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug})
			if !errors.Is(err, fabricengine.ErrPairSiblingDirty) {
				t.Fatalf("Run error = %v, want ErrPairSiblingDirty", err)
			}
			p.requireUntouched(t)
			if got := gitkit.RevParse(t, sibling, "HEAD"); got != tip {
				t.Errorf("sibling branch tip = %s, want unchanged %s", got, tip)
			}
			removeFile(t, stray)
		}},
		{"ALiveDriverStrandRefusesACallerThatRefusesABusyPair", func(t *testing.T) {
			_, err := p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug, RefuseWhenBusy: true})
			if !errors.Is(err, pairteardown.ErrDriverBusy) || !strings.Contains(err.Error(), "driver strand") {
				t.Fatalf("Run error = %v; want ErrDriverBusy naming the driver strand", err)
			}
			p.requireUntouched(t)
		}},
		{"EachHeldLockRefusesAParkedPair", func(t *testing.T) {
			task, err := lymcwd.NamedWorktree(h.Path, p.slug)
			if err != nil {
				t.Fatalf("NamedWorktree: %v", err)
			}
			// A park marker takes the driver strand out of the reading, so only the held lock is left to refuse.
			marker := shedrun.ParkMarker(task, shedrun.SelfRunID)
			writeFile(t, marker, "")
			realSleep := p.td.SleepForTest()
			p.td.SetSleepForTest(func(context.Context, time.Duration) error { return nil })
			t.Cleanup(func() { p.td.SetSleepForTest(realSleep) })
			// The blocker text shows that the refusal comes from this lock's own reading, not from a later check.
			requireBusy := func(request pairteardown.Request, lockPath, wantIn string) {
				t.Helper()
				_, err := p.td.Run(context.Background(), request)
				if !errors.Is(err, pairteardown.ErrDriverBusy) || !strings.Contains(err.Error(), wantIn) {
					t.Fatalf("Run with %s held, verdict %q: error = %v; want ErrDriverBusy naming %q", lockPath, request.Verdict, err, wantIn)
				}
				p.requireUntouched(t)
			}

			runLock := shedrun.RunLock(task, shedrun.SelfRunID)
			for _, row := range []struct{ lockPath, blocker string }{
				{runLock, "the run lock is held"},
				{shedrun.LoopLock(task, shedrun.SelfRunID), "the loop is live"},
				{shedrun.DriverLock(task, shedrun.SelfRunID), "the Go driver is live"},
			} {
				lockPath := row.lockPath
				if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
					t.Fatalf("create the lock's directory: %v", err)
				}
				held, ok, err := lock.TryAcquireWriteLock(lockPath)
				if err != nil || !ok {
					t.Fatalf("take %s: ok = %v, err = %v", lockPath, ok, err)
				}
				requireBusy(pairteardown.Request{Slug: p.slug, RefuseWhenBusy: true}, lockPath, row.blocker)
				if lockPath == runLock {
					requireBusy(pairteardown.Request{Slug: p.slug, Verdict: fabriclayout.EntryEnded}, lockPath, lockPath)
				}
				if err := held.Release(); err != nil {
					t.Fatalf("release %s: %v", lockPath, err)
				}
			}
			removeFile(t, marker)
		}},
		{"AnOwedLandingRefusesEveryVerb", func(t *testing.T) {
			for _, owed := range []struct {
				run string
				key pushledger.Key
			}{
				{p.slug, pushledger.LandingKey},
				{"child", pushledger.RecordsKey(fabricengine.RecordsWorktreePath(h.Location, p.slug))},
			} {
				setLedgerEntry(t, h, owed.key, pushledger.Entry{Landings: []pushledger.Landing{{Run: owed.run}}}, true)
				_, runErr := p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug, Force: true, Remote: true})
				_, removeErr := p.td.RemovePair(pairteardown.Request{Slug: p.slug, Force: true})
				_, cancelErr := p.td.EndForCancel(context.Background(), pairteardown.CancelRequest{Slug: p.slug})
				for verb, err := range map[string]error{"Run": runErr, "RemovePair": removeErr, "EndForCancel": cancelErr} {
					if !errors.Is(err, pairteardown.ErrLandingStands) {
						t.Errorf("%s with a landing of %s owed: error = %v; want ErrLandingStands", verb, owed.run, err)
					}
				}
				p.requireUntouched(t)
				setLedgerEntry(t, h, owed.key, pushledger.Entry{}, false)
			}
		}},
		{"BusyRefusalsNameThePairsOwnAnchor", func(t *testing.T) {
			hubforge.ReanchorPair(t, h, p.slug, "sub")
			task, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(h.Location, p.slug))
			if err != nil {
				t.Fatalf("ResolveWorktree: %v", err)
			}
			driverLockPath := shedrun.DriverLock(task, shedrun.SelfRunID)
			if err := os.MkdirAll(filepath.Dir(driverLockPath), 0o755); err != nil {
				t.Fatalf("create the driver lock directory: %v", err)
			}
			held, ok, err := lock.TryAcquireWriteLock(driverLockPath)
			if err != nil || !ok {
				t.Fatalf("take the driver lock at the pair's own anchor: ok = %v, err = %v", ok, err)
			}
			t.Cleanup(func() { _ = held.Release() })
			pairAnchor := filepath.Join(fabricengine.WorktreePath(h.Location, p.slug), "sub")

			_, err = p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug, RefuseWhenBusy: true})
			if !errors.Is(err, pairteardown.ErrDriverBusy) || !strings.Contains(err.Error(), "lym reed attach, run from "+pairAnchor) {
				t.Errorf("Run error = %v; want ErrDriverBusy naming `lym reed attach, run from %s`", err, pairAnchor)
			}

			_, err = p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug, RefuseWhenBusy: true, Verdict: fabriclayout.EntryEnded})
			if !errors.Is(err, pairteardown.ErrDriverBusy) || !strings.Contains(err.Error(), driverLockPath) {
				t.Errorf("Run error = %v; want ErrDriverBusy naming the driver lock %s", err, driverLockPath)
			}
		}},
	})
}

// TestRun_RemovalsEndTheSessionAndRemoveThePair removes a live pair of one hub per step through Run.
// Steps run serially, since they share the hub and its tmux server.
func TestRun_RemovalsEndTheSessionAndRemoveThePair(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	h, tmux := liveHub(t)

	runSteps(t, []struct {
		name string
		run  func(t *testing.T)
	}{
		{"EndsTheSessionRemovesThePairAndLeavesAnUnseededRunsClaimDraft", func(t *testing.T) {
			p := startLivePair(t, h, tmux, hubforge.TemplatePairSlug)
			board := holdBoardEntry(t, h, p.slug)
			writeStatus(t, h.Location, p.slug, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Run-Shed"})

			res, err := p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if !res.Session.Ended || !res.Session.DriverWasLive {
				t.Errorf("session result = %+v, want Ended and DriverWasLive for a zero-wait run over a live driver", res.Session)
			}
			if p.sessionUp(t) {
				t.Error("session is still up after Run")
			}
			if _, err := os.Stat(fabricengine.WorktreePath(p.h.Location, p.slug)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("<hub>/<slug> after Run: stat err = %v, want not-exist", err)
			}
			task, found, err := board.GetTask(p.slug)
			if err != nil || !found || task.Status == nil || *task.Status != boardengine.StatusDraft {
				t.Errorf("board entry after Run = %+v, %v, %v; want it at draft", task, found, err)
			}
			if _, err := os.Stat(shedrun.StatusFile(h.Location, p.slug)); err != nil {
				t.Errorf("the running run's record after Run: %v; want it kept", err)
			}
		}},
		{"WaitsForALandingDriverThenArchivesItsReportAndSettlesItsRecords", func(t *testing.T) {
			p := addLivePair(t, h, tmux, "pt-wait")
			p.td.SetIntervalForTest(50 * time.Millisecond)
			task, err := lymcwd.NamedWorktree(h.Path, p.slug)
			if err != nil {
				t.Fatalf("NamedWorktree: %v", err)
			}
			board := holdBoardEntry(t, h, p.slug)
			writeStatus(t, h.Location, p.slug, shedengine.Status{State: shedengine.StateCancelled, CurrentProducer: "Run-Shed"})
			if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location, []string{shedrun.RunDirRel(h.Location, p.slug)}, "seed the run record", fabricengine.EnvSyncOptions()); err != nil || !committed {
				t.Fatalf("commit the run record = %v, %v; want a commit", committed, err)
			}
			ledgerKey := pushledger.RecordsKey(fabricengine.RecordsWorktreePath(h.Location, p.slug))
			setLedgerEntry(t, h, ledgerKey, pushledger.Entry{Slug: p.slug}, true)
			accountFile := filepath.Join(fabriclayout.ClaudeAccountsDir(h.Path), lymdirs.ClaudeAccountsFileName)
			writeFile(t, accountFile, `{"rows":{"pt-wait":{"value":"1","account":"1"},"other":{"value":"2","account":"2"}}}`)

			sibling := p.h.PairRecordsSibling(p.slug)
			rel := "_lym/shed/" + p.slug + "/drive-reports/stop.md"
			writeFile(t, filepath.Join(sibling, filepath.FromSlash(rel)), "stopped\n")
			gitkit.MustRun(t, sibling, "git", "add", rel)
			gitkit.MustRun(t, sibling, "git", "commit", "-m", "stop report")

			var marked bool
			realSleep := p.td.SleepForTest()
			p.td.SetSleepForTest(func(ctx context.Context, d time.Duration) error {
				if !marked {
					marked = true
					// The run's Finalize ends during the wait, since a run already landed skips the wait.
					writeStatus(t, task, shedrun.SelfRunID, shedengine.Status{
						State: shedengine.StateDone, History: []shedengine.HistoryEntry{{Producer: loomshed.NameFinalize, Outcome: shedengine.Done}},
					})
					if err := p.eng.MarkRetiring(p.guid, true); err != nil {
						t.Errorf("MarkRetiring: %v", err)
					}
				}
				return realSleep(ctx, d)
			})

			res, err := p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug, QuietWait: 10 * time.Second, RefuseWhenBusy: true})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if !marked {
				t.Error("the quiet wait never slept, so the driver was never marked retiring during it")
			}
			if res.Session.DriverWasLive {
				t.Error("DriverWasLive = true, want false once the driver was marked retiring")
			}
			if res.Removal.ArchiveTag == "" {
				t.Fatal("Removal.ArchiveTag is empty")
			}
			out, err := gitexec.Run([]string{"--git-dir=.", "show", "refs/tags/" + res.Removal.ArchiveTag + ":" + rel}, p.h.RecordsBare)
			if err != nil {
				t.Fatalf("show the report in the archive tag: %v", err)
			}
			if out != "stopped\n" {
				t.Errorf("archived report = %q, want %q", out, "stopped\n")
			}

			entry, found, err := board.GetTask(p.slug)
			if err != nil || !found || entry.Status == nil || *entry.Status != boardengine.StatusDone {
				t.Errorf("board entry after Run = %+v, %v, %v; want it done", entry, found, err)
			}
			if entry, found, err := pushledger.Read(h.Path, ledgerKey); err != nil || found {
				t.Errorf("push ledger entry after Run = %+v, %v, %v; want none", entry, found, err)
			}
			accounts, err := os.ReadFile(accountFile)
			if err != nil || strings.Contains(string(accounts), p.slug) || !strings.Contains(string(accounts), `"other"`) {
				t.Errorf("account rows after Run = %s, %v; want the row of other alone", accounts, err)
			}
			if _, err := os.Stat(shedrun.RunDir(h.Location, p.slug)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the cancelled run's directory after Run: stat err = %v; want not-exist", err)
			}
			if _, tracked, err := fabricengine.CommittedAnchoredFile(h.Location, shedrun.StatusRel(h.Location, p.slug)); err != nil || tracked {
				t.Errorf("the records HEAD tracks the cancelled run's record = %v, %v; want its removal committed", tracked, err)
			}
		}},
	})
}

// TestEndSession_LoopHandOverAndGoneWorktree ends a live pair's session of one hub per step:
// over a live loop, for a pair handed over to another machine, and for a task worktree removed by hand.
// Steps run serially, since they share the hub's tmux server.
// The step that ends the hub's last session by name comes last:
// it asserts that the server's socket file goes with that session.
func TestEndSession_LoopHandOverAndGoneWorktree(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	h, tmux := liveHub(t)

	runSteps(t, []struct {
		name string
		run  func(t *testing.T)
	}{
		{"LiveLoopAndItsStepTreeDieBeforeTheSessionEnds", func(t *testing.T) {
			if _, err := exec.LookPath("flock"); err != nil {
				t.Skipf("flock not found, so no stand-in loop can hold the loop lock: %v", err)
			}
			p := startLivePair(t, h, tmux, hubforge.TemplatePairSlug)
			task, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(p.h.Location, p.slug))
			if err != nil {
				t.Fatalf("ResolveWorktree: %v", err)
			}
			pidPath := shedrun.LoopPIDFile(task, shedrun.SelfRunID)
			lockPath := shedrun.LoopLock(task, shedrun.SelfRunID)
			if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
				t.Fatalf("create the steps directory: %v", err)
			}

			// The stand-in loop is a process holding the loop lock; the stand-in child is its own process group holding a grandchild.
			// The shell locks its own descriptor and execs sleep, so the process that holds the lock keeps the recorded pid.
			loop := execkit.Command("sh", "-c", `exec 9>"$1"; flock 9 && exec sleep 300`, "sh", lockPath)
			grandchildFile := filepath.Join(t.TempDir(), "grandchild.pid")
			child := execkit.Command("sh", "-c", `sleep 300 & echo $! > "$1"; wait`, "sh", grandchildFile)
			child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			loopDone, childDone := startAndReap(t, loop), startAndReap(t, child)
			t.Cleanup(func() { _ = loop.Process.Kill(); _ = syscall.Kill(-child.Process.Pid, syscall.SIGKILL) })

			grandchild := waitForPID(t, grandchildFile)
			waitUntil(t, "the stand-in loop to hold the loop lock", func() bool {
				held, ok, err := lock.TryAcquireWriteLock(lockPath)
				if err == nil && ok {
					_ = held.Release()
				}
				return err == nil && !ok
			})
			loopStart, _ := proc.StartTime(loop.Process.Pid)
			childStart, _ := proc.StartTime(child.Process.Pid)
			record := shedverbs.LoopPIDRecord{
				LoopID: "stand-in",
				Loop:   proc.TreeRecord{PID: loop.Process.Pid, StartTime: loopStart},
				Child:  proc.TreeRecord{PID: child.Process.Pid, PGID: child.Process.Pid, StartTime: childStart},
			}
			if err := shedverbs.WriteLoopPIDRecord(pidPath, record); err != nil {
				t.Fatalf("write the stand-in loop's pid record: %v", err)
			}

			if _, err := p.td.EndSession(context.Background(), pairteardown.Request{Slug: p.slug}); err != nil {
				t.Fatalf("EndSession: %v", err)
			}
			for name, done := range map[string]<-chan struct{}{"loop": loopDone, "child": childDone} {
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Errorf("the stand-in %s is still running after EndSession", name)
				}
			}
			waitUntil(t, "the grandchild to die", func() bool { return processGone(grandchild) })
			if p.sessionUp(t) {
				t.Error("session is still up after EndSession")
			}
			held, ok, err := lock.TryAcquireWriteLock(shedrun.RunLock(task, shedrun.SelfRunID))
			if err != nil || !ok {
				t.Fatalf("the run lock after EndSession: ok = %v, err = %v; want it free", ok, err)
			}
			_ = held.Release()
			if rec, _, err := shedverbs.ReadLoopPIDRecord(pidPath); err != nil || rec != (shedverbs.LoopPIDRecord{LoopID: shedverbs.TeardownLoopID}) {
				t.Errorf("the loop's pid file after EndSession = %+v, %v; want the teardown's mark, which bars a later loop", rec, err)
			}
		}},
		{"HandedOverPairIsRemovedLocallyEndingItsSessionAndLeavingOriginBranches", func(t *testing.T) {
			const slug = "pt-handed"
			p := addLivePair(t, h, tmux, slug)
			pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
			if err != nil {
				t.Fatalf("ResolveWorktree: %v", err)
			}
			if _, err := fabricengine.PushPairAnchored(pair, fabricengine.EnvSyncOptions(), fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
				t.Fatalf("priming push error = %v", err)
			}
			writeFile(t, filepath.Join(h.PairCodeWorktree(slug), "dirty.txt"), "uncommitted\n")
			codeRef := "refs/heads/" + gitkit.CurrentBranch(t, h.PairCodeWorktree(slug))
			recordsRef := "refs/heads/" + fabriclayout.RecordsBranchName(gitkit.CurrentBranch(t, h.PairCodeWorktree(slug)))
			codeBefore := gitkit.RevParse(t, h.CodeBare, codeRef)
			recordsBefore := gitkit.RevParse(t, h.RecordsBare, recordsRef)
			if !p.sessionUp(t) {
				t.Fatal("the pair's session is not up before the removal")
			}

			if _, err := pairteardown.RemoveHandedOverPair(h.Location, slug); err != nil {
				t.Fatalf("RemoveHandedOverPair() error = %v; want nil", err)
			}

			requirePairGone(t, h, slug)
			if p.sessionUp(t) {
				t.Error("the pair's session is still up after the removal")
			}
			if got := gitkit.RevParse(t, h.CodeBare, codeRef); got != codeBefore {
				t.Errorf("origin code branch = %s; want it standing at %s", got, codeBefore)
			}
			if got := gitkit.RevParse(t, h.RecordsBare, recordsRef); got != recordsBefore {
				t.Errorf("origin records branch = %s; want it standing at %s", got, recordsBefore)
			}
		}},
		{"TaskWorktreeRemovedByHandEndsTheSessionByName", func(t *testing.T) {
			// Runs last: it ends the only live session on the hub's server, so the server's socket file must go.
			p := addLivePair(t, h, tmux, "pt-gone")
			if _, err := gitexec.Run([]string{"worktree", "remove", "--force", p.h.PairCodeWorktree(p.slug)}, p.h.PrimeWorktree()); err != nil {
				t.Fatalf("remove the task worktree by hand: %v", err)
			}
			if !p.sessionUp(t) {
				t.Fatal("session is not up before Run")
			}
			scripts := filepath.Join(os.Getenv("XDG_STATE_HOME"), "lym", lymdirs.ReedLaunchDirName, "*", p.guid+".sh")
			if found, err := filepath.Glob(scripts); err != nil || len(found) != 1 {
				t.Fatalf("launch scripts before Run = %q, %v; want the strand's one", found, err)
			}

			board := holdBoardEntry(t, h, p.slug)
			if err := shedrun.WriteSeed(h.Location, p.slug, shedrun.Seed{Recipe: "batten", Driver: shedrun.DriverGo}); err != nil {
				t.Fatalf("write batten's seed: %v", err)
			}
			writeStatus(t, h.Location, p.slug, shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Run-Shed"})

			res, err := p.td.Run(context.Background(), pairteardown.Request{Slug: p.slug, QuietWait: pairteardown.RemoveQuietWait, RefuseWhenBusy: true, DropRunRecord: true})
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if !res.Session.Ended {
				t.Errorf("session result = %+v, want Ended", res.Session)
			}
			if p.sessionUp(t) {
				t.Error("session is still up after Run")
			}
			if found, err := filepath.Glob(scripts); err != nil || len(found) != 0 {
				t.Errorf("launch scripts after Run = %q, %v; want none", found, err)
			}
			if _, err := os.Stat(fabricengine.WorktreePath(p.h.Location, p.slug)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("<hub>/<slug> after Run: stat err = %v, want not-exist", err)
			}
			entry, found, err := board.GetTask(p.slug)
			if err != nil || !found || !boardengine.IsRunStatus(entry.Status) {
				t.Errorf("board entry after Run = %+v, %v, %v; want the claim of a run that reads running kept", entry, found, err)
			}
			if _, err := os.Stat(shedrun.RunDir(h.Location, p.slug)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the run's directory after a removal that drops its record: stat err = %v; want not-exist", err)
			}
			// Ending the last session by name kills the hub's server, and its socket file must go with it.
			socketPath := filepath.Join(os.Getenv("TMUX_TMPDIR"), "tmux-"+strconv.Itoa(os.Getuid()), p.socky)
			if _, err := os.Lstat(socketPath); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("socket file %s after ending the last session by name: lstat err = %v, want not-exist", socketPath, err)
			}
		}},
	})
}
