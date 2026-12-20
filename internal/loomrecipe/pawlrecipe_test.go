// pawlrecipe_test.go pins the pawl recipe's rows against boardengine's holds:
// the entry hold against boardengine.RunHolds and the body lock against boardengine.ProjectRecordHeld.

package loomrecipe

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// wantPawlRow is one row of the pawl recipe: its name, its engine's producer type and the row its Done routes to.
type wantPawlRow struct {
	name         string
	producerType reflect.Type
	onDone       string
}

// TestPawlRecipe_HoldLiftsOnlyBeforeFinalize pins boardengine.RunHolds against the recipe's rows.
// boardengine imports no recipe package.
// A beam project's run holds nothing of its entry at batten's claim row and at every pawl row before Finalize.
// It holds it at Finalize and every row after it.
func TestPawlRecipe_HoldLiftsOnlyBeforeFinalize(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	names, err := RowNames(shedrun.RecipePawl)
	if err != nil {
		t.Fatalf("RowNames(pawl) error = %v; want nil", err)
	}

	held := func(producer string) bool {
		status := boardengine.RunStatus("running", producer)
		return boardengine.RunHolds(boardengine.Task{Slug: "beam", Kind: boardengine.KindProject, Beam: true, Status: &status})
	}

	if held(battenrecipe.NameWorktreeCreate) {
		t.Errorf("RunHolds at %s = true; want false, the claim row holds nothing", battenrecipe.NameWorktreeCreate)
	}
	reachedFinalize := false
	for _, name := range names {
		if name == loomshed.NameFinalize {
			reachedFinalize = true
		}
		if got := held(name); got != reachedFinalize {
			t.Errorf("RunHolds at %s = %v; want %v", name, got, reachedFinalize)
		}
	}
	if !reachedFinalize {
		t.Fatalf("the pawl recipe's rows %v name no %s row", names, loomshed.NameFinalize)
	}
}

// TestPawlRecipe_BodyLocksFromRecordWrite pins boardengine's body lock of a beam project against the recipe's rows.
// boardengine imports no recipe package.
// The project's body takes an edit at batten's claim row and at Preflight.
// Record-Write writes the project record from the body.
// From Record-Write on the body takes no edit from a run's session.
// Before Finalize it takes only a wording correction from the operator or an orch.
func TestPawlRecipe_BodyLocksFromRecordWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	names, err := RowNames(shedrun.RecipePawl)
	if err != nil {
		t.Fatalf("RowNames(pawl) error = %v; want nil", err)
	}

	locked := func(producer string) bool {
		status := boardengine.RunStatus("running", producer)
		return boardengine.ProjectRecordHeld(boardengine.Task{Slug: "beam", Kind: boardengine.KindProject, Beam: true, Status: &status})
	}

	if locked(battenrecipe.NameWorktreeCreate) {
		t.Errorf("ProjectRecordHeld at %s = true; want false, the claim row precedes the record", battenrecipe.NameWorktreeCreate)
	}
	reachedRecordWrite := false
	for _, name := range names {
		if name == loomshed.NameRecordWrite {
			reachedRecordWrite = true
		}
		if got := locked(name); got != reachedRecordWrite {
			t.Errorf("ProjectRecordHeld at %s = %v; want %v", name, got, reachedRecordWrite)
		}
	}
	if !reachedRecordWrite {
		t.Fatalf("the pawl recipe's rows %v name no %s row", names, loomshed.NameRecordWrite)
	}
}
