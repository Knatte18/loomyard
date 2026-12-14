// readsfamily_ahead_test.go holds the Ahead-Check and re-align steps of the reads family's pair hub test.
// They drive the real Ahead-Check deps and the board's plan-ahead mark.
// They also drive the recording of Dependency-Await's re-align entries.

package loomcli

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
)

// readsAheadAlignStep drives the re-align recording through the decision verb, over a hub of its own.
// A plan that is not approved gets the verb's refusal text back and commits nothing.
// An approved one commits the entries, the plan amendment record and the plan-ahead record's realigned mark together.
// The substeps share the one hub in order.
func readsAheadAlignStep(t *testing.T) {
	a := newAwaitHub(t)
	l := a.location
	if err := shedrun.WriteSeed(l, shedrun.SelfRunID, shedrun.Seed{Recipe: shedrun.RecipeArras, Driver: shedrun.DriverGo}); err != nil {
		t.Fatalf("write the run's seed: %v", err)
	}
	status := shedengine.Status{CurrentProducer: loomshed.NameDependencyAwait, State: shedengine.StateRunning}
	if err := state.WriteJSON(shedrun.StatusFile(l, shedrun.SelfRunID), shedrun.StatusLock(l, shedrun.SelfRunID), status); err != nil {
		t.Fatalf("write the run's status file: %v", err)
	}
	record := "# Record\n\n## Goal\n\nG.\n\n## Scope\n\nS.\n\n## Decisions\n\n### First\n\nDecision: a.\n\n" +
		"## Constraints\n\nC.\n\n## Auto-mode assumptions\n\nA.\n\n## Open risks\n\nR.\n\n## Acceptance criteria\n\nK.\n"
	plankit.WriteTree(t, filepath.Dir(loomengine.DiscussionDecisionRecord(l)), map[string]string{
		filepath.Base(loomengine.DiscussionDecisionRecord(l)): record,
		filepath.Base(loomengine.DiscussionSupportLog(l)):     "# Support log\n",
	})
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, []string{loomengine.DiscussionDirRel()}, "test: the discussion", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit the discussion: %v", err)
	}
	writePlan := func(approved bool) {
		plankit.Write(t, planparser.PlanDir(l.AnchorPath()), plankit.Plan{Approved: approved, Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
			Number: 1, Slug: "only", ImpactSummary: "impact", Groups: []plankit.Group{{Label: "Prosa", Targets: []string{"README.md"}}},
		}}})
	}
	err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordPath(l), loomengine.PlanAheadRecordLockPath(l), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
		return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictAhead, Realigned: true, RealignedTitles: []string{"Follow the client", "Keep the cache"}}, nil
	})
	if err != nil {
		t.Fatalf("write the plan-ahead record: %v", err)
	}
	entries := []loomshed.RealignEntry{
		{Title: "Follow the client", Decision: "Card 1 calls the landed client.", Rationale: "It was renamed."},
		{Title: "Keep the cache", Decision: "Keep it per run.", Rationale: "A shared cache races."},
	}

	t.Run("APlanThatIsNotApprovedReturnsTheRefusalAndCommitsNothing", func(t *testing.T) {
		writePlan(false)
		before := a.recordsHead()

		refusal, err := recordAheadAlignEntries(l, entries)

		if err != nil || !strings.HasPrefix(refusal, "loom: decision add: ") || !strings.Contains(refusal, "no approved plan to amend") {
			t.Errorf("recordAheadAlignEntries() = %q, %v; want the verb's refusal text", refusal, err)
		}
		if after := a.recordsHead(); after != before {
			t.Errorf("records head = %s; want it still at %s", after, before)
		}
	})

	t.Run("AnApprovedPlanCommitsTheEntriesWithTheRealignedMark", func(t *testing.T) {
		writePlan(true)

		refusal, err := recordAheadAlignEntries(l, entries)

		if refusal != "" || err != nil {
			t.Fatalf("recordAheadAlignEntries() = %q, %v; want the entries committed", refusal, err)
		}
		changed := gitkit.Git(t, fabricengine.RecordsWorktree(l), "show", "--name-only", "--format=", "HEAD")
		for _, rel := range []string{loomengine.DiscussionDecisionRecordRel(), loomengine.LoomAmendmentRecordRel(), loomengine.PlanAheadRecordRel()} {
			if !strings.Contains(changed, filepath.ToSlash(rel)) {
				t.Errorf("records HEAD changed %q; want it to hold %s", changed, rel)
			}
		}
		for rel, wants := range map[string][]string{
			loomengine.DiscussionDecisionRecordRel(): {"### Added after Discussion (ahead-align, ", "): Follow the client", "): Keep the cache"},
			loomengine.LoomAmendmentRecordRel():      {"Follow the client", "Keep the cache"},
		} {
			data, found, err := fabricengine.CommittedAnchoredFile(l, rel)
			for _, want := range wants {
				if err != nil || !found || !strings.Contains(string(data), want) {
					t.Errorf("committed %s = %q, %v, %v; want it to hold %q", rel, data, found, err, want)
				}
			}
		}
		if committed := a.committedRecord(); !committed.Realigned {
			t.Errorf("committed plan-ahead record = %+v; want the realigned mark", committed)
		}
	})
}

// readsAheadCheckStep asserts the behaviors of the real Ahead-Check closures over h, which holds the pair dependency.
// A done dependency has landed, and one past its plan's approval counts as planned;
// back at Plan-Write, or while it carries ahead_of itself, it no longer does.
// An entry with no recipe field is judged by the board's default recipe.
// A dependency's snapshot holds the decision record and the plan its records branch committed,
// and a slug with no records branch is unreadable.
// The mark lands on the run's own board entry in one commit.
// Setting it again commits nothing and pushes a commit the board holds ahead of origin.
// Clearing the mark of a run with no board entry is no error.
// The substeps share the hub's board in order.
func readsAheadCheckStep(t *testing.T, h *hubforge.Hub) {
	const caller = hubforge.TemplatePairSlug
	const dependency = "dependency"

	board := readsBoard(t, h)
	const landed = "landed"
	// bare names no recipe, so it runs the board's default, darn, whose Finalize follows no plan approval.
	const bare = "bare"
	for _, entry := range []struct {
		slug, status, recipe string
		depends              []string
	}{
		{landed, "running · Finalize", shedrun.RecipeTapestry, nil},
		{dependency, "running · Weave", shedrun.RecipeTapestry, nil},
		{bare, "running · Finalize", "", nil},
		{caller, "running · Ahead-Check", shedrun.RecipeTapestry, []string{dependency, landed, bare}},
	} {
		// An earlier step of the shared hub may have left the entry held by a run, which takes no scope edits.
		if task, found, err := board.GetTask(entry.slug); err != nil {
			t.Fatalf("read board task %q: %v", entry.slug, err)
		} else if found && task.Status != nil {
			if err := board.SetStatus(entry.slug, nil); err != nil {
				t.Fatalf("clear the status of %q: %v", entry.slug, err)
			}
		}
		payload := map[string]any{"slug": entry.slug, "title": "Title of " + entry.slug, "kind": "task", "labels": []string{"bug"}}
		if entry.recipe != "" {
			payload["recipe"] = entry.recipe
		}
		if entry.depends != nil {
			payload["depends_on"] = entry.depends
		}
		if _, err := board.UpsertTask(payload); err != nil {
			t.Fatalf("seed board task %q: %v", entry.slug, err)
		}
		if err := board.SetRunStatus(entry.slug, entry.status); err != nil {
			t.Fatalf("set run status of %q: %v", entry.slug, err)
		}
	}
	done := "done"
	if err := board.SetStatus(landed, &done); err != nil {
		t.Fatalf("land %q: %v", landed, err)
	}

	dependencyLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(dependency))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(dependency) error = %v", err)
	}
	recordPath := loomengine.DiscussionDecisionRecord(dependencyLocation)
	if err := os.MkdirAll(filepath.Dir(recordPath), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(recordPath, []byte("# The dependency's record\n"), 0o644); err != nil {
		t.Fatalf("write the dependency's record: %v", err)
	}
	plankit.Write(t, planparser.PlanDir(dependencyLocation.AnchorPath()), plankit.Plan{Approved: true, Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
		Number: 1, Slug: "only", ImpactSummary: "impact", Groups: []plankit.Group{{Label: "Prosa", Targets: []string{"README.md"}}},
	}}})
	rels := []string{loomengine.DiscussionDirRel(), planparser.PlanDirRel()}
	if _, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), dependencyLocation, rels, "dependency: record and plan", fabricengine.EnvSyncOptions()); err != nil {
		t.Fatalf("commit the dependency's record and plan: %v", err)
	}

	callerLocation, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(caller))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(caller) error = %v", err)
	}
	deps := aheadCheckDeps(callerLocation)

	t.Run("TheBoardGivesALandedDependencyAndAPlannedOneWhichPlanWriteUnplans", func(t *testing.T) {
		got, err := deps.Dependencies()
		want := []loomshed.AheadDependency{{Slug: dependency, Planned: true}, {Slug: landed, Landed: true}, {Slug: bare}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("Dependencies() = %+v, %v; want %+v", got, err, want)
		}
		if err := board.SetAheadOf(dependency, []string{landed}); err != nil {
			t.Fatalf("mark the dependency as planning ahead: %v", err)
		}
		got, err = deps.Dependencies()
		if err != nil || len(got) != 3 || got[0].Planned {
			t.Errorf("Dependencies() with the dependency ahead = %+v, %v; want the dependency not planned", got, err)
		}
		// Cleared here, so the Plan-Write read below is judged by the status alone.
		if err := board.SetAheadOf(dependency, nil); err != nil {
			t.Fatalf("clear the dependency's mark: %v", err)
		}
		if err := board.SetRunStatus(dependency, "running · Plan-Write"); err != nil {
			t.Fatalf("send the dependency back to Plan-Write: %v", err)
		}
		t.Cleanup(func() {
			if err := board.SetRunStatus(dependency, "running · Weave"); err != nil {
				t.Errorf("restore the dependency's status: %v", err)
			}
		})
		got, err = deps.Dependencies()
		if err != nil || len(got) != 3 || got[0].Planned {
			t.Errorf("Dependencies() at Plan-Write = %+v, %v; want the dependency no longer planned", got, err)
		}
	})

	t.Run("ASnapshotHoldsTheCommittedRecordAndPlanAndASlugWithNoRecordsBranchIsUnreadable", func(t *testing.T) {
		snapshot, err := deps.Snapshot(dependency)
		if err != nil {
			t.Fatalf("Snapshot() error = %v", err)
		}
		if string(snapshot.Record) != "# The dependency's record\n" || snapshot.Tip == "" {
			t.Errorf("Snapshot() = record %q at %q; want the committed record at a tip", snapshot.Record, snapshot.Tip)
		}
		if names := slices.Sorted(maps.Keys(snapshot.Plan)); !reflect.DeepEqual(names, []string{"00-overview.md", "01-only.md"}) {
			t.Errorf("Snapshot() plan files = %v; want the overview and the one card", names)
		}

		if _, err := deps.Snapshot("no-such-pair"); !errors.Is(err, loomshed.ErrAheadSnapshotUnreadable) {
			t.Errorf("Snapshot(no-such-pair) error = %v; want one wrapping loomshed.ErrAheadSnapshotUnreadable", err)
		}
	})

	t.Run("TheMarkLandsOnTheRunsOwnEntry", func(t *testing.T) {
		if err := deps.SetAheadOf([]string{dependency}); err != nil {
			t.Fatalf("SetAheadOf() error = %v", err)
		}
		task, found, err := board.GetTask(caller)
		if err != nil || !found || !reflect.DeepEqual(task.AheadOf, []string{dependency}) {
			t.Errorf("caller entry ahead_of = %v, %v, %v; want [%s]", task.AheadOf, found, err, dependency)
		}
		subject := strings.TrimSpace(gitkit.Git(t, h.BoardDir(), "log", "-1", "--format=%s"))
		if want := "board: ahead_of of " + caller; subject != want {
			t.Errorf("board HEAD subject = %q; want %q", subject, want)
		}
		// The empty commit stands for one whose push a held board lock deferred.
		gitkit.Git(t, h.BoardDir(), "commit", "--allow-empty", "-m", "test: a standing commit")
		head := gitkit.RevParse(t, h.BoardDir(), "HEAD")
		if err := deps.SetAheadOf([]string{dependency}); err != nil {
			t.Fatalf("SetAheadOf(same list) error = %v", err)
		}
		if after := gitkit.RevParse(t, h.BoardDir(), "HEAD"); after != head {
			t.Errorf("board HEAD = %s after an unchanged mark; want it still at %s", after, head)
		}
		if unpushed, err := gitrepo.New(h.BoardDir()).HasUnpushed(); err != nil || unpushed {
			t.Errorf("HasUnpushed() = %v, %v after an unchanged mark; want the standing commit pushed", unpushed, err)
		}
		noEntry := aheadOfSetter(&lymcwd.Location{HubPath: h.Path, WorktreeName: "no-such-entry"})
		if err := noEntry(nil); err != nil {
			t.Errorf("clearing the mark of a run with no board entry = %v; want nil", err)
		}
	})
}
