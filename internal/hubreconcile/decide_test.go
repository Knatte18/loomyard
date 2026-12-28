// decide_test.go covers the walk's decisions that do no I/O.

package hubreconcile

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWalkOutcome_AnySkippedStepLeavesTheStampStale(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name               string
		outcome            walkOutcome
		wantStale          bool
		wantRunSettings    bool
		wantMachineCarries bool
	}{
		{"NothingSkipped", walkOutcome{}, false, true, true},
		{"HubWideSkipped", walkOutcome{hubWideSkipped: true}, true, false, false},
		{"CarrySkipped", walkOutcome{carrySkipped: true}, true, true, false},
		{"WorktreeSkipped", walkOutcome{worktreeSkipped: true}, true, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.outcome.stampStale(); got != tt.wantStale {
				t.Errorf("stampStale() = %v; want %v", got, tt.wantStale)
			}
			if got := tt.outcome.carriesRunSettings(); got != tt.wantRunSettings {
				t.Errorf("carriesRunSettings() = %v; want %v", got, tt.wantRunSettings)
			}
			if got := tt.outcome.runsMachineCarries(); got != tt.wantMachineCarries {
				t.Errorf("runsMachineCarries() = %v; want %v", got, tt.wantMachineCarries)
			}
		})
	}
}

func TestClassifyCommitFailure_KeepsALandedCommitAndSkipsABegunMerge(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		committed bool
		err       error
		want      commitFailure
	}{
		{"LandedBeforeALaterStepFailed", true, errors.New("sync failed"), keepCommitted},
		{"LandedBesideAMerge", true, &fabricengine.ErrMergeInProgress{}, keepCommitted},
		{"AFabricMergeBegan", false, fmt.Errorf("commit: %w", &fabricengine.ErrMergeInProgress{}), restoreAndSkip},
		{"AForeignMergeBegan", false, fmt.Errorf("commit: %w", &fabricengine.ErrForeignMergeState{}), restoreAndSkip},
		{"AnyOtherFailure", false, errors.New("index.lock exists"), restoreAndFail},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := classifyCommitFailure(tt.committed, tt.err); got != tt.want {
				t.Errorf("classifyCommitFailure(%v, %v) = %v; want %v", tt.committed, tt.err, got, tt.want)
			}
		})
	}
}
