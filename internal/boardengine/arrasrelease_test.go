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
// The recipe may be the task's own or the board's default.
// The refusal names the motif run as the way forward.
// For a bug task that carries no motif reason, it names the darn recipe and a motif run with a reason.
// Following the named motif upsert lets the task release.
// An arras task whose record is stored, and a task of another recipe, are released.
func TestArrasRelease(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		darnRoute       = `lym board upsert '{"slug":"work","recipe":"darn"}'`
		motifRoute      = `lym board upsert '{"slug":"work","recipe":"motif"}'`
		motifReasonCall = `lym board upsert '{"slug":"work","recipe":"motif","motif_reason":"<reason>"}'`
	)
	motifWithReason := map[string]any{"slug": "work", "recipe": shedrun.RecipeMotif, boardengine.MotifReasonKey: "needs a Discussion"}
	tests := []struct {
		name          string
		recipe        string
		defaultRecipe string
		motifReason   string
		stored        bool
		wantRefused   bool
		wantRoutes    []string
		followRoute   map[string]any
	}{
		{
			"ArrasBugTaskWithNoStoredRecordIsRefused", shedrun.RecipeArras, shedrun.RecipeDarn, "", false, true,
			[]string{darnRoute, motifReasonCall}, motifWithReason,
		},
		{
			"BugTaskUnderAnArrasDefaultIsRefused", "", shedrun.RecipeArras, "", false, true,
			[]string{darnRoute, motifReasonCall}, motifWithReason,
		},
		{
			"ArrasBugTaskWithAMotifReasonIsRefused", shedrun.RecipeArras, shedrun.RecipeDarn, "needs a Discussion", false, true,
			[]string{motifRoute}, map[string]any{"slug": "work", "recipe": shedrun.RecipeMotif},
		},
		{"ArrasTaskWithAStoredRecordIsReleased", shedrun.RecipeArras, shedrun.RecipeDarn, "", true, false, nil, nil},
		{"DarnTaskIsReleased", shedrun.RecipeDarn, shedrun.RecipeDarn, "", false, false, nil, nil},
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
			if tt.motifReason != "" {
				fields[boardengine.MotifReasonKey] = tt.motifReason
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
			wantNamed := append([]string{
				`task "work" runs the arras recipe`, "arras runs only after a motif run",
				`lym board set-status '{"slug":"work","status":null}'`,
			}, tt.wantRoutes...)
			for _, want := range wantNamed {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("SetStatus(work, nil) error = %q; want it to name %q", err, want)
				}
			}
			if _, err := b.UpsertTask(tt.followRoute); err != nil {
				t.Fatalf("UpsertTask(%v) error = %v; want the named motif route accepted", tt.followRoute, err)
			}
			if err := b.SetStatus("work", nil); err != nil {
				t.Errorf("SetStatus(work, nil) after the motif route = %v; want nil", err)
			}
		})
	}
}
