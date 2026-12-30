// parent_cases_test.go drives one parent pass over fake parent seams and a real push ledger, one row per landing case.
// It also pins when a parent target holds work and when a recorded gap clears its refusal.

package runpusher

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seededLanding returns the standing landing of run, whose tip and records commit are named after it.
func seededLanding(run string) pushledger.Landing {
	return pushledger.Landing{Run: run, Tip: "tip-" + run, RecordsCommit: "rec-" + run, ParentBranch: "main"}
}

// newLandingTarget returns the landing target of a fresh hub, with the deps of its ledger entry.
func newLandingTarget(t *testing.T) (Target, Deps) {
	t.Helper()
	hub := t.TempDir()
	target := Target{Location: &lymcwd.Location{HubPath: hub, WorktreeName: "main"}, Kind: KindLanding}
	return target, Deps{HubPath: hub, Key: pushledger.LandingKey, Now: time.Now}
}

func TestSettleParent_LandingCases(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const owner = "elsewhere"
	oneDropped := map[string]string{"one": "tip-one"}
	tests := []struct {
		name string
		// landings are the landings the ledger records.
		landings []pushledger.Landing
		// commits maps each run to the landing commit the parent holds past origin.
		commits map[string]string
		// history lists the parent's commits oldest first; its last one is the head.
		history []string
		// onOrigin lists the tips origin's parent holds.
		onOrigin []string
		// workElsewhere lists the runs whose work origin holds under another commit.
		workElsewhere []string
		// owners maps a run to the machine that owns it.
		owners map[string]string
		// doneFails lists the runs whose done write fails.
		doneFails []string
		// landsAgainDuring names the parent step during which the run one lands again as tip-again, empty for none.
		landsAgainDuring string
		// aheadAlone is whether the parent is ahead of origin by the dropped commit alone.
		aheadAlone bool
		// handOverCancels makes the hand-over end the pass's context and fail with its error.
		handOverCancels           bool
		resetErr, handOverErr     error
		wantErr                   error
		wantPushed, wantDone      []string
		wantReset, wantHandedOver []string
		wantHeld                  []string
		wantRefusals, wantWays    []string
		wantLandings              []string
		wantDropped               map[string]string
		wantHandOvers             map[string]string
	}{
		{
			name:     "ALandingOriginHoldsIsSettledWithItsDoneWrite",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, onOrigin: []string{"tip-one"},
			wantDone: []string{"one"},
		},
		{
			name:     "ALandingRecordedAgainDuringItsDoneWriteIsKeptAndPushed",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one", "tip-again"}, onOrigin: []string{"tip-one"},
			landsAgainDuring: "DoneWrite",
			wantPushed:       []string{"tip-again"},
			wantDone:         []string{"one", "one"},
		},
		{
			name:     "ALandingRecordedAgainDuringTheReadOfTheCommitsKeepsItsTip",
			landings: []pushledger.Landing{seededLanding("one")},
			commits:  map[string]string{"one": "tip-one"},
			history:  []string{"tip-one", "tip-again"}, onOrigin: []string{"tip-one"},
			landsAgainDuring: "LandingCommits",
			wantPushed:       []string{"tip-again"},
			wantDone:         []string{"one"},
		},
		{
			name:     "ALandingRecordedAgainWhileThePairOfARunOwnedElsewhereIsHeldOwesNoHandOver",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one", "tip-again"}, onOrigin: []string{"tip-one"},
			owners:           map[string]string{"one": owner},
			landsAgainDuring: "HoldPair",
			wantErr:          errParentRefused,
			wantHeld:         []string{"one:rec-one"},
			wantLandings:     []string{"one"},
			wantRefusals:     []string{`the landed run one is owned by machine "elsewhere"`},
		},
		{
			name:     "ALandingRecordedAgainWhileThePairOfADroppedOneIsHeldIsPushedAndNotDropped",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one", "tip-again"}, workElsewhere: []string{"one"},
			landsAgainDuring: "HoldPair",
			wantHeld:         []string{"one:rec-one"},
			wantPushed:       []string{"tip-again"},
			wantDone:         []string{"one"},
		},
		{
			name:     "AFailedDoneWriteLeavesTheLandingStandingAndOwesAPass",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, onOrigin: []string{"tip-one"},
			doneFails:    []string{"one"},
			wantErr:      errParentOwed,
			wantLandings: []string{"one"},
		},
		{
			name:     "AFailedDoneWriteHoldsBackNoPushOfALaterLanding",
			landings: []pushledger.Landing{seededLanding("one"), seededLanding("two")},
			history:  []string{"tip-one", "tip-two"}, onOrigin: []string{"tip-one"},
			doneFails:    []string{"one"},
			wantErr:      errParentOwed,
			wantPushed:   []string{"tip-two"},
			wantDone:     []string{"two"},
			wantLandings: []string{"one"},
		},
		{
			name:     "ALandingOriginHoldsOfARunOwnedElsewhereIsHandedOverAndNeverMarkedDone",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, onOrigin: []string{"tip-one"},
			owners:         map[string]string{"one": owner},
			wantHeld:       []string{"one:rec-one"},
			wantHandedOver: []string{"one to " + owner},
		},
		{
			name:     "AFailedHandOverIsRefusedAndStaysOwed",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, onOrigin: []string{"tip-one"},
			owners:         map[string]string{"one": owner},
			handOverErr:    errors.New("the pair is busy"),
			wantErr:        errParentRefused,
			wantHeld:       []string{"one:rec-one"},
			wantHandedOver: []string{"one to " + owner},
			wantRefusals:   []string{`the run one was not handed over to machine "elsewhere": the pair is busy`},
			wantHandOvers:  map[string]string{"one": owner},
		},
		{
			name:     "AHandOverACancelEndsRecordsNoRefusalAndStaysOwed",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, onOrigin: []string{"tip-one"},
			owners:          map[string]string{"one": owner},
			handOverCancels: true,
			wantErr:         context.Canceled,
			wantHeld:        []string{"one:rec-one"},
			wantHandedOver:  []string{"one to " + owner},
			wantHandOvers:   map[string]string{"one": owner},
		},
		{
			name:     "ALandingWhoseWorkOriginHoldsUnderAnotherCommitIsDroppedAndTheParentReset",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, workElsewhere: []string{"one"}, aheadAlone: true,
			wantReset:   []string{"head-1"},
			wantHeld:    []string{"one:rec-one"},
			wantDropped: oneDropped,
		},
		{
			name:     "ADroppedLandingAmongOtherLocalCommitsIsRefusedAndTheParentIsNotReset",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, workElsewhere: []string{"one"},
			wantErr:     errParentRefused,
			wantHeld:    []string{"one:rec-one"},
			wantDropped: oneDropped,
			wantRefusals: []string{
				"dropped landing commit tip-one of run one stands on the parent among other local commits, and origin holds its work already",
			},
			wantWays: []string{"rebase the parent's worktree to drop tip-one, then run " + decideStep},
		},
		{
			name:     "AResetThatFailsIsRefusedWithItsCause",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, workElsewhere: []string{"one"}, aheadAlone: true,
			resetErr:    errors.New("a landing holds the parent lock"),
			wantErr:     errParentRefused,
			wantReset:   []string{"head-1"},
			wantHeld:    []string{"one:rec-one"},
			wantDropped: oneDropped,
			wantRefusals: []string{
				"the parent was not reset past dropped landing commit tip-one of run one: a landing holds the parent lock",
			},
		},
		{
			name:     "ADroppedRunOwnedElsewhereIsResetAndHandedOver",
			landings: []pushledger.Landing{seededLanding("one")},
			history:  []string{"tip-one"}, workElsewhere: []string{"one"}, aheadAlone: true,
			owners:         map[string]string{"one": owner},
			wantReset:      []string{"head-1"},
			wantHeld:       []string{"one:rec-one"},
			wantHandedOver: []string{"one to " + owner},
			wantDropped:    oneDropped,
		},
		{
			name:    "AnUnrecordedLandingCommitIsRefusedNamingTheResumeOfItsRunAndTheRebase",
			commits: map[string]string{"two": "tip-two"},
			history: []string{"tip-one", "tip-two"},
			wantErr: errParentRefused,
			wantRefusals: []string{
				"unrecorded landing commit tip-two of run two",
			},
			wantWays: []string{
				"run `lym loom resume` in the task worktree of two, which records its landing, " +
					"or rebase the parent's worktree to drop tip-two, then run " + decideStep,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			target, deps := newLandingTarget(t)
			if err := updateEntry(target, deps, func(entry *pushledger.Entry) { entry.Landings = tt.landings }); err != nil {
				t.Fatalf("seed the ledger entry: %v", err)
			}
			var pushed, done, reset, handedOver, held, refusals, ways []string
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			commits := tt.commits
			fetched, landedAgain := false, false
			landAgain := func() error {
				landedAgain = true
				again := seededLanding("one")
				again.Tip = "tip-again"
				return updateEntry(target, deps, func(entry *pushledger.Entry) { entry.Landings = []pushledger.Landing{again} })
			}
			deps.Parent = ParentDeps{
				Branch: func() (string, error) { return "main", nil },
				Fetch: func() error {
					fetched = true
					return nil
				},
				LandingCommits: func() (map[string]string, error) {
					read := commits
					if tt.landsAgainDuring == "LandingCommits" && fetched && !landedAgain {
						commits = map[string]string{"one": "tip-again"}
						return read, landAgain()
					}
					return read, nil
				},
				RunDone: func(string) (bool, error) { return false, nil },
				RunPastFinalize: func(string) (bool, error) {
					return false, nil
				},
				RunLanding: func(string) (bool, error) { return false, nil },
				OriginHolds: func(tip string) (bool, error) {
					return slices.Contains(tt.onOrigin, tip) || slices.Contains(pushed, tip), nil
				},
				WorkUnderOtherCommit: func(run string) (bool, error) { return slices.Contains(tt.workElsewhere, run), nil },
				ParentOwner:          func() (string, error) { return "", nil },
				RunOwner:             func(run string) (string, string, error) { return tt.owners[run], run, nil },
				Carries: func(tip, commit string) (bool, error) {
					if tip == "" {
						tip = tt.history[len(tt.history)-1]
					}
					return slices.Index(tt.history, commit) <= slices.Index(tt.history, tip), nil
				},
				AheadByOnly: func([]string) (string, bool, error) { return "head-1", tt.aheadAlone, nil },
				ResetToOrigin: func(head string) error {
					reset = append(reset, head)
					return tt.resetErr
				},
				HoldPair: func(run, records string) error {
					held = append(held, run+":"+records)
					if tt.landsAgainDuring == "HoldPair" && !landedAgain {
						return landAgain()
					}
					return nil
				},
				HandOver: func(run, owner string) error {
					handedOver = append(handedOver, run+" to "+owner)
					if tt.handOverCancels {
						cancel()
						return ctx.Err()
					}
					return tt.handOverErr
				},
				PushTip: func(tip string) error {
					pushed = append(pushed, tip)
					return nil
				},
				DoneWrite: func(run string) error {
					if slices.Contains(tt.doneFails, run) {
						return errors.New("the board is busy")
					}
					done = append(done, run)
					if tt.landsAgainDuring == "DoneWrite" && !landedAgain {
						return landAgain()
					}
					return nil
				},
				WakePair:     func(string) error { return nil },
				ClearRefusal: func() error { return nil },
				RecordRefusal: func(reason, wayForward string) error {
					refusals = append(refusals, reason)
					ways = append(ways, wayForward)
					return nil
				},
				PushStep: decideStep,
			}

			_, err := settleParent(ctx, target, deps)

			if !errors.Is(err, tt.wantErr) {
				t.Errorf("settleParent() error = %v; want %v", err, tt.wantErr)
			}
			for _, check := range []struct {
				what      string
				got, want []string
			}{
				{"tips pushed", pushed, tt.wantPushed},
				{"done writes", done, tt.wantDone},
				{"resets to origin", reset, tt.wantReset},
				{"hand-overs", handedOver, tt.wantHandedOver},
				{"records held", held, tt.wantHeld},
				{"refusal reasons", refusals, tt.wantRefusals},
			} {
				if !slices.Equal(check.got, check.want) {
					t.Errorf("%s = %q; want %q", check.what, check.got, check.want)
				}
			}
			if tt.wantWays != nil && !slices.Equal(ways, tt.wantWays) {
				t.Errorf("refusal ways forward = %q; want %q", ways, tt.wantWays)
			}
			entry, _, readErr := pushledger.Read(deps.HubPath, deps.Key)
			if readErr != nil {
				t.Fatalf("read the ledger entry: %v", readErr)
			}
			var landings []string
			for _, landing := range entry.Landings {
				landings = append(landings, landing.Run)
			}
			if !slices.Equal(landings, tt.wantLandings) {
				t.Errorf("standing landings = %q; want %q", landings, tt.wantLandings)
			}
			if !maps.Equal(entry.Dropped, tt.wantDropped) || !maps.Equal(entry.HandOvers, tt.wantHandOvers) {
				t.Errorf("dropped = %v, hand-overs owed = %v; want %v, %v", entry.Dropped, entry.HandOvers, tt.wantDropped, tt.wantHandOvers)
			}
		})
	}
}

func TestHasParentWork(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		entry    pushledger.Entry
		commits  map[string]string
		doneRuns []string
		wantWork bool
	}{
		{name: "NothingOwedAndNoLandingCommitIsNoWork"},
		{
			name:     "AStandingLandingIsWork",
			entry:    pushledger.Entry{Landings: []pushledger.Landing{seededLanding("one")}},
			wantWork: true,
		},
		{
			name:     "ADroppedLandingIsWork",
			entry:    pushledger.Entry{Dropped: map[string]string{"one": "tip-one"}},
			wantWork: true,
		},
		{
			name:     "AnOwedHandOverIsWork",
			entry:    pushledger.Entry{HandOvers: map[string]string{"one": "elsewhere"}},
			wantWork: true,
		},
		{
			name:     "ALandingCommitNoEntryRecordsOfARunNotDoneIsWork",
			commits:  map[string]string{"one": "tip-one"},
			wantWork: true,
		},
		{
			name:     "LandingCommitsOfDoneRunsAreNoWork",
			commits:  map[string]string{"one": "tip-one", "two": "tip-two"},
			doneRuns: []string{"one", "two"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			target, deps := newLandingTarget(t)
			err := updateEntry(target, deps, func(entry *pushledger.Entry) {
				entry.Landings, entry.Dropped, entry.HandOvers = tt.entry.Landings, tt.entry.Dropped, tt.entry.HandOvers
			})
			if err != nil {
				t.Fatalf("seed the ledger entry: %v", err)
			}
			deps.Parent = ParentDeps{
				LandingCommits: func() (map[string]string, error) { return tt.commits, nil },
				RunDone:        func(run string) (bool, error) { return slices.Contains(tt.doneRuns, run), nil },
			}

			got, err := hasParentWork(deps)

			if err != nil || got != tt.wantWork {
				t.Errorf("hasParentWork() = %v, %v; want %v", got, err, tt.wantWork)
			}
		})
	}
}

func TestClearRecordedGap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const gapOne = "unrecorded landing commit abc1 of run one"
	const gapTwo = "unrecorded landing commit def2 of run two"
	tests := []struct {
		name string
		// reason is the standing refusal's reason, empty for no record.
		reason string
		// commits maps each run to the landing commit the parent still holds past origin.
		commits   map[string]string
		landings  []pushledger.Landing
		wantClear bool
	}{
		{name: "NoRefusalStandsSoNothingIsCleared"},
		{
			name:      "AGapNowRecordedClearsTheRefusal",
			reason:    gapOne,
			commits:   map[string]string{"one": "abc1"},
			landings:  []pushledger.Landing{{Run: "one", Tip: "abc1"}},
			wantClear: true,
		},
		{
			name:      "AGapWhoseCommitLeftTheParentClearsTheRefusal",
			reason:    gapOne,
			wantClear: true,
		},
		{
			name:    "AGapStillStandingKeepsTheRefusal",
			reason:  gapOne,
			commits: map[string]string{"one": "abc1"},
		},
		{
			name:    "ARefusalOfAnotherCauseIsKept",
			reason:  `the parent is owned by machine "elsewhere"`,
			commits: map[string]string{"one": "abc1"},
		},
		{
			name:     "OneGapStillStandingBesideARecordedOneKeepsTheRefusal",
			reason:   gapOne + reasonSeparator + gapTwo,
			commits:  map[string]string{"one": "abc1", "two": "def2"},
			landings: []pushledger.Landing{{Run: "one", Tip: "abc1"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			target, deps := newLandingTarget(t)
			if err := updateEntry(target, deps, func(entry *pushledger.Entry) { entry.Landings = tt.landings }); err != nil {
				t.Fatalf("seed the ledger entry: %v", err)
			}
			cleared := false
			deps.Parent = ParentDeps{
				RefusalReason:  func() (string, error) { return tt.reason, nil },
				LandingCommits: func() (map[string]string, error) { return tt.commits, nil },
				ClearRefusal: func() error {
					cleared = true
					return nil
				},
			}

			if err := clearRecordedGap(deps); err != nil {
				t.Fatalf("clearRecordedGap() = %v; want nil", err)
			}

			if cleared != tt.wantClear {
				t.Errorf("clearRecordedGap() cleared the refusal = %v; want %v", cleared, tt.wantClear)
			}
		})
	}
}
