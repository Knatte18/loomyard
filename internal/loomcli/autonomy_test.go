// autonomy_test.go — tier 0 tests for the setting lookup that answers the keys a run's autonomy forces.

package loomcli

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAutonomySettingLookup pins what the wrapper answers for a forced key, an unforced key and a failed lookup.
// It pins each answer at every level.
// The stub lookup answers loom.raddle.auto_approve false, as a profile's raddle block leaves it.
// It also pins that the level is read on each forced key's call.
func TestAutonomySettingLookup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	errStub := errors.New("stub lookup failed")
	stub := func(module, key string) (any, error) {
		switch module + "." + key {
		case "loom.raddle.auto_approve":
			return false, nil
		case "drift.judge_interactive":
			return true, nil
		case "loom.raddle.model":
			return "opus[high]", nil
		}
		return nil, errStub
	}
	tests := []struct {
		name    string
		level   stopclass.Level
		module  string
		key     string
		want    any
		wantErr error
	}{
		{"HaltsForcesRaddleAutoApprove", stopclass.LevelHalts, "loom", "raddle.auto_approve", true, nil},
		{"FullForcesRaddleAutoApprove", stopclass.LevelFull, "loom", "raddle.auto_approve", true, nil},
		{"OffAnswersTheLookupsRaddleAutoApprove", stopclass.LevelOff, "loom", "raddle.auto_approve", false, nil},
		{"HaltsForcesJudgeInteractiveOff", stopclass.LevelHalts, "drift", "judge_interactive", false, nil},
		{"FullForcesJudgeInteractiveOff", stopclass.LevelFull, "drift", "judge_interactive", false, nil},
		{"OffAnswersTheLookupsJudgeInteractive", stopclass.LevelOff, "drift", "judge_interactive", true, nil},
		{"HaltsForcesDiscussionInteractiveOff", stopclass.LevelHalts, "motif", "discussion.interactive", false, nil},
		{"FullForcesDiscussionInteractiveOff", stopclass.LevelFull, "motif", "discussion.interactive", false, nil},
		{"OffPassesAForcedKeyErrorThrough", stopclass.LevelOff, "motif", "discussion.interactive", nil, errStub},
		{"AutonomyLeavesAnUnforcedKeyToTheLookup", stopclass.LevelFull, "loom", "raddle.model", "opus[high]", nil},
		{"AnUnforcedKeyErrorPassesThrough", stopclass.LevelFull, "loom", "code.review_ask_parent", nil, errStub},
		{"TheOldLoomDiscussionKeyIsNotForced", stopclass.LevelFull, "loom", "discussion.interactive", nil, errStub},
		{"APullRequestKeyIsNotForcedUnderAutonomy", stopclass.LevelFull, "loom", "pr.review_ask_parent", nil, errStub},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			lookup := autonomySettingLookup(stub, func() stopclass.Level { return tt.level })

			got, err := lookup(tt.module, tt.key)

			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("lookup(%q, %q) at %s = %v, %v; want %v, %v", tt.module, tt.key, tt.level, got, err, tt.want, tt.wantErr)
			}
		})
	}

	t.Run("TheLevelIsReadOnEachForcedCall", func(t *testing.T) {
		t.Parallel()
		level := stopclass.LevelOff
		lookup := autonomySettingLookup(stub, func() stopclass.Level { return level })
		if got, _ := lookup("loom", "raddle.auto_approve"); got != false {
			t.Errorf("lookup at off = %v; want the lookup's false", got)
		}
		level = stopclass.LevelHalts
		if got, _ := lookup("loom", "raddle.auto_approve"); got != true {
			t.Errorf("lookup after the level moved to halts = %v; want the forced true", got)
		}
	})
}
