// progress_test.go runs shedengine.Routing.ProgressAt over loom's real recipe.
// It checks that every row maps to a step and that a review segment's three rows share one step.
// It also checks that Friction-Reflect is the last step and that a Burler current producer reports its segment's step.

package loomrecipe

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRouting_ProgressAt asserts, over loom's real recipe, the progress that ProgressAt reports.
// Every row maps to a step; each review segment's three rows share one step.
// A Burler row reports its segment's step name.
// Friction-Reflect is the last main-line step.
// The rows after Webster follow the recipe's tail order and reroute edges.
//
//testtiming:keep pins the exact reroute table of the tapestry tail, which the covering tests do not assert
func TestRouting_ProgressAt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	routing, err := Routing(shedrun.RecipeTapestry, map[string]int{"Discussion-Review": 5, "Plan-Review": 5, "Code-Review": 5})
	if err != nil {
		t.Fatalf("Routing() = _, %v; want nil", err)
	}

	t.Run("every row maps to a step", func(t *testing.T) {
		t.Parallel()
		if len(routing.Producers) == 0 {
			t.Fatal("Routing().Producers is empty")
		}
		for _, def := range routing.Producers {
			if p := routing.ProgressAt(def.Name); p.Step < 1 || p.Step > p.Steps {
				t.Errorf("ProgressAt(%q).Step = %d of %d; want a mapped step", def.Name, p.Step, p.Steps)
			}
		}
	})

	t.Run("review segments share a step", func(t *testing.T) {
		t.Parallel()
		for _, seg := range []struct{ bouncer, review, fix, name string }{
			{"Discussion-Bouncer", "Discussion-Burler-Review", "Discussion-Burler-Fix", "Discussion-Review"},
			{"Plan-Bouncer", "Plan-Burler-Review", "Plan-Burler-Fix", "Plan-Review"},
			{"Code-Bouncer", "Code-Burler-Review", "Code-Burler-Fix", "Code-Review"},
		} {
			a := routing.ProgressAt(seg.bouncer)
			for _, row := range []string{seg.review, seg.fix} {
				b := routing.ProgressAt(row)
				if a.Step != b.Step || a.Step == 0 {
					t.Errorf("%s step = %d, %s step = %d; want the same nonzero step", seg.bouncer, a.Step, row, b.Step)
				}
				if b.Name != seg.name {
					t.Errorf("ProgressAt(%q).Name = %q; want %q", row, b.Name, seg.name)
				}
			}
		}
	})

	t.Run("the tail after Webster runs Parent-Align, Drift-Verify, the Code-Review perch, Drift-Recheck, Describe, PR-Review and Finalize", func(t *testing.T) {
		t.Parallel()
		rows := map[string]struct{ done, stuck, reroute string }{}
		for _, def := range routing.Producers {
			rows[def.Name] = struct{ done, stuck, reroute string }{def.OnDone, def.OnStuck, def.OnReroute}
		}
		for _, want := range []struct{ row, done, stuck, reroute string }{
			{loomshed.NameWebster, loomshed.NameParentAlign, "", loomshed.NamePlanBurlerReview},
			{loomshed.NameParentAlign, loomshed.NameDriftVerify, "", ""},
			{loomshed.NameDriftVerify, loomshed.NameCodeBouncer, "", ""},
			{loomshed.NameCodeBouncer, loomshed.NameDriftRecheck, loomshed.NameCodeBurlerReview, ""},
			{loomshed.NameDriftRecheck, loomshed.NameDescribe, "", ""},
			{loomshed.NameDescribe, loomshed.NamePRReview, "", ""},
			{loomshed.NamePRReview, loomshed.NameFinalize, "", ""},
			{loomshed.NameFinalize, loomshed.NameFrictionReflect, "", ""},
		} {
			got, ok := rows[want.row]
			if !ok {
				t.Errorf("Routing() has no row %q", want.row)
				continue
			}
			if got.done != want.done || got.stuck != want.stuck || got.reroute != want.reroute {
				t.Errorf("%s OnDone/OnStuck/OnReroute = %q/%q/%q; want %q/%q/%q", want.row, got.done, got.stuck, got.reroute, want.done, want.stuck, want.reroute)
			}
		}
	})

	t.Run("Drift-Await hands to Drift-Expect, which hands to Webster", func(t *testing.T) {
		t.Parallel()
		onDone := map[string]string{}
		for _, def := range routing.Producers {
			onDone[def.Name] = def.OnDone
		}
		for _, want := range []struct{ row, done string }{
			{loomshed.NameDriftAwait, loomshed.NameDriftExpect},
			{loomshed.NameDriftExpect, loomshed.NameWebster},
		} {
			if got := onDone[want.row]; got != want.done {
				t.Errorf("%s OnDone = %q; want %q", want.row, got, want.done)
			}
		}
	})

	t.Run("Motif, Discussion-Write, Discussion-Review, Jacquard, Preflight, Ahead-Check and Ahead-Await come before Drift-Baseline", func(t *testing.T) {
		t.Parallel()
		for _, want := range []struct {
			row  string
			step int
			name string
		}{
			{loomshed.NameMotif, 1, loomshed.NameMotif},
			{loomshed.NameDiscussionWrite, 2, loomshed.NameDiscussionWrite},
			{loomshed.NameDiscussionBouncer, 3, "Discussion-Review"},
			{loomshed.NameDiscussionBurlerFix, 3, "Discussion-Review"},
			// The step a pass-over of Motif moves to.
			{loomshed.NameJacquard, 4, loomshed.NameJacquard},
			{loomshed.NamePreflight, 5, loomshed.NamePreflight},
			{loomshed.NameAheadCheck, 7, loomshed.NameAheadCheck},
			{loomshed.NameAheadAwait, 8, loomshed.NameAheadAwait},
			{loomshed.NameDriftBaseline, 9, loomshed.NameDriftBaseline},
		} {
			if got := routing.ProgressAt(want.row); got.Step != want.step || got.Name != want.name {
				t.Errorf("ProgressAt(%q) = step %d %q; want step %d %q", want.row, got.Step, got.Name, want.step, want.name)
			}
		}
	})

	t.Run("Friction-Reflect is last", func(t *testing.T) {
		t.Parallel()
		p := routing.ProgressAt("Friction-Reflect")
		if p.Step != p.Steps || len(p.Remaining) != 0 {
			t.Errorf("ProgressAt(Friction-Reflect) = step %d of %d, remaining %v; want the last step", p.Step, p.Steps, p.Remaining)
		}
	})
}
