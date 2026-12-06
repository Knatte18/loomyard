// decide_test.go covers the walk's decisions that do no I/O, as table rows.

package hubreconcile

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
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
		{"BeamDeferred", walkOutcome{beamDeferred: true}, true, true, false},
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

func TestMissingAccountLetters_ListsTheRenamedLettersTheListLacks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		list    dobbyengine.AccountLetterList
		renamed []string
		want    []string
	}{
		{"EveryLetterHeld", dobbyengine.AccountLetterList{"A", "B"}, []string{"B", "A"}, nil},
		{"SomeLacked", dobbyengine.AccountLetterList{"A"}, []string{"B", "A", "C"}, []string{"B", "C"}},
		{"NoRenames", dobbyengine.AccountLetterList{"A"}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := missingAccountLetters(tt.list, tt.renamed); !slices.Equal(got, tt.want) {
				t.Errorf("missingAccountLetters(%v, %v) = %v; want %v", tt.list, tt.renamed, got, tt.want)
			}
		})
	}
}

func TestPrimeTakesBeamMove_HoldsTheMoveBackFromABusyPrime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		midMerge     bool
		uncommitted  bool
		wantTakes    bool
		wantDeferred bool
	}{
		{"AClearPrime", false, false, true, false},
		{"MidMerge", true, false, false, false},
		{"UncommittedBeamFile", false, true, false, true},
		{"MidMergeWithAnUncommittedBeamFile", true, true, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			takes, deferred := primeTakesBeamMove(tt.midMerge, tt.uncommitted)
			if takes != tt.wantTakes || deferred != tt.wantDeferred {
				t.Errorf("primeTakesBeamMove(%v, %v) = (%v, %v); want (%v, %v)", tt.midMerge, tt.uncommitted, takes, deferred, tt.wantTakes, tt.wantDeferred)
			}
		})
	}
}

func TestPlanBeamMove_DropsPublishedSettingsAndReportsEachOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	moving := dobbyengine.HubDefaultSetting{Key: "autonomy", Value: "halts"}
	movingPublished := dobbyengine.HubDefaultSetting{Key: "autonomy", Value: "halts", Published: true}
	primeSetsWaiting := dobbyengine.HubDefaultSetting{Key: "pull_request", Value: "trail", PrimeSets: true}
	primeSetsPublished := dobbyengine.HubDefaultSetting{Key: "pull_request", Value: "trail", PrimeSets: true, Published: true}
	refused := dobbyengine.HubDefaultSetting{Key: "account", Value: "maybe", Refused: true}
	noValue := dobbyengine.HubDefaultSetting{Key: "task_account"}
	tests := []struct {
		name         string
		settings     []dobbyengine.HubDefaultSetting
		wantDrops    bool
		wantWaiting  []string
		wantReported []string
	}{
		{"AMoveWaitsForTheUpstreamAndHoldsARefusedLineBack", []dobbyengine.HubDefaultSetting{moving, refused}, false, []string{"autonomy"}, []string{"autonomy"}},
		{"PublishedSettingsLeaveAndARefusedOneIsReported", []dobbyengine.HubDefaultSetting{movingPublished, primeSetsPublished, refused}, true, nil, []string{"autonomy", "pull_request", "account"}},
		{"APrimeValueThatWaitsIsNotReported", []dobbyengine.HubDefaultSetting{primeSetsWaiting}, false, []string{"pull_request"}, nil},
		{"AKeyWithNoValueLeaves", []dobbyengine.HubDefaultSetting{noValue}, true, nil, []string{"task_account"}},
		{"RefusedAloneStays", []dobbyengine.HubDefaultSetting{refused}, false, nil, []string{"account"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := planBeamMove(tt.settings)
			var reported []string
			for _, setting := range plan.reported {
				reported = append(reported, setting.Key)
			}
			if plan.dropsFromBoard != tt.wantDrops || !slices.Equal(plan.waiting, tt.wantWaiting) || !slices.Equal(reported, tt.wantReported) {
				t.Errorf("planBeamMove() = {drops %v, waiting %v, reported %v}; want {drops %v, waiting %v, reported %v}",
					plan.dropsFromBoard, plan.waiting, reported, tt.wantDrops, tt.wantWaiting, tt.wantReported)
			}
		})
	}
}
