//go:build !windows

// handover_integration_test.go drives PushRun and HandOverOwnedElsewhere over hub pairs.
// The records origin of a pair holds another machine's takeover entry, or the run is handed over from this side.

package pairteardown_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fabricvocab"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// handOverFixture is a hub pair with local transitions on both sides and a registered sleeping process.
// Another machine's takeover entry for the pair's run may sit on origin's records branch.
type handOverFixture struct {
	h        *hubforge.Hub
	slug     string
	pair     *lymcwd.Location
	entry    shedengine.Takeover
	sleeper  *exec.Cmd
	sleeperG chan struct{}
}

// plainPairShape is the start hub of a test that needs one plain pair under the template's slug.
var plainPairShape = hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}}

// primedPair is a hub holding the template pair, pushed once, with a code and a records commit origin lacks.
// A copy of it needs no pair added or pushed.
var primedPair = &hubforge.Registration{
	Key:  "pairteardown-primed-pair",
	Base: plainPairShape,
	Build: func(tb testing.TB, h *hubforge.Hub) {
		const slug = hubforge.TemplatePairSlug
		pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			tb.Fatalf("ResolveWorktree: %v", err)
		}
		if _, err := fabricengine.PushPairAnchored(pair, fabricengine.EnvSyncOptions(), fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
			tb.Fatalf("priming push error = %v", err)
		}
		gitkit.CommitFile(tb, h.PairCodeWorktree(slug), "code-file.txt", "code\n", "code transition")
		gitkit.CommitFile(tb, h.PairRecordsSibling(slug), "records-file.txt", "records\n", "records transition")
	},
}

// newHandOverFixture returns a fixture over a copy of the primed hub,
// with a sleeping process registered under the pair's slug.
// The takeover entry is on the pair's records branch only when plantTakeover is set.
func newHandOverFixture(t *testing.T, plantTakeover bool) *handOverFixture {
	t.Helper()

	h := hubforge.CopyRegistered(t, primedPair)
	const slug = hubforge.TemplatePairSlug
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	f := &handOverFixture{h: h, slug: slug, pair: pair, entry: shedengine.Takeover{Machine: "oslo-takeover-test", Subject: "sub", At: "2026-11-16T10:00:00Z"}}

	if plantTakeover {
		f.plantRunRecord(t, fabriclayout.RecordsBranchName(gitkit.CurrentBranch(t, h.PairCodeWorktree(slug))), slug, shedengine.Status{State: shedengine.StateRunning}, &f.entry)
	}

	sleeper := execkit.Command("sleep", "300")
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("start the sleeping process: %v", err)
	}
	f.sleeper, f.sleeperG = sleeper, make(chan struct{})
	go func() {
		_ = sleeper.Wait()
		close(f.sleeperG)
	}()
	t.Cleanup(func() { _ = syscall.Kill(-sleeper.Process.Pid, syscall.SIGKILL) })
	if err := runproc.Register(fabriclayout.RunProcDir(h.Path), slug, runproc.ChildRecord(sleeper.Process.Pid, runproc.RoleBatten, []string{"sleep", "300"})); err != nil {
		t.Fatalf("register the sleeping process: %v", err)
	}
	return f
}

// plantRunRecord commits the status file of the run slug to branch on the records origin,
// leaving the hub's worktrees as they are.
// A non-nil takeover is written as the record's takeover entry.
func (f *handOverFixture) plantRunRecord(t *testing.T, branch, slug string, status shedengine.Status, takeover *shedengine.Takeover) {
	t.Helper()

	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
	}
	status.Takeover = takeover
	content, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal the status: %v", err)
	}
	other := filepath.Join(t.TempDir(), "other")
	gitkit.Git(t, filepath.Dir(other), "clone", "--branch", branch, f.h.RecordsBare, other)
	gitkit.CommitFile(t, other, statusRel, string(content), "run record of "+slug)
	gitkit.Git(t, other, "push", "origin", branch)
}

// writeLocalBattenRecord writes the local batten record of the fixture's run, held at Land and holding a pause intent.
func (f *handOverFixture) writeLocalBattenRecord(t *testing.T) shedengine.Status {
	t.Helper()

	status := shedengine.Status{State: shedengine.StatePaused, CurrentProducer: "Land", PauseIntent: &shedengine.PauseIntent{By: "test", At: "2026-11-16T09:00:00Z"}}
	if err := state.WriteJSON(shedrun.StatusFile(f.h.Location, f.slug), shedrun.StatusLock(f.h.Location, f.slug), status); err != nil {
		t.Fatalf("write the local batten record: %v", err)
	}
	return status
}

// requireProcessEnded fails the test unless the sleeping process exits.
func (f *handOverFixture) requireProcessEnded(t *testing.T) {
	t.Helper()

	select {
	case <-f.sleeperG:
	case <-time.After(30 * time.Second):
		t.Fatalf("the registered process %d is still running; want it ended by the hand-over", f.sleeper.Process.Pid)
	}
}

// requireHandedOver fails the test unless err wraps ErrHandedOver and names the entry's machine.
func (f *handOverFixture) requireHandedOver(t *testing.T, err error) {
	t.Helper()

	if !errors.Is(err, fabricengine.ErrHandedOver) || !strings.Contains(err.Error(), f.entry.Machine) {
		t.Fatalf("PushRun() error = %v; want one wrapping ErrHandedOver and naming %q", err, f.entry.Machine)
	}
}

// requireMark fails the test unless the hub holds this machine's hand-over mark naming the entry's machine.
func (f *handOverFixture) requireMark(t *testing.T) {
	t.Helper()

	mark, found, err := fabricengine.ReadHandOverMark(f.h.Path, f.slug)
	if err != nil || !found || mark.Machine != f.entry.Machine {
		t.Errorf("ReadHandOverMark() = %+v, %v, %v; want a mark naming %q", mark, found, err, f.entry.Machine)
	}
}

// recordNotices returns a push notifier that records each notice line and reports it posted, and the recorded lines.
func recordNotices() (fabricengine.PushNotifier, *[]string) {
	var lines []string
	notify := func(_ string, notice fabriclayout.PushNotice) (bool, error) {
		lines = append(lines, notice.Line)
		return true, nil
	}
	return notify, &lines
}

// skipBackoff is a backoff sleep that returns at once.
func skipBackoff(time.Duration) {}

// refuseRecordsPushes makes the records origin of h refuse every push.
func refuseRecordsPushes(t *testing.T, h *hubforge.Hub) {
	t.Helper()

	hook := filepath.Join(h.RecordsBare, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatalf("create the hooks directory: %v", err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write the pre-receive hook: %v", err)
	}
}

func TestHandOverOwnedElsewhere(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// Each step takes a hub copy of its own, since a hand-over removes the pair and a refused push leaves a hook on origin.

	handOver := func(f *handOverFixture, push pairteardown.RunPush) error {
		if push.BackoffSleep == nil {
			push.BackoffSleep = skipBackoff
		}
		return pairteardown.HandOverOwnedElsewhere(f.h.Location, f.slug, f.entry.Machine, push)
	}

	// The local record stands at Land,
	// so this step also pins that a run past its parent-side merge is handed over like any other.
	t.Run("OwedCommitsAndArchiveTagsReachOriginTheProcessEndsAndThePairIsGone", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, false)
		h := f.h
		f.writeLocalBattenRecord(t)
		submodule := addSubmoduleWork(t, h, f.slug)
		// Only an uncommitted file leaves a tip origin lacks once the owed commits are pushed, so each side holds one to archive.
		for _, dir := range []string{h.PairCodeWorktree(f.slug), h.PairRecordsSibling(f.slug)} {
			if err := os.WriteFile(filepath.Join(dir, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
				t.Fatalf("write an uncommitted file in %s: %v", dir, err)
			}
		}
		notify, lines := recordNotices()
		codeBranch := gitkit.CurrentBranch(t, h.PairCodeWorktree(f.slug))
		codeHead := gitkit.RevParse(t, h.PairCodeWorktree(f.slug), "HEAD")
		recordsHead := gitkit.RevParse(t, h.PairRecordsSibling(f.slug), "HEAD")

		if err := handOver(f, pairteardown.RunPush{Notifier: notify}); err != nil {
			t.Fatalf("HandOverOwnedElsewhere() error = %v; want nil", err)
		}

		if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+fabriclayout.RecordsBranchName(codeBranch)); got != recordsHead {
			t.Errorf("origin records tip = %s; want the local commit %s pushed first", got, recordsHead)
		}
		if got := gitkit.RevParse(t, h.CodeBare, "refs/heads/"+codeBranch); got != codeHead {
			t.Errorf("origin code tip = %s; want the local commit %s, with the origin branch standing", got, codeHead)
		}
		for name, bare := range map[string]string{"code": h.CodeBare, "records": h.RecordsBare} {
			if tags := ownerArchiveTags(t, bare, f.slug); len(tags) == 0 {
				t.Errorf("owner archive tags on the %s origin = none; want one for the uncommitted files", name)
			}
		}
		f.requireProcessEnded(t)
		if len(*lines) != 1 || !strings.Contains((*lines)[0], f.entry.Machine) || !strings.Contains((*lines)[0], "pause intent") {
			t.Errorf("notices = %q; want one naming %q and the pause intent", *lines, f.entry.Machine)
		}
		f.requireMark(t)

		// The pair outlives the hand-over and a later removal until its submodule's commit is pushed.
		requirePairStanding(t, h, f.slug)
		again := pairteardown.HandOver(h.Location, f.slug, fabriclayout.TakeoverEntry{Machine: f.entry.Machine}, pairteardown.RunPush{BackoffSleep: skipBackoff, Notifier: notify})
		f.requireHandedOver(t, again)
		codeSide := fabricvocab.SideTokens()[1]
		if want := "its pair stays, since its removal would lose work: in the " + codeSide + " worktree, submodule sub holds 1 commit(s)"; !strings.Contains(again.Error(), want) {
			t.Errorf("HandOver() error = %v; want one containing %q", again, want)
		}
		if _, err := pairteardown.RemoveHandedOverPair(h.Location, f.slug); err == nil || !strings.Contains(err.Error(), "submodule sub holds 1 commit(s)") {
			t.Errorf("RemoveHandedOverPair() error = %v; want one naming the submodule's commit", err)
		}
		requirePairStanding(t, h, f.slug)
		gitkit.Git(t, submodule, "push", "--quiet", "origin", "HEAD:refs/heads/submodule-work")
		if _, err := pairteardown.RemoveHandedOverPair(h.Location, f.slug); err != nil {
			t.Fatalf("RemoveHandedOverPair() error = %v; want nil once the submodule's commit is pushed", err)
		}
		requirePairGone(t, h, f.slug)
	})

	t.Run("ACodeTipWithASecretFileStaysOnThisMachineAndTheHandOverFinishes", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, false)
		h := f.h
		secret := gitkit.CommitFile(t, h.PairCodeWorktree(f.slug), ".env", "TOKEN=x\n", "a secret file")
		notify, lines := recordNotices()

		if err := handOver(f, pairteardown.RunPush{Notifier: notify}); err != nil {
			t.Fatalf("HandOverOwnedElsewhere() error = %v; want nil", err)
		}

		if strings.Contains(gitkit.Git(t, h.CodeBare, "log", "--all", "--format=%H"), secret) {
			t.Errorf("origin holds the commit %s with the secret file", secret)
		}
		requirePairGone(t, h, f.slug)
		f.requireMark(t)
		withheld := fabriclayout.OwnerArchiveTagName(f.slug, secret) + " stays on this machine alone"
		if !slices.ContainsFunc(*lines, func(line string) bool { return strings.Contains(line, withheld) }) {
			t.Errorf("notices = %q; want one holding %q", *lines, withheld)
		}
	})

	t.Run("ATakeoverEntryOnOriginPushesNothingFirstAndAnswersNil", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, false)
		h := f.h
		primeBranch := gitkit.CurrentBranch(t, h.PrimeRecords())
		gitkit.Git(t, h.PrimeRecords(), "push", "--set-upstream", "origin", primeBranch)
		f.plantRunRecord(t, primeBranch, f.slug, shedengine.Status{State: shedengine.StateRunning}, &f.entry)
		originRecords := "refs/heads/" + fabriclayout.RecordsBranchName(gitkit.CurrentBranch(t, h.PairCodeWorktree(f.slug)))
		before := gitkit.RevParse(t, h.RecordsBare, originRecords)

		if err := handOver(f, pairteardown.RunPush{}); err != nil {
			t.Fatalf("HandOverOwnedElsewhere() error = %v; want nil", err)
		}

		if got := gitkit.RevParse(t, h.RecordsBare, originRecords); got != before {
			t.Errorf("origin records tip = %s; want it unchanged at %s, nothing pushed first", got, before)
		}
		f.requireProcessEnded(t)
		f.requireMark(t)
	})

	t.Run("AnEmptiedOriginRecordIsReportedWithItsPlace", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, false)
		h := f.h
		primeBranch := gitkit.CurrentBranch(t, h.PrimeRecords())
		gitkit.Git(t, h.PrimeRecords(), "push", "--set-upstream", "origin", primeBranch)
		_, statusRel, err := shedrun.TreeRunFileRels(f.slug)
		if err != nil {
			t.Fatalf("TreeRunFileRels(%q): %v", f.slug, err)
		}
		tip := gitkit.CommitOnBare(t, h.RecordsBare, primeBranch, statusRel, "", "empty the batten record")

		err = handOver(f, pairteardown.RunPush{})

		want := fmt.Sprintf("read its batten record on origin: parse %s at %s in %s", statusRel, tip, h.PrimeRecords())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("HandOverOwnedElsewhere() error = %v; want one holding %q", err, want)
		}
	})

	t.Run("AFailedPushReturnsItsErrorAndWritesNoArchiveTagAndNoMark", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, false)
		refuseRecordsPushes(t, f.h)

		notify, lines := recordNotices()
		sleeps := 0
		primeBranch := gitkit.CurrentBranch(t, f.h.PrimeRecords())

		err := handOver(f, pairteardown.RunPush{Notifier: notify, BackoffSleep: func(time.Duration) { sleeps++ }})

		if err == nil || !strings.Contains(err.Error(), "push its owed commits") {
			t.Errorf("HandOverOwnedElsewhere() error = %v; want one naming the push step", err)
		}
		if sleeps == 0 {
			t.Errorf("backoff sleeps = 0; want the retries of the declined push to sleep through BackoffSleep")
		}
		if want := "records branch " + primeBranch + " failed"; len(*lines) != 1 || !strings.Contains((*lines)[0], want) {
			t.Errorf("notices = %q; want one holding %q", *lines, want)
		}
		for name, bare := range map[string]string{"code": f.h.CodeBare, "records": f.h.RecordsBare} {
			if tags := ownerArchiveTags(t, bare, f.slug); len(tags) != 0 {
				t.Errorf("owner archive tags on the %s origin = %q; want none", name, tags)
			}
		}
		if mark, found, markErr := fabricengine.ReadHandOverMark(f.h.Path, f.slug); markErr != nil || found {
			t.Errorf("ReadHandOverMark() = %+v, %v, %v; want no mark", mark, found, markErr)
		}
	})
}

// writeLedgerEntry replaces the entry of key in the ledger of the hub at hubPath, removing it when entry is nil.
func writeLedgerEntry(t *testing.T, hubPath string, key pushledger.Key, entry *pushledger.Entry) {
	t.Helper()
	err := pushledger.Update(hubPath, key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
		if entry == nil {
			return pushledger.Entry{}, false, nil
		}
		return *entry, true, nil
	})
	if err != nil {
		t.Fatalf("pushledger.Update(%s): %v", key, err)
	}
}

func TestPushRun_StopsShortOfAHeldRecordsCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const slug = hubforge.TemplatePairSlug
	h := hubforge.CopyRegistered(t, primedPair)
	boardkit.InstallReplay(t)
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	push := func(l *lymcwd.Location, runSlug string, push pairteardown.RunPush) fabriclayout.PushResult {
		t.Helper()
		push.LockWait = fabriclayout.LockWaitUnbounded
		result, err := pairteardown.PushRun(h.Location, l, runSlug, push)
		if err != nil {
			t.Fatalf("PushRun(%s) error = %v; want nil", l.WorktreeName, err)
		}
		return result
	}

	records := h.PairRecordsSibling(slug)
	recordsRef := "refs/heads/" + fabriclayout.RecordsBranchName(gitkit.CurrentBranch(t, h.PairCodeWorktree(slug)))
	originRecords := func() string { return gitkit.RevParse(t, h.RecordsBare, recordsRef) }
	below := gitkit.CommitFile(t, records, "below.txt", "below\n", "records below the hold")
	held := gitkit.CommitFile(t, records, "held.txt", "held\n", "held records")
	after := gitkit.CommitFile(t, records, "after.txt", "after\n", "records after the hold")
	landing := pushledger.Landing{Run: slug, Tip: held, RecordsCommit: held, ParentBranch: "main", At: time.Unix(1, 0)}
	writeLedgerEntry(t, h.Path, pushledger.LandingKey, &pushledger.Entry{Landings: []pushledger.Landing{landing}})

	push(pair, slug, pairteardown.RunPush{})
	if got := originRecords(); got != below {
		t.Errorf("origin records tip = %s; want it short of the held commit at %s", got, below)
	}

	primeRecords := gitkit.CommitFile(t, h.PrimeRecords(), "prime.txt", "prime\n", "prime records")
	push(h.Location, slug, pairteardown.RunPush{})
	if got := gitkit.RevParse(t, h.PrimeRecords(), "@{u}"); got != primeRecords {
		t.Errorf("prime records upstream = %s; want the prime's records pushed whole, %s", got, primeRecords)
	}

	var out strings.Builder
	if code := clihelp.ExecuteIn(fabriccli.Command(), h.PairCodeWorktree(slug), &out, []string{"push"}); code != 0 {
		t.Fatalf("lym fabric push exit = %d: %s", code, out.String())
	}
	if got := originRecords(); got != below {
		t.Errorf("origin records tip after lym fabric push = %s; want %s", got, below)
	}

	// A dropped landing leaves the commit held on the pair's own entry.
	pairKey := pushledger.RecordsKey(records)
	writeLedgerEntry(t, h.Path, pushledger.LandingKey, nil)
	writeLedgerEntry(t, h.Path, pairKey, &pushledger.Entry{Slug: slug, HeldRecords: held})
	push(pair, slug, pairteardown.RunPush{})
	if got := originRecords(); got != below {
		t.Errorf("origin records tip under HeldRecords = %s; want %s", got, below)
	}
	writeLedgerEntry(t, h.Path, pairKey, nil)
	push(pair, slug, pairteardown.RunPush{})
	if got := originRecords(); got != after {
		t.Errorf("origin records tip with no hold = %s; want the local tip %s", got, after)
	}

	const beamSlug = "held-beam"
	beamAdded := hubforge.AddPairWith(t, h, beamSlug, fabricengine.AddOptions{Beam: true})
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(beamSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	push(beam, beamSlug, pairteardown.RunPush{})
	own := gitkit.CommitFile(t, beam.WorktreePath(), "own.txt", "own\n", "the beam's own work")
	tip := gitkit.CommitFile(t, beam.WorktreePath(), "landed.txt", "landed\n", "a member's landing")
	beamRecords := h.PairRecordsSibling(beamSlug)
	writeLedgerEntry(t, h.Path, pushledger.RecordsKey(beamRecords), &pushledger.Entry{Landings: []pushledger.Landing{{Run: "member", Tip: tip, ParentBranch: beamAdded.Branch, At: time.Unix(1, 0)}}})
	originCode := func() string { return gitkit.RevParse(t, h.CodeBare, "refs/heads/"+beamAdded.Branch) }

	push(beam, beamSlug, pairteardown.RunPush{})
	if got := originCode(); got != own {
		t.Errorf("origin beam code tip = %s; want the landing commit's first parent %s", got, own)
	}

	gitkit.CommitFile(t, beamRecords, "judged.txt", "judged\n", "beam records")
	result := push(beam, beamSlug, pairteardown.RunPush{CodeCeiling: tip})
	if got := originCode(); got != tip {
		t.Errorf("origin beam code tip with the ceiling set = %s; want %s", got, tip)
	}
	var pushedSides []string
	for _, entry := range result.Mutated().Entries() {
		if entry.Kind == fabriclayout.KindBranchPushed {
			side, _, _ := strings.Cut(entry.Detail, " ")
			pushedSides = append(pushedSides, side)
		}
	}
	if want := []string{"side=records", "side=code"}; !slices.Equal(pushedSides, want) {
		t.Errorf("pushed sides = %q; want %q", pushedSides, want)
	}

	// A landing the ledger lost is read from its commit's trailer.
	writeLedgerEntry(t, h.Path, pushledger.RecordsKey(beamRecords), nil)
	below2 := gitkit.CommitFile(t, beam.WorktreePath(), "below2.txt", "below\n", "work below the landing")
	gitkit.CommitFile(t, beam.WorktreePath(), "lost.txt", "lost\n", "a lost landing\n\n"+fabriclayout.LandingTrailerKey+": lost-member")
	push(beam, beamSlug, pairteardown.RunPush{})
	if got := originCode(); got != below2 {
		t.Errorf("origin beam code tip with a landing commit and no ledger entry = %s; want %s", got, below2)
	}
}

func TestPushRun_HandsOverOnATakeover(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// Each step takes a hub copy of its own, since a hand-over consumes the pair and the hub's prime records.

	run := func(f *handOverFixture, push pairteardown.RunPush) error {
		push.LockWait = fabriclayout.LockWaitUnbounded
		push.BackoffSleep = skipBackoff
		_, err := pairteardown.PushRun(f.h.Location, f.pair, f.slug, push)
		return err
	}

	t.Run("OutsideThePairTheProcessEndsThePairIsGoneAndTheMarkStands", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, true)

		err := run(f, pairteardown.RunPush{})

		f.requireHandedOver(t, err)
		f.requireProcessEnded(t)
		requirePairGone(t, f.h, f.slug)
		f.requireMark(t)
	})

	t.Run("WithTheLandingStandingThePairStays", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, true)
		h := f.h
		tip := gitkit.RevParse(t, h.PairCodeWorktree(f.slug), "HEAD")
		writeLedgerEntry(t, h.Path, pushledger.LandingKey, &pushledger.Entry{Landings: []pushledger.Landing{{Run: f.slug, Tip: tip, ParentBranch: "main", At: time.Unix(1, 0)}}})

		err := run(f, pairteardown.RunPush{})

		f.requireHandedOver(t, err)
		if _, statErr := os.Stat(h.PairCodeWorktree(f.slug)); statErr != nil {
			t.Errorf("stat the pair error = %v; want the pair left standing", statErr)
		}
		f.requireMark(t)
	})

	t.Run("InsideThePairItStaysTheErrorNamesThePairLeftForTheParentAndTheNoticeNamesALocalPauseIntent", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, true)
		h := f.h
		gitkit.Git(t, h.PrimeRecords(), "push", "--set-upstream", "origin", gitkit.CurrentBranch(t, h.PrimeRecords()))
		f.writeLocalBattenRecord(t)
		notify, lines := recordNotices()

		err := run(f, pairteardown.RunPush{InsidePair: true, Notifier: notify})

		f.requireHandedOver(t, err)
		if !strings.Contains(err.Error(), "left standing") {
			t.Errorf("PushRun() error = %v; want it to say the pair is left standing for the parent's dobby", err)
		}
		if len(*lines) != 1 || !strings.Contains((*lines)[0], "pause intent") {
			t.Errorf("notices = %q; want one naming the pause intent", *lines)
		}
		f.requireProcessEnded(t)
		if _, statErr := os.Stat(h.PairCodeWorktree(f.slug)); statErr != nil {
			t.Errorf("stat the pair error = %v; want the pair left standing", statErr)
		}
		f.requireMark(t)

		originRecords := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+fabriclayout.RecordsBranchName(gitkit.CurrentBranch(t, h.PairCodeWorktree(f.slug))))
		err = run(f, pairteardown.RunPush{InsidePair: true})
		f.requireHandedOver(t, err)
		if got := gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+fabriclayout.RecordsBranchName(gitkit.CurrentBranch(t, h.PairCodeWorktree(f.slug)))); got != originRecords {
			t.Errorf("origin records tip = %s after the second PushRun; want it unchanged at %s", got, originRecords)
		}
	})

	t.Run("AStalePrimeTrackingRefNamesNoIntentOriginAlreadyHolds", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, true)
		h := f.h
		primeBranch := gitkit.CurrentBranch(t, h.PrimeRecords())
		gitkit.Git(t, h.PrimeRecords(), "push", "--set-upstream", "origin", primeBranch)
		local := f.writeLocalBattenRecord(t)
		f.plantRunRecord(t, primeBranch, f.slug, local, nil)
		notify, lines := recordNotices()

		f.requireHandedOver(t, run(f, pairteardown.RunPush{InsidePair: true, Notifier: notify}))

		if len(*lines) != 1 || strings.Contains((*lines)[0], "pause intent") {
			t.Errorf("notices = %q; want one naming no intent, since origin holds the pause intent", *lines)
		}
	})

	// mergeIntoPrime merges the run's code branch into the prime's, over a prime branch level with its upstream.
	// It returns the prime's worktree and the upstream's tip.
	mergeIntoPrime := func(t *testing.T, f *handOverFixture) (string, string) {
		t.Helper()
		primeDir := f.h.Location.WorktreePath()
		gitkit.Git(t, primeDir, "push", "--set-upstream", "origin", gitkit.CurrentBranch(t, primeDir))
		upstream := gitkit.RevParse(t, primeDir, "HEAD")
		gitkit.Git(t, primeDir, "merge", "--no-ff", "-m", "merge the run", gitkit.CurrentBranch(t, f.h.PairCodeWorktree(f.slug)))
		return primeDir, upstream
	}

	t.Run("AParentBranchAheadByTheRunsMergeAloneIsTaggedAndResetLevelWithItsUpstream", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, true)
		primeDir, upstream := mergeIntoPrime(t, f)
		merge := gitkit.RevParse(t, primeDir, "HEAD")

		f.requireHandedOver(t, run(f, pairteardown.RunPush{InsidePair: true, Parent: f.h.Location}))

		mergeTag := fabriclayout.OwnerArchiveTagName(f.slug, merge)
		if got := gitkit.RevParse(t, f.h.CodeBare, mergeTag+"^{commit}"); got != merge {
			t.Errorf("origin tag %s points at %s; want the merge %s", mergeTag, got, merge)
		}
		if got := gitkit.RevParse(t, primeDir, "HEAD"); got != upstream {
			t.Errorf("parent branch = %s; want it reset level with its upstream %s", got, upstream)
		}
	})

	t.Run("AParentBranchWithACommitBeyondTheRunsMergeIsLeftAlone", func(t *testing.T) {
		t.Parallel()
		f := newHandOverFixture(t, true)
		primeDir, _ := mergeIntoPrime(t, f)
		operators := gitkit.CommitFile(t, primeDir, "operator.txt", "operator\n", "the operator's own commit")

		f.requireHandedOver(t, run(f, pairteardown.RunPush{InsidePair: true, Parent: f.h.Location}))

		if got := gitkit.RevParse(t, primeDir, "HEAD"); got != operators {
			t.Errorf("parent branch = %s; want it left at the operator's commit %s", got, operators)
		}
	})

	// primeAhead builds the fixture whose prime records hold unpushed commits of two batten runs, interleaved.
	// The run slug is taken over on origin,
	// and origin's prime records branch moved past the local tip.
	// It returns the fixture, the prime's branch and the prime's local tip before any push.
	const keptSlug = "kept-run"
	primeAhead := func(t *testing.T) (*handOverFixture, string, string) {
		t.Helper()
		f := newHandOverFixture(t, false)
		boardkit.InstallReplay(t)
		primeRecords := f.h.PrimeRecords()
		branch := gitkit.CurrentBranch(t, primeRecords)
		gitkit.Git(t, primeRecords, "push", "--set-upstream", "origin", branch)
		for i, runSlug := range []string{keptSlug, f.slug, keptSlug} {
			_, statusRel, err := shedrun.TreeRunFileRels(runSlug)
			if err != nil {
				t.Fatalf("TreeRunFileRels(%q): %v", runSlug, err)
			}
			message := fmt.Sprintf("transition %d of %s\n\n%s: %s", i, runSlug, fabriclayout.TransitionTrailerKey, runSlug)
			gitkit.CommitFile(t, primeRecords, path.Join(path.Dir(statusRel), fmt.Sprintf("transition-%d.txt", i)), "x\n", message)
		}
		head := gitkit.RevParse(t, primeRecords, "HEAD")
		f.plantRunRecord(t, branch, f.slug, shedengine.Status{State: shedengine.StateRunning}, &f.entry)
		return f, branch, head
	}
	// runPrime pushes the prime's records for the run named, and returns the notice lines the push posted.
	runPrime := func(f *handOverFixture, named string) ([]string, error) {
		notify, lines := recordNotices()
		push := pairteardown.RunPush{LockWait: fabriclayout.LockWaitUnbounded, BackoffSleep: skipBackoff, Notifier: notify}
		_, err := pairteardown.PushRun(f.h.Location, f.h.Location, named, push)
		return *lines, err
	}
	// originTransitions returns the subjects of the transition commits on origin's prime records branch, oldest first.
	originTransitions := func(t *testing.T, f *handOverFixture, branch string) []string {
		t.Helper()
		var subjects []string
		for _, subject := range strings.Split(gitkit.Git(t, f.h.RecordsBare, "log", "--reverse", "--format=%s", "refs/heads/"+branch), "\n") {
			if strings.HasPrefix(subject, "transition ") {
				subjects = append(subjects, subject)
			}
		}
		return subjects
	}
	wantKeptOnly := []string{"transition 0 of " + keptSlug, "transition 2 of " + keptSlug}

	t.Run("APrimePushHandsTheTakenOverRunOverAndLandsTheOthersCommitsInOrder", func(t *testing.T) {
		t.Parallel()
		f, branch, primeHead := primeAhead(t)

		lines, err := runPrime(f, "")
		if err != nil {
			t.Fatalf("PushRun(prime) error = %v; want nil", err)
		}

		if want := "the run " + f.slug + " was handed over"; len(lines) != 1 || !strings.Contains(lines[0], want) {
			t.Errorf("notices = %q; want one holding %q", lines, want)
		}
		f.requireMark(t)
		f.requireProcessEnded(t)
		requirePairGone(t, f.h, f.slug)
		holdsPrimeTip := false
		for _, tag := range ownerArchiveTags(t, f.h.RecordsBare, f.slug) {
			if gitkit.RevParse(t, f.h.RecordsBare, tag+"^{commit}") == primeHead {
				holdsPrimeTip = true
			}
		}
		if !holdsPrimeTip {
			t.Errorf("owner archive tags of %q on origin hold none at the prime's tip %s", f.slug, primeHead)
		}
		if got := originTransitions(t, f, branch); !slices.Equal(got, wantKeptOnly) {
			t.Errorf("origin transition commits = %q; want %q, none of the taken-over run's", got, wantKeptOnly)
		}
	})

	t.Run("AFailedArchiveOwesThePassAndTheNextPushNamingTheRunHandsItOver", func(t *testing.T) {
		t.Parallel()
		f, branch, _ := primeAhead(t)
		hook := filepath.Join(f.h.RecordsBare, "hooks", "pre-receive")
		if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
			t.Fatalf("create the hooks directory: %v", err)
		}
		refuseTags := "#!/bin/sh\nwhile read old new ref; do case \"$ref\" in refs/tags/*) exit 1;; esac; done\n"
		if err := os.WriteFile(hook, []byte(refuseTags), 0o755); err != nil {
			t.Fatalf("write the pre-receive hook: %v", err)
		}
		before := gitkit.RevParse(t, f.h.RecordsBare, "refs/heads/"+branch)

		_, err := runPrime(f, "")

		if !errors.Is(err, fabricengine.ErrTakeoverPassOwed) || !fabricengine.IsPushOwed(err) {
			t.Fatalf("PushRun(prime) error = %v; want one wrapping ErrTakeoverPassOwed that IsPushOwed reads owed", err)
		}
		if mark, found, markErr := fabricengine.ReadHandOverMark(f.h.Path, f.slug); markErr != nil || found {
			t.Errorf("ReadHandOverMark() = %+v, %v, %v; want no mark", mark, found, markErr)
		}
		if got := gitkit.RevParse(t, f.h.RecordsBare, "refs/heads/"+branch); got != before {
			t.Errorf("origin prime records tip = %s; want it unchanged at %s", got, before)
		}

		if err := os.Remove(hook); err != nil {
			t.Fatalf("remove the pre-receive hook: %v", err)
		}
		_, err = runPrime(f, f.slug)
		f.requireHandedOver(t, err)
		f.requireMark(t)
		if got := originTransitions(t, f, branch); !slices.Equal(got, wantKeptOnly) {
			t.Errorf("origin transition commits = %q; want %q, none of the taken-over run's", got, wantKeptOnly)
		}
	})
}
