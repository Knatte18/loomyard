// owner_test.go checks the owner, lock recheck, pre-verify and hand-off choices over made-up facts.

package landingcore_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestOwnerCheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.OwnerFacts
	type answer = landingcore.OwnerAnswer
	gone := errors.New("gone")
	away := []string{"box", "other"}
	verdict := landingcore.Stop{Kind: landingcore.StopStuck, Reason: "stopped"}
	tests := []struct {
		name  string
		facts facts
		want  answer
		kind  landingcore.StopKind
		names []string
	}{
		{"held work goes to the reconcile alone", facts{Held: true, ReconcileWired: true}, answer{Step: landingcore.OwnerReconcileOnly}, 0, nil},
		{"reconcile is read first", facts{ReconcileWired: true, ParentWired: true}, answer{Step: landingcore.OwnerReadReconcile}, 0, nil},
		{"then the parent", facts{ParentWired: true}, answer{Step: landingcore.OwnerReadParent}, 0, nil},
		{"nothing to read goes on", facts{}, answer{Step: landingcore.OwnerGoOn}, 0, nil},
		{"unreachable origin is transient", facts{Last: landingcore.OwnerReadReconcile, Unreachable: true}, answer{Step: landingcore.OwnerEnd}, landingcore.StopTransient, []string{"origin was unreachable"}},
		{"reached origin is judged", facts{Last: landingcore.OwnerReadReconcile}, answer{Step: landingcore.OwnerJudgeReconcile}, 0, nil},
		{"reconcile verdict ends the call", facts{Last: landingcore.OwnerJudgeReconcile, Reconcile: verdict}, answer{Step: landingcore.OwnerEnd}, landingcore.StopStuck, []string{"stopped"}},
		{"owned elsewhere with a hand-over reads the subject", facts{Last: landingcore.OwnerJudgeReconcile, ElsewhereOwners: away, HandOverWired: true, ParentWired: true}, answer{Step: landingcore.OwnerReadSubject}, 0, nil},
		{"the first owner takes the run, under the slug", facts{Last: landingcore.OwnerReadSubject, Slug: "task", ElsewhereOwners: away, HandOverWired: true}, answer{Step: landingcore.OwnerHandOver, Owner: "box", Subject: "task"}, 0, nil},
		{"unreadable parent owner halts", facts{Last: landingcore.OwnerReadParent, ParentWired: true, ParentError: gone, Rerun: "rerun it"}, answer{Step: landingcore.OwnerEnd}, landingcore.StopHalt, []string{"gone", "rerun it"}},
		{"parent here goes on", facts{Last: landingcore.OwnerReadParent, ParentWired: true, ParentHere: true}, answer{Step: landingcore.OwnerGoOn}, 0, nil},
		{"parent elsewhere reads the subject", facts{Last: landingcore.OwnerReadParent, ParentWired: true}, answer{Step: landingcore.OwnerReadSubject}, 0, nil},
		{"parent elsewhere names both adopts", facts{Last: landingcore.OwnerReadSubject, Slug: "task", RootSubject: "root", ParentWired: true, ParentOwner: "box"}, answer{Step: landingcore.OwnerEnd}, landingcore.StopHalt, []string{"lym adopt root", `lym adopt task" on machine "box"`}},
		{"run elsewhere names its adopt", facts{Last: landingcore.OwnerReadSubject, Slug: "task", Subject: "beam", ElsewhereOwners: away}, answer{Step: landingcore.OwnerEnd}, landingcore.StopHalt, []string{`lym adopt beam" here`}},
		{"both elsewhere adopt together", facts{Last: landingcore.OwnerReadSubject, Slug: "task", ElsewhereOwners: away, ParentWired: true, ParentSlug: "up", ParentOwner: "far"}, answer{Step: landingcore.OwnerEnd}, landingcore.StopHalt, []string{`the parent pair "up"`, "lym adopt up task"}},

		{"no owner seam goes on", facts{Last: landingcore.OwnerStartHandedOver}, answer{Step: landingcore.OwnerGoOn}, 0, nil},
		{"skipped pushes read no owner", facts{Last: landingcore.OwnerStartHandedOver, ElsewhereWired: true, PushSkipped: true}, answer{Step: landingcore.OwnerGoOn}, 0, nil},
		{"the owner is read", facts{Last: landingcore.OwnerStartHandedOver, ElsewhereWired: true}, answer{Step: landingcore.OwnerReadElsewhere}, 0, nil},
		{"unread owner fails", facts{Last: landingcore.OwnerReadElsewhere, ElsewhereFailed: true}, answer{Step: landingcore.OwnerFailElsewhere}, 0, nil},
		{"owned here goes on", facts{Last: landingcore.OwnerReadElsewhere}, answer{Step: landingcore.OwnerGoOn}, 0, nil},
		{"owned elsewhere is handed over", facts{Last: landingcore.OwnerReadElsewhere, Elsewhere: true, ElsewhereOwner: "box", Subject: "beam"}, answer{Step: landingcore.OwnerHandOver, Owner: "box", Subject: "beam"}, 0, nil},
		{"failed hand-over fails", facts{Last: landingcore.OwnerHandOver, HandOverError: gone}, answer{Step: landingcore.OwnerFailHandOver}, 0, nil},
		{"handed over halts", facts{Last: landingcore.OwnerHandOver, HandedOver: true, HandOverError: gone}, answer{Step: landingcore.OwnerEnd}, landingcore.StopHalt, []string{"gone"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := landingcore.OwnerCheck(tt.facts)
			if got.Step != tt.want.Step || got.Owner != tt.want.Owner || got.Subject != tt.want.Subject {
				t.Errorf("OwnerCheck = %+v; want %+v", got, tt.want)
			}
			assertStop(t, got.Stop, tt.kind, 0, tt.names)
		})
	}
}

func TestLockRecheck(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.LockRecheckFacts
	tests := []struct {
		name     string
		facts    facts
		kind     landingcore.StopKind
		haltKind string
		names    []string
	}{
		{"own record goes on", facts{Found: true, SameRun: true}, landingcore.StopNone, "", nil},
		{"unreadable record halts", facts{ReadError: errors.New("torn"), Branch: "main"}, landingcore.StopHalt, "unreadable", []string{"torn", "lym batten lock release main"}},
		{"another run's record halts", facts{Found: true}, landingcore.StopHalt, "not-owned", []string{"lym loom resume"}},
		{"no record halts", facts{}, landingcore.StopHalt, "not-owned", []string{"lym loom resume"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.facts
			f.UnreadableKind, f.NotOwnedKind = "unreadable", "not-owned"
			got := landingcore.LockRecheck(f)
			if got.HaltKind != tt.haltKind {
				t.Errorf("LockRecheck halt kind = %q; want %q", got.HaltKind, tt.haltKind)
			}
			assertStop(t, got, tt.kind, 0, tt.names)
		})
	}
}

func TestNextPreVerifyStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PreVerifyFacts
	tests := []struct {
		name  string
		facts facts
		want  landingcore.PreVerifyStep
	}{
		{"no lock store gates nothing", facts{}, landingcore.PreSkip},
		{"a lock store is read", facts{LockWired: true}, landingcore.PreReadLocks},
		{"another live run holds the parent", facts{Last: landingcore.PreJudgeLock, EntryAlive: true, EntryOnParent: true}, landingcore.PreHolder},
		{"the run's own lock is no holder", facts{Last: landingcore.PreJudgeLock, EntryAlive: true, EntryOnParent: true, EntrySameRun: true}, landingcore.PreSkip},
		{"an errored entry is no holder", facts{Last: landingcore.PreJudgeLock, EntryAlive: true, EntryOnParent: true, EntryErrored: true}, landingcore.PreSkip},
		{"a stale entry is no holder", facts{Last: landingcore.PreJudgeLock, EntryOnParent: true}, landingcore.PreSkip},

		{"held work is not gated", facts{Last: landingcore.PreReadHeld, Held: true}, landingcore.PreSkip},
		{"the queue entry is read", facts{Last: landingcore.PreReadHeld, QueueWired: true}, landingcore.PreReadEntry},
		{"no queue reads the merge", facts{Last: landingcore.PreReadHeld}, landingcore.PreReadMergeRecord},
		{"landed at the head is not gated", facts{Last: landingcore.PreReadEntry, EntryFound: true, EntryLanded: true, HeadUnchanged: true}, landingcore.PreSkip},
		{"landed at another head reads the merge", facts{Last: landingcore.PreReadEntry, EntryFound: true, EntryLanded: true}, landingcore.PreReadMergeRecord},
		{"a merge with no tip is not gated", facts{Last: landingcore.PreReadMergeRecord, MergeFound: true}, landingcore.PreSkip},
		{"a merged tip reads the leader", facts{Last: landingcore.PreReadMergeRecord, MergeFound: true, MergedTip: "abc"}, landingcore.PreReadLeader},
		{"left to the leader", facts{Last: landingcore.PreReadLeader, LeftToLeader: true}, landingcore.PreSkip},
		{"otherwise gated", facts{Last: landingcore.PreReadLeader}, landingcore.PreGate},

		{"an ending gate ends the call", facts{Last: landingcore.PreGate, Ended: true}, landingcore.PreEnd},
		{"an overtaken run merges again", facts{Last: landingcore.PreGate, Overtaken: true}, landingcore.PreAgain},
		{"a pass reads the head", facts{Last: landingcore.PreGate}, landingcore.PreReadHeadAfter},
		{"a moved head merges again", facts{Last: landingcore.PreReadHeadAfter}, landingcore.PreAgain},
		{"an unmoved head keeps the pass", facts{Last: landingcore.PreReadHeadAfter, HeadUnchanged: true}, landingcore.PreKeepPass},

		{"a held lock is not overtaken", facts{Last: landingcore.PreStartOvertaken, QueueWired: true, LockHeld: true}, landingcore.PreSkip},
		{"the entry is read for a landing", facts{Last: landingcore.PreStartOvertaken, QueueWired: true}, landingcore.PreReadOvertaken},
		{"a failed read is not overtaken", facts{Last: landingcore.PreReadOvertaken, EntryFound: true, EntryLanded: true, EntryReadFailed: true}, landingcore.PreSkip},
		{"a landed entry is overtaken", facts{Last: landingcore.PreReadOvertaken, EntryFound: true, EntryLanded: true}, landingcore.PreOvertaken},

		{"no pass stands for nothing", facts{Last: landingcore.PreStartStands}, landingcore.PreSkip},
		{"a pass reads the task head", facts{Last: landingcore.PreStartStands, Passed: true}, landingcore.PreReadStandsHead},
		{"a moved task head does not stand", facts{Last: landingcore.PreReadStandsHead}, landingcore.PreSkip},
		{"then the parent head", facts{Last: landingcore.PreReadStandsHead, HeadUnchanged: true}, landingcore.PreReadParentHead},
		{"a moved parent does not stand", facts{Last: landingcore.PreReadParentHead}, landingcore.PreSkip},
		{"both unmoved stands", facts{Last: landingcore.PreReadParentHead, ParentUnchanged: true}, landingcore.PreStands},

		{"no pass judged the head", facts{Last: landingcore.PreStartAtHead}, landingcore.PreSkip},
		{"a pass compares the head", facts{Last: landingcore.PreStartAtHead, Passed: true}, landingcore.PreReadAtHead},
		{"the gated head was judged", facts{Last: landingcore.PreReadAtHead, HeadUnchanged: true}, landingcore.PreAtHead},

		{"new parent commits run the gate", facts{Last: landingcore.PreStartGate, Passed: true}, landingcore.PreRunGate},
		{"an empty merge-in reads the head", facts{Last: landingcore.PreStartGate, Passed: true, MergedUpToDate: true}, landingcore.PreReadGateHead},
		{"the passed head skips the gate", facts{Last: landingcore.PreReadGateHead, HeadUnchanged: true}, landingcore.PreGatePassed},
		{"a moved head runs the gate", facts{Last: landingcore.PreReadGateHead}, landingcore.PreRunGate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.NextPreVerifyStep(tt.facts); got != tt.want {
				t.Errorf("NextPreVerifyStep(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}

func TestHandOffSteps(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		stop    = landingcore.HandOffStopIfHandedOver
		row     = landingcore.HandOffWriteIndexRow
		pattern = landingcore.HandOffApplyLocalPattern
		records = landingcore.HandOffPushRecords
		mark    = landingcore.HandOffMarkDone
		head    = landingcore.HandOffReadHead
		land    = landingcore.HandOffLandLocally
		tries   = landingcore.HandOffRemoveAttempts
		entry   = landingcore.HandOffRemoveQueueEntry
		notify  = landingcore.HandOffNotify
	)
	tests := []struct {
		name  string
		facts landingcore.HandOffFacts
		want  []landingcore.HandOffStep
	}{
		{"ledger", landingcore.HandOffFacts{Ledger: true, QueueWired: true}, []landingcore.HandOffStep{stop, row, pattern, head, land, tries, entry, notify}},
		{"records only", landingcore.HandOffFacts{}, []landingcore.HandOffStep{stop, row, pattern, records, tries, notify}},
		{"records and done", landingcore.HandOffFacts{WritesDone: true}, []landingcore.HandOffStep{stop, row, pattern, records, mark, tries, notify}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := landingcore.HandOffSteps(tt.facts); !slices.Equal(got, tt.want) {
				t.Errorf("HandOffSteps(%+v) = %v; want %v", tt.facts, got, tt.want)
			}
		})
	}
}
