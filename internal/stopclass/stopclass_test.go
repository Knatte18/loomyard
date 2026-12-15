// stopclass_test.go pins each class's verdicts and bound per autonomy level and halt count, and Settle's reading order.
// It also pins every action row's verdicts, overrides and unread verdict.
// It pins the strings of the levels and verdicts, which levels are on, and the stamps that read as a level.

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
)

// verdictGrid holds a class's verdicts at the first, second and third halt at a row, per level.
type verdictGrid map[stopclass.Level][3]stopclass.Verdict

var (
	// retriedOnce is a class lym retries once, then hands to the orch, and that turns a knock-off at the third halt.
	retriedOnce = verdictGrid{
		stopclass.LevelOff:   {lym, orch, orch},
		stopclass.LevelHalts: {lym, orch, operator},
		stopclass.LevelFull:  {lym, orch, operator},
	}
	// handedOn is a class the orch takes from the first halt and that turns a knock-off at the third halt.
	handedOn = verdictGrid{
		stopclass.LevelOff:   {orch, orch, orch},
		stopclass.LevelHalts: {orch, orch, operator},
		stopclass.LevelFull:  {orch, orch, operator},
	}
	// waited is a wait lym settles every time.
	waited = verdictGrid{
		stopclass.LevelOff:   {lym, lym, lym},
		stopclass.LevelHalts: {lym, lym, lym},
		stopclass.LevelFull:  {lym, lym, lym},
	}
	// orchOnly is a class the orch takes at every halt, with no counted operator case.
	orchOnly = verdictGrid{
		stopclass.LevelOff:   {orch, orch, orch},
		stopclass.LevelHalts: {orch, orch, orch},
		stopclass.LevelFull:  {orch, orch, orch},
	}
	// alwaysKnockOff is a class that reaches the operator at every halt under autonomy.
	alwaysKnockOff = verdictGrid{
		stopclass.LevelOff:   {orch, orch, orch},
		stopclass.LevelHalts: {operator, operator, operator},
		stopclass.LevelFull:  {operator, operator, operator},
	}
)

// TestSettle_TableRows pins each class's verdicts and bound.
// The nth halt at a row is settled with lym's n-1 earlier settles counted, as when lym settled every earlier halt.
func TestSettle_TableRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		class stopclass.Class
		bound int
		want  verdictGrid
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
			for level, verdicts := range tt.want {
				for index, want := range verdicts {
					halts := index + 1
					got := stopclass.Settle(tt.class, level, halts, halts-1)
					if got.Verdict != want || got.Bound != tt.bound {
						t.Errorf("Settle(%s, %s, %d, %d) = %+v; want {Verdict:%s Bound:%d}",
							tt.class, level, halts, halts-1, got, want, tt.bound)
					}
				}
			}
			if got := stopclass.Settle(tt.class, stopclass.LevelOff, 9, 9).Verdict; got == operator {
				t.Errorf("Settle(%s, off, 9, 9).Verdict = %s; want a verdict other than operator", tt.class, got)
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
// It also pins how overrides and unread places change the answer, and the verdict of an unread level.
// It fails on an action the table holds that tests lacks, and on one tests lists that the table lacks.
func TestDecide_ActionRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		held    = stopclass.VerdictHeld
		setting = stopclass.VerdictSetting
		none    = stopclass.VerdictNone
	)
	var (
		// closedCells are cells no level lets an override move.
		closedCells = map[stopclass.Level][]stopclass.Verdict{}
		// openCells are cells each level lets an override move to the operator or the orch.
		openCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelOff:   {operator, orch},
			stopclass.LevelHalts: {operator, orch},
			stopclass.LevelFull:  {operator, orch},
		}
		// acceptHeldCells are openCells where the level full also lets an override hold the action.
		acceptHeldCells = map[stopclass.Level][]stopclass.Verdict{
			stopclass.LevelOff:   {operator, orch},
			stopclass.LevelHalts: {operator, orch},
			stopclass.LevelFull:  {held, operator, orch},
		}
	)
	tests := []struct {
		action           stopclass.Action
		off, halts, full stopclass.Verdict
		unread           stopclass.Verdict
		allowed          map[stopclass.Level][]stopclass.Verdict
		// reports is whether the orch reports the action to the operator once it takes it.
		reports bool
	}{
		{stopclass.ActionResume, operator, orch, orch, operator, openCells, true},
		{stopclass.ActionDecisionAdd, operator, orch, orch, operator, openCells, false},
		{stopclass.ActionDesignQuestion, operator, orch, orch, operator, openCells, true},
		{stopclass.ActionAcceptClean, operator, orch, orch, operator, openCells, false},
		{stopclass.ActionAcceptHeld, operator, orch, orch, held, acceptHeldCells, true},
		{stopclass.ActionBudgetAccept, none, lym, none, none, closedCells, false},
		{stopclass.ActionBlockingEscalate, none, none, lym, lym, closedCells, false},
		{stopclass.ActionScopeNote, operator, orch, orch, operator, openCells, true},
		{stopclass.ActionCancel, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionHold, orch, orch, orch, orch, openCells, false},
		{stopclass.ActionDarnFromTriage, operator, operator, lym, operator, closedCells, false},
		{stopclass.ActionDarnFromNote, operator, operator, lym, operator, closedCells, false},
		{stopclass.ActionReleaseDraft, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionFileRecurring, lym, lym, lym, lym, closedCells, false},
		{stopclass.ActionQueueMove, operator, orch, orch, operator, openCells, true},
		{stopclass.ActionPromoteSketch, operator, orch, orch, operator, openCells, false},
		{stopclass.ActionDiscussion, setting, lym, lym, setting, closedCells, false},
		{stopclass.ActionRaddleProposal, setting, orch, orch, setting, closedCells, false},
		{stopclass.ActionMotifFromNote, operator, operator, lym, operator, closedCells, false},
		{stopclass.ActionTaskFromNote, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionFeatureNote, operator, operator, operator, operator, closedCells, false},
		{stopclass.ActionResearchNote, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionNoteRemoveMerge, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionProjectOrWide, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionProfileOrProject, operator, operator, operator, operator, closedCells, false},
		{stopclass.ActionProfileTriageKeys, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionSetAutonomy, operator, operator, operator, operator, closedCells, false},
		{stopclass.ActionSetTriageKeys, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionSetOtherKey, operator, orch, orch, operator, openCells, false},
		{stopclass.ActionSetCapacity, operator, orch, orch, operator, openCells, true},
		{stopclass.ActionSetHubWideKey, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionHeddleRule, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionEndReview, operator, operator, operator, operator, closedCells, false},
		{stopclass.ActionAdopt, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionOtherHub, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionOrchChoice, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionChase, none, lym, lym, none, closedCells, false},
		{stopclass.ActionKnockOff, none, none, lym, none, closedCells, false},
		{stopclass.ActionIntake, none, none, lym, none, closedCells, false},
		{stopclass.ActionIntakeByOrch, operator, operator, orch, operator, openCells, true},
		{stopclass.ActionVetIssue, operator, operator, operator, operator, closedCells, false},
		{stopclass.ActionDriftJudge, setting, lym, lym, setting, closedCells, false},
		{stopclass.ActionBeamDrained, none, lym, lym, none, closedCells, false},
		{stopclass.ActionOrchWake, orch, orch, setting, orch, closedCells, false},
		{stopclass.ActionArbiterRuling, none, none, lym, none, closedCells, false},
		{stopclass.ActionHardCapExtend, none, none, lym, none, closedCells, false},
		{stopclass.ActionTacklerHandBack, none, none, lym, none, closedCells, false},
		{stopclass.ActionLandingRerun, none, none, lym, none, closedCells, false},
		{stopclass.ActionNudgeAwait, none, none, lym, none, closedCells, false},
		{stopclass.ActionPiecerStart, none, none, lym, none, closedCells, false},
		{stopclass.ActionPiecerResume, none, none, lym, none, closedCells, false},
		{stopclass.ActionPiecerRespawn, none, none, lym, none, closedCells, false},
		{stopclass.ActionPiecerNudge, none, none, lym, none, closedCells, false},
		{stopclass.ActionPiecerGoto, none, none, lym, none, closedCells, false},
		{stopclass.ActionPiecerHold, none, none, lym, none, closedCells, false},
		{stopclass.ActionTriageAgentStart, none, none, lym, none, closedCells, false},
		{stopclass.ActionTriageAgentDarn, none, none, lym, none, closedCells, false},
		{stopclass.ActionTriageAgentSkip, none, none, lym, none, closedCells, false},
		{stopclass.ActionAutonomyRoute, none, lym, lym, lym, closedCells, false},
		{stopclass.ActionTidyRemoveNote, operator, operator, lym, operator, closedCells, false},
		{stopclass.ActionHeldRoundHold, none, none, lym, none, closedCells, false},
		{stopclass.ActionAnswererStart, none, none, lym, none, closedCells, false},
	}
	for _, tt := range tests {
		t.Run(string(tt.action), func(t *testing.T) {
			t.Parallel()
			if got := stopclass.RowReports(tt.action); got != tt.reports {
				t.Errorf("RowReports(%s) = %t; want %t", tt.action, got, tt.reports)
			}
			byLevel := map[stopclass.Level]stopclass.Verdict{
				stopclass.LevelOff:   tt.off,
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
				for _, overridden := range []stopclass.Verdict{held, operator, orch, lym} {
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
				if got := stopclass.Decide(tt.action, unreadLevel); got != tt.unread {
					t.Errorf("Decide(%s, %s unread) = %s; want %s", tt.action, level, got, tt.unread)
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
		for _, name := range []string{"accept-held", "nope@full", "accept-held@on"} {
			if got, ok := stopclass.ParseCell(name); ok {
				t.Errorf("ParseCell(%q) = %v, true; want false", name, got)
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
		{"Off", "off", stopclass.LevelOff, true},
		{"Halts", "halts", stopclass.LevelHalts, true},
		{"Full", "full", stopclass.LevelFull, true},
		{"EarlierFalse", "false", stopclass.LevelOff, true},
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

// TestLevelAndVerdict_HoldTheirRecordedStrings pins the strings a config level converts from and a halt records.
// It also pins that halts and full are the levels that are on.
func TestLevelAndVerdict_HoldTheirRecordedStrings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"LevelOff", string(stopclass.LevelOff), "off"},
		{"LevelHalts", string(stopclass.LevelHalts), "halts"},
		{"LevelFull", string(stopclass.LevelFull), "full"},
		{"VerdictLym", string(stopclass.VerdictLym), "lym"},
		{"VerdictOrch", string(stopclass.VerdictOrch), "orch"},
		{"VerdictOperator", string(stopclass.VerdictOperator), "operator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("string(%s) = %q; want %q", tt.name, tt.got, tt.want)
			}
		})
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
		level      stopclass.Level
		haltsAtRow int
		lymSettles int
		want       stopclass.Verdict
	}{
		{"ThirdHaltOutranksLymBound", stopclass.ClassAgentFailure, stopclass.LevelFull, 3, 0, operator},
		{"FourthHaltStaysAKnockOff", stopclass.ClassGateAttempts, stopclass.LevelHalts, 4, 3, operator},
		{"ThirdHaltAtLevelOffLeavesLymBound", stopclass.ClassAgentFailure, stopclass.LevelOff, 3, 0, lym},
		{"LymBoundOutranksOrch", stopclass.ClassBoardClaim, stopclass.LevelHalts, 2, 0, lym},
		{"PastLymBoundGoesToOrch", stopclass.ClassBounceBudget, stopclass.LevelFull, 1, 1, orch},
		{"WaitIgnoresHaltCount", stopclass.ClassPause, stopclass.LevelFull, 5, 5, lym},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := stopclass.Settle(tt.class, tt.level, tt.haltsAtRow, tt.lymSettles).Verdict; got != tt.want {
				t.Errorf("Settle(%s, %s, %d, %d).Verdict = %s; want %s",
					tt.class, tt.level, tt.haltsAtRow, tt.lymSettles, got, tt.want)
			}
		})
	}
}
