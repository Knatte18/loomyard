// deps_integration_test.go drives hubLandDeps's seams and the landing seams of a beam's dobby.
// Both run against a real hub pair and real git.

package beamcli

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pawlengine"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestHubLandDeps_Flow(t *testing.T) {
	// The steps share the hub and run in order: the land notice and ready flag reads need a beam that no step has set up.
	// The test is not parallel, since one step clears the push skip in the process environment.
	tiergate.Require(t, 1)

	h, dobby := landingHub(t)
	prime := h.Location
	worktree := h.PairCodeWorktree("b")
	beam, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		t.Fatalf("resolve the beam: %v", err)
	}
	land := hubLandDeps(prime)
	descriptionPath := summaryparser.Path(loomengine.LandingDir(beam))

	if recorded, err := dobby.PullRequestRecorded(); recorded || err != nil {
		t.Errorf("PullRequestRecorded() with no landing record = %v, %v; want false, nil", recorded, err)
	}

	// A slug a run directory holds and a slug a task branch holds are both listed.
	t.Run("HeldSlugs", func(t *testing.T) {
		if err := os.MkdirAll(shedrun.RunDir(prime, "held-run"), 0o755); err != nil {
			t.Fatalf("create the run directory: %v", err)
		}
		gitkit.Git(t, h.PrimeWorktree(), "branch", "held-branch")

		held, err := land.HeldSlugs()
		if err != nil {
			t.Fatalf("HeldSlugs() error = %v; want nil", err)
		}
		for _, slug := range []string{"held-run", "held-branch"} {
			if !slices.Contains(held, slug) {
				t.Errorf("HeldSlugs() = %v; want it to hold %q", held, slug)
			}
		}
	})

	// A commit another clone pushed to the parent's origin is fetched and judged,
	// so a beam holding the local tip is unmerged until it merges the upstream tip in.
	t.Run("ParentUnmergedReadsTheUpstreamTip", func(t *testing.T) {
		t.Setenv("FABRIC_SKIP_PUSH", "")
		parentBranch := gitkit.CurrentBranch(t, h.PrimeWorktree())

		if unmerged, err := land.ParentUnmerged("b"); unmerged || err != nil {
			t.Fatalf("ParentUnmerged(b) = %t, %v for a beam holding both parent tips; want false", unmerged, err)
		}

		other := filepath.Join(t.TempDir(), "other")
		gitkit.Git(t, filepath.Dir(other), "clone", h.CodeBare, other)
		gitkit.CommitFile(t, other, "upstream.txt", "upstream\n", "Upstream commit")
		gitkit.Git(t, other, "push", "origin", "HEAD:"+parentBranch)
		if unmerged, err := land.ParentUnmerged("b"); !unmerged || err != nil {
			t.Errorf("ParentUnmerged(b) = %t, %v after the origin's parent moved past the local tip; want true", unmerged, err)
		}

		gitkit.Git(t, worktree, "merge", "--no-ff", "-m", "Merge the upstream", "origin/"+parentBranch)
		if unmerged, err := land.ParentUnmerged("b"); unmerged || err != nil {
			t.Errorf("ParentUnmerged(b) = %t, %v after the beam merged the upstream tip; want false", unmerged, err)
		}

		// A squash merge puts the beam's own work on the parent in a commit the beam does not hold.
		beamTip := gitkit.Git(t, worktree, "rev-parse", "HEAD")
		parentTip := gitkit.Git(t, other, "rev-parse", "HEAD")
		gitkit.CommitFile(t, worktree, "squashed.txt", "squashed\n", "Beam work")
		gitkit.CommitFile(t, other, "squashed.txt", "squashed\n", "Ship the beam (#7)")
		gitkit.Git(t, other, "push", "origin", "HEAD:"+parentBranch)
		if unmerged, err := land.ParentUnmerged("b"); unmerged || err != nil {
			t.Errorf("ParentUnmerged(b) = %t, %v after the beam's own squash commit reached the origin's parent; want false", unmerged, err)
		}
		// The later steps need a beam that holds the origin's parent, so both sides drop the squashed work.
		gitkit.Git(t, worktree, "reset", "--hard", beamTip)
		gitkit.Git(t, other, "push", "--force", "origin", parentTip+":"+parentBranch)
	})

	// For beam.pull_request, the beam's own worktree comes first and its parents' after.
	t.Run("ReadyReads", func(t *testing.T) {
		origin, found, err := land.OriginRecord("b")
		if err != nil || !found {
			t.Fatalf("OriginRecord(b) = %+v, %v, %v; want the beam's origin record", origin, found, err)
		}

		// The parent's origin is the fixture's local path, not on GitHub, so no rule is read.
		// The prime's own beam.yaml is the Bolt checkout's file.
		layer := configengine.ConfigFile(h.BoardDir(), "beam")
		writeTextFile(t, layer, "pull_request: \"off\"\n")
		mode, rulesRequired, err := land.PullRequestMode("b")
		if mode != "off" || rulesRequired || err != nil {
			t.Errorf("PullRequestMode(b) = %q, %t, %v; want off, no rule and no error", mode, rulesRequired, err)
		}
		writeTextFile(t, configengine.ConfigFile(beam.AnchorPath(), "beam"), "pull_request: \"trail\"\n")
		if mode, _, err := land.PullRequestMode("b"); mode != "trail" || err != nil {
			t.Errorf("PullRequestMode(b) with the beam's own beam.yaml = %q, %v; want trail and no error", mode, err)
		}

		gitkit.CommitFile(t, worktree, "widgets.txt", "widgets\n", "Add widgets")
		mergedHead := gitkit.Git(t, worktree, "rev-parse", "HEAD")
		if unmerged, err := land.ParentUnmerged("b"); unmerged || err != nil {
			t.Errorf("ParentUnmerged(b) = %t, %v for a beam holding the parent's tip; want false", unmerged, err)
		}
		gitkit.CommitFile(t, h.PrimeWorktree(), "parent.txt", "parent\n", "Parent commit")
		if unmerged, err := land.ParentUnmerged("b"); !unmerged || err != nil {
			t.Errorf("ParentUnmerged(b) = %t, %v after a parent commit; want true", unmerged, err)
		}
		if conflicts, err := land.ParentConflicts("b"); conflicts || err != nil {
			t.Errorf("ParentConflicts(b) = %t, %v for a parent commit on a file the beam leaves alone; want false", conflicts, err)
		}

		// With no upstream the parent is judged by its local tip alone.
		// The unset fails for a parent that tracks nothing, which leaves it as wanted.
		_ = exec.Command("git", "-C", h.PrimeWorktree(), "branch", "--unset-upstream").Run()
		if unmerged, err := land.ParentUnmerged("b"); !unmerged || err != nil {
			t.Errorf("ParentUnmerged(b) = %t, %v for a parent with no upstream and a commit the beam lacks; want true", unmerged, err)
		}
		gitkit.Git(t, worktree, "merge", "--no-ff", "-m", "Merge the parent", origin.ParentBranch)
		if unmerged, err := land.ParentUnmerged("b"); unmerged || err != nil {
			t.Errorf("ParentUnmerged(b) = %t, %v after the merge of the parent; want false", unmerged, err)
		}

		if lacking, err := land.MergedLacks("b", mergedHead); len(lacking) != 0 || err != nil {
			t.Errorf("MergedLacks(b) = %v, %v for a merged head followed only by a merge of the parent; want none", lacking, err)
		}
		gitkit.CommitFile(t, worktree, "gadgets.txt", "gadgets\n", "Add gadgets")
		lacking, err := land.MergedLacks("b", mergedHead)
		if err != nil || len(lacking) != 1 || !strings.Contains(lacking[0], "Add gadgets") {
			t.Errorf("MergedLacks(b) = %v, %v after a beam commit; want the one commit named", lacking, err)
		}

		// The conflicting commits are dropped again, so the later steps land a beam that merges cleanly.
		primeTip := gitkit.Git(t, h.PrimeWorktree(), "rev-parse", "HEAD")
		beamTip := gitkit.Git(t, worktree, "rev-parse", "HEAD")
		gitkit.CommitFile(t, h.PrimeWorktree(), "shared.txt", "parent\n", "Parent writes shared")
		gitkit.CommitFile(t, worktree, "shared.txt", "beam\n", "Beam writes shared")
		if conflicts, err := land.ParentConflicts("b"); !conflicts || err != nil {
			t.Errorf("ParentConflicts(b) = %t, %v after both sides wrote shared.txt apart; want true", conflicts, err)
		}
		gitkit.Git(t, h.PrimeWorktree(), "reset", "--hard", primeTip)
		gitkit.Git(t, worktree, "reset", "--hard", beamTip)

		writeTextFile(t, descriptionPath, "# Ship the beam\n")
		findings, err := land.DescriptionFindings("b")
		if err != nil || len(findings) != 1 || !strings.Contains(findings[0], summaryparser.CheckEmptyBody) {
			t.Errorf("DescriptionFindings(b) = %v, %v for an empty body; want the one %s finding", findings, err, summaryparser.CheckEmptyBody)
		}
		writeTextFile(t, descriptionPath, "# Ship the beam\n\nGroups the work.\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** beam\n")
		if findings, err := land.DescriptionFindings("b"); len(findings) != 0 || err != nil {
			t.Errorf("DescriptionFindings(b) = %v, %v for a valid description; want none", findings, err)
		}
		// The draft step starts from no description.
		if err := os.Remove(descriptionPath); err != nil {
			t.Fatalf("remove the description: %v", err)
		}
	})

	t.Run("PushBeamRefusesWhileTheBeamHoldsLandings", func(t *testing.T) {
		const beamBranch = "b"
		pushed, err := land.PushBeam("b")
		if err != nil {
			t.Fatalf("PushBeam(b) = %v; want nil", err)
		}
		originTip := func() string { return gitkit.RevParse(t, h.CodeBare, "refs/heads/"+beamBranch) }
		tip := gitkit.CommitFile(t, worktree, "landed.txt", "landed\n", "a member's landing")
		key := pushledger.RecordsKey(h.PairRecordsSibling("b"))
		setEntry := func(keep bool) {
			t.Helper()
			entry := pushledger.Entry{Landings: []pushledger.Landing{{Run: "member", Tip: tip, ParentBranch: beamBranch, At: time.Unix(1, 0)}}}
			err := pushledger.Update(h.Path, key, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
				return entry, keep, nil
			})
			if err != nil {
				t.Fatalf("pushledger.Update: %v", err)
			}
		}
		setEntry(true)

		_, err = land.PushBeam("b")

		const wayForward = "way forward: wait for the beam's parent push, or run the step its refused-push record names, then rerun `lym beam pr`"
		if err == nil || !strings.Contains(err.Error(), wayForward) {
			t.Errorf("PushBeam(b) with a landing owed = %v; want a refusal ending in %q", err, wayForward)
		}
		if got := originTip(); got != pushed {
			t.Errorf("origin beam tip = %s; want it left at %s", got, pushed)
		}

		setEntry(false)
		head, err := land.PushBeam("b")
		if err != nil || head != tip || originTip() != tip {
			t.Errorf("PushBeam(b) with no landing = %s, %v, origin at %s; want %s pushed and returned", head, err, originTip(), tip)
		}

		gitkit.CommitFile(t, worktree, "lost.txt", "lost\n", "a lost landing\n\n"+fabriclayout.LandingTrailerKey+": lost-member")
		if _, err = land.PushBeam("b"); err == nil || !strings.Contains(err.Error(), wayForward) {
			t.Errorf("PushBeam(b) with an unrecorded landing commit = %v; want a refusal ending in %q", err, wayForward)
		}
		if got := originTip(); got != tip {
			t.Errorf("origin beam tip = %s; want it left at %s", got, tip)
		}
		gitkit.Git(t, worktree, "reset", "--hard", tip)
	})

	// The draft lists a member's landing and skips a records-only commit.
	// Recording it stamps the landing record with the beam's slug and the time, and both files go in one commit.
	// Under the template's landing.yaml, both recorders and the findings seam refuse a line holding a forbidden term.
	t.Run("DraftThenRecordStampsAndCommits", func(t *testing.T) {
		cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
		if err != nil {
			t.Fatalf("load board config: %v", err)
		}
		cfg.Path = h.BoardDir()
		entry := map[string]any{"slug": "b", "kind": "project", "title": "Ship the beam", "brief": "Groups the work.", "labels": []string{"bug"}}
		if _, err := boardengine.New(cfg).UpsertTask(entry); err != nil {
			t.Fatalf("seed the beam's board entry: %v", err)
		}

		gitkit.CommitFile(t, worktree, "cogs.txt", "cogs\n", "Add cogs (#12)\n\nAdds the cogs.")
		source := filepath.Join(t.TempDir(), "record")
		writeTextFile(t, source, "{}\n")
		blob := gitkit.Git(t, worktree, "hash-object", "-w", source)
		gitkit.Git(t, worktree, "update-index", "--add", "--cacheinfo", "100644,"+blob+",_lym/landing/beam-ready.json")
		gitkit.Git(t, worktree, "commit", "-m", "beam: bookkeeping")

		at := time.Date(2026, 3, 1, 9, 30, 0, 0, time.UTC)
		path, err := land.DraftDescription("b")
		if err != nil {
			t.Fatalf("DraftDescription() error = %v; want nil", err)
		}
		// The draft's Merge danger placeholders are refused on purpose, so they get a call before recording.
		draft, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read the draft: %v", err)
		}
		called := strings.NewReplacer("one-way or two-way", "two-way", "one word", "widgets").Replace(string(draft))
		writeTextFile(t, path, called)
		if recorded, err := land.RecordDescription("b", "", at); err != nil || recorded != path {
			t.Fatalf("RecordDescription() = %q, %v; want %q, nil", recorded, err, path)
		}

		description, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read the description: %v", err)
		}
		if !strings.Contains(string(description), "#12 Add cogs") || strings.Contains(string(description), "bookkeeping") {
			t.Errorf("description = %q; want it to list the landing and not the records-only commit", description)
		}
		record, found, err := pawlengine.ReadLanding(loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam), "b")
		if err != nil || !found || !record.DescribedAt.Equal(at) {
			t.Errorf("ReadLanding() = %+v, %v, %v; want the record naming b with DescribedAt %v", record, found, err, at)
		}
		committed := gitkit.Git(t, fabricengine.RecordsWorktree(beam), "show", "--name-only", "--format=", "HEAD")
		for _, file := range []string{filepath.Base(path), filepath.Base(loomengine.BeamLandingPath(beam))} {
			if !strings.Contains(committed, file) {
				t.Errorf("HEAD of the records worktree changes %q; want it to hold %s", committed, file)
			}
		}

		facts, err := beamDescribeFacts(prime, beam, "b")
		if err != nil {
			t.Fatalf("beamDescribeFacts() = _, %v; want nil", err)
		}
		origin, _, err := land.OriginRecord("b")
		if err != nil {
			t.Fatalf("OriginRecord(b) = _, _, %v; want nil", err)
		}
		if facts.DescriptionPath != path || facts.ParentBranch != origin.ParentBranch || facts.Branch != gitkit.CurrentBranch(t, worktree) {
			t.Errorf("beamDescribeFacts() = %+v; want the description %s, the beam's branch and the parent %s", facts, path, origin.ParentBranch)
		}
		if !strings.Contains(facts.Changes, "#12 Add cogs") || strings.Contains(facts.Changes, "bookkeeping") {
			t.Errorf("beamDescribeFacts().Changes = %q; want the landing listed and not the records-only commit", facts.Changes)
		}

		rewritten := "# Ship the beam\n\nGroups the work and its cogs.\n\n- #12 Add cogs\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** widgets\n"
		draftPath := filepath.Join(t.TempDir(), "draft.md")
		writeTextFile(t, draftPath, rewritten)
		if recorded, err := land.RecordDescription("b", draftPath, at.Add(time.Hour)); err != nil || recorded != path {
			t.Fatalf("RecordDescription(from the draft) = %q, %v; want %q, nil", recorded, err, path)
		}
		if description, err := os.ReadFile(path); err != nil || string(description) != rewritten {
			t.Errorf("description after the rewrite = %q, %v; want the draft %q", description, err, rewritten)
		}

		writeTextFile(t, configengine.ConfigFile(h.BoardDir(), "landing"), landingshed.ConfigTemplate())
		forbidden := strings.Replace(rewritten, "Groups the work and its cogs.", "Run lym.", 1)
		writeTextFile(t, draftPath, forbidden)
		if _, err := land.RecordDescription("b", draftPath, at); err == nil || !strings.Contains(err.Error(), summaryparser.CheckForbiddenTerm) {
			t.Errorf("RecordDescription(from a draft naming lym) = %v; want the %s refusal", err, summaryparser.CheckForbiddenTerm)
		}
		writeTextFile(t, path, forbidden)
		if _, err := land.RecordDescription("b", "", at); err == nil || !strings.Contains(err.Error(), summaryparser.CheckForbiddenTerm) {
			t.Errorf("RecordDescription(of a description naming lym) = %v; want the %s refusal", err, summaryparser.CheckForbiddenTerm)
		}
		if findings, err := land.DescriptionFindings("b"); err != nil || len(findings) != 1 || !strings.Contains(findings[0], summaryparser.CheckForbiddenTerm) {
			t.Errorf("DescriptionFindings(b) = %v, %v for a description naming lym; want the one %s finding", findings, err, summaryparser.CheckForbiddenTerm)
		}
		writeTextFile(t, path, rewritten)
	})

	t.Run("DobbyLandsOnlyAFlaggedBeam", func(t *testing.T) {
		requestPath := hubgeom.PawlPaths(beam).LandRequest

		reading, err := dobby.CanLand("b")
		if err != nil || reading.Passes {
			t.Fatalf("CanLand() = %+v, %v for an unflagged beam; want a reading that does not pass", reading, err)
		}
		err = dobby.Land("b")
		if err == nil || !strings.Contains(err.Error(), "lym beam ready b") {
			t.Fatalf("Land() = %v for an unflagged beam; want a refusal naming `lym beam ready b`", err)
		}
		if _, statErr := os.Stat(requestPath); !errors.Is(statErr, fs.ErrNotExist) {
			t.Errorf("land request after a refused Land: stat = %v; want none written", statErr)
		}

		// The fixture's beam is not at a judged Beam-Await, so the record is written below `markReady`'s judgment.
		if _, err := land.MarkReady("b", pawlengine.ReadyRecord{Slug: "b", SetAt: time.Now().UTC()}); err != nil {
			t.Fatalf("MarkReady(b) = %v; want nil", err)
		}
		reading, err = dobby.CanLand("b")
		if err != nil || !reading.Passes || reading.ParentOwner != "" {
			t.Fatalf("CanLand() = %+v, %v for a flagged beam; want a passing reading with no foreign parent owner", reading, err)
		}
		if err := dobby.Land("b"); err != nil {
			t.Fatalf("Land() = %v for a flagged beam; want nil", err)
		}
		if _, statErr := os.Stat(requestPath); statErr != nil {
			t.Errorf("land request after Land: stat = %v; want the request `lym beam land` writes", statErr)
		}
	})

	t.Run("MarkReadyCommitsAnUncommittedFlaggedRecord", func(t *testing.T) {
		path, lockPath := loomengine.BeamReadyPath(beam), loomengine.BeamReadyLockPath(beam)
		flaggedAt := time.Date(2026, 3, 1, 9, 30, 0, 0, time.UTC)
		if err := pawlengine.WriteReady(path, lockPath, pawlengine.ReadyRecord{Slug: "b", SetAt: flaggedAt}); err != nil {
			t.Fatalf("write the ready record: %v", err)
		}

		result, err := markReady(land, "b")
		if err != nil || result["already"] != true {
			t.Fatalf("markReady(b) = %v, %v for a flagged beam; want already true", result, err)
		}

		dirty := gitkit.Git(t, filepath.Dir(path), "status", "--porcelain", "--", ".")
		if dirty != "" {
			t.Errorf("git status of the ready record = %q; want it committed", dirty)
		}
		record, found, err := state.ReadJSON[pawlengine.ReadyRecord](path, lockPath)
		if err != nil || !found || !record.SetAt.Equal(flaggedAt) {
			t.Errorf("ready record = %+v, %v, %v; want the original, not rewritten", record, found, err)
		}
	})

	t.Run("FileTaskReleasesTheTaskAndCodeReviewCapsReadTheHubConfig", func(t *testing.T) {
		// Distinct values for the code perch, so a read of another perch or of another config source fails the caps assertion.
		// The Bolt checkout's file is the prime's own config.
		writeTextFile(t, configengine.ConfigFile(h.BoardDir(), "loom"), "code: {max_bounces: 7, hard_max_bounces: 9}\n")
		writeTextFile(t, configengine.ConfigFile(h.BoardDir(), "motif"), loomengine.MotifConfigTemplate())

		err := land.FileTask(map[string]any{"slug": "b-merge-in", "title": "Merge main into the beam b", "kind": boardengine.KindTask, "project": "b", "recipe": "darn", "labels": []string{"bug"}})
		if err != nil {
			t.Fatalf("FileTask(b-merge-in) = %v; want nil", err)
		}
		// A second call that read the board before the first one filed picks the same slug.
		if err := land.FileTask(map[string]any{"slug": "b-merge-in", "title": "A second merge", "kind": boardengine.KindTask, "project": "b", "recipe": "darn"}); err == nil {
			t.Error("FileTask of a slug already filed = nil; want a refusal")
		}

		tasks, err := land.Tasks()
		if err != nil {
			t.Fatalf("Tasks() = %v; want nil", err)
		}
		var filed *boardengine.Task
		for i := range tasks {
			if tasks[i].Slug == "b-merge-in" {
				filed = &tasks[i]
			}
		}
		if filed == nil {
			t.Fatalf("Tasks() = %v; want the filed task b-merge-in", tasks)
		}
		if filed.Title != "Merge main into the beam b" {
			t.Errorf("b-merge-in title = %q; want the first filing kept", filed.Title)
		}
		if filed.Status != nil {
			t.Errorf("b-merge-in status = %q; want it released (nil), not draft", *filed.Status)
		}

		caps, err := land.CodeReviewCaps()
		if err != nil {
			t.Fatalf("CodeReviewCaps() = %v; want nil", err)
		}
		if caps.Soft != 7 || caps.Hard != 9 {
			t.Errorf("CodeReviewCaps() = %+v; want soft 7 and hard 9, the code perch's caps", caps)
		}

		// A hub base still holding old keys under a stale stamp is moved before the strict load.
		// The hard cap sits beside the soft one, since the template's run-wide hard cap is below 7.
		stale := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		gitkit.CommitFile(t, stale.BoardDir(), configengine.ConfigFileRel("loom"), "code_max_bounces: 7\ncode_hard_max_bounces: 9\n", "fixture: old loom keys")
		caps, err = hubLandDeps(stale.Location).CodeReviewCaps()
		if err != nil {
			t.Fatalf("CodeReviewCaps() over old keys = %v; want nil", err)
		}
		if caps.Soft != 7 || caps.Hard != 9 {
			t.Errorf("CodeReviewCaps() over old keys = %+v; want soft 7 and hard 9", caps)
		}
	})

	t.Run("PullRequestRecordedReadsTheBeamLandingRecord", func(t *testing.T) {
		path, lockPath := loomengine.BeamLandingPath(beam), loomengine.BeamLandingLockPath(beam)
		if err := pawlengine.UpdateLanding(path, lockPath, "b", func(*pawlengine.LandingRecord) error { return nil }); err != nil {
			t.Fatalf("write a landing record with no pull request: %v", err)
		}
		if recorded, err := dobby.PullRequestRecorded(); recorded || err != nil {
			t.Errorf("PullRequestRecorded() with a record holding no pull request = %v, %v; want false, nil", recorded, err)
		}

		err := pawlengine.UpdateLanding(path, lockPath, "b", func(record *pawlengine.LandingRecord) error {
			record.PullRequest = &pawlengine.LandingPullRequest{Number: 7, URL: "https://example.test/pull/7", PushedHead: "abc"}
			return nil
		})
		if err != nil {
			t.Fatalf("write a landing record holding a pull request: %v", err)
		}
		if recorded, err := dobby.PullRequestRecorded(); !recorded || err != nil {
			t.Errorf("PullRequestRecorded() with a record holding a pull request = %v, %v; want true, nil", recorded, err)
		}
	})

	t.Run("LandNoticeReadsTheRunsWorktreeLayer", func(t *testing.T) {
		if on, err := dobby.LandNotice("b"); on || err != nil {
			t.Fatalf("LandNotice(b) with no layer setting it = %v, %v; want false, nil", on, err)
		}
		if level, err := dobby.RunWatch.Level("b"); level != "stops" || err != nil {
			t.Fatalf("RunWatch.Level(b) with no layer setting it = %q, %v; want stops, nil", level, err)
		}

		if got, err := dobby.GateHolds.TaskWorktree("b"); got != beam.WorktreePath() || err != nil {
			t.Errorf("GateHolds.TaskWorktree(b) = %q, %v; want %q, nil", got, err, beam.WorktreePath())
		}

		set := []yamlengine.KV{{Key: dobbyengine.LandNoticeKey, Value: "on"}, {Key: dobbyengine.RunWatchKey, Value: "rows"}}
		if err := configengine.Set(fabricengine.ConfigDirs(beam), dobbyengine.ConfigSpec(), configengine.LayerWorktree, set); err != nil {
			t.Fatalf("set the beam worktree's settings: %v", err)
		}
		if on, err := dobby.LandNotice("b"); !on || err != nil {
			t.Errorf("LandNotice(b) with its worktree's beam.yaml setting on = %v, %v; want true, nil", on, err)
		}
		if level, err := dobby.RunWatch.Level("b"); level != "rows" || err != nil {
			t.Errorf("RunWatch.Level(b) with its worktree's beam.yaml setting rows = %q, %v; want rows, nil", level, err)
		}
	})
}
