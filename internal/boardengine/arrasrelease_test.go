// arrasrelease_test.go pins the board's refusal to release an arras task that holds no stored decision record.

package boardengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestArrasRelease asserts that releasing an arras task with no stored decision record is refused and leaves it draft.
// The recipe may be the task's own or the board's default, and the refusal names the motif run as the way forward.
// An arras task whose record is stored, and a task of another recipe, are released.
func TestArrasRelease(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name          string
		recipe        string
		defaultRecipe string
		stored        bool
		wantRefused   bool
	}{
		{"ArrasTaskWithNoStoredRecordIsRefused", shedrun.RecipeArras, shedrun.RecipeDarn, false, true},
		{"TaskUnderAnArrasDefaultIsRefused", "", shedrun.RecipeArras, false, true},
		{"ArrasTaskWithAStoredRecordIsReleased", shedrun.RecipeArras, shedrun.RecipeDarn, true, false},
		{"DarnTaskIsReleased", shedrun.RecipeDarn, shedrun.RecipeDarn, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			types := append([]boardengine.Label{{Name: boardengine.SketchType}}, testTypes...)
			b := boardengine.New(boardengine.Config{
				Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", DefaultRecipe: tt.defaultRecipe,
				Types: types, Labels: []boardengine.Label{{Name: "board"}}, SkipGit: true,
			})
			fields := map[string]any{"slug": "work", "title": "Work", "kind": boardengine.KindTask, "labels": bugLabels}
			if tt.recipe != "" {
				fields["recipe"] = tt.recipe
			}
			mustUpsertEntry(t, b, fields)
			if tt.stored {
				if err := b.StoreDecisionRecord("work", []byte("record\n")); err != nil {
					t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
				}
			}

			err := b.SetStatus("work", nil)

			released := mustGetEntry(t, b, "work").Status == nil
			if !tt.wantRefused {
				if err != nil || !released {
					t.Errorf("SetStatus(work, nil) = %v, released %v; want nil, released", err, released)
				}
				return
			}
			if err == nil || released {
				t.Fatalf("SetStatus(work, nil) = %v, released %v; want a refusal, still draft", err, released)
			}
			for _, want := range []string{
				`task "work" runs the arras recipe`, "arras runs only after a motif run",
				`lym board upsert '{"slug":"work","recipe":"motif"}'`, `lym board set-status '{"slug":"work","status":null}'`,
			} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("SetStatus(work, nil) error = %q; want it to name %q", err, want)
				}
			}
		})
	}
}
