// bouncerentryrules_test.go tables the steps of the Bouncer's entry, judge-end and settled-verdict rules.

package shedadapters

import (
	"errors"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDecideEntry covers what each state of a call over a settled verdict leads to.
func TestDecideEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bad := errors.New("bad")
	// base has every read made: a judged subject with no settle record and a changed live subject.
	base := func(change func(*entryFacts)) entryFacts {
		facts := entryFacts{
			hasSubject: true, settleRead: true, generationRead: true, judged: true,
			subjectRead: true, subjectFound: true, compared: true,
		}
		change(&facts)
		return facts
	}
	tests := []struct {
		name  string
		facts entryFacts
		want  entryStep
	}{
		{"NoSubjectSeam", entryFacts{}, entryTakeClear},
		{"SettleUnread", entryFacts{hasSubject: true}, entryReadSettle},
		{"SettleUnreadable", base(func(f *entryFacts) { f.settleErr = bad }), entryFailSettle},
		{"SettleFound", base(func(f *entryFacts) { f.settleFound = true }), entryReadLive},
		{"LiveRecord", base(func(f *entryFacts) { f.settleFound, f.liveRead, f.live = true, true, true }), entryTakeLiveGeneration},
		{"DeadRecord", base(func(f *entryFacts) { f.settleFound, f.liveRead = true, true }), entryTakeReplay},
		{"GenerationUnread", base(func(f *entryFacts) { f.generationRead = false }), entryReadGeneration},
		{"GenerationUnreadable", base(func(f *entryFacts) { f.generationErr = bad }), entryFailGeneration},
		{"NoJudgedSubject", base(func(f *entryFacts) { f.judged = false }), entryTakeClear},
		{"SubjectUnread", base(func(f *entryFacts) { f.subjectRead = false }), entryReadSubject},
		{"SubjectFails", base(func(f *entryFacts) { f.subjectErr = bad }), entryFailSubject},
		{"NoLiveSubject", base(func(f *entryFacts) { f.subjectFound = false }), entryTakeClear},
		{"Uncompared", base(func(f *entryFacts) { f.compared = false }), entryCompareSubject},
		{"CompareFails", base(func(f *entryFacts) { f.compareErr = bad }), entryFailCompare},
		{"UnchangedSubject", base(func(f *entryFacts) { f.unchanged = true }), entryTakeHarvest},
		{"ChangedSubject", base(func(*entryFacts) {}), entryTakeChangedGeneration},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideEntry(tt.facts); got != tt.want {
				t.Errorf("decideEntry(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideJudgeEnd covers what each ending of a judge run comes to.
func TestDecideJudgeEnd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	bad := errors.New("bad")
	tests := []struct {
		name  string
		facts judgeEndFacts
		want  judgeEndStep
	}{
		{"RecordedOverAFailedRun", judgeEndFacts{recorded: true, runErr: bad}, judgeEndSettle},
		{"RunFailed", judgeEndFacts{runErr: bad}, judgeEndRunFailed},
		{"Died", judgeEndFacts{outcome: shuttleengine.OutcomeDied}, judgeEndDied},
		{"APIError", judgeEndFacts{outcome: shuttleengine.OutcomeAPIError}, judgeEndDied},
		{"TimedOut", judgeEndFacts{outcome: shuttleengine.OutcomeTimeout}, judgeEndIncomplete},
		{"DoneUnparsed", judgeEndFacts{outcome: shuttleengine.OutcomeDone}, judgeEndUnparsed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideJudgeEnd(tt.facts); got != tt.want {
				t.Errorf("decideJudgeEnd(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

// TestDecideSettleVerdict covers how each verdict settles, the narrowing of CIRCLING included.
func TestDecideSettleVerdict(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// base is a CIRCLING round at the checkpoint with every read made and no decision file.
	base := func(change func(*settleVerdictFacts)) settleVerdictFacts {
		facts := settleVerdictFacts{
			verdict: verdictCircling, round: 3, checkpoint: 3,
			decisionRead: true, evidenceRead: true, evidenced: true,
		}
		change(&facts)
		return facts
	}
	tests := []struct {
		name  string
		facts settleVerdictFacts
		want  settleVerdictStep
	}{
		{"Converged", settleVerdictFacts{verdict: verdictConverged}, settleVerdictDone},
		{"Continue", settleVerdictFacts{verdict: verdictContinue}, settleVerdictUnconverged},
		{"Unrecognized", settleVerdictFacts{verdict: "OTHER"}, settleVerdictUnrecognized},
		{"DecisionUnread", base(func(f *settleVerdictFacts) { f.decisionRead = false }), settleVerdictReadDecision},
		{"DecisionUnreadable", base(func(f *settleVerdictFacts) { f.round, f.decisionErr = 2, errors.New("bad") }), settleVerdictUnconverged},
		{"DecisionRecorded", base(func(f *settleVerdictFacts) { f.round, f.decisionExists = 2, true }), settleVerdictUnconverged},
		{"BelowCheckpoint", base(func(f *settleVerdictFacts) { f.round = 2 }), settleVerdictNarrowEarly},
		{"EvidenceUnread", base(func(f *settleVerdictFacts) { f.evidenceRead = false }), settleVerdictReadEvidence},
		{"NoEvidence", base(func(f *settleVerdictFacts) { f.evidenced = false }), settleVerdictNarrowUnevidenced},
		{"CirclingStands", base(func(*settleVerdictFacts) {}), settleVerdictUnconverged},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := decideSettleVerdict(tt.facts); got != tt.want {
				t.Errorf("decideSettleVerdict(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
