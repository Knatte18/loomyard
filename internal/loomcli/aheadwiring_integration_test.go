// aheadwiring_integration_test.go drives the real Ahead-Check deps over a hub forged by hubforge:
// the dependencies the board gives, a dependency's snapshot read from its records branch and the board's plan-ahead mark.
// This package's own testmain_test.go arms the hermetic git test environment for the whole binary,
// so this file adds no TestMain.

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

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAheadCheckDeps_OverRealHub asserts the behaviors of the real Ahead-Check closures.
// A done dependency has landed, and one past its plan's approval counts as planned;
// back at Plan-Write, or while it carries ahead_of itself, it no longer does.
// An entry with no recipe field is judged by the board's default recipe.
// A dependency's snapshot holds the decision record and the plan its records branch committed,
// and a slug with no records branch is unreadable.
// The mark lands on the run's own board entry in one commit, and setting it again commits nothing.
// Clearing the mark of a run with no board entry is no error.
// The subtests share the one hub's board in order, so they are not parallel.
func TestAheadCheckDeps_OverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, pairHubShape)
	const caller = hubforge.TemplatePairSlug
	const dependency = "dependency"
	hubforge.AddPair(t, h, dependency)

	boardConfig, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	boardConfig.Path = h.BoardDir()
	board := boardengine.New(boardConfig)
	const landed = "landed"
	// bare names no recipe, so it runs the board's default, darn, whose Finalize follows no plan approval.
	const bare = "bare"
	for _, entry := range []struct {
		slug, status, recipe string
		depends              []string
	}{
		{landed, "running · Finalize", shedrun.RecipeTapestry, nil},
		{dependency, "running · Webster", shedrun.RecipeTapestry, nil},
		{bare, "running · Finalize", "", nil},
		{caller, "running · Ahead-Check", shedrun.RecipeTapestry, []string{dependency, landed, bare}},
	} {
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

	t.Run("the board gives a landed dependency and a planned one, which Plan-Write unplans", func(t *testing.T) {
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
			if err := board.SetRunStatus(dependency, "running · Webster"); err != nil {
				t.Errorf("restore the dependency's status: %v", err)
			}
		})
		got, err = deps.Dependencies()
		if err != nil || len(got) != 3 || got[0].Planned {
			t.Errorf("Dependencies() at Plan-Write = %+v, %v; want the dependency no longer planned", got, err)
		}
	})

	t.Run("a snapshot holds the committed record and plan, and a slug with no records branch is unreadable", func(t *testing.T) {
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

	t.Run("the mark lands on the run's own entry", func(t *testing.T) {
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
		head := gitkit.RevParse(t, h.BoardDir(), "HEAD")
		if err := deps.SetAheadOf([]string{dependency}); err != nil {
			t.Fatalf("SetAheadOf(same list) error = %v", err)
		}
		if after := gitkit.RevParse(t, h.BoardDir(), "HEAD"); after != head {
			t.Errorf("board HEAD = %s after an unchanged mark; want it still at %s", after, head)
		}
		noEntry := aheadOfSetter(&lymcwd.Location{HubPath: h.Path, WorktreeName: "no-such-entry"})
		if err := noEntry(nil); err != nil {
			t.Errorf("clearing the mark of a run with no board entry = %v; want nil", err)
		}
	})
}
