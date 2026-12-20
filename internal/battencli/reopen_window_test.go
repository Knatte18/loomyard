// reopen_window_test.go asserts that a root-driven beam's own run opens no window, at the Open-Window row or at a resume.

package battencli

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestWire_OpensNoWindowForARootDrivenBeam pins the Open-Window row's gate and a resume's reopening over a wired run.
// The run's worktree is absent, so a run that reads the switch from its own layers is refused naming the slug.
// A root-driven beam's run is off before that read, so its gate does not hold and its resume runs no command.
func TestWire_OpensNoWindowForARootDrivenBeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	recipe, err := shedbuild.Parse(recipes.BattenRecipe)
	if err != nil {
		t.Fatalf("shedbuild.Parse(BattenRecipe) = %v; want nil", err)
	}
	index := slices.IndexFunc(recipe.Producers, func(row shedbuild.Row) bool { return row.Name == battenrecipe.NameOpenWindow })
	if index < 0 {
		t.Fatalf("the batten recipe holds no %s row", battenrecipe.NameOpenWindow)
	}

	tests := []struct {
		name            string
		entry           string
		wantReadsLayers bool
	}{
		{"RootDrivenBeam", `{"id":1,"slug":"a-slug","title":"A","kind":"project","labels":["bug"],"beam":true,"root_driven":true}`, false},
		{"SelfDrivenBeam", `{"id":1,"slug":"a-slug","title":"A","kind":"project","labels":["bug"],"beam":true}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c, location := wiredPrime(t)
			boardkit.WriteBoard(t, fabriclayout.BoardDir(location.HubPath), tt.entry)
			c.clientAttached = func() (bool, error) { return false, nil }
			commands := 0
			c.env.Command.Run = func(context.Context, string, string, string, time.Duration) (shedadapters.CommandResult, error) {
				commands++
				return shedadapters.CommandResult{}, nil
			}
			checkErr := func(call string, err error) {
				t.Helper()
				if tt.wantReadsLayers {
					if err == nil || !strings.Contains(err.Error(), "a-slug") {
						t.Errorf("%s error = %v; want the absent-worktree refusal naming the slug", call, err)
					}
				} else if err != nil {
					t.Errorf("%s error = %v; want nil", call, err)
				}
			}

			gate, err := shedbuild.RowEntryGate(recipe.Producers[index], c.env)
			if err != nil {
				t.Fatalf("RowEntryGate(%s) = %v; want nil", battenrecipe.NameOpenWindow, err)
			}
			holds, _, err := gate()
			checkErr("Open-Window gate", err)
			if holds {
				t.Error("Open-Window gate holds; want it not to hold")
			}

			checkErr("reopenWindow()", c.reopenWindow(context.Background(), shedengine.Status{
				CurrentProducer: battenrecipe.NameRunShed,
				State:           shedengine.StateRunning,
				History:         []shedengine.HistoryEntry{{Producer: battenrecipe.NameOpenWindow, Outcome: shedengine.Done}},
			}))
			if commands != 0 {
				t.Errorf("reopenWindow() ran %d commands; want 0", commands)
			}
		})
	}
}
