// firstsession_test.go covers the first agent session a fresh run of each kind of recipe launches.

package loomrecipe_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeConfigFile writes content to the config file at path, creating its directory.
func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

// TestFirstSessionOf pins the row and model setting of a fresh run's first session, as the entry and settings route it.
// A run reaching a session no setting names, as the hardener's review or a beam's, finds none.
func TestFirstSessionOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		recipe    string
		discussed bool
		dependent bool
		drift     bool
		want      loomrecipe.FirstSession
		wantFound bool
	}{
		{"DarnWritesFirst", shedrun.RecipeDarn, false, false, false, loomrecipe.FirstSession{Row: "Darn-Write", ModelKey: shuttleengine.ModelKey{Module: "darn", Key: "writer"}}, true},
		{"DarnWithDriftSealsTheExpectationFirst", shedrun.RecipeDarn, false, false, true, loomrecipe.FirstSession{Row: "Drift-Expect", ModelKey: shuttleengine.ModelKey{Module: "drift", Key: "expect_model"}}, true},
		{"UndiscussedTapestryDiscussesFirst", shedrun.RecipeTapestry, false, false, false, loomrecipe.FirstSession{Row: "Discussion-Write", ModelKey: shuttleengine.ModelKey{Module: "motif", Key: "discussion.model"}}, true},
		{"DiscussedTapestryPlansFirst", shedrun.RecipeTapestry, true, false, false, loomrecipe.FirstSession{Row: "Plan-Write", ModelKey: shuttleengine.ModelKey{Module: "jacquard", Key: "plan.model"}}, true},
		{"DependentJacquardMayCheckAheadFirst", shedrun.RecipeJacquard, true, true, false, loomrecipe.FirstSession{}, false},
		{"RaddleWritesFirst", shedrun.RecipeRaddle, false, false, false, loomrecipe.FirstSession{Row: "Raddle-Write", ModelKey: shuttleengine.ModelKey{Module: "loom", Key: "raddle.model"}}, true},
		{"HardenerReviewsFirst", shedrun.RecipeHardener, false, false, false, loomrecipe.FirstSession{}, false},
		{"BeamLaunchesNoWriter", shedrun.RecipePawl, false, false, false, loomrecipe.FirstSession{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			dirs := configengine.Dirs{Anchor: anchor}
			// A setting is read only where its module's config file exists.
			for _, module := range configreg.Modules() {
				if file, applies := configengine.LayerFile(dirs, module.Spec(), configengine.LayerWorktree); applies {
					writeConfigFile(t, file, module.Template())
				}
			}
			if tt.drift {
				writeConfigFile(t, configengine.LocalFile(anchor, "drift"), "enabled: true\n")
			}
			setting := configreg.SettingLookup(dirs)

			got, found, err := loomrecipe.FirstSessionOf(tt.recipe, tt.discussed, tt.dependent, setting)
			if err != nil {
				t.Fatalf("FirstSessionOf(%q, %v) error: %v", tt.recipe, tt.discussed, err)
			}
			if got != tt.want || found != tt.wantFound {
				t.Errorf("FirstSessionOf(%q, %v) = %+v, %v; want %+v, %v", tt.recipe, tt.discussed, got, found, tt.want, tt.wantFound)
			}
		})
	}
}
