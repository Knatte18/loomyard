// parent_settle_test.go drives one parent pass over fake parent seams and a real push ledger.

package runpusher

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSettleParent_UnrecordedLandingCommit covers a landing commit on the parent that no landing records.
// While its run is still landing, the push of every tip carrying it waits with no refusal recorded.
func TestSettleParent_UnrecordedLandingCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const gapReason = "unrecorded landing commit tip-two of run two"
	tests := []struct {
		name string
		// recorded lists the runs whose landing the ledger records.
		recorded []string
		// stillLanding is what RunLanding answers for run two.
		stillLanding bool
		// finishesMidRead makes run two finish just before RunLanding reads it.
		finishesMidRead bool
		wantPushed      []string
		wantRefusals    []string
		wantErr         error
	}{
		{
			name:         "ARunStillLandingHoldsThePushBackWithNoRefusal",
			stillLanding: true,
			wantErr:      errParentOwed,
		},
		{
			name:         "AnOlderRecordedLandingIsPushedWhileTheNewerRunIsStillLanding",
			recorded:     []string{"one"},
			stillLanding: true,
			wantPushed:   []string{"tip-one"},
			wantErr:      errParentOwed,
		},
		{
			name:         "AHaltedRunRefusesThePush",
			wantRefusals: []string{gapReason},
			wantErr:      errParentRefused,
		},
		{
			name:            "ARunFinishingBetweenTheReadsIsNotRefused",
			finishesMidRead: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hub := t.TempDir()
			target := Target{Location: &lymcwd.Location{HubPath: hub, WorktreeName: "main"}, Kind: KindLanding}
			deps := Deps{HubPath: hub, Key: pushledger.LandingKey, Now: time.Now}
			var landings []pushledger.Landing
			for _, run := range tt.recorded {
				landings = append(landings, pushledger.Landing{Run: run, Tip: "tip-" + run, ParentBranch: "main"})
			}
			if err := updateEntry(target, deps, func(entry *pushledger.Entry) { entry.Landings = landings }); err != nil {
				t.Fatalf("seed the ledger entry: %v", err)
			}
			// The parent holds tip-one, then tip-two; its head is tip-two, and origin holds what was pushed.
			history := []string{"tip-one", "tip-two"}
			commits := map[string]string{"two": "tip-two"}
			if len(tt.recorded) > 0 {
				commits["one"] = "tip-one"
			}
			var pushed, refusals []string
			finished := false
			deps.Parent = ParentDeps{
				Fetch:           func() error { return nil },
				LandingCommits:  func() (map[string]string, error) { return commits, nil },
				RunDone:         func(string) (bool, error) { return false, nil },
				RunPastFinalize: func(string) (bool, error) { return finished, nil },
				RunLanding: func(string) (bool, error) {
					finished = tt.finishesMidRead
					return tt.stillLanding, nil
				},
				OriginHolds:          func(tip string) (bool, error) { return slices.Contains(pushed, tip), nil },
				WorkUnderOtherCommit: func(string) (bool, error) { return false, nil },
				ParentOwner:          func() (string, error) { return "", nil },
				RunOwner:             func(string) (string, string, error) { return "", "", nil },
				Carries: func(tip, commit string) (bool, error) {
					if tip == "" {
						tip = history[len(history)-1]
					}
					return slices.Index(history, commit) <= slices.Index(history, tip), nil
				},
				PushTip:       func(tip string) error { pushed = append(pushed, tip); return nil },
				DoneWrite:     func(string) error { return nil },
				WakePair:      func(string) error { return nil },
				ClearRefusal:  func() error { return nil },
				RecordRefusal: func(reason, _ string) error { refusals = append(refusals, reason); return nil },
			}

			_, err := settleParent(context.Background(), target, deps)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("settleParent() error = %v; want %v", err, tt.wantErr)
			}
			if !slices.Equal(pushed, tt.wantPushed) {
				t.Errorf("tips pushed = %q; want %q", pushed, tt.wantPushed)
			}
			if !slices.Equal(refusals, tt.wantRefusals) {
				t.Errorf("refusals recorded = %q; want %q", refusals, tt.wantRefusals)
			}
		})
	}
}
