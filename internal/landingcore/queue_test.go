// queue_test.go checks the landing queue's choices over made-up facts.

package landingcore_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJoinChoice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.JoinFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.JoinAnswer
	}{
		{"no queue writes none", facts{Squash: true, MergeInMode: "merge-in"}, landingcore.JoinAnswer{}},
		{"squashing hub writes a squash entry", facts{QueueWired: true, Squash: true, MergeInMode: "merge-in"}, landingcore.JoinAnswer{Writes: true}},
		{"GitHub landing writes none", facts{QueueWired: true, NeedsGitHub: true, Squash: true, MergeInMode: "merge-in"}, landingcore.JoinAnswer{}},
		{"failed need read writes none", facts{QueueWired: true, NeedsGitHubFailed: true, Squash: true, MergeInMode: "merge-in"}, landingcore.JoinAnswer{}},
		{"merge-in lands a true merge", facts{QueueWired: true, Squash: true, Mode: "merge-in", MergeInMode: "merge-in"}, landingcore.JoinAnswer{Writes: true, TrueMerge: true}},
		{"no squash lands a true merge", facts{QueueWired: true, MergeInMode: "merge-in"}, landingcore.JoinAnswer{Writes: true, TrueMerge: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.JoinChoice(tt.facts); got != tt.want {
				t.Errorf("JoinChoice(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestHeldLandingCommit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.HeldLandingFacts
	tests := []struct {
		name     string
		facts    facts
		want     string
		own      bool
		wantBase string
	}{
		{"entry commit on the parent wins", facts{EntryCommit: "e", EntryOnParent: true, Newest: "n", NewestFound: true}, "e", true, "e^1"},
		{"then the newest landing", facts{EntryCommit: "e", Newest: "n", NewestFound: true}, "n", true, "n^1"},
		{"then the parent head, not own", facts{ParentHead: "h"}, "h", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, own := landingcore.HeldLandingCommit(tt.facts)
			if got != tt.want || own != tt.own {
				t.Errorf("HeldLandingCommit(%+v) = %q, %v; want %q, %v", tt.facts, got, own, tt.want, tt.own)
			}
			if base := landingcore.HeldLandingBase(got, own); base != tt.wantBase {
				t.Errorf("HeldLandingBase(%q, %v) = %q; want %q", got, own, base, tt.wantBase)
			}
		})
	}
}

func TestNextLeadStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.LeadFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.LeadStep
	}{
		{"starts by reading held", facts{}, landingcore.LeadReadHeld},
		{"held work lands held", facts{Last: landingcore.LeadReadHeld, Held: true}, landingcore.LeadLandHeld},
		{"then the merge check", facts{Last: landingcore.LeadReadHeld}, landingcore.LeadCheckMerge},
		{"a merge seam is read", facts{Last: landingcore.LeadCheckMerge, MergeSeam: true}, landingcore.LeadReadMergeClean},
		{"no merge seam takes the batch", facts{Last: landingcore.LeadCheckMerge}, landingcore.LeadTakeBatch},
		{"a conflict frees the lock", facts{Last: landingcore.LeadReadMergeClean}, landingcore.LeadFreeLock},
		{"a clean merge takes the batch", facts{Last: landingcore.LeadReadMergeClean, Clean: true}, landingcore.LeadTakeBatch},
		{"one run lands alone", facts{Last: landingcore.LeadTakeBatch, Members: 1}, landingcore.LeadAlone},
		{"two runs are led", facts{Last: landingcore.LeadTakeBatch, Members: 2}, landingcore.LeadBatch},
		{"a joining run repeats the lead", facts{Last: landingcore.LeadBatch, Joined: true}, landingcore.LeadReadHeld},
		{"otherwise the lead settles", facts{Last: landingcore.LeadBatch}, landingcore.LeadSettle},
		{"a baseline is a fixer change", facts{Last: landingcore.LeadReadAttempts, FixerBaseline: true}, landingcore.LeadChangeHeld},
		{"an undecodable record is one too", facts{Last: landingcore.LeadReadAttempts, AttemptUndecoded: true}, landingcore.LeadChangeHeld},
		{"an empty record holds none", facts{Last: landingcore.LeadReadAttempts}, landingcore.LeadNoChange},
		{"an open entry is kept out", facts{Last: landingcore.LeadReadEntry, EntryFound: true}, landingcore.LeadKeepOut},
		{"an outcome stays", facts{Last: landingcore.LeadReadEntry, EntryFound: true, EntryHasOutcome: true}, landingcore.LeadLeaveEntry},
		{"no entry is left", facts{Last: landingcore.LeadReadEntry}, landingcore.LeadLeaveEntry},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NextLeadStep(tt.facts); got != tt.want {
				t.Errorf("NextLeadStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestGateWatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.GateWatchFacts
	type answer = landingcore.GateWatchAnswer
	young := func(members int) facts {
		return facts{QueueWired: true, Members: members, Window: time.Minute, SleepWired: true, BatchSize: 3}
	}
	tests := []struct {
		name  string
		facts facts
		want  answer
	}{
		{"no queue marks nothing", facts{Members: 2}, answer{}},
		{"no batch marks nothing", facts{QueueWired: true}, answer{}},
		{"a young batch is watched", young(2), answer{Marks: true, Watches: true}},
		{"a lone leader follows its head", young(1), answer{Marks: true, Watches: true, FollowsHead: true}},
		{"a full batch is only marked", young(3), answer{Marks: true}},
		{"no window is only marked", facts{QueueWired: true, Members: 2, SleepWired: true, BatchSize: 3}, answer{Marks: true}},
		{"no sleeper is only marked", facts{QueueWired: true, Members: 2, Window: time.Minute, BatchSize: 3}, answer{Marks: true}},
		{"a moved head rewrites the entry", facts{EntryFound: true}, answer{Follows: true, MovesEntry: true}},
		{"a current entry stays", facts{EntryFound: true, HeadIsEntry: true}, answer{Follows: true}},
		{"a joiner stops a failed gate", facts{Joiner: true, GateFailed: true}, answer{Stops: true}},
		{"a passed gate keeps its verdict", facts{Joiner: true}, answer{}},
		{"a cancelled call is no stop", facts{Joiner: true, GateFailed: true, ContextDone: true}, answer{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.GateWatch(tt.facts); got != tt.want {
				t.Errorf("GateWatch(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestBisectionStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.BisectionFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.BisectionAction
	}{
		{"a passing prefix", facts{Passed: true}, landingcore.BisectPassed},
		{"a failing prefix", facts{}, landingcore.BisectFailed},
		{"an unjudged gate halts", facts{Unjudged: true}, landingcore.BisectHaltUnjudged},
		{"budgets give up the batch", facts{BudgetOnly: true}, landingcore.BisectGiveUp},
		{"no passing prefix fails the leader", facts{Stage: landingcore.BisectionSettled}, landingcore.BisectFailLeader},
		{"a passing prefix lands", facts{Stage: landingcore.BisectionSettled, Passing: 1}, landingcore.BisectLandPrefix},
		{"spent attempts end", facts{Stage: landingcore.BisectionCulprit, Spent: 2, FixAttempts: 2}, landingcore.BisectEndSpent},
		{"an attempt left runs the fixer", facts{Stage: landingcore.BisectionCulprit, Spent: 1, FixAttempts: 2}, landingcore.BisectRunFixer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.BisectionStep(tt.facts).Action; got != tt.want {
				t.Errorf("BisectionStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestPrefixLanding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PrefixFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.PrefixAction
	}{
		{"the leader reads its head", facts{Leader: true}, landingcore.PrefixReadAtHead},
		{"a member reads whether it stands", facts{}, landingcore.PrefixReadStands},
		{"a left-out member is not read", facts{LeftOut: true}, landingcore.PrefixLeaveOut},
		{"a standing run stays", facts{StandsRead: true, Stands: true}, landingcore.PrefixProceed},
		{"a moved run is left out", facts{Leader: true, StandsRead: true}, landingcore.PrefixLeaveOut},
		{"a run left out rebuilds", facts{Stage: landingcore.PrefixMembers, AnyLeftOut: true}, landingcore.PrefixRebuild},
		{"all standing goes on", facts{Stage: landingcore.PrefixMembers}, landingcore.PrefixProceed},
		{"a moved parent rebuilds", facts{Stage: landingcore.PrefixHead, Head: "h", Base: "b"}, landingcore.PrefixRebuild},
		{"a parent at base goes on", facts{Stage: landingcore.PrefixHead, Head: "b", Base: "b"}, landingcore.PrefixProceed},
		{"a guard refusal is stuck", facts{Stage: landingcore.PrefixMove, Refused: true, Failed: true}, landingcore.PrefixStuckDirtyParent},
		{"a move error fails", facts{Stage: landingcore.PrefixMove, Failed: true}, landingcore.PrefixFail},
		{"no move rebuilds", facts{Stage: landingcore.PrefixMove}, landingcore.PrefixRebuild},
		{"a move goes on", facts{Stage: landingcore.PrefixMove, Moved: true}, landingcore.PrefixProceed},
		{"the hand-off writes the ledger", facts{Stage: landingcore.PrefixLedger, HandOffLedger: true}, landingcore.PrefixWriteLedger},
		{"otherwise none is written", facts{Stage: landingcore.PrefixLedger}, landingcore.PrefixSkipLedger},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.PrefixLanding(tt.facts).Action; got != tt.want {
				t.Errorf("PrefixLanding(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestGatherStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.GatherFacts
	type answer = landingcore.GatherAnswer
	end := answer{Action: landingcore.GatherEnd}
	on := answer{Action: landingcore.GatherProceed}
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	start := facts{Window: time.Minute, RunsWired: true, QueueWired: true, MemberSeams: true, BatchSize: 2}
	noWindow, noRuns, alone := start, start, start
	noWindow.Window, noRuns.RunsWired, alone.BatchSize = 0, false, 1
	run := facts{Stage: landingcore.GatherRunCheck, SameParent: true, Running: true, PastReview: true, Known: true, Now: now, Left: time.Minute, Deadline: now.Add(time.Minute)}
	queued, late, early := run, run, run
	queued.HasEntry, late.Left, early.PastReview = true, 2*time.Minute, false
	sleep := func(due, waited []string, prior, left time.Duration) facts {
		return facts{Stage: landingcore.GatherPause, Due: due, WaitedFor: waited, PriorPause: prior, Now: now, Deadline: now.Add(left)}
	}
	a := []string{"a"}
	tests := []struct {
		name  string
		facts facts
		want  answer
	}{
		{"a run with its seams waits", start, on},
		{"no window skips", noWindow, end},
		{"no runs seam skips", noRuns, end},
		{"a batch of one skips", alone, end},
		{"the deadline ends", facts{Stage: landingcore.GatherClock, Now: now, Deadline: now}, end},
		{"a gone entry ends", facts{Stage: landingcore.GatherOwnEntry}, end},
		{"an outcome ends", facts{Stage: landingcore.GatherOwnEntry, Found: true, HasOutcome: true}, end},
		{"another open entry may count", facts{Stage: landingcore.GatherOtherEntry}, on},
		{"a full batch ends", facts{Stage: landingcore.GatherCount, Queued: 2, BatchSize: 2}, end},
		{"a run arriving by the deadline is due", run, on},
		{"a run with an entry is not", queued, end},
		{"a late run is not", late, end},
		{"a run before review is not", early, end},
		{"no run due ends", facts{Stage: landingcore.GatherDue}, end},
		{"a pause ends", facts{Stage: landingcore.GatherPause, Paused: true, Due: a}, end},
		{"a new set polls at the base", sleep(a, nil, 0, time.Hour), answer{Action: landingcore.GatherSleep, Pause: 5 * time.Second, Sleep: 5 * time.Second, DueChanged: true}},
		{"an unchanged set doubles", sleep(a, a, 5*time.Second, time.Hour), answer{Action: landingcore.GatherSleep, Pause: 10 * time.Second, Sleep: 10 * time.Second}},
		{"up to the ceiling", sleep(a, a, 20*time.Second, time.Hour), answer{Action: landingcore.GatherSleep, Pause: 30 * time.Second, Sleep: 30 * time.Second}},
		{"never past the deadline", sleep(a, a, 20*time.Second, time.Second), answer{Action: landingcore.GatherSleep, Pause: 30 * time.Second, Sleep: time.Second}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.GatherStep(tt.facts); got != tt.want {
				t.Errorf("GatherStep(%+v) = %+v; want %+v", tt.facts, got, tt.want)
			}
		})
	}
}
