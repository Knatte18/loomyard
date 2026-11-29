// handover_integration_test.go covers HandOverTips over pair fixtures.
// The records origin of each has moved past the pair's local tip.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// plantTransition commits a transition of the run slug on origin's records branch from a second clone, naming codeTip.
// It then fetches the records branch into the pair's records worktree, whose upstream the hand-over reads.
func plantTransition(t *testing.T, d *divergedPair, codeTip string) {
	t.Helper()

	message := "transition\n\n" + fabriclayout.TransitionTrailerKey + ": " + d.slug + "\n" + fabriclayout.WarpSHATrailerKey + ": " + codeTip
	d.originCommit(d.weftBranch, "transition-"+codeTip[:8]+".txt", codeTip, message)
	gitkit.Git(t, d.weftPath, "fetch")
}

// requireHandOverMark fails the test unless d's hub holds this machine's hand-over mark exactly when want says so.
func requireHandOverMark(t *testing.T, d *divergedPair, entry fabriclayout.TakeoverEntry, want bool) {
	t.Helper()

	mark, found, err := fabricengine.ReadHandOverMark(d.hub.Location.HubPath, d.slug)
	if err != nil {
		t.Fatalf("ReadHandOverMark() error = %v", err)
	}
	if found != want {
		t.Fatalf("hand-over mark found = %v; want %v", found, want)
	}
	if want && (mark.Machine != entry.Machine || mark.At != entry.At) {
		t.Errorf("hand-over mark = %+v; want machine %q and time %q", mark, entry.Machine, entry.At)
	}
}

// TestHandOverTips drives the git steps of a hand-over over a pair whose run another machine took over.
// The rows install the process's push notifier and set package-level hooks, so none of them runs in parallel.
func TestHandOverTips(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = "hand-over"
	entry := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "sub", At: "2026-11-16T10:00:00Z"}
	request := func(d *divergedPair) fabricengine.HandOverRequest {
		return fabricengine.HandOverRequest{Slug: slug, Pair: d.location, Entry: entry}
	}

	t.Run("LocalCommitsAndAnUncommittedFileEndUnderPushedTagsAndOriginsBranchesStay", func(t *testing.T) {
		d := newDivergedPair(t, slug)
		localCode := gitkit.RevParse(t, d.warpPath, "HEAD")
		if err := os.WriteFile(filepath.Join(d.warpPath, "uncommitted.txt"), []byte("work in progress\n"), 0o644); err != nil {
			t.Fatalf("write the uncommitted file: %v", err)
		}
		primeDir := d.hub.Location.WorktreePath()
		gitkit.Git(t, primeDir, "push", "--set-upstream", "origin", gitkit.CurrentBranch(t, primeDir))
		upstream := gitkit.RevParse(t, primeDir, "HEAD")
		gitkit.Git(t, primeDir, "merge", "--no-ff", "-m", "merge the run", d.warpBranch)
		merge := gitkit.RevParse(t, primeDir, "HEAD")
		hookCalls := 0
		fabricengine.SetArchiveTagPushHookForTest(t, func(string) error {
			hookCalls++
			requireHandOverMark(t, d, entry, false)
			return nil
		})
		notifier := &fakePushNotifier{hub: d.hub.Location.HubPath, posted: true}
		t.Cleanup(fabricengine.InstallPushNotifier(notifier.notify))
		req := request(d)
		req.Parent = d.hub.Location

		snapshot, res, err := fabricengine.HandOverSnapshotForTest(d.hub.Location, req)

		if err != nil {
			t.Fatalf("HandOverTips() error = %v", err)
		}
		if res.TipPushed || len(res.Tags) != 3 || hookCalls != 3 {
			t.Fatalf("HandOverTips() = %+v with %d tag pushes; want three tags, no tip pushed and three tag pushes", res, hookCalls)
		}
		if want := []fabriccore.Phase{fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
			t.Errorf("phases = %v; want %v", snapshot.Phases, want)
		}
		if owed := snapshot.HandOver.Owed; !owed.Read || !owed.HasUpstream || owed.Tip != "" {
			t.Errorf("owed tip facts = %+v; want an upstream naming no tip", owed)
		}
		if parent := snapshot.HandOver.Parent; parent.Tip != merge || parent.Upstream != upstream ||
			!slices.Equal(parent.Foreign(), []string{merge}) || !parent.ParentsRead || parent.Parents != 2 {
			t.Errorf("parent facts = %+v; want the merge %s alone foreign over %s, with two parents", parent, merge, upstream)
		}
		mergeTag := fabriclayout.OwnerArchiveTagName(slug, merge)
		if got := tagTargetAt(t, d.hub.CodeBare, mergeTag); res.Tags[2] != mergeTag || got != merge {
			t.Errorf("third tag = %s at %q on origin; want %s at the merge %s", res.Tags[2], got, mergeTag, merge)
		}
		if got := gitkit.RevParse(t, primeDir, "HEAD"); got != upstream {
			t.Errorf("parent branch = %s; want it reset level with its upstream %s", got, upstream)
		}
		if len(notifier.notices) != 1 || notifier.notices[0].Topic != "hand-over/"+slug || !strings.Contains(notifier.notices[0].Line, mergeTag) {
			t.Errorf("notices = %+v; want one under the topic hand-over/%s naming the tags", notifier.notices, slug)
		}
		codeTag, recordsTag := res.Tags[0], res.Tags[1]
		codeCommit := tagTargetAt(t, d.hub.CodeBare, codeTag)
		if got := gitkit.Git(t, d.warpPath, "show", codeCommit+":uncommitted.txt"); got != "work in progress" {
			t.Errorf("uncommitted.txt at the code tag = %q; want the file's content", got)
		}
		if got := gitkit.RevParse(t, d.warpPath, codeCommit+"^"); got != localCode {
			t.Errorf("parent of the code tag's commit = %s; want the local tip %s", got, localCode)
		}
		if got, want := tagTargetAt(t, d.hub.RecordsBare, recordsTag), d.localRecords; got != want {
			t.Errorf("records tag %s points at %s; want the local records tip %s", recordsTag, got, want)
		}
		if got := gitkit.RevParse(t, d.warpPath, "HEAD"); got != localCode {
			t.Errorf("local code branch = %s; want it left at %s", got, localCode)
		}
		d.requireNothingPushed(t)
		requireHandOverMark(t, d, entry, true)
	})

	t.Run("ATipTheLastTransitionNamesIsPushedUnderTheLease", func(t *testing.T) {
		d := newDivergedPair(t, slug)
		localCode := gitkit.RevParse(t, d.warpPath, "HEAD")
		plantTransition(t, d, localCode)

		res, err := fabricengine.HandOverTips(d.hub.Location, request(d))

		if err != nil {
			t.Fatalf("HandOverTips() error = %v", err)
		}
		if !res.TipPushed {
			t.Errorf("HandOverTips() = %+v; want TipPushed", res)
		}
		if got := bareBranchTip(t, d.hub.CodeBare, d.warpBranch); got != localCode {
			t.Errorf("origin code tip = %s; want the owed tip %s", got, localCode)
		}
	})

	t.Run("ATipWhoseTransitionIsGivenUpOnOriginIsResetOffOrigin", func(t *testing.T) {
		d := newDivergedPair(t, slug)
		localCode := gitkit.RevParse(t, d.warpPath, "HEAD")
		plantTransition(t, d, localCode)
		fabricengine.SetOwedTipPushedHookForTest(t, func() { plantTransition(t, d, d.codeOrigin) })

		res, err := fabricengine.HandOverTips(d.hub.Location, request(d))

		if err != nil {
			t.Fatalf("HandOverTips() error = %v", err)
		}
		if res.TipPushed {
			t.Errorf("HandOverTips() = %+v; want no tip left pushed", res)
		}
		if got := bareBranchTip(t, d.hub.CodeBare, d.warpBranch); got != d.codeOrigin {
			t.Errorf("origin code tip = %s; want it reset to %s", got, d.codeOrigin)
		}
	})

	t.Run("ATipWhoseTransitionIsGivenUpDeletesTheOriginCodeBranchItCreated", func(t *testing.T) {
		d := newDivergedPair(t, slug)
		localCode := gitkit.RevParse(t, d.warpPath, "HEAD")
		plantTransition(t, d, localCode)
		gitkit.Git(t, d.hub.CodeBare, "branch", "-D", d.warpBranch)
		fabricengine.SetOwedTipPushedHookForTest(t, func() { plantTransition(t, d, d.codeOrigin) })

		res, err := fabricengine.HandOverTips(d.hub.Location, request(d))

		if err != nil {
			t.Fatalf("HandOverTips() error = %v", err)
		}
		if res.TipPushed {
			t.Errorf("HandOverTips() = %+v; want no tip left pushed", res)
		}
		if got := gitkit.Git(t, d.hub.CodeBare, "for-each-ref", "--format=%(refname)", "refs/heads/"+d.warpBranch); got != "" {
			t.Errorf("origin code branch refs = %q; want the branch the push created deleted", got)
		}
		tag := fabriclayout.OwnerArchiveTagName(slug, localCode)
		if got := tagTargetAt(t, d.hub.CodeBare, tag); got != localCode {
			t.Errorf("origin tag %s points at %q; want the given-up tip %s", tag, got, localCode)
		}
	})

	t.Run("ATagPushOriginRefusesLeavesNoMarkAndReturnsTheFailure", func(t *testing.T) {
		d := newDivergedPair(t, slug)
		fabricengine.SetArchiveTagPushHookForTest(t, func(string) error { return errors.New("origin refuses the tag push") })

		_, err := fabricengine.HandOverTips(d.hub.Location, request(d))

		if !errors.Is(err, fabricengine.ErrArchiveFailed) || !strings.Contains(err.Error(), "origin refuses the tag push") {
			t.Fatalf("HandOverTips() error = %v; want one wrapping ErrArchiveFailed and naming the refusal", err)
		}
		requireHandOverMark(t, d, entry, false)
	})

	t.Run("ThePrimesLocalRecordsTipIsTaggedForTheRunBeforeTheMarkIsWritten", func(t *testing.T) {
		d := newDivergedPair(t, slug)
		primeRecordsTip := gitkit.CommitFile(t, d.hub.PrimeRecords(), "prime.txt", "prime\n", "prime batten commit")
		hookCalls := 0
		fabricengine.SetArchiveTagPushHookForTest(t, func(string) error {
			hookCalls++
			requireHandOverMark(t, d, entry, false)
			return nil
		})

		res, err := fabricengine.HandOverTips(d.hub.Location, fabricengine.HandOverRequest{Slug: slug, PrimeRecords: d.hub.Location, Entry: entry})

		if err != nil {
			t.Fatalf("HandOverTips() error = %v", err)
		}
		tag := fabriclayout.OwnerArchiveTagName(slug, primeRecordsTip)
		if hookCalls != 1 || !slices.Equal(res.Tags, []string{tag}) {
			t.Fatalf("HandOverTips() = %+v with %d tag pushes; want the one tag %s", res, hookCalls, tag)
		}
		if got := tagTargetAt(t, d.hub.RecordsBare, tag); got != primeRecordsTip {
			t.Errorf("origin tag %s points at %q; want the prime's local records tip %s", tag, got, primeRecordsTip)
		}
		requireHandOverMark(t, d, entry, true)
	})
}
