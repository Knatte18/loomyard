// seedinput_test.go covers the parent branch a run's bootstrap seeds against, read from the origin record and --parent.

package loomcli

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestResolveParentBranch pins the parent a bootstrap seeds against and whether the origin record needs writing.
// A landing run's parent comes from the record alone and may not be the task's own branch.
func TestResolveParentBranch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	recorded := func(parent string) fabriclayout.Origin { return fabriclayout.Origin{ParentBranch: parent} }
	tests := []struct {
		name     string
		recorded fabriclayout.Origin
		found    bool
		// parentFlag is the --parent flag, empty when unset.
		parentFlag string
		// taskBranch, when set, resolves a landing run's parent instead.
		taskBranch string
		wantParent string
		wantWrite  bool
		// wantErr lists the substrings of a refusal, nil when the call succeeds.
		wantErr []string
	}{
		{"RecordPresent_NonEmpty_NoFlag", recorded("main"), true, "", "", "main", false, nil},
		{"RecordPresent_MatchesFlag", recorded("main"), true, "main", "", "main", false, nil},
		{"RecordPresent_DisagreesWithFlag", recorded("main"), true, "develop", "", "", false, []string{"main", "develop"}},
		{"NoRecord_WithFlag", fabriclayout.Origin{}, false, "main", "", "main", true, nil},
		{"NoRecord_NoFlag", fabriclayout.Origin{}, false, "", "", "", false, []string{"--parent"}},
		{"RecordPresentButEmpty_WithFlag", recorded(""), true, "main", "", "main", true, nil},
		{"RecordPresentButEmpty_NoFlag", recorded(""), true, "", "", "", false, []string{"--parent"}},
		{"Landing_Unrecorded", fabriclayout.Origin{}, false, "", "task/foo", "", false, []string{"--parent"}},
		{"Landing_RecordedParentEqualsTaskBranch", recorded("task/foo"), true, "", "task/foo", "", false, []string{"task/foo", "own branch"}},
		{"Landing_OrdinaryRecordedParent", recorded("main"), true, "", "task/foo", "main", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var parent string
			var write bool
			var err error
			if tt.taskBranch != "" {
				parent, err = resolveLandingParent(tt.recorded, tt.found, tt.taskBranch)
			} else {
				parent, write, err = resolveParentBranch(tt.recorded, tt.found, tt.parentFlag)
			}
			if tt.wantErr != nil {
				if err == nil {
					t.Fatalf("resolve(%+v, %v, %q, %q) = nil error; want error", tt.recorded, tt.found, tt.parentFlag, tt.taskBranch)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("resolve(%+v, %v, %q, %q) error = %q; want it to contain %q", tt.recorded, tt.found, tt.parentFlag, tt.taskBranch, err, want)
					}
				}
				return
			}
			if err != nil || parent != tt.wantParent || write != tt.wantWrite {
				t.Errorf("resolve(%+v, %v, %q, %q) = %q, write %v, %v; want %q, write %v, nil",
					tt.recorded, tt.found, tt.parentFlag, tt.taskBranch, parent, write, err, tt.wantParent, tt.wantWrite)
			}
		})
	}
}
