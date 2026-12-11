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
		{"FoldDeferred", walkOutcome{foldDeferred: true}, true, true, false},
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

func TestPlanPrimeFold_FoldsCleanFilesAndHoldsAnOperatorsEdit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	clean := primeConfigFile{module: "beam", rel: "_lym/config/beam.yaml", present: true}
	edited := primeConfigFile{module: "loom", rel: "_lym/config/loom.yaml", present: true, uncommitted: true}
	removedUncommitted := primeConfigFile{module: "orch", rel: "_lym/config/orch.yaml", uncommitted: true}
	absent := primeConfigFile{module: "arras", rel: "_lym/config/arras.yaml"}
	tests := []struct {
		name           string
		midMerge       bool
		files          []primeConfigFile
		wantFold       []string
		wantCommitOnly []string
		wantHeld       []string
	}{
		{"ACleanFileFolds", false, []primeConfigFile{clean, absent}, []string{"beam"}, nil, nil},
		{"AnEditedFileIsHeldBesideACleanOne", false, []primeConfigFile{clean, edited}, []string{"beam"}, nil, []string{edited.rel}},
		{"ARemovalLeftUncommittedIsCommitted", false, []primeConfigFile{removedUncommitted, absent}, nil, []string{removedUncommitted.rel}, nil},
		{"AMidMergePrimeFoldsNothing", true, []primeConfigFile{clean, edited, removedUncommitted}, nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := planPrimeFold(tt.midMerge, tt.files)
			var folded []string
			for _, file := range plan.fold {
				folded = append(folded, file.module)
			}
			if !slices.Equal(folded, tt.wantFold) || !slices.Equal(plan.commitOnly, tt.wantCommitOnly) || !slices.Equal(plan.held, tt.wantHeld) {
				t.Errorf("planPrimeFold() = {fold %v, commitOnly %v, held %v}; want {fold %v, commitOnly %v, held %v}",
					folded, plan.commitOnly, plan.held, tt.wantFold, tt.wantCommitOnly, tt.wantHeld)
			}
		})
	}
}
