// stopclass_test.go pins each class's verdicts and bound per autonomy level and halt count, and Settle's reading order.
// It also pins the strings of the levels and verdicts, which levels are on, and the stamps that read as a level.

package stopclass_test

import (
	"slices"
	"strings"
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

// TestDecide_ActionRows pins every action row's verdict at each level and the verdict of an unread level.
// It fails on an action the table holds that tests lacks, and on one tests lists that the table lacks.
func TestDecide_ActionRows(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		held    = stopclass.VerdictHeld
		setting = stopclass.VerdictSetting
		none    = stopclass.VerdictNone
	)
	tests := []struct {
		action           stopclass.Action
		off, halts, full stopclass.Verdict
		unread           stopclass.Verdict
	}{
		{stopclass.ActionResume, operator, orch, orch, operator},
		{stopclass.ActionDecisionAdd, operator, orch, orch, operator},
		{stopclass.ActionDesignQuestion, operator, orch, orch, operator},
		{stopclass.ActionAcceptClean, operator, orch, orch, operator},
		{stopclass.ActionAcceptHeld, operator, orch, held, held},
		{stopclass.ActionBudgetAccept, none, lym, none, none},
		{stopclass.ActionScopeNote, operator, operator, orch, operator},
		{stopclass.ActionCancel, operator, operator, operator, operator},
		{stopclass.ActionHold, orch, orch, orch, orch},
		{stopclass.ActionDarnFromTriage, operator, operator, lym, operator},
		{stopclass.ActionDarnFromNote, operator, operator, lym, operator},
		{stopclass.ActionReleaseDraft, operator, operator, lym, operator},
		{stopclass.ActionQueueMove, operator, operator, operator, operator},
		{stopclass.ActionPromoteSketch, operator, orch, orch, operator},
		{stopclass.ActionDiscussion, setting, lym, lym, setting},
		{stopclass.ActionRaddleProposal, setting, lym, lym, setting},
		{stopclass.ActionMotifFromNote, operator, operator, lym, operator},
		{stopclass.ActionProjectOrWide, operator, operator, operator, operator},
		{stopclass.ActionProfileOrProject, operator, operator, operator, operator},
		{stopclass.ActionSetAutonomy, operator, operator, operator, operator},
		{stopclass.ActionSetTriageKeys, operator, operator, operator, operator},
		{stopclass.ActionSetOtherKey, operator, orch, orch, operator},
		{stopclass.ActionSetHubWideKey, operator, operator, operator, operator},
		{stopclass.ActionEndReview, operator, operator, operator, operator},
		{stopclass.ActionChase, none, lym, lym, none},
		{stopclass.ActionKnockOff, none, none, lym, none},
		{stopclass.ActionIntake, none, none, lym, none},
		{stopclass.ActionDriftJudge, setting, lym, lym, setting},
		{stopclass.ActionBeamDrained, none, lym, lym, none},
		{stopclass.ActionSlackOperatorOnly, none, lym, lym, none},
		{stopclass.ActionOrchWake, orch, orch, setting, orch},
		{stopclass.ActionArbiterRuling, none, none, lym, none},
		{stopclass.ActionHardCapExtend, none, none, lym, none},
		{stopclass.ActionTacklerHandBack, none, none, lym, none},
		{stopclass.ActionLandingRerun, none, none, lym, none},
		{stopclass.ActionPiecerStart, none, none, lym, none},
		{stopclass.ActionPiecerResume, none, none, lym, none},
		{stopclass.ActionPiecerRespawn, none, none, lym, none},
		{stopclass.ActionPiecerNudge, none, none, lym, none},
		{stopclass.ActionPiecerGoto, none, none, lym, none},
		{stopclass.ActionPiecerHold, none, none, lym, none},
		{stopclass.ActionTriageAgentStart, none, none, lym, none},
		{stopclass.ActionTriageAgentDarn, none, none, lym, none},
		{stopclass.ActionTriageAgentSkip, none, none, lym, none},
		{stopclass.ActionAutonomyRoute, none, lym, lym, lym},
		{stopclass.ActionTidyRemoveNote, operator, operator, lym, operator},
		{stopclass.ActionHeldRoundHold, none, none, lym, none},
	}
	for _, tt := range tests {
		t.Run(string(tt.action), func(t *testing.T) {
			t.Parallel()
			byLevel := map[stopclass.Level]stopclass.Verdict{
				stopclass.LevelOff:   tt.off,
				stopclass.LevelHalts: tt.halts,
				stopclass.LevelFull:  tt.full,
			}
			for level, want := range byLevel {
				if got := stopclass.Decide(tt.action, level, true); got != want {
					t.Errorf("Decide(%s, %s, true) = %s; want %s", tt.action, level, got, want)
				}
				if got := stopclass.Decide(tt.action, level, false); got != tt.unread {
					t.Errorf("Decide(%s, %s, false) = %s; want %s", tt.action, level, got, tt.unread)
				}
			}
		})
	}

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

// TestRenderActionsAt pins one level's column.
// It checks the header, a row the orch or the operator takes, and the rows lym takes, which it leaves out.
func TestRenderActionsAt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	keys := map[stopclass.SettingKey]string{}
	for _, key := range []stopclass.SettingKey{
		stopclass.KeyAutonomy, stopclass.KeyTriageCadence, stopclass.KeyTriageTypes, stopclass.KeyTriageBatchMin,
		stopclass.KeyTriageBatchCount, stopclass.KeyDiscussionInteractive, stopclass.KeyRaddleAutoApprove,
		stopclass.KeyDriftJudgeAskParent, stopclass.KeyOrchWakeBatched, stopclass.KeyReportBatchMin,
	} {
		keys[key] = "key." + string(key)
	}
	tests := []struct {
		level stopclass.Level
		// lines are the lines the table must hold, and gone the row texts it must leave out.
		lines []string
		gone  []string
	}{
		{
			level: stopclass.LevelOff,
			lines: []string{
				"| Action | off |",
				"| --- | --- |",
				"| hold a run with `lym tender pause --hold` | orch |",
				"| run a Discussion with no operator interview; key.discussion-interactive decides at the level off | setting: key.discussion-interactive |",
			},
			gone: []string{"chase the orch over an unsettled stall", "a piecer resumes a run"},
		},
		{
			level: stopclass.LevelHalts,
			lines: []string{"| Action | halts |", "| give a run up with `lym batten cancel` | operator |"},
			gone:  []string{"chase the orch over an unsettled stall", "run a Discussion with no operator interview", "the arbiter accepts a review round"},
		},
		{
			level: stopclass.LevelFull,
			lines: []string{
				"| Action | full |",
				"| accept a review round over an open BLOCKING finding, a red gate or an input that could not be read | held |",
				"| deliver a run event of a batchable class to the orch: at once, or in the batched report when key.orch-wake-batched lists its class | setting: key.orch-wake-batched |",
			},
			gone: []string{"a piecer resumes a run", "post a stall still standing after its chase", "the arbiter accepts a review round"},
		},
	}
	for _, tt := range tests {
		t.Run(string(tt.level), func(t *testing.T) {
			t.Parallel()
			got := stopclass.RenderActionsAt(keys, tt.level)
			held := strings.Split(got, "\n")
			for _, line := range tt.lines {
				if !slices.Contains(held, line) {
					t.Errorf("RenderActionsAt(%s) lacks the line %q:\n%s", tt.level, line, got)
				}
			}
			for _, text := range tt.gone {
				if strings.Contains(got, text) {
					t.Errorf("RenderActionsAt(%s) holds the row %q, which the orch takes no step on:\n%s", tt.level, text, got)
				}
			}
		})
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
