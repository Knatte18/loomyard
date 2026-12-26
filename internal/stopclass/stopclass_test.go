// stopclass_test.go pins each class's verdicts and bound per halt count, and Settle's reading order.
// It also pins every action row's verdicts and overrides, and the off cell an unread level answers.
// It pins the strings of the levels and verdicts, the level set, and the stamps that read as a level.

package stopclass_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	lym      = stopclass.VerdictLym
	orch     = stopclass.VerdictOrch
	operator = stopclass.VerdictOperator
	module   = stopclass.VerdictModule
)

// verdictRow holds a class's verdicts at the first, second and third halt at a row.
type verdictRow [3]stopclass.Verdict

var (
	// retriedOnce is a class lym retries once, then hands to the orch.
	retriedOnce = verdictRow{lym, orch, orch}
	// waited is a wait lym settles every time.
	waited = verdictRow{lym, lym, lym}
	// orchOnly is a class the orch takes at every halt.
	orchOnly = verdictRow{orch, orch, orch}
	// operatorOnly is a class that reaches the operator at every halt.
	operatorOnly = verdictRow{operator, operator, operator}
)

func TestSettle_TableRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		class stopclass.Class
		bound int
		want  verdictRow
	}{
		{stopclass.ClassBoardClaim, 1, retriedOnce},
		{stopclass.ClassPause, stopclass.BoundUnlimited, waited},
		{stopclass.ClassAgentFailure, 1, retriedOnce},
		{stopclass.ClassStaleBuild, 0, orchOnly},
		{stopclass.ClassReviewEscalation, 0, orchOnly},
		{stopclass.ClassBudgetEscalation, 0, orchOnly},
		{stopclass.ClassBounceBudget, 1, retriedOnce},
		{stopclass.ClassGateAttempts, 1, retriedOnce},
		{stopclass.ClassRowDefect, 0, orchOnly},
		{stopclass.ClassLanding, 0, orchOnly},
		{stopclass.ClassDriverNotParked, stopclass.BoundUnlimited, waited},
		{stopclass.ClassDeadDriver, 0, orchOnly},
		{stopclass.ClassRunQuestion, 0, orchOnly},
		{stopclass.ClassOwnerHalt, 0, operatorOnly},
		{stopclass.ClassOperatorStep, 0, operatorOnly},
		{stopclass.ClassUnnamed, 0, orchOnly},
	}
	for _, tt := range tests {
		t.Run(string(tt.class), func(t *testing.T) {
			t.Parallel()
			for index, want := range tt.want {
				halts := index + 1
				// The nth halt at a row counts n-1 settles by lym, as when lym settled every earlier halt.
				got := stopclass.Settle(tt.class, halts, halts-1)
				if got.Verdict != want || got.Bound != tt.bound {
					t.Errorf("Settle(%s, %d, %d) = %+v; want {Verdict:%s Bound:%d}", tt.class, halts, halts-1, got, want, tt.bound)
				}
			}
		})
	}

	listed := make(map[stopclass.Class]bool, len(tests))
	for _, tt := range tests {
		listed[tt.class] = true
	}
	held := stopclass.TableClasses()
	for _, class := range held {
		if !listed[class] {
			t.Errorf("TableClasses() holds %s; want a row for it in tests", class)
		}
	}
	for class := range listed {
		if !slices.Contains(held, class) {
			t.Errorf("TableClasses() lacks %s, which tests lists", class)
		}
	}
}

func TestDecide_ActionRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var (
		// closedCells are cells no level lets an override move.
		closedCells = map[stopclass.Level][]stopclass.Verdict{}
		// openCells are cells each level lets an override move to the operator or the orch.
		openCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelOff: {operator, orch},
			stopclass.LevelOn:  {operator, orch},
		}
		// moduleCells are the cells of a row the autonomy module takes at on: an override only gives the operator the step.
		moduleCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelOff: {operator},
			stopclass.LevelOn:  {operator},
		}
		// releaseCells are release-draft's cells: its off cell takes no orch, since drafts are offered only at on.
		releaseCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelOff: {operator},
			stopclass.LevelOn:  {operator, orch},
		}
	)
	tests := []struct {
		action      stopclass.Action
		atOff, atOn stopclass.Verdict
		allowed     map[stopclass.Level][]stopclass.Verdict
		// reports is whether the orch reports the action to the operator once it takes it.
		reports bool
	}{
		{stopclass.ActionCancel, operator, orch, openCells, true},
		{stopclass.ActionNoteToTask, operator, module, moduleCells, false},
		{stopclass.ActionReleaseDraft, operator, orch, releaseCells, true},
		{stopclass.ActionQueueMove, orch, orch, openCells, true},
		{stopclass.ActionFeatureNote, operator, operator, closedCells, false},
		{stopclass.ActionResearchNote, operator, orch, openCells, true},
		{stopclass.ActionNoteRemoveMerge, operator, orch, openCells, true},
		{stopclass.ActionTidyRemoveNote, operator, module, moduleCells, false},
		{stopclass.ActionProjectOrWide, operator, orch, openCells, true},
		{stopclass.ActionProfileOrProject, operator, operator, closedCells, false},
		{stopclass.ActionProfileTriageKeys, operator, orch, openCells, true},
		{stopclass.ActionSetAutonomy, operator, operator, closedCells, false},
		{stopclass.ActionSetTriageKeys, operator, orch, openCells, true},
		{stopclass.ActionSetOtherKey, orch, orch, openCells, false},
		{stopclass.ActionSetCapacity, orch, orch, openCells, true},
		{stopclass.ActionSetHubWideKey, operator, orch, openCells, true},
		{stopclass.ActionSetActionScript, operator, operator, closedCells, false},
		{stopclass.ActionHeddleRule, operator, orch, openCells, true},
		{stopclass.ActionEndReview, operator, operator, closedCells, false},
		{stopclass.ActionAdopt, operator, orch, openCells, true},
		{stopclass.ActionOtherHub, operator, orch, openCells, true},
		{stopclass.ActionOrchChoice, operator, orch, openCells, true},
		{stopclass.ActionIntake, operator, module, moduleCells, false},
		{stopclass.ActionIntakeByOrch, operator, orch, openCells, true},
		{stopclass.ActionVetIssue, operator, operator, closedCells, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.action), func(t *testing.T) {
			t.Parallel()
			if got := stopclass.RowReports(tt.action); got != tt.reports {
				t.Errorf("RowReports(%s) = %t; want %t", tt.action, got, tt.reports)
			}
			byLevel := map[stopclass.Level]stopclass.Verdict{
				stopclass.LevelOff: tt.atOff,
				stopclass.LevelOn:  tt.atOn,
			}
			for level, shipped := range byLevel {
				cell := stopclass.Cell{Action: tt.action, Level: level}
				allowed := tt.allowed[level]
				if got := stopclass.AllowedOverrides(cell); !slices.Equal(got, allowed) {
					t.Errorf("AllowedOverrides(%s) = %v; want %v", cell.Name(), got, allowed)
				}
				if got := stopclass.Decide(tt.action, stopclass.Reading{Level: level, Read: true}); got != shipped {
					t.Errorf("Decide(%s, %s read) = %s; want %s", tt.action, level, got, shipped)
				}
				approved := shipped
				if tt.action == stopclass.ActionFeatureNote {
					approved = orch
				}
				if got := stopclass.Decide(tt.action, stopclass.Reading{Level: level, Read: true, GoalApproved: true}); got != approved {
					t.Errorf("Decide(%s, %s read under an approved goal) = %s; want %s", tt.action, level, got, approved)
				}
				for _, overridden := range []stopclass.Verdict{operator, orch, lym} {
					want := shipped
					if slices.Contains(allowed, overridden) {
						want = overridden
					}
					reading := stopclass.Reading{
						Level: level, Read: true,
						Overrides: map[stopclass.Cell]stopclass.Override{cell: {Verdict: overridden, Source: "test"}},
					}
					if got := stopclass.Decide(tt.action, reading); got != want {
						t.Errorf("Decide(%s, %s read, override %s) = %s; want %s", tt.action, level, overridden, got, want)
					}
				}
				wantUnreadPlace := shipped
				if len(allowed) > 0 {
					wantUnreadPlace = allowed[0]
				}
				withUnreadPlace := stopclass.Reading{
					Level: level, Read: true,
					Unread: []stopclass.UnreadPlace{{Place: "beam.yaml", WayForward: "fix the file"}},
				}
				if got := stopclass.Decide(tt.action, withUnreadPlace); got != wantUnreadPlace {
					t.Errorf("Decide(%s, %s read, unread place) = %s; want %s", tt.action, level, got, wantUnreadPlace)
				}
				unreadLevel := stopclass.Reading{
					Level: level,
					Overrides: map[stopclass.Cell]stopclass.Override{
						cell: {Verdict: orch, Source: "test"},
					},
					Unread: []stopclass.UnreadPlace{{Place: "beam.yaml", WayForward: "fix the file"}},
				}
				if got := stopclass.Decide(tt.action, unreadLevel); got != tt.atOff {
					t.Errorf("Decide(%s, %s unread) = %s; want the off cell %s", tt.action, level, got, tt.atOff)
				}
			}
		})
	}

	t.Run("CellNames", func(t *testing.T) {
		t.Parallel()
		for _, action := range stopclass.Actions() {
			for _, level := range stopclass.Levels() {
				cell := stopclass.Cell{Action: action, Level: level}
				if got, ok := stopclass.ParseCell(cell.Name()); !ok || got != cell {
					t.Errorf("ParseCell(%q) = %v, %v; want %v, true", cell.Name(), got, ok, cell)
				}
			}
		}
		removed := []string{
			"cancel", "nope@on", "cancel@halts", "cancel@full",
			"task-from-note@on", "darn-from-triage@on", "darn-from-note@on", "motif-from-note@on",
			"triage-agent-start@on", "triage-agent-darn@on", "triage-agent-skip@on",
			"discussion@off", "raddle-proposal@off", "drift-judge@off", "orch-wake@on",
		}
		for _, name := range removed {
			if got, ok := stopclass.ParseCell(name); ok {
				t.Errorf("ParseCell(%q) = %v, true; want false", name, got)
			}
		}
	})

	t.Run("VerdictSet", func(t *testing.T) {
		t.Parallel()
		verdicts := []stopclass.Verdict{operator, orch, module}
		for _, cell := range stopclass.ResolveCells(stopclass.Reading{}) {
			if !slices.Contains(verdicts, cell.Verdict) {
				t.Errorf("ResolveCells() holds %s at %s@%s; want one of %v", cell.Verdict, cell.Action, cell.Level, verdicts)
			}
		}
	})

	listed := make(map[stopclass.Action]bool, len(tests))
	for _, tt := range tests {
		listed[tt.action] = true
	}
	ordered := stopclass.Actions()
	for _, action := range ordered {
		if !listed[action] {
			t.Errorf("Actions() holds %s; want a row for it in tests", action)
		}
	}
	for action := range listed {
		if !slices.Contains(ordered, action) {
			t.Errorf("Actions() lacks %s, which tests lists", action)
		}
	}
	tableActions := stopclass.TableActions()
	slices.Sort(tableActions)
	sorted := stopclass.Actions()
	slices.Sort(sorted)
	if !slices.Equal(tableActions, sorted) {
		t.Errorf("TableActions() = %v; want the actions of Actions() = %v", tableActions, sorted)
	}
}

func TestReadStampedLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		stamp     string
		want      stopclass.Level
		wantNamed bool
	}{
		{"Off", "off", stopclass.LevelOff, true},
		{"On", "on", stopclass.LevelOn, true},
		{"EarlierHalts", "halts", stopclass.LevelOff, true},
		{"EarlierFull", "full", stopclass.LevelOn, true},
		{"EarlierFalse", "false", stopclass.LevelOff, true},
		{"EarlierTrue", "true", stopclass.LevelOff, true},
		{"EarlierUnattended", "unattended", stopclass.LevelOn, true},
		{"Empty", "", "", false},
		{"Unknown", "maybe", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, named := stopclass.ReadStampedLevel(tt.stamp)
			if got != tt.want || named != tt.wantNamed {
				t.Errorf("ReadStampedLevel(%q) = %q, %v; want %q, %v", tt.stamp, got, named, tt.want, tt.wantNamed)
			}
		})
	}
}

func TestOperatorReach_BoardAndSlackOnlyAtAReadOn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		reading stopclass.Reading
		want    stopclass.Reach
	}{
		{"On", stopclass.Reading{Level: stopclass.LevelOn, Read: true}, "board-and-slack"},
		{"Off", stopclass.Reading{Level: stopclass.LevelOff, Read: true}, "pane"},
		{"OnUnread", stopclass.Reading{Level: stopclass.LevelOn}, "pane"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := stopclass.OperatorReach(tt.reading); got != tt.want {
				t.Errorf("OperatorReach(%+v) = %q; want %q", tt.reading, got, tt.want)
			}
		})
	}
}

func TestLevelAndVerdict_HoldTheirRecordedStrings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"LevelOff", string(stopclass.LevelOff), "off"},
		{"LevelOn", string(stopclass.LevelOn), "on"},
		{"VerdictLym", string(stopclass.VerdictLym), "lym"},
		{"VerdictOrch", string(stopclass.VerdictOrch), "orch"},
		{"VerdictOperator", string(stopclass.VerdictOperator), "operator"},
		{"VerdictModule", string(stopclass.VerdictModule), "module"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("string(%s) = %q; want %q", tt.name, tt.got, tt.want)
			}
		})
	}
	if got, want := stopclass.Levels(), []stopclass.Level{"off", "on"}; !slices.Equal(got, want) {
		t.Errorf("Levels() = %v; want %v", got, want)
	}
}

func TestSettle_GivesARepeatingStopToTheOrch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		class      stopclass.Class
		haltsAtRow int
		lymSettles int
		want       stopclass.Verdict
	}{
		{"ThirdHaltOutranksLymBound", stopclass.ClassAgentFailure, 3, 0, orch},
		{"FourthHaltOutranksLymBound", stopclass.ClassGateAttempts, 4, 0, orch},
		{"LymBoundOutranksOrch", stopclass.ClassBoardClaim, 2, 0, lym},
		{"PastLymBoundGoesToOrch", stopclass.ClassBounceBudget, 1, 1, orch},
		{"WaitIgnoresHaltCount", stopclass.ClassPause, 5, 5, lym},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := stopclass.Settle(tt.class, tt.haltsAtRow, tt.lymSettles).Verdict; got != tt.want {
				t.Errorf("Settle(%s, %d, %d).Verdict = %s; want %s", tt.class, tt.haltsAtRow, tt.lymSettles, got, tt.want)
			}
		})
	}
}
