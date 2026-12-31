// broadmerge_test.go drives landing a pair on its parent, handing a run's tips over, taking a run over
// and dropping a pair's local commits, on real hubs.

package fabricengine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// broadLandingMessage returns the conclude message of a merge that lands slug on its parent.
func broadLandingMessage(slug string) string {
	return "land " + slug + "\n\n" + fabriclayout.LandingTrailerKey + ": " + slug
}

// broadPushPrimeCode pushes the prime's code branch with an upstream and returns the branch.
func broadPushPrimeCode(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	gitkit.Git(t, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
	return headBranch(t, h.PrimeWorktree())
}

// broadMergeTarget returns the hub-relative target the merge mutations name for the checkout at dir.
func broadMergeTarget(dir string) string {
	return filepath.ToSlash(filepath.Base(dir))
}

// requireBroadTagOnOrigin fails the test unless the tag sits on the bare repository at a commit that holds base.
func requireBroadTagOnOrigin(t *testing.T, bare, tag, base string) {
	t.Helper()
	target := refAt(t, bare, "refs/tags/"+tag)
	if target == "" {
		t.Errorf("tag %s in %s is absent; want it pushed", tag, bare)
		return
	}
	if !gitkit.IsAncestor(t, bare, base, target) {
		t.Errorf("tag %s in %s points at %s; want a commit that holds %s", tag, bare, target, base)
	}
}

func TestMerge_LandsAPairOnItsParentAndHandsTheTipsOver(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("LandsThePairAndPushesOnlyTheLandingTip", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newBroadPairHub(t)
		_, branch := pairLocationAndBranch(t, h, slug)
		prime := h.PrimeWorktree()
		// The prime diverges from the pair, so the merge writes a merge commit.
		commitFile(t, prime, "prime.txt", "prime\n")
		primeBranch := broadPushPrimeCode(t, h)
		primeStart := gitkit.RevParse(t, prime, "HEAD")
		pairTip := commitFile(t, h.PairCodeWorktree(slug), "pair.txt", "pair\n")
		f := hubforge.OpenFabric(t, h)

		res, err := traced(t, "Merge", func() (fabriclayout.MergeResult, error) {
			return f.Merge(branch, fabriclayout.MergeOptions{Message: broadLandingMessage(slug)})
		})
		if err != nil {
			t.Fatalf("Merge(%s) error = %v", branch, err)
		}

		head := gitkit.RevParse(t, prime, "HEAD")
		if parents := gitkit.Git(t, prime, "log", "-1", "--format=%P"); parents != primeStart+" "+pairTip {
			t.Errorf("parents of the prime's HEAD = %q; want the prime's start %s and the pair's tip %s", parents, primeStart, pairTip)
		}
		requireStands(t, filepath.Join(prime, "pair.txt"), true)
		if !res.Committed || res.AlreadyUpToDate || len(res.Conflicts) != 0 {
			t.Errorf("Merge(%s) = %+v; want a committed merge with no conflicts", branch, res)
		}
		target := broadMergeTarget(prime)
		requireMutations(t, "Merge", res.Mutations,
			fabriclayout.Mutation{Kind: fabriclayout.KindMergeStaged, Target: target},
			fabriclayout.Mutation{Kind: fabriclayout.KindMergeCommitted, Target: target, Detail: head},
		)
		if got := refAt(t, prime, "refs/heads/"+branch); got != pairTip {
			t.Errorf("pair branch %s = %s after the merge; want it left at %s", branch, got, pairTip)
		}

		landings, err := traced(t, "LandingCommits", func() (map[string]string, error) {
			return fabricengine.LandingCommits(h.Location)
		})
		if want := map[string]string{slug: head}; err != nil || !maps.Equal(landings, want) {
			t.Errorf("LandingCommits() = %v, %v; want %v", landings, err, want)
		}

		extra := commitFile(t, prime, "extra.txt", "a commit no landing recorded\n")
		opts := fabricengine.SyncOptions{OwedUnrecorded: true, BackoffSleep: func(time.Duration) {}}
		if err := tracedErr(t, "PushPrimeCodeTip", func() error { return fabricengine.PushPrimeCodeTip(h.Location, head, opts) }); err != nil {
			t.Fatalf("PushPrimeCodeTip(%s) error = %v", head, err)
		}
		if got := refAt(t, h.CodeBare, "refs/heads/"+primeBranch); got != head {
			t.Errorf("origin's %s = %s; want the landing tip %s and nothing past it", primeBranch, got, head)
		}
		if got := refAt(t, h.CodeBare, "refs/heads/"+branch); got == pairTip {
			t.Errorf("origin's pair branch = %s; want the landing push to leave it at the pair's earlier push", got)
		}
		landings, err = traced(t, "LandingCommits", func() (map[string]string, error) {
			return fabricengine.LandingCommits(h.Location)
		})
		if err != nil || len(landings) != 0 {
			t.Errorf("LandingCommits() after the push = %v, %v; want none left", landings, err)
		}

		moved := gitkit.CommitOnBare(t, h.CodeBare, primeBranch, "other.txt", "other\n", "another clone's commit")
		err = tracedErr(t, "PushPrimeCodeTip", func() error { return fabricengine.PushPrimeCodeTip(h.Location, extra, opts) })
		var failed *fabricengine.PushFailedError
		if !errors.As(err, &failed) || failed.Record.Class != fabriclayout.PushFailureNotFastForward || fabricengine.IsPushOwed(err) {
			t.Fatalf("PushPrimeCodeTip(%s) over a moved origin error = %v; want a refused not-fast-forward push", extra, err)
		}
		if got := refAt(t, h.CodeBare, "refs/heads/"+primeBranch); got != moved {
			t.Errorf("origin's %s = %s after the refused push; want it unchanged at %s", primeBranch, got, moved)
		}
		stands, err := traced(t, "PrimeCodeRefusalStands", func() (bool, error) { return fabricengine.PrimeCodeRefusalStands(h.Location) })
		if err != nil || !stands {
			t.Errorf("PrimeCodeRefusalStands() = %v, %v; want a standing refusal", stands, err)
		}
		if err := tracedErr(t, "ClearPrimeCodeRefusal", func() error { return fabricengine.ClearPrimeCodeRefusal(h.Location) }); err != nil {
			t.Fatalf("ClearPrimeCodeRefusal() error = %v", err)
		}
		stands, err = traced(t, "PrimeCodeRefusalStands", func() (bool, error) { return fabricengine.PrimeCodeRefusalStands(h.Location) })
		if err != nil || stands {
			t.Errorf("PrimeCodeRefusalStands() after the clear = %v, %v; want none standing", stands, err)
		}
	})

	t.Run("AConflictingPairIsRefusedReportedAbortedAndResolvedBeforeItLands", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		h := newBroadPairHub(t)
		pairLoc, branch := pairLocationAndBranch(t, h, slug)
		prime, pairDir := h.PrimeWorktree(), h.PairCodeWorktree(slug)
		primeBranch := headBranch(t, prime)
		commitRecords := func(name string) {
			t.Helper()
			rel := "_lym/" + name + ".md"
			writeUntracked(t, h.PrimeRecords(), rel, name+"\n")
			if _, _, err := fabricengine.CommitAnchoredPathsWithTrailers(nil, h.Location, []string{rel}, "commit "+rel, nil, fabricengine.SyncOptions{}); err != nil {
				t.Fatalf("CommitAnchoredPathsWithTrailers(%s) error = %v", rel, err)
			}
		}
		// The prime's line is longer than the pair's, so the landing's fast-forward leaves the prime on a shorter line.
		commitFile(t, prime, "first.txt", "first\n")
		commitRecords("first")
		commitFile(t, prime, "second.txt", "second\n")
		primeStart := commitFile(t, prime, "clash.txt", "prime side\n")
		commitRecords("clash")
		pairTip := commitFile(t, pairDir, "clash.txt", "pair side\n")
		primeFabric := hubforge.OpenFabric(t, h)
		pairFabric, err := fabricengine.Open(pairLoc)
		if err != nil {
			t.Fatalf("Open(%s) error = %v", pairDir, err)
		}

		res, err := traced(t, "Merge", func() (fabriclayout.MergeResult, error) {
			return primeFabric.Merge(branch, fabriclayout.MergeOptions{})
		})
		var required *fabricengine.ErrMergeInRequired
		if !errors.As(err, &required) || required.Source != branch || len(res.Conflicts) != 0 {
			t.Fatalf("Merge(%s) = %+v, %v; want a refusal that names the source and lists no conflict", branch, res, err)
		}
		if got := gitkit.RevParse(t, prime, "HEAD"); got != primeStart {
			t.Errorf("prime HEAD = %s after the refused merge; want it back at %s", got, primeStart)
		}
		inProgress, err := primeFabric.MergeInProgress()
		if err != nil || inProgress {
			t.Errorf("MergeInProgress() on the prime = %v, %v; want the aborted merge gone", inProgress, err)
		}

		res, err = traced(t, "MergeIn", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeIn(primeBranch) })
		if err != nil || res.Committed || len(res.Conflicts) != 1 || res.Conflicts[0] != "clash.txt" {
			t.Fatalf("MergeIn(%s) = %+v, %v; want the conflict on clash.txt and no commit", primeBranch, res, err)
		}
		requireMutations(t, "MergeIn", res.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindMergeStaged, Target: broadMergeTarget(pairDir)})
		if inProgress, err := pairFabric.MergeInProgress(); err != nil || !inProgress {
			t.Errorf("MergeInProgress() in the pair = %v, %v; want the conflicted merge in progress", inProgress, err)
		}

		res, err = traced(t, "MergeContinue", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeContinue("") })
		var guard *fabricengine.MergeGuardError
		if !errors.As(err, &guard) || len(res.Conflicts) != 1 || res.Conflicts[0] != "clash.txt" {
			t.Fatalf("MergeContinue() over an unresolved conflict = %+v, %v; want a guard refusal that lists clash.txt", res, err)
		}

		if _, err := traced(t, "MergeAbort", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeAbort() }); err != nil {
			t.Fatalf("MergeAbort() error = %v", err)
		}
		if got := gitkit.RevParse(t, pairDir, "HEAD"); got != pairTip {
			t.Errorf("pair HEAD = %s after the abort; want it back at %s", got, pairTip)
		}
		if got, err := os.ReadFile(filepath.Join(pairDir, "clash.txt")); err != nil || string(got) != "pair side\n" {
			t.Errorf("pair's clash.txt after the abort = %q, %v; want the pair's own content", got, err)
		}
		if inProgress, err := pairFabric.MergeInProgress(); err != nil || inProgress {
			t.Errorf("MergeInProgress() after the abort = %v, %v; want none", inProgress, err)
		}
		_, err = traced(t, "MergeContinue", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeContinue("") })
		var none *fabricengine.ErrNoMergeInProgress
		if !errors.As(err, &none) {
			t.Errorf("MergeContinue() after the abort error = %v; want ErrNoMergeInProgress", err)
		}

		pairGit := func(args ...string) string {
			t.Helper()
			return gitkit.Git(t, pairDir, args...)
		}
		if _, err := traced(t, "MergeIn", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeIn(primeBranch) }); err != nil {
			t.Fatalf("MergeIn(%s) before git drops the merge error = %v", primeBranch, err)
		}
		pairGit("merge", "--abort")
		_, err = traced(t, "MergeContinue", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeContinue("") })
		if err == nil || !strings.Contains(err.Error(), "lym fabric merge --abort") || strings.Contains(err.Error(), "--continue") {
			t.Errorf("MergeContinue() over a merge git dropped error = %v; want a refusal that names the abort alone", err)
		}
		if _, err := traced(t, "MergeAbort", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeAbort() }); err != nil {
			t.Fatalf("MergeAbort() over a merge git dropped error = %v", err)
		}
		if inProgress, err := pairFabric.MergeInProgress(); err != nil || inProgress {
			t.Errorf("MergeInProgress() after the abort of a dropped merge = %v, %v; want none", inProgress, err)
		}

		// stopEarly leaves the record of a merge whose process ended with outcome, and commits name after it.
		stopEarly := func(outcome, name string) string {
			t.Helper()
			err := fabricengine.SaveMergeStateForTest(pairFabric, fabriccore.MergeRecord{
				Verb: fabriclayout.MergeVerbMergeIn, Source: primeBranch, WarpStart: refAt(t, pairDir, "HEAD"),
				WarpSource: primeStart, WarpOutcome: outcome, WeftOutcome: fabriccore.MergeOutcomeAlreadyUpToDate,
			})
			if err != nil {
				t.Fatalf("SaveMergeStateForTest() error = %v", err)
			}
			return commitFile(t, pairDir, name, "work committed after the stop\n")
		}
		requireAbortKeeps := func(outcome, later string) {
			t.Helper()
			if _, err := traced(t, "MergeAbort", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeAbort() }); err != nil {
				t.Errorf("outcome %q: MergeAbort() over a later commit error = %v", outcome, err)
			}
			if got := refAt(t, pairDir, "HEAD"); got != later {
				t.Errorf("outcome %q: pair HEAD = %s after the abort; want the later commit %s kept", outcome, got, later)
			}
			if inProgress, err := pairFabric.MergeInProgress(); err != nil || inProgress {
				t.Errorf("outcome %q: MergeInProgress() after the abort = %v, %v; want none", outcome, inProgress, err)
			}
		}
		requireAbortKeeps("", stopEarly("", "later-unreached.txt"))
		requireAbortKeeps(fabriccore.MergeOutcomeFastForwarded, stopEarly(fabriccore.MergeOutcomeFastForwarded, "later-forwarded.txt"))

		later := stopEarly("", "later-live.txt")
		pairGit("merge", "--no-ff", "--no-commit", "-s", "ours", primeBranch)
		_, err = traced(t, "MergeAbort", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeAbort() })
		if err == nil || !strings.Contains(err.Error(), "commit later-live.txt") || strings.Contains(err.Error(), "commit later-forwarded.txt") {
			t.Errorf("MergeAbort() under a live git merge error = %v; want a refusal that names the later commit alone", err)
		}
		if got := refAt(t, pairDir, "HEAD"); got != later {
			t.Errorf("pair HEAD = %s after the refused abort; want the later commit %s kept", got, later)
		}
		pairGit("merge", "--abort")
		requireAbortKeeps("", later)
		pairGit("reset", "-q", "--hard", pairTip)

		if _, err := traced(t, "MergeIn", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeIn(primeBranch) }); err != nil {
			t.Fatalf("MergeIn(%s) error = %v", primeBranch, err)
		}
		if err := os.WriteFile(filepath.Join(pairDir, "clash.txt"), []byte("resolved\n"), 0o644); err != nil {
			t.Fatalf("write the resolved clash.txt: %v", err)
		}
		pairGit("add", "clash.txt")
		indexLock := filepath.Join(pairGit("rev-parse", "--absolute-git-dir"), "index.lock")
		if err := os.WriteFile(indexLock, nil, 0o644); err != nil {
			t.Fatalf("hold the index lock: %v", err)
		}
		_, err = traced(t, "MergeContinue", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeContinue("") })
		if err == nil || !strings.Contains(err.Error(), "index.lock") {
			t.Errorf("MergeContinue() under a held index lock error = %v; want git's own cause in it", err)
		}
		if err := os.Remove(indexLock); err != nil {
			t.Fatalf("release the index lock: %v", err)
		}
		res, err = traced(t, "MergeContinue", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeContinue("resolve the clash") })
		if err != nil || !res.Committed || len(res.Conflicts) != 0 {
			t.Fatalf("MergeContinue() = %+v, %v; want the resolved merge committed", res, err)
		}
		requireMutations(t, "MergeContinue", res.Mutations, fabriclayout.Mutation{Kind: fabriclayout.KindMergeCommitted, Target: broadMergeTarget(pairDir)})
		resolved := gitkit.RevParse(t, pairDir, "HEAD")
		if parents := pairGit("log", "-1", "--format=%P"); parents != pairTip+" "+primeStart {
			t.Errorf("parents of the pair's HEAD = %q; want the pair's tip %s and the prime's %s", parents, pairTip, primeStart)
		}
		if subject := pairGit("log", "-1", "--format=%s"); subject != "resolve the clash" {
			t.Errorf("subject of the pair's HEAD = %q; want the message MergeContinue was given", subject)
		}

		res, err = traced(t, "Merge", func() (fabriclayout.MergeResult, error) {
			return primeFabric.Merge(branch, fabriclayout.MergeOptions{})
		})
		if err != nil || res.Committed {
			t.Fatalf("Merge(%s) after the resolution = %+v, %v; want a fast-forward that makes no commit", branch, res, err)
		}
		if got := gitkit.RevParse(t, prime, "HEAD"); got != resolved {
			t.Errorf("prime HEAD = %s after the landing; want the pair's resolved tip %s", got, resolved)
		}
		requireNoRecordsChange(t, primeFabric, resolved)
	})

	t.Run("HandsOverTheUnpushedTipsUnderOwnerTagsAndResetsTheParent", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		entry := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-16T10:00:00Z"}
		h := newBroadPairHub(t)
		pairLoc, branch := pairLocationAndBranch(t, h, slug)
		recordsBranch := fabriclayout.RecordsBranchName(branch)
		prime, pairDir, recordsDir := h.PrimeWorktree(), h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)
		// The prime diverges from the pair, so the merge writes a merge commit.
		commitFile(t, prime, "prime.txt", "prime\n")
		primeBranch := broadPushPrimeCode(t, h)
		upstream := gitkit.RevParse(t, prime, "HEAD")
		localCode := commitFile(t, pairDir, "unpushed.txt", "unpushed\n")
		localRecords := commitFile(t, recordsDir, "_lym/unpushed.txt", "unpushed\n")
		originCode, originRecords := refAt(t, h.CodeBare, "refs/heads/"+branch), refAt(t, h.RecordsBare, "refs/heads/"+recordsBranch)
		f := hubforge.OpenFabric(t, h)
		if _, err := traced(t, "Merge", func() (fabriclayout.MergeResult, error) {
			return f.Merge(branch, fabriclayout.MergeOptions{Message: broadLandingMessage(slug)})
		}); err != nil {
			t.Fatalf("Merge(%s) error = %v", branch, err)
		}
		merge := gitkit.RevParse(t, prime, "HEAD")
		var notices []fabriclayout.PushNotice
		req := fabricengine.HandOverRequest{
			Slug: slug, Pair: pairLoc, Parent: h.Location, Entry: entry,
			Notifier: func(_ string, notice fabriclayout.PushNotice) (bool, error) {
				notices = append(notices, notice)
				return true, nil
			},
		}

		res, err := traced(t, "HandOverTips", func() (fabricengine.HandOverResult, error) { return fabricengine.HandOverTips(h.Location, req) })
		if err != nil {
			t.Fatalf("HandOverTips() error = %v", err)
		}

		if res.TipPushed || len(res.Tags) != 3 {
			t.Fatalf("HandOverTips() = %+v; want the code, records and parent tags and no tip pushed", res)
		}
		requireBroadTagOnOrigin(t, h.CodeBare, res.Tags[0], localCode)
		requireBroadTagOnOrigin(t, h.RecordsBare, res.Tags[1], localRecords)
		if want := "archive-owner/" + slug + "/" + merge[:12]; res.Tags[2] != want || refAt(t, h.CodeBare, "refs/tags/"+want) != merge {
			t.Errorf("parent tag = %s at %q on origin; want %s at the landing merge %s", res.Tags[2], refAt(t, h.CodeBare, "refs/tags/"+res.Tags[2]), want, merge)
		}
		if got := gitkit.RevParse(t, prime, "HEAD"); got != upstream {
			t.Errorf("prime HEAD = %s; want it reset to its upstream %s", got, upstream)
		}
		if got := refAt(t, prime, "refs/heads/"+primeBranch); got != upstream {
			t.Errorf("prime branch %s = %s; want it reset to its upstream %s", primeBranch, got, upstream)
		}
		if got := gitkit.RevParse(t, pairDir, "HEAD"); got != localCode {
			t.Errorf("pair code HEAD = %s; want it left at %s", got, localCode)
		}
		if got := gitkit.RevParse(t, recordsDir, "HEAD"); got != localRecords {
			t.Errorf("pair records HEAD = %s; want it left at %s", got, localRecords)
		}
		if got := refAt(t, h.CodeBare, "refs/heads/"+branch); got != originCode {
			t.Errorf("origin's pair code branch = %s; want it unchanged at %s", got, originCode)
		}
		if got := refAt(t, h.RecordsBare, "refs/heads/"+recordsBranch); got != originRecords {
			t.Errorf("origin's pair records branch = %s; want it unchanged at %s", got, originRecords)
		}
		if len(notices) != 1 || notices[0].Topic != "hand-over/"+slug || !strings.Contains(notices[0].Line, res.Tags[2]) {
			t.Errorf("notices = %+v; want one under the topic hand-over/%s that names the tags", notices, slug)
		}
		mark, found, err := fabricengine.ReadHandOverMark(h.Path, slug)
		if err != nil || !found || mark.Machine != entry.Machine || mark.At != entry.At {
			t.Errorf("ReadHandOverMark() = %+v, %v, %v; want the mark of machine %q at %q", mark, found, err, entry.Machine, entry.At)
		}

		requireHandOverSparesOtherRuns(t, h, f, branch, upstream, req)
	})

	t.Run("LeavesTheParentHoldingAnotherRunsLandingThePairMergedIn", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		entry := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-16T10:00:00Z"}
		h := newBroadPairHub(t)
		pairLoc, branch := pairLocationAndBranch(t, h, slug)
		prime, pairDir := h.PrimeWorktree(), h.PairCodeWorktree(slug)
		primeBranch := broadPushPrimeCode(t, h)
		mustGit(prime, "commit", "-q", "--allow-empty", "-m", broadLandingMessage("another-run"))
		commitFile(t, pairDir, "own.txt", "own\n")
		pairFabric, err := fabricengine.Open(pairLoc)
		if err != nil {
			t.Fatalf("Open(%s) error = %v", pairDir, err)
		}
		if _, err := traced(t, "MergeIn", func() (fabriclayout.MergeResult, error) { return pairFabric.MergeIn(primeBranch) }); err != nil {
			t.Fatalf("MergeIn(%s) error = %v", primeBranch, err)
		}
		// The pair holds the prime's tip, so only a forced merge commit gives the landing the two parents a reset takes.
		mustGit(prime, "merge", "-q", "--no-ff", "-m", broadLandingMessage(slug), branch)
		landed := refAt(t, prime, "HEAD")

		if _, err := traced(t, "HandOverTips", func() (fabricengine.HandOverResult, error) {
			return fabricengine.HandOverTips(h.Location, fabricengine.HandOverRequest{Slug: slug, Pair: pairLoc, Parent: h.Location, Entry: entry})
		}); err != nil {
			t.Fatalf("HandOverTips() error = %v", err)
		}

		if got := refAt(t, prime, "refs/heads/"+primeBranch); got != landed {
			t.Errorf("prime branch %s = %s after the hand-over; want it left at %s, which holds another run's landing", primeBranch, got, landed)
		}
	})

	t.Run("PushesTheTipTheLastTransitionNamesToOrigin", func(t *testing.T) {
		t.Parallel()
		const slug = hubforge.TemplatePairSlug
		entry := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-16T10:00:00Z"}
		h := newBroadPairHub(t)
		pairLoc, branch := pairLocationAndBranch(t, h, slug)
		recordsBranch := fabriclayout.RecordsBranchName(branch)
		localCode := commitFile(t, h.PairCodeWorktree(slug), "owed.txt", "owed\n")
		transition := "transition\n\n" + fabriclayout.TransitionTrailerKey + ": " + slug + "\n" + fabriclayout.WarpSHATrailerKey + ": " + localCode
		gitkit.CommitOnBare(t, h.RecordsBare, recordsBranch, "transition.txt", localCode, transition)
		gitkit.Git(t, h.PairRecordsSibling(slug), "fetch")

		gated, held := broadHeldContext(t, slug)
		res, err := traced(t, "HandOverTips", func() (fabricengine.HandOverResult, error) {
			return fabricengine.HandOverTips(h.Location, fabricengine.HandOverRequest{Slug: slug, Pair: pairLoc, Entry: entry, Context: gated})
		})
		if err != nil || !res.TipPushed {
			t.Fatalf("HandOverTips() = %+v, %v; want the owed tip pushed", res, err)
		}
		if !*held {
			t.Error("HandOverTips() waited at no gate; want its remote calls held by the pause its context's gate reads")
		}

		if got := refAt(t, h.CodeBare, "refs/heads/"+branch); got != localCode {
			t.Errorf("origin's pair code branch = %s; want the tip the last transition names, %s", got, localCode)
		}
		if _, found, err := fabricengine.ReadHandOverMark(h.Path, slug); err != nil || !found {
			t.Errorf("ReadHandOverMark() = found %v, %v; want the mark written", found, err)
		}
	})
}

// requireHandOverSparesOtherRuns lands the pair of req on the prime again and hands it over beside another run.
// It fails the test unless the prime keeps a commit the other run lands during the reset.
// The prime must also stay as it is while the other run holds its parent lock.
// The hand-over must still reset the prime to upstream while the handed-over run holds that lock itself.
func requireHandOverSparesOtherRuns(t *testing.T, h *hubforge.Hub, f *fabricengine.Fabric, branch, upstream string, req fabricengine.HandOverRequest) {
	t.Helper()
	prime := h.PrimeWorktree()
	commitFile(t, h.PairCodeWorktree(req.Slug), "again.txt", "again\n")
	if _, err := f.Merge(branch, fabriclayout.MergeOptions{Message: broadLandingMessage(req.Slug)}); err != nil {
		t.Fatalf("second Merge(%s) error = %v", branch, err)
	}
	merge := refAt(t, prime, "HEAD")
	handOver := func() error {
		return tracedErr(t, "HandOverTips", func() error {
			_, err := fabricengine.HandOverTips(h.Location, req)
			return err
		})
	}

	// Origin answers the reset's look-up of the archive tag through this script, and another run lands while it does.
	landed := filepath.Join(t.TempDir(), "landed")
	script := filepath.Join(t.TempDir(), "upload-pack.sh")
	text := fmt.Sprintf(`#!/bin/sh
if [ ! -e '%[1]s' ] && [ -n "$(git --git-dir='%[2]s' for-each-ref --points-at %[3]s refs/tags)" ]; then
	: > '%[1]s'
	{
		echo other > '%[4]s/other-run.txt'
		git -C '%[4]s' add other-run.txt
		git -C '%[4]s' -c user.name=other -c user.email=other@example.com commit -q -m 'land another-run'
		git -C '%[4]s' rev-parse HEAD > '%[1]s'
	} >/dev/null 2>&1
fi
exec git upload-pack "$@"
`, landed, h.CodeBare, merge, prime)
	if err := os.WriteFile(script, []byte(text), 0o755); err != nil {
		t.Fatalf("write the upload-pack script: %v", err)
	}
	syncGit(t, prime, "config", "remote.origin.uploadpack", script)
	err := handOver()
	sha, readErr := os.ReadFile(landed)
	other := strings.TrimSpace(string(sha))
	if readErr != nil || other == "" {
		t.Fatalf("the other run landed nothing: %q, %v; hand-over error %v", sha, readErr, err)
	}
	if got := refAt(t, prime, "HEAD"); err == nil || got != other {
		t.Errorf("HandOverTips() error = %v with the prime at %s; want an error and the other run's landing %s kept", err, got, other)
	}
	syncGit(t, prime, "config", "--unset", "remote.origin.uploadpack")
	syncGit(t, prime, "reset", "--quiet", "--hard", merge)

	release := holdParentLock(t, h, headBranch(t, prime), "another-run", os.Getpid())
	err = handOver()
	if got := refAt(t, prime, "HEAD"); err == nil || !strings.Contains(err.Error(), "another-run") || got != merge {
		t.Errorf("HandOverTips() under another run's parent lock error = %v with the prime at %s; want one naming the holder and the prime left at %s",
			err, got, merge)
	}
	release()

	release = holdParentLock(t, h, headBranch(t, prime), req.Slug, os.Getpid())
	err = handOver()
	if got := refAt(t, prime, "HEAD"); err != nil || got != upstream {
		t.Errorf("HandOverTips() under the run's own parent lock error = %v with the prime at %s; want it reset to %s", err, got, upstream)
	}
	release()
}

// broadHeldContext returns a context whose network gate reads a live pause of slug, and whether a call waited there.
// The first wait lifts the pause, so the held call goes on.
func broadHeldContext(t *testing.T, slug string) (context.Context, *bool) {
	t.Helper()
	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	pausedAt := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	setLive := func(live ...pauserecord.Entry) {
		if _, err := pauserecord.Update(recordPath, pausedAt, func(record *pauserecord.Record) error {
			record.Live = live
			return nil
		}); err != nil {
			t.Errorf("pauserecord.Update() = %v; want nil", err)
		}
	}
	setLive(pauserecord.Entry{Scope: slug, PausedAt: pausedAt})
	held := false
	gate := pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath, Slug: slug},
		PID:      os.Getpid(),
		Notify:   func(string) {},
		Sleep: func(context.Context, time.Duration) error {
			held = true
			setLive()
			return nil
		},
	}
	return pauserecord.WithGate(context.Background(), gate), &held
}

// broadStatusRecord is the part of a run's status record that holds the kept key and the takeover entry.
type broadStatusRecord struct {
	Kept     string                      `json:"kept"`
	Takeover *fabriclayout.TakeoverEntry `json:"takeover"`
}

// broadTakeoverHub is a hub whose pair holds a run record on its records branch and on the prime's, both pushed.
type broadTakeoverHub struct {
	hub                *hubforge.Hub
	pair               *lymcwd.Location
	slug               string
	codeBranch         string
	recordsBranch      string
	primeRecordsBranch string
	statusRel          string
}

// newBroadTakeoverHub returns a copy of a hub whose pair holds a run record, pushed, on both records branches.
func newBroadTakeoverHub(t *testing.T) *broadTakeoverHub {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	h := copyBroadRegistered(t, takeoverRunHub)
	pair, branch := pairLocationAndBranch(t, h, slug)
	statusRel, err := fabricengine.TreeStatusRelForTest(slug)
	if err != nil {
		t.Fatalf("TreeStatusRelForTest(%q) error = %v", slug, err)
	}
	return &broadTakeoverHub{
		hub: h, pair: pair, slug: slug, codeBranch: branch, statusRel: statusRel,
		recordsBranch:      fabriclayout.RecordsBranchName(branch),
		primeRecordsBranch: headBranch(t, h.PrimeRecords()),
	}
}

// request returns the takeover of the hub's run by machine oslo.
func (b *broadTakeoverHub) request() fabricengine.TakeOverRequest {
	return fabricengine.TakeOverRequest{
		Slug: b.slug, Subject: "beam", Machine: "oslo", Pair: b.pair,
		At: time.Date(2026, 11, 17, 10, 0, 0, 0, time.UTC),
	}
}

// originRecord reads the run record at the tip of branch in the bare records repository.
func (b *broadTakeoverHub) originRecord(t *testing.T, branch string) broadStatusRecord {
	t.Helper()
	var record broadStatusRecord
	if err := json.Unmarshal([]byte(gitkit.Git(t, b.hub.RecordsBare, "show", "refs/heads/"+branch+":"+b.statusRel)), &record); err != nil {
		t.Fatalf("decode the run record on origin's %s: %v", branch, err)
	}
	return record
}

// tips returns the tips a takeover moves.
// They are origin's two records branches, the pair's code branch, and the local records heads.
func (b *broadTakeoverHub) tips(t *testing.T) []string {
	t.Helper()
	h := b.hub
	return []string{
		refAt(t, h.RecordsBare, "refs/heads/"+b.recordsBranch),
		refAt(t, h.RecordsBare, "refs/heads/"+b.primeRecordsBranch),
		refAt(t, h.CodeBare, "refs/heads/"+b.codeBranch),
		gitkit.RevParse(t, h.PairRecordsSibling(b.slug), "HEAD"),
		gitkit.RevParse(t, h.PrimeRecords(), "HEAD"),
		gitkit.RevParse(t, h.PairCodeWorktree(b.slug), "HEAD"),
	}
}

// requireNoEntryOnOrigin fails the test when origin's tip of either records branch carries a takeover entry.
func (b *broadTakeoverHub) requireNoEntryOnOrigin(t *testing.T) {
	t.Helper()
	for _, branch := range []string{b.recordsBranch, b.primeRecordsBranch} {
		if record := b.originRecord(t, branch); record.Takeover != nil {
			t.Errorf("origin's records branch %s holds the takeover entry %+v; want none", branch, *record.Takeover)
		}
	}
}

func TestTakeOverRun_MovesARunToThisMachineOrRefusesWithNothingMoved(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("RefusesOnAHeldTeardownLockAndThenTakesTheRunOver", func(t *testing.T) {
		t.Parallel()
		b := newBroadTakeoverHub(t)
		slug := b.slug
		h := b.hub
		hubPath := h.Location.HubPath
		localCode := commitFile(t, h.PairCodeWorktree(slug), "local-code.txt", "code\n")
		earlier := fabriclayout.HandOverMark{Machine: "paris", At: "2026-11-16T10:00:00Z", Written: time.Now()}
		if err := fabricengine.WriteHandOverMark(hubPath, slug, earlier); err != nil {
			t.Fatalf("WriteHandOverMark() error = %v", err)
		}
		before := b.tips(t)

		// The takeover's parent is the prime, whose teardown lock is named root.
		for _, held := range []string{slug, "root"} {
			lockPath := fabriclayout.TeardownLockPath(hubPath, held)
			if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
				t.Fatalf("make the directory of %s: %v", lockPath, err)
			}
			fileLock, err := lock.AcquireWriteLock(lockPath)
			if err != nil {
				t.Fatalf("hold %s: %v", lockPath, err)
			}
			req := b.request()
			req.LockWait = 20 * time.Millisecond

			_, err = traced(t, "TakeOverRun", func() (fabriclayout.TakeOverResult, error) { return fabricengine.TakeOverRun(h.Location, req) })

			if releaseErr := fileLock.Release(); releaseErr != nil {
				t.Fatalf("release %s: %v", lockPath, releaseErr)
			}
			if !errors.Is(err, fabricengine.ErrPairPushRunning) || !strings.Contains(err.Error(), slug) {
				t.Errorf("TakeOverRun() with the %q lock held error = %v; want a refusal wrapping ErrPairPushRunning that names the run", held, err)
			}
			for i, tip := range b.tips(t) {
				if tip != before[i] {
					t.Errorf("tip %d after the refusal with the %q lock held = %s; want it unchanged at %s", i, held, tip, before[i])
				}
			}
			b.requireNoEntryOnOrigin(t)
			if _, found, err := fabricengine.ReadHandOverMark(hubPath, slug); err != nil || !found {
				t.Errorf("ReadHandOverMark() after the refusal = found %v, %v; want the earlier mark kept", found, err)
			}
		}

		res, err := traced(t, "TakeOverRun", func() (fabriclayout.TakeOverResult, error) { return fabricengine.TakeOverRun(h.Location, b.request()) })
		if err != nil {
			t.Fatalf("TakeOverRun() error = %v", err)
		}

		want := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-17T10:00:00Z"}
		for _, branch := range []string{b.recordsBranch, b.primeRecordsBranch} {
			if record := b.originRecord(t, branch); record.Takeover == nil || *record.Takeover != want || record.Kept != "as is" {
				t.Errorf("origin's run record on %s = %+v; want the entry %+v beside the kept key", branch, record, want)
			}
		}
		for name, tips := range map[string][2]string{
			"pair records":  {gitkit.RevParse(t, h.PairRecordsSibling(slug), "HEAD"), refAt(t, h.RecordsBare, "refs/heads/"+b.recordsBranch)},
			"prime records": {gitkit.RevParse(t, h.PrimeRecords(), "HEAD"), refAt(t, h.RecordsBare, "refs/heads/"+b.primeRecordsBranch)},
			"pair code":     {gitkit.RevParse(t, h.PairCodeWorktree(slug), "HEAD"), refAt(t, h.CodeBare, "refs/heads/"+b.codeBranch)},
		} {
			if tips[0] != tips[1] {
				t.Errorf("%s HEAD = %s; want origin's tip %s", name, tips[0], tips[1])
			}
		}
		if got := refAt(t, h.CodeBare, "refs/heads/"+b.codeBranch); got != before[2] {
			t.Errorf("origin's pair code branch = %s; want the takeover to push no code, so %s", got, before[2])
		}
		var archived []string
		for _, tag := range res.Tags {
			if strings.HasPrefix(tag, fabriclayout.OwnerArchiveTagPrefix+slug+"/") {
				archived = append(archived, tag)
			}
		}
		if len(archived) != 1 {
			t.Fatalf("TakeOverRun() Tags = %v; want one owner tag of the pair's code tip", res.Tags)
		}
		requireBroadTagOnOrigin(t, h.CodeBare, archived[0], localCode)
		if res.Retries != 0 {
			t.Errorf("TakeOverRun() Retries = %d; want 0", res.Retries)
		}
		if _, found, err := fabricengine.ReadHandOverMark(hubPath, slug); err != nil || found {
			t.Errorf("ReadHandOverMark() after the takeover = found %v, %v; want the earlier mark dropped", found, err)
		}
	})

	t.Run("RefusesAReAnchoredRecordsBranchBeforeAnyEntryIsWritten", func(t *testing.T) {
		t.Parallel()
		b := newBroadTakeoverHub(t)
		commitFile(t, b.hub.PairRecordsSibling(b.slug), lymcwd.AnchorFileName, "sub\n")
		before := b.tips(t)

		_, err := traced(t, "TakeOverRun", func() (fabriclayout.TakeOverResult, error) {
			return fabricengine.TakeOverRun(b.hub.Location, b.request())
		})

		if !errors.Is(err, fabricengine.ErrAnchorChange) {
			t.Fatalf("TakeOverRun() error = %v; want one wrapping ErrAnchorChange", err)
		}
		after := b.tips(t)
		for _, i := range []int{0, 1, 2} {
			if after[i] != before[i] {
				t.Errorf("origin tip %d = %s after the refusal; want it unchanged at %s", i, after[i], before[i])
			}
		}
		b.requireNoEntryOnOrigin(t)
	})
}

func TestTakeOverRun_LandsTheEntryOnATipPushedWhileItsPushWasRejected(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: the hook before the landing's push is process-global.

	const pushedBefore = 2
	b := newBroadTakeoverHub(t)
	h := b.hub
	branches := []string{b.recordsBranch, b.primeRecordsBranch}
	// The prime's records branch needs an upstream, which its landing retries over.
	mustGit(h.PrimeRecords(), "branch", "--set-upstream-to=origin/"+b.primeRecordsBranch)
	lastPushed := map[string]string{}
	pushOnOrigin := func(name string) {
		for _, branch := range branches {
			clone := t.TempDir()
			mustGit(clone, "clone", "--quiet", h.RecordsBare, ".")
			mustGit(clone, "checkout", "--quiet", branch)
			lastPushed[branch] = commitFile(t, clone, name, "pushed\n")
			mustGit(clone, "push", "--quiet", "origin", branch)
		}
	}
	req := b.request()
	req.Delays = []time.Duration{time.Millisecond, time.Millisecond}

	// A commit made on top of the entry commit refuses the landing that would drop it.
	before := map[string]string{}
	for _, dir := range []string{h.PairRecordsSibling(b.slug), h.PrimeRecords()} {
		before[dir] = refAt(t, dir, "HEAD")
	}
	var landed, late string
	fabricengine.SetTakeoverBeforePushHookForTest(t, func(int) {
		if late != "" {
			return
		}
		for dir, tip := range before {
			if refAt(t, dir, "HEAD") != tip {
				landed, late = dir, commitFile(t, dir, "late.txt", "late\n")
			}
		}
		pushOnOrigin("pushed-first.txt")
	})
	_, lateErr := traced(t, "TakeOverRun", func() (fabriclayout.TakeOverResult, error) { return fabricengine.TakeOverRun(h.Location, req) })
	if lateErr == nil || late == "" || !strings.Contains(lateErr.Error(), late) {
		t.Fatalf("TakeOverRun() over a commit on the entry commit error = %v; want a refusal naming %q", lateErr, late)
	}
	requireSyncTip(t, landed, "HEAD", late)
	mustGit(landed, "reset", "--quiet", "--hard", before[landed])

	pushes := 0
	fabricengine.SetTakeoverBeforePushHookForTest(t, func(int) {
		if pushes == pushedBefore {
			return
		}
		pushes++
		pushOnOrigin(fmt.Sprintf("pushed-%d.txt", pushes))
	})

	res, err := traced(t, "TakeOverRun", func() (fabriclayout.TakeOverResult, error) { return fabricengine.TakeOverRun(h.Location, req) })
	if err != nil {
		t.Fatalf("TakeOverRun() error = %v", err)
	}

	want := fabriclayout.TakeoverEntry{Machine: "oslo", Subject: "beam", At: "2026-11-17T10:00:00Z"}
	for _, branch := range branches {
		if parent := refAt(t, h.RecordsBare, "refs/heads/"+branch+"~1"); parent != lastPushed[branch] {
			t.Errorf("origin's %s has the parent %s; want the last pushed commit %q under the entry", branch, parent, lastPushed[branch])
		}
		if record := b.originRecord(t, branch); record.Takeover == nil || *record.Takeover != want {
			t.Errorf("origin's run record on %s = %+v; want the entry %+v", branch, record, want)
		}
	}
	// Each commit the hook pushes goes to both branches,
	// so the second landing's first push is rejected over the same commits as the first landing's.
	if wantRetries := pushedBefore + 1; res.Retries != wantRetries {
		t.Errorf("TakeOverRun() Retries = %d; want %d, two for the first landing and one for the second", res.Retries, wantRetries)
	}
}

func TestDropLocal_KeepsACommitMadeAfterItTaggedTheTip(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: the hook after the drop reads the tip again is process-global.

	b := newBroadTakeoverHub(t)
	slug := b.slug
	h := b.hub
	code := h.PairCodeWorktree(slug)
	local := commitFile(t, code, "local-code.txt", "code\n")
	standing := fabriclayout.ArchiveTagName(slug, local)
	mustGit(code, "tag", standing, local)
	// The hook commits once, after the read of the tip that commitAtRead numbers.
	var late string
	reads, commitAtRead := 0, 1
	fabricengine.SetDropLocalAfterTipReadHookForTest(t, func() {
		if reads++; reads == commitAtRead {
			late = commitFile(t, code, fmt.Sprintf("late-%d.txt", commitAtRead), "late\n")
		}
	})

	refused := fabricengine.NewMutations(h.Location.HubPath)
	_, err := fabricengine.DropLocalForTest(refused, h.Location, slug)
	if err == nil || !strings.Contains(err.Error(), late) || !strings.Contains(err.Error(), standing) {
		t.Fatalf("DropLocal() over a commit made after the tag error = %v; want a refusal naming %s and the tag %s", err, late, standing)
	}
	requireSyncTip(t, code, "HEAD", late)
	for _, entry := range refused.Snapshot().Entries() {
		if entry.Kind == fabriclayout.KindTagCreated || entry.Kind == fabriclayout.KindCommitsDropped {
			t.Errorf("DropLocal() refused with the mutation %+v; want no tag created and no commit dropped", entry)
		}
	}

	res, err := fabricengine.DropLocalForTest(fabricengine.NewMutations(h.Location.HubPath), h.Location, slug)
	if err != nil {
		t.Fatalf("DropLocal() error = %v", err)
	}
	moved := fabriclayout.ArchiveTagName(slug, late)
	if len(res.Tags) != 1 || res.Tags[0] != moved {
		t.Errorf("DropLocal() Tags = %v; want [%s]", res.Tags, moved)
	}
	requireSyncTip(t, code, "refs/tags/"+moved, late)
	requireSyncTip(t, code, "HEAD", refAt(t, h.CodeBare, "refs/heads/"+b.codeBranch))
	requireMutations(t, "DropLocal", res.Mutations,
		fabriclayout.Mutation{Kind: fabriclayout.KindTagCreated},
		fabriclayout.Mutation{Kind: fabriclayout.KindCommitsDropped},
	)

	commitFile(t, code, "again.txt", "again\n")
	reads, commitAtRead = 0, 2
	movedOff, err := fabricengine.DropLocalForTest(fabricengine.NewMutations(h.Location.HubPath), h.Location, slug)
	kept := fabriclayout.ArchiveTagName(slug, late)
	if err == nil || !strings.Contains(err.Error(), late) || !strings.Contains(err.Error(), kept) {
		t.Fatalf("DropLocal() over a commit made after the last read error = %v; want one naming %s and the tag %s", err, late, kept)
	}
	requireSyncTip(t, code, "refs/tags/"+kept, late)
	if !slices.ContainsFunc(movedOff.Mutations.Entries(), func(entry fabriclayout.Mutation) bool {
		return entry.Kind == fabriclayout.KindCommitsDropped && entry.Detail == late
	}) {
		t.Errorf("DropLocal() mutations = %+v; want %s recorded as dropped", movedOff.Mutations.Entries(), late)
	}
}
