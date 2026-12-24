// stopclass_test.go pins each class's verdicts and bound per halt count, and Settle's reading order.
// It also pins every action row's verdicts and overrides, and the halts cell an unread level answers.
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
	// retriedOnce is a class lym retries once, then hands to the orch, and that turns a knock-off at the third halt.
	retriedOnce = verdictRow{lym, orch, operator}
	// handedOn is a class the orch takes from the first halt and that turns a knock-off at the third halt.
	handedOn = verdictRow{orch, orch, operator}
	// waited is a wait lym settles every time.
	waited = verdictRow{lym, lym, lym}
	// orchOnly is a class the orch takes at every halt, with no counted operator case.
	orchOnly = verdictRow{orch, orch, orch}
	// alwaysKnockOff is a class that reaches the operator at every halt.
	alwaysKnockOff = verdictRow{operator, operator, operator}
)

// TestSettle_TableRows pins each class's verdicts and bound.
// The nth halt at a row is settled with lym's n-1 earlier settles counted, as when lym settled every earlier halt.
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
		{stopclass.ClassStaleBuild, 0, handedOn},
		{stopclass.ClassReviewEscalation, 0, handedOn},
		{stopclass.ClassBudgetEscalation, 0, handedOn},
		{stopclass.ClassBounceBudget, 1, retriedOnce},
		{stopclass.ClassGateAttempts, 1, retriedOnce},
		{stopclass.ClassRowDefect, 0, handedOn},
		{stopclass.ClassLanding, 0, handedOn},
		{stopclass.ClassDriverNotParked, stopclass.BoundUnlimited, waited},
		{stopclass.ClassDeadDriver, 0, orchOnly},
		{stopclass.ClassRunQuestion, 0, orchOnly},
		{stopclass.ClassOwnerHalt, 0, alwaysKnockOff},
		{stopclass.ClassOperatorStep, 0, alwaysKnockOff},
		{stopclass.ClassUnnamed, 0, handedOn},
	}
	for _, tt := range tests {
		t.Run(string(tt.class), func(t *testing.T) {
			t.Parallel()
			for index, want := range tt.want {
				halts := index + 1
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

// TestDecide_ActionRows pins every action row's verdict at each level and the verdicts an override may give each cell.
// It also pins how overrides and unread places change the answer, and that an unread level answers the halts cell.
// It pins that every cell holds operator, orch or module, and that no removed row reads as a cell.
// It fails on an action the table holds that tests lacks, and on one tests lists that the table lacks.
func TestDecide_ActionRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var (
		// closedCells are cells no level lets an override move.
		closedCells = map[stopclass.Level][]stopclass.Verdict{}
		// openCells are cells each level lets an override move to the operator or the orch.
		openCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelHalts: {operator, orch},
			stopclass.LevelFull:  {operator, orch},
		}
		// moduleCells are the cells of a row the autonomy module takes at full: an override only gives the operator the step.
		moduleCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelHalts: {operator},
			stopclass.LevelFull:  {operator},
		}
		// releaseCells are release-draft's cells: its halts cell takes no orch, since the module offers drafts only at full.
		releaseCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelHalts: {operator},
			stopclass.LevelFull:  {operator, orch},
		}
	)
	tests := []struct {
		action      stopclass.Action
		halts, full stopclass.Verdict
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
				stopclass.LevelHalts: tt.halts,
				stopclass.LevelFull:  tt.full,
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
				if got := stopclass.Decide(tt.action, unreadLevel); got != tt.halts {
					t.Errorf("Decide(%s, %s unread) = %s; want the halts cell %s", tt.action, level, got, tt.halts)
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
			"cancel", "nope@full", "cancel@on", "cancel@off",
			"task-from-note@full", "darn-from-triage@full", "darn-from-note@full", "motif-from-note@full",
			"triage-agent-start@full", "triage-agent-darn@full", "triage-agent-skip@full",
			"discussion@halts", "raddle-proposal@halts", "drift-judge@halts", "orch-wake@full",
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

// TestReadStampedLevel pins the stamps a stored record reads as a level: each level's name and each earlier name.
func TestReadStampedLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		stamp     string
		want      stopclass.Level
		wantNamed bool
	}{
		{"Halts", "halts", stopclass.LevelHalts, true},
		{"Full", "full", stopclass.LevelFull, true},
		{"EarlierOff", "off", stopclass.LevelHalts, true},
		{"EarlierFalse", "false", stopclass.LevelHalts, true},
		{"EarlierTrue", "true", stopclass.LevelHalts, true},
		{"EarlierUnattended", "unattended", stopclass.LevelFull, true},
		{"On", "on", "", false},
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

// TestOperatorReach_BoardAndSlackOnlyAtAReadFull pins the channel an item reaches the operator through at each reading.
func TestOperatorReach_BoardAndSlackOnlyAtAReadFull(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		reading stopclass.Reading
		want    stopclass.Reach
	}{
		{"Full", stopclass.Reading{Level: stopclass.LevelFull, Read: true}, "board-and-slack"},
		{"Halts", stopclass.Reading{Level: stopclass.LevelHalts, Read: true}, "pane"},
		{"FullUnread", stopclass.Reading{Level: stopclass.LevelFull}, "pane"},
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

// TestLevelAndVerdict_HoldTheirRecordedStrings pins the strings a config level converts from and a halt records.
// It also pins the level set as halts and full, in the order a toggle steps through them.
func TestLevelAndVerdict_HoldTheirRecordedStrings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"LevelHalts", string(stopclass.LevelHalts), "halts"},
		{"LevelFull", string(stopclass.LevelFull), "full"},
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
	if got, want := stopclass.Levels(), []stopclass.Level{"halts", "full"}; !slices.Equal(got, want) {
		t.Errorf("Levels() = %v; want %v", got, want)
	}
}

// TestSettle_ReadsOperatorThenLymThenOrch pins the order Settle reads a row in:
// the operator case before lym's bound, and lym's bound before the orch.
func TestSettle_ReadsOperatorThenLymThenOrch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		class      stopclass.Class
		haltsAtRow int
		lymSettles int
		want       stopclass.Verdict
	}{
		{"ThirdHaltOutranksLymBound", stopclass.ClassAgentFailure, 3, 0, operator},
		{"FourthHaltStaysAKnockOff", stopclass.ClassGateAttempts, 4, 3, operator},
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
