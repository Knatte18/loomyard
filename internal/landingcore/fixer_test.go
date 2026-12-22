// fixer_test.go checks the merge fixer's choices over made-up facts.

package landingcore_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNextFixStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.FixFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.FixStep
	}{
		{"undecodable record halts", facts{Undecodable: true}, landingcore.FixHaltRecord},
		{"accepted halt is cleared", facts{ReviewCapped: true, Accepted: true}, landingcore.FixClearHalt},
		{"capped halt reviews afresh", facts{ReviewCapped: true}, landingcore.FixClearReviews},
		{"then the gate", facts{}, landingcore.FixGate},

		{"joined batch stands down", facts{Last: landingcore.FixGate, Joined: true}, landingcore.FixStandDown},
		{"halting gate", facts{Last: landingcore.FixGate, Halting: true}, landingcore.FixHaltGate},
		{"pass checks the tree", facts{Last: landingcore.FixGate, GatePassed: true, Cap: 2}, landingcore.FixCleanTree},
		{"clean pass is judged", facts{Last: landingcore.FixCleanTree, GatePassed: true, Cap: 2}, landingcore.FixJudge},
		{"pending findings run the fixer", facts{Last: landingcore.FixCleanTree, GatePassed: true, PendingReview: true, Cap: 2}, landingcore.FixRun},
		{"failure with turns left", facts{Last: landingcore.FixGate, Cap: 2}, landingcore.FixRun},
		{"failure with none left", facts{Last: landingcore.FixGate, Spent: 2, Cap: 2}, landingcore.FixEndSpent},
		{"spent on an earlier failure", facts{Last: landingcore.FixGate, Spent: 2, Cap: 2, Judged: true}, landingcore.FixEndSpentRepaired},
		{"charged since judged", facts{Last: landingcore.FixGate, Spent: 2, Cap: 2, Judged: true, ChargedSinceJudged: true}, landingcore.FixEndSpent},

		{"spent halt names commits", facts{Last: landingcore.FixEndSpent}, landingcore.FixNameCommits},
		{"no turn ended", facts{Last: landingcore.FixEndSpent, NoFixerHead: true}, landingcore.FixNoCommits},
		{"empty range", facts{Last: landingcore.FixEndSpent, FixerHeadIsBaseline: true}, landingcore.FixNoCommits},

		{"landed run runs no fixer", facts{Last: landingcore.FixRun, Landed: true}, landingcore.FixStandDown},
		{"fixer spawns", facts{Last: landingcore.FixRun}, landingcore.FixSpawn},
		{"first spawn keeps a baseline", facts{Last: landingcore.FixSpawn, NoBaseline: true}, landingcore.FixReadBaseline},
		{"fixed drops pending findings", facts{Last: landingcore.FixRan, Fixed: true, PendingReview: true}, landingcore.FixDropFindings},
		{"fixed is judged", facts{Last: landingcore.FixRan, Fixed: true}, landingcore.FixJudge},
		{"spent session", facts{Last: landingcore.FixRan, TurnsSpent: true}, landingcore.FixEndSpent},
		{"other end halts", facts{Last: landingcore.FixRan}, landingcore.FixHaltEnd},

		{"fixer never ran", facts{Last: landingcore.FixJudge, NoBaseline: true}, landingcore.FixDone},
		{"baseline is the head", facts{Last: landingcore.FixReadHead, BaselineIsHead: true}, landingcore.FixLetThrough},
		{"within the caps", facts{Last: landingcore.FixReadChange, WithinCaps: true}, landingcore.FixLetThrough},
		{"reviewed at head", facts{Last: landingcore.FixReadChange, ReviewedAtHead: true}, landingcore.FixLetThrough},
		{"accepted at head", facts{Last: landingcore.FixReadChange, Accepted: true, AcceptedAtHead: true}, landingcore.FixLetThrough},
		{"stale acceptance", facts{Last: landingcore.FixReadChange, Accepted: true}, landingcore.FixResetAcceptance},
		{"over the caps", facts{Last: landingcore.FixReadChange}, landingcore.FixReviewDue},
		{"landed run runs no review", facts{Last: landingcore.FixReviewDue, Landed: true}, landingcore.FixStandDown},
		{"approved", facts{Last: landingcore.FixRunReview, ReviewApproved: true}, landingcore.FixApprove},
		{"review changed the branch", facts{Last: landingcore.FixRunReview, ReviewChanged: true}, landingcore.FixHaltChanged},
		{"out of rounds", facts{Last: landingcore.FixRunReview, ReviewRejected: true, Rounds: 2, RoundCap: 2}, landingcore.FixHaltCapped},
		{"rejected goes to the fixer", facts{Last: landingcore.FixRunReview, ReviewRejected: true, Rounds: 1, RoundCap: 2}, landingcore.FixRefix},
		{"no verdict reviews again", facts{Last: landingcore.FixRunReview, Rounds: 1, RoundCap: 2}, landingcore.FixReviewAgain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NextFixStep(tt.facts); got != tt.want {
				t.Errorf("NextFixStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestFixerTurn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.FixerTurnFacts
	type answer = landingcore.FixerTurnAnswer
	tests := []struct {
		name  string
		facts facts
		want  answer
	}{
		{"long turn", facts{OverTime: true, TimeoutKey: "key"}, answer{Step: landingcore.TurnHaltTimeout, Findings: "the fixer's turn ran past key"}},
		{"turn in time", facts{}, answer{Step: landingcore.TurnReadTree}},
		{"clean tree", facts{Stage: landingcore.TurnTreeRead}, answer{Step: landingcore.TurnReadReport}},
		{"dirty with a turn left", facts{Stage: landingcore.TurnTreeRead, Dirty: true, Spent: 1, Cap: 2}, answer{Step: landingcore.TurnRepromptDirty}},
		{"dirty with none", facts{Stage: landingcore.TurnTreeRead, Dirty: true, Spent: 2, Cap: 2}, answer{Step: landingcore.TurnHaltDirty}},
		{"no report", facts{Stage: landingcore.TurnReportRead, NoReport: true}, answer{Step: landingcore.TurnHaltNoReport}},
		{"escalate", facts{Stage: landingcore.TurnReportRead, Escalate: true}, answer{Step: landingcore.TurnHaltEscalate}},
		{"fixed report", facts{Stage: landingcore.TurnReportRead}, answer{Step: landingcore.TurnRunGate}},
		{"gate halting", facts{Stage: landingcore.TurnGateRan, GateHalts: true}, answer{Step: landingcore.TurnHaltGate}},
		{"gate pass", facts{Stage: landingcore.TurnGateRan, GatePassed: true}, answer{Step: landingcore.TurnPass}},
		{"gate fails with none left", facts{Stage: landingcore.TurnGateRan, Spent: 2, Cap: 2}, answer{Step: landingcore.TurnHaltSpent}},
		{"gate fails with a turn left", facts{Stage: landingcore.TurnGateRan, Spent: 1, Cap: 2}, answer{Step: landingcore.TurnRepromptGate}},

		{"halted session", facts{Stage: landingcore.SessionEnded, Halted: true}, answer{Step: landingcore.SessionHalted}},
		{"fixed session", facts{Stage: landingcore.SessionEnded, Passed: true}, answer{Step: landingcore.SessionFixed}},
		{"timed out session", facts{Stage: landingcore.SessionEnded, TimedOut: true}, answer{Step: landingcore.SessionTimedOut}},
		{"silent session", facts{Stage: landingcore.SessionEnded}, answer{Step: landingcore.SessionNoReport}},
		{"remote still", facts{Stage: landingcore.SessionRemoteRead}, answer{Step: landingcore.SessionRemoteStill}},
		{"remote deleted", facts{Stage: landingcore.SessionRemoteRead, Moved: true, Deleted: true}, answer{Step: landingcore.SessionPushed}},
		{"remote moved", facts{Stage: landingcore.SessionRemoteRead, Moved: true}, answer{Step: landingcore.SessionReadHeld}},
		{"head holds the tip", facts{Stage: landingcore.SessionHeldRead, HeadHolds: true}, answer{Step: landingcore.SessionRemoteHeld}},
		{"head lacks the tip", facts{Stage: landingcore.SessionHeldRead}, answer{Step: landingcore.SessionPushed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.FixerTurn(tt.facts); got != tt.want {
				t.Errorf("FixerTurn(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestJudgeFixReview(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.FixReviewFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.FixReviewEnd
	}{
		{"dirty tree", facts{Dirty: true, TimedOut: true}, landingcore.ReviewChanged},
		{"moved head", facts{HeadMoved: true}, landingcore.ReviewChanged},
		{"timeout", facts{TimedOut: true}, landingcore.ReviewNoVerdict},
		{"report due", facts{}, landingcore.ReviewReadReport},
		{"parse error", facts{ReportRead: true, ParseFailed: true}, landingcore.ReviewNoVerdict},
		{"approved", facts{ReportRead: true, Approved: true}, landingcore.ReviewApproved},
		{"rejected", facts{ReportRead: true}, landingcore.ReviewRejected},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.JudgeFixReview(tt.facts); got != tt.want {
				t.Errorf("JudgeFixReview(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestFixReviewAcceptance(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.AcceptFacts
	type answer = landingcore.AcceptAnswer
	tests := []struct {
		name  string
		facts facts
		want  answer
	}{
		{"not halted", facts{NotHalted: "not halted"}, answer{Step: landingcore.AcceptRefused, Refusal: "not halted"}},
		{"already accepted", facts{ReviewCapped: true, Accepted: true}, answer{Step: landingcore.AcceptNothing}},
		{"reads first", facts{ReviewCapped: true}, answer{Step: landingcore.AcceptReadDescription}},
		{"section absent", facts{ReviewCapped: true, DescriptionRead: true}, answer{Step: landingcore.AcceptAppend}},
		{"section present", facts{ReviewCapped: true, DescriptionRead: true, SectionPresent: true}, answer{Step: landingcore.AcceptRecord}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.FixReviewAcceptance(tt.facts); got != tt.want {
				t.Errorf("FixReviewAcceptance(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}
