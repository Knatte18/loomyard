// parentpush_integration_test.go drives the parent step of the pusher over a hubforge hub with bare origins.
// It goes through the pusher verb's seams: fabric's parent steps, the board's done write and the refused-push records.
// Each flow runs its scenarios one after another over a single hub copy.
// The decisions the parent step makes over plain facts are pinned at the runpusher package's own tests.

package loomcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/parentlock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// errPassWaits ends a pass at the point where the pusher would wait.
var errPassWaits = errors.New("the pusher waits")

// otherMachine is a machine name that is not this one.
const otherMachine = "another-machine"

// parentFixture is a hub whose prime code branch is on origin, with the runs that land on it.
type parentFixture struct {
	t      *testing.T
	h      *hubforge.Hub
	branch string
	// branches maps each run added to its pair's code branch.
	branches map[string]string
	// boardRefusesPushes is set once the board's origin rejects every push, which no later scenario undoes.
	boardRefusesPushes bool
}

func newParentFixture(t *testing.T) *parentFixture {
	t.Helper()
	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	gitkit.Git(t, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
	return &parentFixture{t: t, h: h, branch: gitkit.CurrentBranch(t, h.PrimeWorktree()), branches: map[string]string{}}
}

// step runs body as the next scenario of a flow over this hub, with the fixture reporting to the scenario's own T.
// Scenarios run one after another, so each leaves the hub as the next expects it:
// no refusal standing and no landing owed.
func (f *parentFixture) step(t *testing.T, name string, body func(t *testing.T)) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		f.t = t
		body(t)
	})
}

// board returns the hub's board.
func (f *parentFixture) board() *boardengine.Board {
	f.t.Helper()
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: f.h.BoardDir()}, "board")
	if err != nil {
		f.t.Fatalf("load the board config: %v", err)
	}
	cfg.Path = f.h.BoardDir()
	return boardengine.New(cfg)
}

// addRun adds the pair of slug under parent, "" for the prime, with its board entry.
func (f *parentFixture) addRun(slug, parent string, beam bool) {
	f.t.Helper()
	added := hubforge.AddPairWith(f.t, f.h, slug, fabricengine.AddOptions{Parent: parent, Beam: beam})
	f.branches[slug] = added.Branch
	entry := map[string]any{"slug": slug, "kind": "task", "title": slug, "labels": []string{"bug"}}
	if beam {
		entry["kind"] = "project"
	}
	if parent != "" {
		entry["project"] = parent
	}
	board := f.board()
	if _, err := board.UpsertTask(entry); err != nil {
		f.t.Fatalf("seed the board entry %s: %v", slug, err)
	}
	if err := board.PusherSync(); err != nil {
		f.t.Fatalf("push the board: %v", err)
	}
	if beam {
		machine, err := machinename.Name()
		if err != nil {
			f.t.Fatalf("machine name: %v", err)
		}
		f.setOwners(boardengine.OwnerRequest{Machine: machine, Slugs: []string{slug}, Beam: true})
	}
}

// prune removes the board entry of slug, as a board sync prunes a done one, and pushes the board.
func (f *parentFixture) prune(slug string) {
	f.t.Helper()
	board := f.board()
	if err := board.RemoveTask(slug); err != nil {
		f.t.Fatalf("remove the board entry %s: %v", slug, err)
	}
	if err := board.PusherSync(); err != nil {
		f.t.Fatalf("push the board: %v", err)
	}
}

// makeBoardOriginRefusePushes installs a pre-receive hook on the board's origin that rejects every push.
// Fetches from it, and so the board's pulls, still succeed.
func (f *parentFixture) makeBoardOriginRefusePushes() {
	f.t.Helper()
	url := strings.TrimSpace(gitkit.Git(f.t, f.h.BoardDir(), "config", "--get", "remote.origin.url"))
	hook := filepath.Join(url, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'pushes are refused' >&2\nexit 1\n"), 0o755); err != nil {
		f.t.Fatalf("write the pre-receive hook: %v", err)
	}
	f.boardRefusesPushes = true
}

func (f *parentFixture) setOwners(request boardengine.OwnerRequest) {
	f.t.Helper()
	if _, err := boardengine.SetOwners(f.h.BoardDir(), request); err != nil {
		f.t.Fatalf("SetOwners(%+v): %v", request, err)
	}
}

func (f *parentFixture) location(slug string) *lymcwd.Location {
	f.t.Helper()
	location, err := lymcwd.ResolveWorktree(f.h.PairCodeWorktree(slug))
	if err != nil {
		f.t.Fatalf("ResolveWorktree(%s): %v", slug, err)
	}
	return location
}

// merge commits the work of slug on its pair and lands it on the checkout at parentDir, returning the landing commit.
func (f *parentFixture) merge(slug, parentDir string) string {
	f.t.Helper()
	pairDir := f.h.PairCodeWorktree(slug)
	if _, err := os.Stat(filepath.Join(pairDir, slug+".txt")); err != nil {
		gitkit.CommitFile(f.t, pairDir, slug+".txt", slug+"\n", "the work of "+slug)
	}
	gitkit.Git(f.t, parentDir, "merge", "--no-ff", "-q", "-m", "land "+slug+"\n\n"+fabriclayout.LandingTrailerKey+": "+slug, f.branches[slug])
	return gitkit.RevParse(f.t, parentDir, "HEAD")
}

// land merges slug onto the parent at target and records the landing with its records commit, which it returns.
func (f *parentFixture) land(slug string, target runpusher.Target) (tip, records string) {
	f.t.Helper()
	tip = f.merge(slug, target.Location.WorktreePath())
	records = gitkit.CommitFile(f.t, f.h.PairRecordsSibling(slug), "finalize.txt", slug+"\n", "finalize records")
	landing := pushledger.Landing{Run: slug, Tip: tip, RecordsCommit: records, ParentBranch: f.branch, At: time.Now()}
	if err := runpusher.RecordLanding(target, landing, time.Now()); err != nil {
		f.t.Fatalf("RecordLanding(%s): %v", slug, err)
	}
	return tip, records
}

// clone returns a fresh clone of branch of the bare repository, ready to commit in.
func (f *parentFixture) clone(bare, branch string) string {
	f.t.Helper()
	clone := filepath.Join(f.t.TempDir(), "clone")
	gitkit.MustRun(f.t, filepath.Dir(clone), "git", "clone", "-q", "-b", branch, bare, clone)
	gitkit.Git(f.t, clone, "config", "user.email", "test@test.com")
	gitkit.Git(f.t, clone, "config", "user.name", "Test")
	return clone
}

// landUnderAnotherCommit puts the work of slug on origin's branch through a commit of another clone.
func (f *parentFixture) landUnderAnotherCommit(slug, branch string) {
	f.t.Helper()
	clone := f.clone(f.h.CodeBare, branch)
	gitkit.CommitFile(f.t, clone, slug+".txt", slug+"\n", "the work of "+slug+" landed elsewhere")
	gitkit.Git(f.t, clone, "push", "-q")
}

// takeOverOnOriginOnly records another machine as the owner of the beam slug on origin's board, leaving the local board.
func (f *parentFixture) takeOverOnOriginOnly(slug string) {
	f.t.Helper()
	url := strings.TrimSpace(gitkit.Git(f.t, f.h.BoardDir(), "config", "--get", "remote.origin.url"))
	clone := f.clone(url, gitkit.CurrentBranch(f.t, f.h.BoardDir()))
	request := boardengine.OwnerRequest{Machine: otherMachine, Slugs: []string{slug}, Beam: true, Takeover: true}
	if _, err := boardengine.SetOwners(clone, request); err != nil {
		f.t.Fatalf("SetOwners(%+v) on another clone: %v", request, err)
	}
}

// requireHandedOver fails unless the pair of slug is gone and its landing is off the target.
// It also requires that no done write was made and that no origin branch holds the run's records commit.
func (f *parentFixture) requireHandedOver(slug, records string) {
	f.t.Helper()
	if _, err := os.Stat(f.h.PairCodeWorktree(slug)); !errors.Is(err, os.ErrNotExist) {
		f.t.Errorf("stat the pair of %s = %v; want it removed by the hand-over", slug, err)
	}
	entry := f.entry(pushledger.LandingKey)
	if f.done(slug) || len(entry.Landings) != 0 || len(entry.HandOvers) != 0 {
		f.t.Errorf("done = %v, landing entry = %+v; want no done write and nothing owed", f.done(slug), entry)
	}
	if refs := strings.TrimSpace(gitkit.Git(f.t, f.h.RecordsBare, "for-each-ref", "--contains", records, "refs/heads")); refs != "" {
		f.t.Errorf("origin branches holding the held records commit = %q; want none", refs)
	}
}

// deps returns the pusher's production seams of target, with a pre-push check that skips and a wait that ends the pass.
// Once the board's origin refuses pushes, its done write retries a refused push with no sleep between the attempts.
func (f *parentFixture) deps(target runpusher.Target) runpusher.Deps {
	f.t.Helper()
	check := prePushCheck{skip: func() (bool, error) { return true, nil }}
	deps := pusherDeps(f.h.Location, target, check, func(prime, l *lymcwd.Location, slug string, push pairteardown.RunPush) error {
		_, err := pairteardown.PushRun(prime, l, slug, push)
		return err
	})
	deps.Wait = func(context.Context, time.Duration, <-chan struct{}) error { return errPassWaits }
	if deps.Parent.DoneWrite != nil && f.boardRefusesPushes {
		deps.Parent.DoneWrite = runpusher.BoardDoneWrite(f.h.Path, func(time.Duration) {})
	}
	return deps
}

// pass runs the pusher of target with the push-now mark until it would wait or stops.
func (f *parentFixture) pass(target runpusher.Target) {
	f.t.Helper()
	deps := f.deps(target)
	if err := markPushNow(deps, target); err != nil {
		f.t.Fatalf("mark the push now: %v", err)
	}
	if _, err := runpusher.Run(context.Background(), target, deps); err != nil && !errors.Is(err, errPassWaits) {
		f.t.Fatalf("Run() = %v; want nil or a wait", err)
	}
}

func (f *parentFixture) settleRefused(target runpusher.Target) {
	f.t.Helper()
	if err := runpusher.SettleRefused(context.Background(), target, f.deps(target)); err != nil {
		f.t.Fatalf("SettleRefused() = %v; want nil", err)
	}
}

func (f *parentFixture) done(slug string) bool {
	f.t.Helper()
	tasks, err := boardengine.ReadTasks(f.h.BoardDir())
	if err != nil {
		f.t.Fatalf("ReadTasks: %v", err)
	}
	return slices.ContainsFunc(tasks, func(task boardengine.Task) bool {
		return task.Slug == slug && task.Status != nil && *task.Status == boardengine.StatusDone
	})
}

func (f *parentFixture) entry(key pushledger.Key) pushledger.Entry {
	f.t.Helper()
	entry, _, err := pushledger.Read(f.h.Path, key)
	if err != nil {
		f.t.Fatalf("pushledger.Read(%s): %v", key, err)
	}
	return entry
}

func (f *parentFixture) pairEntry(slug string) pushledger.Entry {
	f.t.Helper()
	return f.entry(pushledger.RecordsKey(f.h.PairRecordsSibling(slug)))
}

func (f *parentFixture) originTip(branch string) string {
	f.t.Helper()
	return gitkit.RevParse(f.t, f.h.CodeBare, "refs/heads/"+branch)
}

// requireRefusal fails unless the hub holds one held-back record whose way forward holds each of wants.
// With no wants, it fails unless the hub holds no record.
func (f *parentFixture) requireRefusal(wants ...string) {
	f.t.Helper()
	records, err := fabricengine.ListFailedPushes(f.h.Path)
	if err != nil {
		f.t.Fatalf("ListFailedPushes: %v", err)
	}
	if len(wants) == 0 {
		if len(records) != 0 {
			f.t.Errorf("failed-push records = %+v; want none", records)
		}
		return
	}
	if len(records) != 1 || records[0].Class != fabriclayout.PushFailureHeldBack {
		f.t.Fatalf("failed-push records = %+v; want one held-back record", records)
	}
	for _, want := range wants {
		if got := fabricengine.FailedPushWayForward(records[0]); !strings.Contains(got, want) {
			f.t.Errorf("way forward = %q; want it to hold %q", got, want)
		}
	}
}

// TestParentPush_PlainRunsOnThePrime walks runs that land on the prime's branch through every origin-side outcome.
// They cover an unreachable then answering origin and a prime owned elsewhere.
// They also cover landings dropped from the branch and a landing commit removed from it.
// They cover a reset over a dirty file and a failed done write.
// The last are a board origin refusing pushes and a landing recorded again.
// Each scenario takes the next unused run, bar the one that adds its own.
// Each leaves the branch level with origin and no refusal standing.
func TestParentPush_PlainRunsOnThePrime(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	slugs := append([]string{"one", "three"}, plainPushRunSlugs...)
	f := newRunsFixture(t, true, slugs...)
	target := runpusher.LandingTarget(f.h.Location)
	prime := f.h.PrimeWorktree()
	used := 0
	nextRun := func() string {
		used++
		return slugs[used-1]
	}
	var doneRun, doneTip, prunedRun, prunedTip string

	f.step(t, "APrimeOwnedElsewhereRefusesUntilAdoptedAndPushed", func(t *testing.T) {
		run := nextRun()
		before := f.originTip(f.branch)
		tip, _ := f.land(run, target)
		f.setOwners(boardengine.OwnerRequest{Machine: otherMachine, Prime: true, Takeover: true})

		f.pass(target)
		f.requireRefusal("lym adopt root", "`git push` in "+prime)
		if got := f.originTip(f.branch); got != before || f.done(run) {
			t.Errorf("origin tip = %s, done = %v; want nothing pushed and no done write", got, f.done(run))
		}

		machine, err := machinename.Name()
		if err != nil {
			t.Fatalf("machine name: %v", err)
		}
		f.setOwners(boardengine.OwnerRequest{Machine: machine, Prime: true, Takeover: true})
		gitkit.Git(t, prime, "push", "-q")
		f.settleRefused(target)
		if got := f.originTip(f.branch); got != tip || !f.done(run) {
			t.Errorf("origin tip = %s, done = %v; want %s and the done write", got, f.done(run), tip)
		}
		f.requireRefusal()
		doneRun, doneTip = run, tip
	})

	f.step(t, "TwoLandingsSettleOnceTheNewestLands", func(t *testing.T) {
		older, newer := nextRun(), nextRun()
		_, olderRecords := f.land(older, target)
		tip, _ := f.land(newer, target)
		originURL := strings.TrimSpace(gitkit.Git(t, prime, "config", "--get", "remote.origin.url"))

		gitkit.Git(t, prime, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing"))
		f.pass(target)
		f.requireRefusal()
		if held, _, err := pushledger.HeldRecordsCommit(f.h.Path, older); err != nil || held != olderRecords || f.done(older) || f.done(newer) {
			t.Fatalf("with origin unreachable: held = %q, %v, done = %v, %v; want %s held and neither done",
				held, err, f.done(older), f.done(newer), olderRecords)
		}
		gitkit.Git(t, prime, "remote", "set-url", "origin", originURL)

		f.pass(target)
		if got := f.originTip(f.branch); got != tip {
			t.Errorf("origin tip = %s; want the newest landing %s", got, tip)
		}
		if !f.done(older) || !f.done(newer) || len(f.entry(pushledger.LandingKey).Landings) != 0 {
			t.Errorf("done = %v, %v, landings = %+v; want both done and none standing",
				f.done(older), f.done(newer), f.entry(pushledger.LandingKey).Landings)
		}
		if _, held, err := pushledger.HeldRecordsCommit(f.h.Path, older); err != nil || held || !f.pairEntry(older).PushNow {
			t.Errorf("after the settle: held = %v, %v, pair entry = %+v; want the hold released and the pair marked", held, err, f.pairEntry(older))
		}
		f.requireRefusal()
	})

	f.step(t, "ALandingCommitRemovedFromTheParentIsNotPushedUntilItIsMergedAgain", func(t *testing.T) {
		f.addRun("removed", "", false)
		before := f.originTip(f.branch)
		tip, _ := f.land("removed", target)
		gitkit.Git(t, prime, "reset", "-q", "--keep", "HEAD~1")

		f.pass(target)

		f.requireRefusal("git merge --no-ff " + tip)
		if got := f.originTip(f.branch); got != before || f.done("removed") {
			t.Errorf("origin tip = %s, done = %v; want nothing pushed and no done write", got, f.done("removed"))
		}

		gitkit.Git(t, prime, "merge", "--no-ff", "-q", "-m", "merge the removed landing again", tip)
		gitkit.Git(t, prime, "push", "-q")
		f.settleRefused(target)
		f.requireRefusal()
		if got := f.originTip(f.branch); got != gitkit.RevParse(t, prime, "HEAD") || !f.done("removed") {
			t.Errorf("origin tip = %s, done = %v; want the parent's head pushed and the done write", got, f.done("removed"))
		}
	})

	f.step(t, "ADroppedLandingUnderANewerOneRefusesUntilRebasedAndARemovedPairIsNotRecordedAgain", func(t *testing.T) {
		dropped, newer := nextRun(), nextRun()
		f.land(dropped, target)
		f.land(newer, target)
		f.landUnderAnotherCommit(dropped, f.branch)
		other := f.originTip(f.branch)

		f.pass(target)
		f.requireRefusal("rebase", "`git push` in "+prime)
		if got := f.originTip(f.branch); got != other || f.done(newer) {
			t.Errorf("origin tip = %s, newer done = %v; want nothing pushed", got, f.done(newer))
		}

		teardown, err := pairteardown.New(f.h.Location)
		if err != nil {
			t.Fatalf("pairteardown.New: %v", err)
		}
		if _, err := teardown.RemovePair(pairteardown.Request{Slug: dropped, Local: true, Force: true}); err != nil {
			t.Fatalf("RemovePair(%s): %v", dropped, err)
		}
		f.pass(target)
		f.requireRefusal("rebase")
		landings := f.entry(pushledger.LandingKey).Landings
		if got := f.originTip(f.branch); got != other || len(landings) != 1 || landings[0].Run != newer {
			t.Errorf("origin tip = %s, landings = %+v; want %s and the landing of %s alone", got, landings, other, newer)
		}

		gitkit.Git(t, prime, "reset", "-q", "--keep", "@{u}")
		tip := f.merge(newer, prime)
		f.settleRefused(target)
		f.requireRefusal()
		gitkit.Git(t, prime, "push", "-q")
		f.settleRefused(target)
		if got := f.originTip(f.branch); got != tip || !f.done(newer) || f.done(dropped) {
			t.Errorf("origin tip = %s, done = %v, %v; want %s with only %s done", got, f.done(dropped), f.done(newer), tip, newer)
		}
	})

	f.step(t, "ADroppedLandingAloneResetsTheParentAndKeepsItsRecordsHeld", func(t *testing.T) {
		run := nextRun()
		_, records := f.land(run, target)
		f.landUnderAnotherCommit(run, f.branch)

		f.pass(target)
		entry := f.entry(pushledger.LandingKey)
		pair := f.pairEntry(run)
		if len(entry.Landings) != 0 || f.done(run) || pair.HeldRecords != records || pair.Slug != run || pair.Worktree != f.h.PairCodeWorktree(run) {
			t.Errorf("landing entry = %+v, pair entry = %+v, done = %v; want the landing dropped with its records held", entry, pair, f.done(run))
		}
		if got, want := gitkit.RevParse(t, prime, "HEAD"), gitkit.RevParse(t, prime, "@{u}"); got != want {
			t.Errorf("prime head = %s; want origin's tip %s", got, want)
		}
		f.requireRefusal()

		if err := os.RemoveAll(filepath.Dir(pushledger.EntryPath(f.h.Path, pushledger.LandingKey))); err != nil {
			t.Fatalf("delete the ledger: %v", err)
		}
		recordsRef := "refs/heads/" + fabriclayout.RecordsBranchName(f.branches[run])
		if _, err := fabricengine.PushPairAnchored(f.location(run), fabricengine.SyncOptions{}, fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
			t.Fatalf("PushPairAnchored() = %v; want nil", err)
		}
		if got := gitkit.RevParse(t, f.h.RecordsBare, recordsRef); got == records {
			t.Errorf("origin records tip = %s; want the held commit kept off origin with the ledger gone", got)
		}
	})

	f.step(t, "ALandingNoEntryRecordsIsRefusedAtFinalizeAndRecordedAgainPastIt", func(t *testing.T) {
		run := nextRun()
		tip := f.merge(run, prime)

		f.pass(target)
		f.requireRefusal(tip, "lym loom resume")
		if err := runpusher.RecordLanding(target, pushledger.Landing{Run: run, Tip: tip, ParentBranch: f.branch, At: time.Now()}, time.Now()); err != nil {
			t.Fatalf("RecordLanding: %v", err)
		}
		f.settleRefused(target)
		f.requireRefusal()

		if err := os.RemoveAll(filepath.Dir(pushledger.EntryPath(f.h.Path, pushledger.LandingKey))); err != nil {
			t.Fatalf("delete the ledger: %v", err)
		}
		pair := f.location(run)
		if err := state.WriteJSON(shedrun.StatusFile(pair, run), shedrun.StatusLock(pair, run), shedengine.Status{State: shedengine.StateDone}); err != nil {
			t.Fatalf("write the run status: %v", err)
		}
		if ahead, err := f.deps(target).Ahead(); err != nil || !ahead {
			t.Fatalf("Ahead() over a lost ledger = %v, %v; want true", ahead, err)
		}
		f.pass(target)
		if got := f.originTip(f.branch); got != tip || !f.done(run) {
			t.Errorf("origin tip = %s, done = %v; want %s pushed and the done write", got, f.done(run), tip)
		}

		// A done run's commit past origin, as a landing with pushes off leaves it, starts no pusher.
		gitkit.Git(t, prime, "commit", "-q", "--allow-empty", "-m", "again\n\n"+fabriclayout.LandingTrailerKey+": "+run)
		if ahead, err := f.deps(target).Ahead(); err != nil || ahead {
			t.Errorf("Ahead() over a done run's commit = %v, %v; want false", ahead, err)
		}
		gitkit.Git(t, prime, "reset", "-q", "--keep", "HEAD~1")
	})

	f.step(t, "ALandingOnOriginWhoseEntryWasPrunedIsSettledAndARecordedLandingOfASettledRunRecordsNothing", func(t *testing.T) {
		run := nextRun()
		tip, _ := f.land(run, target)
		gitkit.Git(t, prime, "push", "-q")
		f.prune(run)

		f.pass(target)

		if landings := f.entry(pushledger.LandingKey).Landings; len(landings) != 0 {
			t.Errorf("landings = %+v; want the pruned run's landing settled", landings)
		}
		f.requireRefusal()
		prunedRun, prunedTip = run, tip

		for _, settled := range []pushledger.Landing{{Run: doneRun, Tip: doneTip}, {Run: prunedRun, Tip: prunedTip}} {
			settled.ParentBranch, settled.At = f.branch, time.Now()
			if err := runpusher.RecordLanding(target, settled, time.Now()); err != nil {
				t.Fatalf("RecordLanding(%s): %v", settled.Run, err)
			}
			if landings := f.entry(pushledger.LandingKey).Landings; len(landings) != 0 {
				t.Errorf("landings after recording %s again = %+v; want none, since origin holds the tip of a done or pruned run", settled.Run, landings)
			}
		}
	})

	f.step(t, "AFailedDoneWriteHoldsBackNoPushOfALaterLanding", func(t *testing.T) {
		first, second := nextRun(), nextRun()
		f.land(first, target)
		gitkit.Git(t, prime, "push", "-q")
		tip, _ := f.land(second, target)
		deps := f.deps(target)
		doneWrite := deps.Parent.DoneWrite
		deps.Parent.DoneWrite = func(run string) error {
			if run == first {
				return errors.New("the board is busy")
			}
			return doneWrite(run)
		}
		if err := markPushNow(deps, target); err != nil {
			t.Fatalf("mark the push now: %v", err)
		}

		if _, err := runpusher.Run(context.Background(), target, deps); !errors.Is(err, errPassWaits) {
			t.Fatalf("Run() = %v; want the wait before the owed done write is made again", err)
		}

		landings := f.entry(pushledger.LandingKey).Landings
		if got := f.originTip(f.branch); got != tip || !f.done(second) || len(landings) != 1 || landings[0].Run != first {
			t.Errorf("origin tip = %s, second done = %v, landings = %+v; want %s pushed, the second done and the first's landing standing",
				got, f.done(second), landings, tip)
		}
		// Only an owed result doubles the interval; a landed push writes the base of one minute.
		if got := f.entry(pushledger.LandingKey).IntervalS; got != 120 {
			t.Errorf("interval after the pass = %ds; want 120s, the base doubled for the owed done write", got)
		}

		f.pass(target)
		if !f.done(first) || len(f.entry(pushledger.LandingKey).Landings) != 0 {
			t.Errorf("first done = %v, landings = %+v; want the owed done write made and nothing standing", f.done(first), f.entry(pushledger.LandingKey).Landings)
		}
		f.requireRefusal()
	})

	f.step(t, "ARefusedResetIsRecordedAndMadeAgain", func(t *testing.T) {
		run := nextRun()
		gitkit.CommitFile(t, prime, "shared.txt", "base\n", "a shared file")
		gitkit.Git(t, prime, "push", "-q")
		tip, _ := f.land(run, target)
		// Origin changes the shared file too, so the reset to origin has to rewrite it.
		clone := f.clone(f.h.CodeBare, f.branch)
		gitkit.CommitFile(t, clone, "shared.txt", "changed on origin\n", "change the shared file")
		gitkit.CommitFile(t, clone, run+".txt", run+"\n", "the work of "+run+" landed elsewhere")
		gitkit.Git(t, clone, "push", "-q")
		if err := os.WriteFile(filepath.Join(prime, "shared.txt"), []byte("edited\n"), 0o644); err != nil {
			t.Fatalf("edit shared.txt: %v", err)
		}

		f.pass(target)
		f.requireRefusal(tip)

		gitkit.Git(t, prime, "checkout", "--", "shared.txt")
		// A landing holds the parent lock while it moves the branch, so the reset leaves the branch alone.
		locks := &parentlock.Store{Dir: parentlock.Dir(fabriclayout.BoltDir(f.h.Path))}
		self := proc.SelfRecord()
		landing := parentlock.Owner{Slug: "landing", PID: self.PID, StartTime: self.StartTime}
		if attempt, err := locks.TryAcquire(f.branch, landing); err != nil || !attempt.Granted {
			t.Fatalf("TryAcquire() = %+v, %v; want the lock granted", attempt, err)
		}
		held := gitkit.RevParse(t, prime, "HEAD")
		f.settleRefused(target)
		f.requireRefusal(tip)
		if got := gitkit.RevParse(t, prime, "HEAD"); got != held {
			t.Errorf("prime head under a held parent lock = %s; want it left at %s", got, held)
		}
		if entries, err := locks.List(); err != nil || len(entries) != 1 || len(entries[0].Waiters) != 0 {
			t.Errorf("parent locks after the refused reset = %+v, %v; want the landing's alone with no waiter", entries, err)
		}
		if released, err := locks.Release(f.branch, landing); err != nil || !released {
			t.Fatalf("Release() = %v, %v; want the lock released", released, err)
		}

		f.settleRefused(target)
		f.requireRefusal()
		if got, want := gitkit.RevParse(t, prime, "HEAD"), f.originTip(f.branch); got != want {
			t.Errorf("prime head = %s; want origin's tip %s", got, want)
		}
	})

	f.step(t, "ALandingOnOriginWithItsDoneWriteFailedIsNotPushedBehindOrigin", func(t *testing.T) {
		run := nextRun()
		f.land(run, target)
		gitkit.Git(t, prime, "push", "-q")
		f.makeBoardOriginRefusePushes()
		f.landUnderAnotherCommit("elsewhere", f.branch)
		ahead := f.originTip(f.branch)

		f.pass(target)

		landings := f.entry(pushledger.LandingKey).Landings
		if got := f.originTip(f.branch); got != ahead || len(landings) != 1 || landings[0].Run != run {
			t.Errorf("origin tip = %s, landings = %+v; want %s kept and the run's landing standing", got, landings, ahead)
		}
		records, err := fabricengine.ListFailedPushes(f.h.Path)
		if err != nil {
			t.Fatalf("ListFailedPushes: %v", err)
		}
		if codeRecords := slices.DeleteFunc(records, func(r fabriclayout.FailedPush) bool { return r.Repo != fabriclayout.RepoCode }); len(codeRecords) != 0 {
			t.Errorf("failed code-push records = %+v; want none, since no push behind origin is made", codeRecords)
		}
	})

	f.step(t, "ADoneWriteThatFailsOtherThanForAMissingEntryReturnsTheError", func(t *testing.T) {
		err := f.deps(target).Parent.DoneWrite(nextRun())

		if err == nil || errors.Is(err, boardengine.ErrTaskNotFound) {
			t.Errorf("DoneWrite() = %v; want an error that is no missing entry", err)
		}
	})

	f.step(t, "ALandingOfADoneRunOriginLacksIsRecordedAgain", func(t *testing.T) {
		gitkit.Git(t, prime, "commit", "-q", "--allow-empty", "-m", "again\n\n"+fabriclayout.LandingTrailerKey+": "+doneRun)
		tip := gitkit.RevParse(t, prime, "HEAD")

		landing := pushledger.Landing{Run: doneRun, Tip: tip, ParentBranch: f.branch, At: time.Now()}
		if err := runpusher.RecordLanding(target, landing, time.Now()); err != nil {
			t.Fatalf("RecordLanding: %v", err)
		}

		landings := f.entry(pushledger.LandingKey).Landings
		if !slices.ContainsFunc(landings, func(l pushledger.Landing) bool { return l.Run == doneRun && l.Tip == tip }) {
			t.Errorf("landings = %+v; want the landing of the done run recorded, since origin lacks its tip", landings)
		}
	})
}

// TestParentPush_BeamRunsOnThePrime walks beam runs, which another machine can own, through the prime's landing target:
// held back while owned elsewhere, taken over on origin alone and dropped while owned elsewhere.
// A failed hand-over is made again.
// Each scenario leaves the branch level with origin and no refusal standing.
func TestParentPush_BeamRunsOnThePrime(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newRunsFixture(t, false, "one", "two")
	target := runpusher.LandingTarget(f.h.Location)
	prime := f.h.PrimeWorktree()
	takeOver := func(slug string) {
		f.setOwners(boardengine.OwnerRequest{Machine: otherMachine, Slugs: []string{slug}, Beam: true, Takeover: true})
	}

	f.step(t, "ARunOwnedElsewhereHoldsItsLandingWhileAnOlderTipIsPushedAndTheRefusalEndsOnceItsTipIsOnOrigin", func(t *testing.T) {
		f.addRun("moved", "", true)
		older, _ := f.land("one", target)
		_, records := f.land("moved", target)
		takeOver("moved")

		f.pass(target)

		f.requireRefusal("lym adopt moved")
		if got := f.originTip(f.branch); got != older || !f.done("one") || f.done("moved") {
			t.Errorf("origin tip = %s, done = %v, %v; want %s with only the older done", got, f.done("one"), f.done("moved"), older)
		}

		gitkit.Git(t, prime, "push", "-q")
		f.settleRefused(target)
		f.requireHandedOver("moved", records)
		f.requireRefusal()

		tip, _ := f.land("two", target)
		f.pass(target)
		if got := f.originTip(f.branch); got != tip || !f.done("two") {
			t.Errorf("origin tip = %s, done = %v; want %s pushed and the done write", got, f.done("two"), tip)
		}
	})

	originOnly := []struct {
		name string
		slug string
		act  func(f *parentFixture, target runpusher.Target)
	}{
		{"APassHandsOverALandedRunTakenOverOnOriginAlone", "taken", (*parentFixture).pass},
		{"SettleRefusedHandsOverALandedRunTakenOverOnOriginAlone", "retaken", (*parentFixture).settleRefused},
	}
	for _, tt := range originOnly {
		f.step(t, tt.name, func(t *testing.T) {
			f.addRun(tt.slug, "", true)
			_, records := f.land(tt.slug, target)
			gitkit.Git(t, prime, "push", "-q")
			f.takeOverOnOriginOnly(tt.slug)

			tt.act(f, target)

			f.requireHandedOver(tt.slug, records)
			f.requireRefusal()
		})
	}

	f.step(t, "ADroppedRunOwnedElsewhereIsResetAndHandedOver", func(t *testing.T) {
		f.addRun("dropped", "", true)
		_, records := f.land("dropped", target)
		f.landUnderAnotherCommit("dropped", f.branch)
		takeOver("dropped")

		f.pass(target)

		f.requireHandedOver("dropped", records)
		if got, want := gitkit.RevParse(t, prime, "HEAD"), f.originTip(f.branch); got != want {
			t.Errorf("prime head = %s; want origin's tip %s", got, want)
		}
		f.requireRefusal()
	})

	f.step(t, "AFailedHandOverIsRecordedAndMadeAgain", func(t *testing.T) {
		f.addRun("busy", "", true)
		f.land("busy", target)
		gitkit.Git(t, prime, "push", "-q")
		takeOver("busy")
		var handedOver []string
		handOverErr := errors.New("the pair is busy")
		deps := f.deps(target)
		deps.Parent.HandOver = func(run, owner string) error {
			handedOver = append(handedOver, run+" to "+owner)
			return handOverErr
		}

		if err := runpusher.SettleRefused(context.Background(), target, deps); err != nil {
			t.Fatalf("SettleRefused() = %v; want nil", err)
		}
		f.requireRefusal("hand-over of busy")
		// The owed hand-over alone makes the target ahead, so a pusher runs it once no record stands.
		if ahead, err := deps.Ahead(); err != nil || !ahead {
			t.Errorf("Ahead() with a hand-over owed = %v, %v; want true", ahead, err)
		}

		handOverErr = nil
		if err := runpusher.SettleRefused(context.Background(), target, deps); err != nil {
			t.Fatalf("SettleRefused() = %v; want nil", err)
		}
		f.requireRefusal()
		want := []string{"busy to " + otherMachine, "busy to " + otherMachine}
		if owed := f.entry(pushledger.LandingKey).HandOvers; !slices.Equal(handedOver, want) || len(owed) != 0 {
			t.Errorf("hand-overs = %q, still owed %v; want %q and none owed", handedOver, owed, want)
		}
	})
}

// TestParentPush_ABeamParentsLandings walks the landings of a beam's members through the beam's own target:
// a dropped landing refused until rebased, a landing recorded on the beam's own ledger entry and pushed,
// and a beam parent held back whole while another machine owns one of its runs.
func TestParentPush_ABeamParentsLandings(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f := newParentFixture(t)
	f.addRun("beam", "", true)
	f.addRun("member", "beam", false)
	f.addRun("later", "beam", false)
	f.addRun("sibling", "beam", false)
	f.addRun("moved", "beam", true)
	beam := f.location("beam")
	gitkit.Git(t, beam.WorktreePath(), "push", "-q", "-u", "origin", "HEAD")
	target, err := runpusher.ParentTarget(f.h.Location, beam)
	if err != nil {
		t.Fatalf("ParentTarget: %v", err)
	}
	beamBranch := f.branches["beam"]

	f.step(t, "ABeamParentsOnlyDroppedLandingIsUnrefusedOnceRebasedAndTheNextLandsOnTheBeamsOwnEntry", func(t *testing.T) {
		f.land("member", target)
		gitkit.CommitFile(t, beam.WorktreePath(), "plain.txt", "plain\n", "a plain commit")
		f.landUnderAnotherCommit("member", beamBranch)
		f.pass(target)
		f.requireRefusal("rebase", "`lym fabric push` in ")

		gitkit.Git(t, beam.WorktreePath(), "reset", "-q", "--keep", "@{u}")
		f.settleRefused(target)
		f.requireRefusal()

		tip, _ := f.land("later", target)
		entry := f.pairEntry("beam")
		if len(entry.Landings) != 1 || entry.Slug != "beam" || entry.Worktree != beam.WorktreePath() || len(f.entry(pushledger.LandingKey).Landings) != 0 {
			t.Fatalf("beam entry = %+v; want the landing on the beam's key alone", entry)
		}
		f.pass(target)
		if got := f.originTip(beamBranch); got != tip || !f.done("later") {
			t.Errorf("origin beam tip = %s, later done = %v; want %s and the done write", got, f.done("later"), tip)
		}
		f.requireRefusal()
	})

	f.step(t, "ABeamParentIsHeldBackWhole", func(t *testing.T) {
		before := f.originTip(beamBranch)
		f.land("sibling", target)
		f.land("moved", target)
		f.setOwners(boardengine.OwnerRequest{Machine: otherMachine, Slugs: []string{"moved"}, Beam: true, Takeover: true})

		f.pass(target)

		f.requireRefusal("lym adopt moved")
		if got := f.originTip(beamBranch); got != before || f.done("sibling") || f.done("moved") {
			t.Errorf("origin beam tip = %s, done = %v, %v; want nothing pushed", got, f.done("sibling"), f.done("moved"))
		}
	})
}
