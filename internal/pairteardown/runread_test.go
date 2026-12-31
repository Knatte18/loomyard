// runread_test.go drives ReadRun's reader through fake substrates, so it spawns nothing.

package pairteardown

import (
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/contracts/recipes"
	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/runfsm"
	"github.com/Knatte18/loomyard/internal/shedbuild"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runFakes is the state of the substrates a runReader reads.
type runFakes struct {
	// battenRow is the row batten's running record stands at, and empty reads as no record.
	battenRow string
	pairHere  bool
	// childHere and childOrigin are the child records of each side, and a zero status reads as none.
	childHere, childOrigin shedengine.Status
	// parkedHere and parkedOnOrigin are the park marks of each side, and parkedHereErr fails the pair's own read.
	parkedHere, parkedOnOrigin string
	parkedHereErr              error

	owners boardengine.Owners
	// pauseScope is the scope of the covering pause, and empty reads as no pause.
	pauseScope string
	// removedWait is the text of the entry's wait on a removed project.
	removedWait string

	skipPush          bool
	originParentHolds bool
	localParentHolds  bool

	owedPush      []fabriclayout.FailedPush
	codeTip       fabriclayout.CodeTipReading
	localHoldsTip bool
}

// reader returns a runReader that answers every slug alike from f, with no board entry, on a machine named "here".
func (f runFakes) reader() runReader {
	child := func(status shedengine.Status) func(string) (shedengine.Status, bool, error) {
		return func(string) (shedengine.Status, bool, error) { return status, status.State != "", nil }
	}
	answer := func(value bool) func(string) (bool, error) {
		return func(string) (bool, error) { return value, nil }
	}
	return runReader{
		board: func(string) (*string, bool, error) { return nil, false, nil },
		batten: func(string) (shedengine.Status, bool, error) {
			return shedengine.Status{State: shedengine.StateRunning, CurrentProducer: f.battenRow}, f.battenRow != "", nil
		},
		pairHere:       answer(f.pairHere),
		childHere:      child(f.childHere),
		childOnOrigin:  child(f.childOrigin),
		parkedHere:     func(string) (string, error) { return f.parkedHere, f.parkedHereErr },
		parkedOnOrigin: func(string) (string, error) { return f.parkedOnOrigin, nil },
		owners:         func() (boardengine.Owners, error) { return f.owners, nil },
		identity:       func() (machinename.Identity, error) { return machinename.Identity{Name: "here"}, nil },
		parentOf:       func(string) (string, error) { return "", nil },
		removedWait:    func(string) (string, error) { return f.removedWait, nil },
		pauseCoverage: func(string) (pauserecord.Coverage, error) {
			return pauserecord.Coverage{Covered: f.pauseScope != "", Entry: pauserecord.Entry{Scope: f.pauseScope}}, nil
		},
		owedPush:          func(string) ([]fabriclayout.FailedPush, error) { return f.owedPush, nil },
		codeTip:           func(string) (fabriclayout.CodeTipReading, error) { return f.codeTip, nil },
		localHoldsTip:     func(string, string) (bool, error) { return f.localHoldsTip, nil },
		skipPush:          f.skipPush,
		originParentHolds: answer(f.originParentHolds),
		localParentHolds:  answer(f.localParentHolds),
	}
}

func TestReadRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	_, undecodable := loomshed.ParsePlanAhead([]byte("{"))
	working := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: "Code-Burler"}
	landing := shedengine.Status{State: shedengine.StateRunning, CurrentProducer: loomshed.NameFinalize}
	blocked := shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: "Code-Burler"}
	missingTip := fabriclayout.CodeTipReading{Tip: "abc123", Missing: true, Machine: "oslo"}
	refused := fabriclayout.FailedPush{Error: "connection refused", RepoPath: "/hub/task-records"}
	tests := []struct {
		name       string
		fakes      runFakes
		wantState  runfsm.State
		wantParked string
		wantIn     runfsm.Inputs
	}{
		{
			name:      "AParkMarkOfAPairHereIsReadFromThePair",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: working, parkedHere: "Ahead-Await"},
			wantState: runfsm.Parked, wantParked: "Ahead-Await",
		},
		{
			name:      "AParkMarkOfAPairOnAnotherMachineIsReadFromOrigin",
			fakes:     runFakes{battenRow: runShedRow, childOrigin: working, parkedOnOrigin: "Ahead-Await"},
			wantState: runfsm.Parked, wantParked: "Ahead-Await",
		},
		{
			name:      "AParkedRunCarriesItsWaitOnARemovedProject",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: working, parkedHere: "Ahead-Await", removedWait: "waits on gone"},
			wantState: runfsm.Parked, wantParked: "Ahead-Await", wantIn: runfsm.Inputs{RemovedWait: "waits on gone"},
		},
		{
			name:      "AParkMarkThatDoesNotDecodeReadsAsNone",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: working, parkedHereErr: undecodable},
			wantState: runfsm.Running,
		},
		{
			name:      "ABlockedChildReadsNoParkMark",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: blocked, parkedHere: "Ahead-Await"},
			wantState: runfsm.Halted,
		},
		{
			name:      "WorkOnOriginsParentIsPastTheMerge",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: landing, originParentHolds: true},
			wantState: runfsm.Landing, wantIn: runfsm.Inputs{PastParentMerge: true},
		},
		{
			name:      "WorkOnTheLocalParentAloneIsPastTheMerge",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: landing, localParentHolds: true},
			wantState: runfsm.Landing, wantIn: runfsm.Inputs{PastParentMerge: true},
		},
		{
			name:      "OriginsParentIsNotReadUnderThePushSkip",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: landing, skipPush: true, originParentHolds: true},
			wantState: runfsm.Landing,
		},
		{
			name:      "WorkOnNeitherParentIsNotPastTheMerge",
			fakes:     runFakes{battenRow: landRow, pairHere: true, childHere: landing},
			wantState: runfsm.Landing,
		},
		{
			name:      "ALandingWhosePairIsGoneIsPastTheMerge",
			fakes:     runFakes{battenRow: landRow},
			wantState: runfsm.Landing, wantIn: runfsm.Inputs{PastParentMerge: true},
		},
		{
			name:      "ATeardownWhosePairIsGoneIsPastTheMerge",
			fakes:     runFakes{battenRow: worktreeTeardownRow},
			wantState: runfsm.Landing, wantIn: runfsm.Inputs{PastParentMerge: true},
		},
		{
			name: "AnotherMachinesRunUnderAPause",
			fakes: runFakes{battenRow: runShedRow, childOrigin: working, pauseScope: "slug", owners: boardengine.Owners{
				Entries: map[string]boardengine.OwnerEntry{"slug": {IsProject: true, Beam: true, Owner: "other"}},
			}},
			wantState: runfsm.Running, wantIn: runfsm.Inputs{Owner: "other", AdoptSubject: "slug", OwnedElsewhere: true, PauseCovers: true},
		},
		{
			name:      "ARunUnderAPauseOfTheHub",
			fakes:     runFakes{battenRow: runShedRow, childOrigin: working, pauseScope: pauserecord.ScopeHub},
			wantState: runfsm.Running, wantIn: runfsm.Inputs{PauseCovers: true, PauseOfHub: true},
		},
		{
			name:      "AnOwedPushIsCarried",
			fakes:     runFakes{battenRow: runShedRow, childOrigin: working, owedPush: []fabriclayout.FailedPush{refused}},
			wantState: runfsm.Running,
			wantIn: runfsm.Inputs{
				PushOwed: true, PushOwedError: "connection refused", PushOwedWorktree: "/hub/task-records",
				PushOwedWayForward: fabricengine.FailedPushWayForward(refused),
			},
		},
		{
			name:      "ACodeTipOriginLacksIsMissing",
			fakes:     runFakes{battenRow: runShedRow, childOrigin: working, codeTip: missingTip},
			wantState: runfsm.Running,
			wantIn:    runfsm.Inputs{CodeTipMissing: true, CodeTip: "abc123", CodeTipMachine: "oslo", CodeTipPairAbsent: true},
		},
		{
			name:      "ACodeTipThePairHereHoldsIsNotMissing",
			fakes:     runFakes{battenRow: runShedRow, pairHere: true, childHere: working, codeTip: missingTip, localHoldsTip: true},
			wantState: runfsm.Running,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			records, inputs, err := tt.fakes.reader().read("slug")

			if err != nil {
				t.Fatalf("read(slug) error = %v; want none", err)
			}
			if state := runfsm.Derive(records).State; state != tt.wantState || records.ParkedAt != tt.wantParked {
				t.Errorf("read(slug) derives %v parked at %q; want %v parked at %q", state, records.ParkedAt, tt.wantState, tt.wantParked)
			}
			if !reflect.DeepEqual(inputs, tt.wantIn) {
				t.Errorf("read(slug) inputs = %+v; want %+v", inputs, tt.wantIn)
			}
		})
	}
}

func TestReadRun_RowNamesMatchTheBattenRecipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	if runShedRow != battenrecipe.NameRunShed {
		t.Errorf("runShedRow = %q; want %q", runShedRow, battenrecipe.NameRunShed)
	}
	recipe, err := shedbuild.Parse(recipes.BattenRecipe)
	if err != nil {
		t.Fatalf("Parse(BattenRecipe) error = %v; want none", err)
	}
	var started []string
	before := battenrecipe.RowsBeforeRunShed()
	for _, row := range recipe.Producers {
		if !slices.Contains(before, row.Name) {
			started = append(started, row.Name)
		}
	}
	want := []string{runShedRow, closeWindowRow, landRow, worktreeTeardownRow}
	slices.Sort(started)
	slices.Sort(want)
	if !slices.Equal(started, want) {
		t.Errorf("the batten recipe's rows from Run-Shed on = %v; want ReadRun's started rows %v", started, want)
	}
}
