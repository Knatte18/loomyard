// parentpush_integration_test.go drives the parent step of the pusher over a hubforge hub with bare origins.
// It goes through the pusher verb's seams: fabric's parent steps, the board's done write and the refused-push records.
// Two flows run in parallel, each over its own copy of the runs template;
// the held-landings flow runs its scenarios one after another.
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
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// errPassWaits ends a pass at the point where the pusher would wait.
var errPassWaits = errors.New("the pusher waits")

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
	if err := runpusher.RecordLanding(target, landing); err != nil {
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

// newParentPushFlow returns the fixture of one parent push flow, a copy of the runs template, with its landing target.
func newParentPushFlow(t *testing.T) (*parentFixture, runpusher.Target) {
	t.Helper()
	f := newRunsFixture(t, true, "one", "two", "three", "four")
	return f, runpusher.LandingTarget(f.h.Location)
}

// TestParentPush_HeldLandingsSettleWithTheirDoneWrites walks the prime's landings through their settle and done writes.
// Landings are held while origin is unreachable, and they are pushed with their done writes once it answers.
// A landing origin holds records nothing once its run is done or pruned.
// Once the board's origin refuses pushes, a landing whose done write fails is not pushed behind origin.
// A done run's landing that origin lacks is recorded again.
// Each scenario before the board's origin refuses pushes leaves the branch level with origin and no refusal standing.
func TestParentPush_HeldLandingsSettleWithTheirDoneWrites(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, target := newParentPushFlow(t)
	prime := f.h.PrimeWorktree()
	var doneRun, doneTip string

	f.step(t, "TwoLandingsAreHeldWhileOriginIsUnreachableAndSettleOnceTheNewestLands", func(t *testing.T) {
		older, newer := "one", "two"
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
		doneRun, doneTip = newer, tip
	})

	f.step(t, "ALandingOnOriginWhoseEntryWasPrunedIsSettledAndARecordedLandingOfASettledRunRecordsNothing", func(t *testing.T) {
		run := "pruned"
		f.addRun(run, "", false)
		tip, _ := f.land(run, target)
		gitkit.Git(t, prime, "push", "-q")
		f.prune(run)

		f.pass(target)

		if landings := f.entry(pushledger.LandingKey).Landings; len(landings) != 0 {
			t.Errorf("landings = %+v; want the pruned run's landing settled", landings)
		}
		f.requireRefusal()

		for _, settled := range []pushledger.Landing{{Run: doneRun, Tip: doneTip}, {Run: run, Tip: tip}} {
			settled.ParentBranch, settled.At = f.branch, time.Now()
			if err := runpusher.RecordLanding(target, settled); err != nil {
				t.Fatalf("RecordLanding(%s): %v", settled.Run, err)
			}
			if landings := f.entry(pushledger.LandingKey).Landings; len(landings) != 0 {
				t.Errorf("landings after recording %s again = %+v; want none, since origin holds the tip of a done or pruned run", settled.Run, landings)
			}
		}
	})

	f.step(t, "ALandingOnOriginWithItsDoneWriteFailedIsNotPushedBehindOrigin", func(t *testing.T) {
		run := "behind"
		f.addRun(run, "", false)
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
		// The run's entry stands, so its done write fails on the refused push and not on a missing entry.
		if err := f.deps(target).Parent.DoneWrite(run); err == nil || errors.Is(err, boardengine.ErrTaskNotFound) {
			t.Errorf("DoneWrite() = %v; want an error that is no missing entry", err)
		}
	})

	f.step(t, "ALandingOfADoneRunOriginLacksIsRecordedAgain", func(t *testing.T) {
		gitkit.Git(t, prime, "commit", "-q", "--allow-empty", "-m", "again\n\n"+fabriclayout.LandingTrailerKey+": "+doneRun)
		tip := gitkit.RevParse(t, prime, "HEAD")

		landing := pushledger.Landing{Run: doneRun, Tip: tip, ParentBranch: f.branch, At: time.Now()}
		if err := runpusher.RecordLanding(target, landing); err != nil {
			t.Fatalf("RecordLanding: %v", err)
		}

		landings := f.entry(pushledger.LandingKey).Landings
		if !slices.ContainsFunc(landings, func(l pushledger.Landing) bool { return l.Run == doneRun && l.Tip == tip }) {
			t.Errorf("landings = %+v; want the landing of the done run recorded, since origin lacks its tip", landings)
		}
	})
}

// TestParentPush_ABeamMembersLandingIsPushedThroughTheBeamsOwnTarget lands a member of a beam on the beam pair's branch.
// The landing is recorded on the beam's own ledger key alone, and a pass pushes it with the member's done write.
func TestParentPush_ABeamMembersLandingIsPushedThroughTheBeamsOwnTarget(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	f, _ := newParentPushFlow(t)
	f.addRun("beam", "", true)
	f.addRun("member", "beam", false)
	beam := f.location("beam")
	beamBranch := f.branches["beam"]
	gitkit.Git(t, beam.WorktreePath(), "push", "-q", "-u", "origin", "HEAD")
	beamTarget, err := runpusher.ParentTarget(f.h.Location, beam)
	if err != nil {
		t.Fatalf("ParentTarget: %v", err)
	}

	tip, _ := f.land("member", beamTarget)
	entry := f.pairEntry("beam")
	if len(entry.Landings) != 1 || entry.Slug != "beam" || entry.Worktree != beam.WorktreePath() || len(f.entry(pushledger.LandingKey).Landings) != 0 {
		t.Fatalf("beam entry = %+v; want the landing on the beam's key alone", entry)
	}
	f.pass(beamTarget)
	if got := f.originTip(beamBranch); got != tip || !f.done("member") {
		t.Errorf("origin beam tip = %s, member done = %v; want %s and the done write", got, f.done("member"), tip)
	}
	f.requireRefusal()
}
