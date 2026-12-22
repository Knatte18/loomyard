// guard_test.go checks the parent lock wait and pre-merge choices over made-up facts.

package landingcore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLockWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.LockWaitFacts
	tests := []struct {
		name     string
		facts    facts
		kind     landingcore.StopKind
		waitKind string
		paused   bool
		names    []string
	}{
		{"a taken lock goes on", facts{}, landingcore.StopNone, "parent", false, nil},
		{"a free lock behind another turn is the queue", facts{LockFree: true}, landingcore.StopNone, "queue", false, nil},
		{"a pause is read", facts{PauseSet: true}, landingcore.StopNone, "parent", true, nil},
		{"an unreadable pause is not asked", facts{PauseSet: true, PauseError: errors.New("torn")}, landingcore.StopNone, "parent", false, nil},
		{"paused behind a holder", facts{AcquirePaused: true, HolderSlug: "other", Producer: "row"}, landingcore.StopHalt, "parent", false, []string{"held by other", "lym loom pause --after row", "lym loom resume", "other frees the lock"}},
		{"paused in the queue", facts{AcquirePaused: true}, landingcore.StopHalt, "parent", false, []string{"parent lock queue", "lym loom resume", "its turn comes"}},
		{"unreadable record", facts{UnreadableError: errors.New("torn"), Branch: "main"}, landingcore.StopHalt, "parent", false, []string{"torn", "lym batten lock release main"}},
		{"another failure is the caller's error", facts{AcquireFailed: true}, landingcore.StopFail, "parent", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := tt.facts
			f.LockQueueKind, f.ParentLockKind = "queue", "parent"
			got := landingcore.LockWait(f)
			if got.WaitKind != tt.waitKind || got.Paused != tt.paused {
				t.Errorf("LockWait = %+v; want wait kind %q, paused %v", got, tt.waitKind, tt.paused)
			}
			assertStop(t, got.Stop, tt.kind, 0, tt.names)
		})
	}
}

func TestNextPreMergeStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type facts = landingcore.PreMergeFacts
	boom := errors.New("boom")
	own := func(last landingcore.PreMergeStep) facts {
		return facts{Last: last, ParentBranch: "main", MergeInVerb: "merge-in", Parked: true, Verb: "merge-in", Source: "main"}
	}
	stopWired := own(landingcore.PreMergeReadState)
	stopWired.StopWired, stopWired.AbortWired = true, true
	abortWired := own(landingcore.PreMergeReadState)
	abortWired.AbortWired = true
	otherVerb := own(landingcore.PreMergeReadState)
	otherVerb.Verb = "merge"
	otherSource := own(landingcore.PreMergeReadState)
	otherSource.Source = "other"
	stopped := own(landingcore.PreMergeStopSession)
	stopped.AbortWired = true
	stopUnlisted := own(landingcore.PreMergeStopSession)
	stopUnlisted.StopError = boom
	stopLive := stopUnlisted
	stopLive.StopGUID = "guid-1"
	abortFailed := own(landingcore.PreMergeAbort)
	abortFailed.AbortError = boom

	tests := []struct {
		name  string
		facts facts
		want  landingcore.PreMergeStep
		names []string
	}{
		{"no probe is free", facts{}, landingcore.PreMergeFree, nil},
		{"the state is probed", facts{ProbeWired: true}, landingcore.PreMergeReadState, nil},
		{"failed probe", facts{Last: landingcore.PreMergeReadState, ProbeFailed: true}, landingcore.PreMergeFailProbe, nil},
		{"no merge is free", facts{Last: landingcore.PreMergeReadState, NoMerge: true}, landingcore.PreMergeFree, nil},
		{"foreign merge", facts{Last: landingcore.PreMergeReadState}, landingcore.PreMergeStuckForeign, []string{"conclude or abort it with git"}},
		{"another verb", otherVerb, landingcore.PreMergeStuckParked, []string{"merge of main", "lym fabric merge --abort"}},
		{"another source", otherSource, landingcore.PreMergeStuckParked, []string{"merge-in of other", "lym fabric merge --continue"}},
		{"own merge stops the session first", stopWired, landingcore.PreMergeStopSession, nil},
		{"with no stop it aborts", abortWired, landingcore.PreMergeAbort, nil},
		{"with neither it is cleared", own(landingcore.PreMergeReadState), landingcore.PreMergeCleared, nil},
		{"a stopped session aborts", stopped, landingcore.PreMergeAbort, nil},
		{"unlisted sessions fail", stopUnlisted, landingcore.PreMergeFailStop, nil},
		{"a live session refuses", stopLive, landingcore.PreMergeStuckStop, []string{"boom", "lym reed remove guid-1", "lym loom resume"}},
		{"failed abort refuses", abortFailed, landingcore.PreMergeStuckAbort, []string{`"main"`, "boom", "lym fabric merge --abort"}},
		{"aborted is cleared", own(landingcore.PreMergeAbort), landingcore.PreMergeCleared, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := landingcore.NextPreMergeStep(tt.facts)
			if got != tt.want {
				t.Errorf("NextPreMergeStep = %d; want %d", got, tt.want)
			}
			reason := landingcore.PreMergeRefusal(got, tt.facts)
			if (reason == "") != (tt.names == nil) {
				t.Errorf("PreMergeRefusal = %q; want one only for a refusing step", reason)
			}
			for _, name := range tt.names {
				if !strings.Contains(reason, name) {
					t.Errorf("PreMergeRefusal = %q; want it to name %q", reason, name)
				}
			}
		})
	}
}
