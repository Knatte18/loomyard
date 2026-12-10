package orchengine

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newCompactEnv builds a watchEnv in compact mode whose soft threshold sits above the hard cap, so only the hard cap and a request fire.
func newCompactEnv(t *testing.T) *watchEnv {
	t.Helper()
	e := newWatchEnv(t)
	e.cfg.CycleMode = CycleCompact
	e.cfg.SoftThresholdTokens = 5000
	e.cfg.SoftIdleS = 60
	e.s.autoCompact = map[string]shuttleengine.CompactionBoundary{}
	e.w = e.newWatcher()
	return e
}

func (e *watchEnv) compactFocus() string {
	e.t.Helper()
	focus, err := RenderCompactFocus(e.stDir)
	if err != nil {
		e.t.Fatal(err)
	}
	return focus
}

// finishNote writes the pending note and ends a turn, which ticks: the note gate passes and the next step is sent.
func (e *watchEnv) finishNote() {
	e.t.Helper()
	e.writeHandoff()
	e.endTurn("note")
}

// reachCompacting makes one over-threshold turn end and ticks until `/compact` is sent, through the note gate.
func (e *watchEnv) reachCompacting() {
	e.t.Helper()
	e.injectHandoff()
	e.finishNote()
	if st := e.state(); st.Phase != PhaseCompacting {
		e.t.Fatalf("phase = %s, want compacting", st.Phase)
	}
}

// landBoundary makes the transcript of turn end "a" hold a compaction boundary at, with no turn end after it, and reads tokens through "a".
func (e *watchEnv) landBoundary(at time.Time, tokens int) {
	e.landBoundaryFollowedBy(at, tokens, 0)
}

// landBoundaryFollowedBy is landBoundary with turnEndsAfter turn ends after the boundary, "a" being the newest.
func (e *watchEnv) landBoundaryFollowedBy(at time.Time, tokens, turnEndsAfter int) {
	e.s.autoCompact["a"] = shuttleengine.CompactionBoundary{At: at, TurnEndsAfter: turnEndsAfter, ReadTurnEndAfter: turnEndsAfter > 0}
	e.s.usage["a"] = tokens
}

func (e *watchEnv) assertCompactCalls(n int) {
	e.t.Helper()
	if got := e.s.count("compact:"); got != n {
		e.t.Fatalf("compact calls = %d, want %d: %v", got, n, e.s.calls)
	}
}

func TestCompact_PersistsCompactingBeforeTyping(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	var stateAtCompact State
	e.injectHandoff()
	e.s.onSend = func() {
		if strings.HasPrefix(e.s.calls[len(e.s.calls)-1], "compact:") {
			stateAtCompact = e.state()
		}
	}
	e.finishNote()
	if stateAtCompact.Phase != PhaseCompacting || stateAtCompact.Pending == nil || stateAtCompact.Pending.Command != commandCompact || stateAtCompact.Pending.ID != 0 {
		t.Errorf("state when /compact was sent = %+v, want compacting with the compact pending and no id", stateAtCompact)
	}
	want := "compact:" + e.compactFocus()
	if got := e.s.calls[len(e.s.calls)-1]; got != want {
		t.Fatalf("last call = %q, want %q", got, want)
	}
	st := e.state()
	if st.Phase != PhaseCompacting || st.Pending == nil || st.Pending.ID == 0 || st.CycleTrigger != TriggerHard || st.LastHandoff == "" {
		t.Errorf("state = %+v", st)
	}
	if st.ReadingTurnEnd == nil || st.ReadingTurnEnd.Message != "a" {
		t.Errorf("ReadingTurnEnd = %+v, want the turn end a", st.ReadingTurnEnd)
	}
}

func TestCompact_RequestedCycleClearsRequestAndCompactsAfterNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, slack := range []bool{false, true} {
		name := "NoPresence"
		if slack {
			name = "PresenceSlack"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			if slack {
				e.paths.SlackPresencePath = presenceFileIn(t, slackengine.PresenceSlack)
				e.w = e.newWatcher()
			}
			e.s.usage["a"] = 10
			e.s.events = []shuttleengine.Event{stop("a")}
			requestedAt := e.clock.now
			if err := RequestCycle(e.paths, CycleCompact, requestedAt); err != nil {
				t.Fatal(err)
			}
			e.tick()
			e.clock.advance(11 * time.Second)
			e.tick()
			e.assertCompactCalls(0)
			if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerRequested || st.CycleMode != CycleCompact || !st.CycleRequestedAt.Equal(requestedAt) {
				t.Fatalf("state = %+v, want a requested compact note request", st)
			}
			if _, requested, _ := CycleRequested(e.paths); requested {
				t.Error("cycle request was not cleared")
			}
			e.finishNote()
			e.assertCompactCalls(1)
			if !slack {
				return
			}
			e.landBoundary(e.state().PhaseEnteredAt.Add(time.Second), 150)
			e.tick() // boundary read: the plugins queued
			e.tick() // the plugins typed, the pointer queued
			e.endTurn("resumed")
			if last := e.s.calls[len(e.s.calls)-1]; !strings.HasPrefix(last, "send:") || strings.Count(last, presenceLine) != 1 {
				t.Errorf("last call = %q, want the resume pointer with the presence line once", last)
			}
		})
	}
}

func TestCompact_RenderFailureAfterNoteChangesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	e.injectHandoff()
	if err := os.WriteFile(stencilstore.Path(e.stDir, compactStencilName), []byte("one\ntwo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.writeHandoff()
	e.s.events = append(e.s.events, stop("note"))
	e.tickErr()
	e.assertCompactCalls(0)
	if st := e.state(); st.Phase != PhaseHandoffRequested || st.LastHandoff != "" {
		t.Errorf("state = %+v, want the note phase kept and no LastHandoff", st)
	}
}

func TestCompact_CompletesOnBoundaryAfterEntryAndIdle(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, c := range []struct {
		name          string
		turnEndsAfter int
		// unconfirmed scripts the /compact inject as typed but not seen to be taken, which keeps the search going.
		unconfirmed bool
		// timedTurnEnd reads a turn end stamped after the compact's sending on the tick that finds the boundary.
		timedTurnEnd bool
	}{
		{"no turn end after the boundary", 0, false, false},
		{"a turn end answered after the boundary", 2, false, false},
		{"an unconfirmed compact", 0, true, false},
		{"a timed turn end read with the boundary", 1, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			e.reachCompacting()
			if c.unconfirmed {
				e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelUnconfirmed})
			}
			entered := e.state().PhaseEnteredAt

			for _, at := range []time.Time{entered.Add(-time.Second), entered} {
				e.landBoundaryFollowedBy(at, 3000, c.turnEndsAfter)
				e.clock.advance(5 * time.Second)
				e.tick()
				if st := e.state(); st.Phase != PhaseCompacting || st.CycleCount != 0 {
					t.Fatalf("a boundary at %v (entry %v) completed the phase: %+v", at, entered, st)
				}
			}

			// A turn end stamped at the compact's sending time ends nothing.
			e.s.events = append(e.s.events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "at sending", At: e.state().CompactSendingAt})
			e.tick()
			if st := e.state(); st.Phase != PhaseCompacting || st.LastAbortReason != "" {
				t.Fatalf("a turn end at the sending time left compacting: %+v", st)
			}

			e.landBoundaryFollowedBy(entered.Add(2*time.Second), 150, c.turnEndsAfter)
			if c.timedTurnEnd {
				e.endTurn("after the boundary")
			} else {
				e.tick()
			}
			st := e.state()
			if st.Phase != PhaseResuming || st.CycleCount != 1 || st.LastContextTokens != 150 || !st.LastContextKnown {
				t.Errorf("state = %+v", st)
			}
			if !st.CompactionBaseline.Equal(entered.Add(2 * time.Second)) {
				t.Errorf("CompactionBaseline = %v, want the handled boundary", st.CompactionBaseline)
			}
			if st.LastAbortReason != "" || st.LastHandoff == "" {
				t.Errorf("completion recorded an abort or lost the note: %+v", st)
			}
			e.assertCompactCalls(1)
			if got := e.c.count("withdraw:"); got != 0 {
				t.Errorf("withdraws = %d, want none for a compact typed before the boundary", got)
			}
		})
	}
}

// TestCompact_BoundaryWithdrawsAStillQueuedCompact pins that a boundary found while the /compact inject has no outcome withdraws it, and that a typed one is left alone.
func TestCompact_BoundaryWithdrawsAStillQueuedCompact(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	withdrawCall := "withdraw:" + fakeOrchStrandName
	// compactingEnv reaches compacting with the fake creel leaving every inject queued, and returns the time a boundary after the phase entry takes.
	compactingEnv := func(t *testing.T) (*watchEnv, time.Time) {
		e := newCompactEnv(t)
		e.c.autoLand = false
		e.reachCompacting()
		return e, e.state().PhaseEnteredAt.Add(2 * time.Second)
	}
	// lockPauseRecord makes the pause record unwritable until the returned function runs.
	lockPauseRecord := func(e *watchEnv) (unlock func()) {
		lock := e.pausePath + ".lock"
		if err := os.Remove(lock); err != nil {
			e.t.Fatal(err)
		}
		if err := os.Mkdir(lock, 0o755); err != nil {
			e.t.Fatal(err)
		}
		return func() {
			if err := os.Remove(lock); err != nil {
				e.t.Fatal(err)
			}
		}
	}
	resumeNoticed := func(e *watchEnv) bool {
		sessions := e.orchSessions()
		if len(sessions) != 1 {
			e.t.Fatalf("orch sessions = %+v, want the one", sessions)
		}
		return sessions[0].ResumeNoticed
	}

	t.Run("AQueuedCompactIsWithdrawnAndThePhaseCompletes", func(t *testing.T) {
		t.Parallel()
		e, boundaryAt := compactingEnv(t)
		e.landBoundary(boundaryAt, 150)
		e.tick()
		if got := e.c.count(withdrawCall); got != 1 {
			t.Errorf("withdraws = %d, want 1; calls = %v", got, e.c.calls)
		}
		if st := e.state(); st.Phase != PhaseResuming || st.CycleCount != 1 {
			t.Errorf("state = %+v, want resuming after the cycle", st)
		}
	})

	t.Run("ACompactInADeliveryAttemptHoldsTheBoundaryUntilItSettles", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// settled is the outcome the delivery attempt leaves before the second tick.
			settled CreelState
			// advance is how far the clock moves before the second tick.
			advance       time.Duration
			wantWithdraws int
		}{
			{"Typed_CompletesWithNoFurtherWithdraw", CreelInjected, 0, 1},
			{"Unconfirmed_CompletesWithNoFurtherWithdraw", CreelUnconfirmed, 0, 1},
			{"BackInTheQueue_IsWithdrawnAndCompletes", CreelQueued, 0, 2},
			{"StillSendingPastTheHandoffTimeout_Completes", CreelSending, time.Hour, 2},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				e, boundaryAt := compactingEnv(t)
				compactID := e.lastInjectID()
				e.setOutcome(compactID, CreelOutcome{State: CreelSending})
				e.landBoundary(boundaryAt, 150)
				e.tick()
				st := e.state()
				if st.Phase != PhaseCompacting || st.Pending == nil || st.Pending.ID != compactID || st.CycleCount != 0 {
					t.Fatalf("state = %+v, want compacting with the compact %d still pending", st, compactID)
				}
				e.setOutcome(compactID, CreelOutcome{State: tt.settled})
				e.clock.advance(tt.advance)
				e.tick()
				if got := e.c.count(withdrawCall); got != tt.wantWithdraws {
					t.Errorf("withdraws = %d, want %d; calls = %v", got, tt.wantWithdraws, e.c.calls)
				}
				if st := e.state(); st.Phase != PhaseResuming || st.CycleCount != 1 {
					t.Errorf("state = %+v, want resuming after the cycle", st)
				}
				if got := e.c.injects[len(e.c.injects)-1].Step.Command; got == commandCompact {
					t.Errorf("last inject = %q, want a reload step queued after the compact", got)
				}
			})
		}
	})

	t.Run("AWithdrawnResumeLineHasItsMarkClearedWhileTheCompactIsStillInFlight", func(t *testing.T) {
		t.Parallel()
		e, boundaryAt := compactingEnv(t)
		e.noticedResumedEntry()
		e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
		compactID := e.lastInjectID()
		e.setOutcome(compactID, CreelOutcome{State: CreelSending})
		e.landBoundary(boundaryAt, 150)
		e.tick()
		if resumeNoticed(e) {
			t.Error("the resume-noticed mark is still set after the withdraw removed the resume line")
		}
		if st := e.state(); st.Phase != PhaseCompacting || st.Pending == nil || st.Pending.ID != compactID || st.ResumeLineWithdrawn {
			t.Errorf("state = %+v, want compacting with the compact %d still pending and no withdrawn line kept", st, compactID)
		}
	})

	t.Run("AFailedReadAfterTheWithdrawKeepsTheLineAndTheNextTickClearsIt", func(t *testing.T) {
		t.Parallel()
		e, boundaryAt := compactingEnv(t)
		e.noticedResumedEntry()
		e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
		// The first read, before the withdraw, succeeds; the second, after it, fails.
		e.c.failNext("injectoutcome", nil)
		e.c.failNext("injectoutcome", errBoom)
		e.landBoundary(boundaryAt, 150)
		e.tick()
		st := e.state()
		if st.Phase != PhaseCompacting || st.Pending == nil || !st.ResumeLineWithdrawn || !st.StuckByCreel {
			t.Fatalf("state = %+v, want compacting with the step pending, the withdrawn line kept and the creel failure shown", st)
		}
		e.tick()
		if resumeNoticed(e) {
			t.Error("the resume-noticed mark is still set after the next tick")
		}
		if got := e.c.count(withdrawCall); got != 1 {
			t.Errorf("withdraws = %d, want only the first tick's", got)
		}
		if st := e.state(); st.Phase != PhaseResuming || st.ResumeLineWithdrawn {
			t.Errorf("state = %+v, want resuming with the withdrawn line cleared", st)
		}
	})

	t.Run("AnInjectedCompactMakesNoWithdraw", func(t *testing.T) {
		t.Parallel()
		e, boundaryAt := compactingEnv(t)
		e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelInjected})
		e.landBoundary(boundaryAt, 150)
		e.tick()
		if got := e.c.count("withdraw:"); got != 0 {
			t.Errorf("withdraws = %d, want none; calls = %v", got, e.c.calls)
		}
		if st := e.state(); st.Phase != PhaseResuming {
			t.Errorf("phase = %s, want resuming", st.Phase)
		}
	})

	t.Run("AWithdrawnResumeLineHasItsNoticedMarkCleared", func(t *testing.T) {
		t.Parallel()
		e, boundaryAt := compactingEnv(t)
		e.noticedResumedEntry()
		e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
		e.landBoundary(boundaryAt, 150)
		e.tick()
		if resumeNoticed(e) {
			t.Error("the resume-noticed mark is still set after the withdraw removed the resume line")
		}
	})

	t.Run("AFailedMarkClearKeepsTheLineAndTheNextTickClearsItBeforeCompleting", func(t *testing.T) {
		t.Parallel()
		e, boundaryAt := compactingEnv(t)
		e.noticedResumedEntry()
		e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
		unlock := lockPauseRecord(e)
		e.landBoundary(boundaryAt, 150)
		e.tickErr()
		st := e.state()
		if st.Phase != PhaseCompacting || st.Pending != nil || !st.ResumeLineWithdrawn || st.CycleCount != 0 {
			t.Fatalf("state = %+v, want compacting with no pending step and the withdrawn line kept", st)
		}
		unlock()
		e.c.withdrawn = nil
		e.tick()
		if resumeNoticed(e) {
			t.Error("the resume-noticed mark is still set after the retry")
		}
		if got := e.c.count(withdrawCall); got != 1 {
			t.Errorf("withdraws = %d, want only the first tick's", got)
		}
		if st := e.state(); st.Phase != PhaseResuming || st.ResumeLineWithdrawn {
			t.Errorf("state = %+v, want resuming with the withdrawn line cleared", st)
		}
	})

	t.Run("ACompactWithNoIdIsWithdrawnWhenTheJournalLookupFails", func(t *testing.T) {
		t.Parallel()
		e := newCompactEnv(t)
		e.c.autoLand = false
		e.injectHandoff()
		e.c.failNext("inject", errBoom)
		e.finishNote()
		if st := e.state(); st.Phase != PhaseCompacting || st.Pending == nil || st.Pending.ID != 0 {
			t.Fatalf("state = %+v, want compacting with the compact pending and no id", st)
		}
		e.landBoundary(e.state().PhaseEnteredAt.Add(2*time.Second), 150)
		e.c.failNext("sent", errBoom)
		e.tick()
		if got := e.c.count(withdrawCall); got != 1 {
			t.Errorf("withdraws = %d, want 1; calls = %v", got, e.c.calls)
		}
		if st := e.state(); st.Phase != PhaseResuming {
			t.Errorf("phase = %s, want resuming", st.Phase)
		}
	})

	t.Run("AFailedWithdrawHoldsThePhaseAndTheNextTickRetries", func(t *testing.T) {
		t.Parallel()
		e, boundaryAt := compactingEnv(t)
		e.c.failNext("withdraw", errBoom)
		e.landBoundary(boundaryAt, 150)
		e.tick()
		st := e.state()
		if st.Phase != PhaseCompacting || st.CycleCount != 0 || st.Stuck != errBoom.Error() || !st.StuckByCreel {
			t.Fatalf("state = %+v, want compacting with the creel failure shown", st)
		}
		e.tick()
		if got := e.c.count(withdrawCall); got != 2 {
			t.Errorf("withdraws = %d, want the failed one and its retry", got)
		}
		if st := e.state(); st.Phase != PhaseResuming || st.CycleCount != 1 {
			t.Errorf("state = %+v, want resuming after the retry", st)
		}
	})
}

func TestCompact_CompletionRemovesOnlyASatisfiedCompactRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		duringHandoff    = "during handoff"
		duringCompacting = "during compacting"
		afterBoundary    = "after boundary"
	)
	cases := []struct {
		name        string
		mode        string
		when        string
		wantPending bool
	}{
		{"compact request during the handoff phase is removed", CycleCompact, duringHandoff, false},
		{"compact request during compacting before the boundary is removed", CycleCompact, duringCompacting, false},
		{"compact request after the boundary stays pending", CycleCompact, afterBoundary, true},
		{"clear request during the cycle stays pending", CycleClear, duringCompacting, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			e.injectHandoff()
			request := func(at time.Time) {
				if err := RequestCycle(e.paths, c.mode, at); err != nil {
					t.Fatal(err)
				}
			}
			if c.when == duringHandoff {
				request(e.clock.Now())
			}
			e.finishNote()
			entered := e.state().PhaseEnteredAt
			boundaryAt := entered.Add(2 * time.Second)
			switch c.when {
			case duringCompacting:
				request(entered.Add(time.Second))
			case afterBoundary:
				request(boundaryAt.Add(time.Second))
			}
			e.landBoundary(boundaryAt, 150)
			e.tick()
			if st := e.state(); st.Phase != PhaseResuming {
				t.Fatalf("phase = %s, want the compaction completed", st.Phase)
			}
			if _, pending, _ := CycleRequested(e.paths); pending != c.wantPending {
				t.Errorf("request pending = %v, want %v", pending, c.wantPending)
			}
		})
	}
}

func TestCompact_CycleReloadsPluginsSkillsThenPointerNamingTheNote(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	e := newCompactEnv(t)
	e.withSkills()
	e.reachCompacting()
	e.landBoundary(e.state().PhaseEnteredAt.Add(time.Second), 150)
	e.tick() // boundary read: the plugins queued
	if st := e.state(); st.Phase != PhaseResuming || st.ReloadStep != ReloadStepPlugins {
		t.Fatalf("state = %+v", st)
	} else if !st.RoleRereadOwed {
		t.Errorf("RoleRereadOwed = false, want the compaction to owe the role reread until the pointer is read")
	}
	e.tick() // the plugins typed: the skills load queued
	if st := e.state(); st.Phase != PhaseResuming || st.ReloadStep != ReloadStepSkills {
		t.Fatalf("state = %+v, want the skills step after the plugins", st)
	}
	e.endTurn("skills loaded")
	e.endTurn("resumed")
	if st := e.state(); st.RoleRereadOwed {
		t.Errorf("RoleRereadOwed = true, want it settled by the pointer's turn end")
	}
	e.assertReload("compact:", e.state().LastHandoff)
	if role, err := os.ReadFile(e.paths.RolePath); err != nil || !strings.Contains(string(role), "Decision for <slug>:") {
		t.Errorf("role file = %q, %v; want it rendered", role, err)
	}
	if st := e.state(); st.Phase != PhaseIdle {
		t.Errorf("phase = %s, want idle", st.Phase)
	}
	e.assertCompactCalls(1)
	e.tick()
	if e.s.count(reloadPluginsCall) != 1 {
		t.Errorf("the compaction's own boundary reloaded again: %v", e.s.calls)
	}
}

// TestCompact_HookDeliveredPointerIsSkippedAndAStaleMarkIsTyped pins that the pointer the session-start hook delivered during a compact cycle is not typed, although the hook stamped its mark before the provider wrote the compaction boundary,
// and that a mark older than the compaction baseline from before the cycle does not count as that delivery.
func TestCompact_HookDeliveredPointerIsSkippedAndAStaleMarkIsTyped(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// markAt returns the time of the mark written before the boundary lands.
		markAt    func(baseline, boundary time.Time) time.Time
		wantTyped bool
	}{
		{"a mark stamped just before the boundary skips the pointer", func(_, boundary time.Time) time.Time {
			return boundary.Add(-30 * time.Millisecond)
		}, false},
		{"a mark older than the previous baseline types the pointer", func(baseline, _ time.Time) time.Time {
			return baseline.Add(-time.Second)
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			e.withSkills()
			baseline := e.clock.now.Add(-time.Minute)
			e.setState(func(st *State) { st.CompactionBaseline = baseline })
			e.w = e.newWatcher()
			e.reachCompacting()
			boundary := e.state().PhaseEnteredAt.Add(time.Second)
			pointer, err := RenderResumePrompt(e.stDir, e.paths.RolePath, e.state().LastHandoff)
			if err != nil {
				t.Fatal(err)
			}
			if err := WriteResumeMark(e.paths, ResumeMark{At: tt.markAt(baseline, boundary), Text: pointer}); err != nil {
				t.Fatal(err)
			}
			e.landBoundary(boundary, 150)
			e.tick() // boundary read: the plugins queued
			e.tick() // the plugins typed: the skills load queued
			e.endTurn("skills loaded")
			if tt.wantTyped {
				e.endTurn("resumed")
			}

			if got := e.s.count(reloadSkillsCall); got != 1 {
				t.Errorf("skills loaded %d times, want 1; calls = %q", got, e.s.calls)
			}
			wantTyped := 0
			if tt.wantTyped {
				wantTyped = 1
			}
			if got := e.s.count("send:" + pointer); got != wantTyped {
				t.Errorf("pointer typed %d times, want %d; calls = %q", got, wantTyped, e.s.calls)
			}
			if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "" || !st.PointerMarkSince.IsZero() {
				t.Errorf("state = %+v, want idle with no abort reason and no pointer mark bound", st)
			}
		})
	}
}

func TestCompact_TimeoutReturnsToIdleAndHoldsAutomaticTriggers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, c := range []struct {
		name        string
		unconfirmed bool
	}{
		{"a compact that was typed", false},
		{"an unconfirmed compact", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			e.reachCompacting()
			if c.unconfirmed {
				e.setOutcome(e.lastInjectID(), CreelOutcome{State: CreelUnconfirmed})
			}
			e.s.usage["a"] = 1500
			e.clock.advance(100 * time.Second)
			e.tick()
			st := e.state()
			if st.Phase != PhaseIdle || st.LastAbortReason != "compaction timed out" {
				t.Fatalf("state = %+v", st)
			}
			if !st.LastDeferral.Equal(e.clock.Now()) {
				t.Errorf("LastDeferral = %v, want now %v", st.LastDeferral, e.clock.Now())
			}
			if st.LastContextTokens != 1500 || !st.LastContextKnown {
				t.Errorf("reading was not re-read: %d known=%v", st.LastContextTokens, st.LastContextKnown)
			}
			if st.CycleCount != 0 {
				t.Errorf("a timed-out compaction counted as a cycle: %d", st.CycleCount)
			}

			// A hard trigger is held for orch.soft_idle_s (60s) after the failure.
			e.s.usage["b"] = 2000
			e.s.events = append(e.s.events, stop("b"))
			e.tick()
			e.clock.advance(11 * time.Second)
			e.tick()
			if st := e.state(); st.Phase != PhaseIdle {
				t.Fatalf("phase = %s, want the hard trigger held in idle", st.Phase)
			}
			e.clock.advance(50 * time.Second)
			e.tick()
			if st := e.state(); st.Phase != PhaseHandoffRequested {
				t.Fatalf("phase = %s, want a note request once the hold ended", st.Phase)
			}
		})
	}
}

// TestCompact_UnfinishedCompactAbortsAndAQueuedClearRunsNext pins that a compact that never completes leaves compacting.
// It leaves at a turn end read after the typed compact with no boundary, as after an interrupted compact.
// It also leaves past the handoff timeout.
// A clear request queued behind the phase then starts with no fresh turn end, although the hard cap still stands.
func TestCompact_UnfinishedCompactAbortsAndAQueuedClearRunsNext(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// end makes the compact end without completing, after the clear request.
		end        func(e *watchEnv)
		wantReason string
	}{
		{"InterruptedCompactFollowedByATurnEnd", func(e *watchEnv) {
			e.s.usage["b"] = 2000
			e.clock.advance(5 * time.Second)
			e.endTurn("b")
		}, "the compact ended without completing"},
		{"CompactUnfinishedPastTheHandoffTimeout", func(e *watchEnv) {
			e.clock.advance(40 * time.Second)
			e.tick()
		}, "compaction timed out"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			e.reachCompacting()
			e.tick() // the compact typed
			e.clock.advance(60 * time.Second)
			if err := RequestCycle(e.paths, CycleClear, e.clock.Now()); err != nil {
				t.Fatal(err)
			}
			tt.end(e)
			if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != tt.wantReason || st.CycleCount != 0 {
				t.Fatalf("state = %+v, want idle with %q and no cycle counted", st, tt.wantReason)
			}
			e.tick()
			if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerRequested || st.CycleMode != CycleClear {
				t.Fatalf("state = %+v, want the queued clear request started", st)
			}
			e.finishNote()
			if got := e.s.count("clear"); got != 1 {
				t.Errorf("clear calls = %d, want 1: %v", got, e.s.calls)
			}
			if st := e.state(); st.Phase != PhaseClearing {
				t.Errorf("phase = %s, want clearing", st.Phase)
			}
			e.assertCompactCalls(1)
		})
	}
}

func TestCompact_TimeoutHoldsSoftTrigger(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	e.cfg.SoftThresholdTokens = 500
	e.cfg.ThresholdTokens = 5000
	e.w = e.newWatcher()
	e.s.usage["a"] = 600
	e.s.events = []shuttleengine.Event{stop("a")}
	e.tick()
	e.clock.advance(61 * time.Second)
	e.tick()
	e.finishNote()
	e.assertCompactCalls(1)

	e.clock.advance(100 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "compaction timed out" {
		t.Fatalf("state = %+v", st)
	}

	e.s.usage["b"] = 600
	e.s.events = append(e.s.events, stop("b"))
	e.tick()
	e.clock.advance(30 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseIdle {
		t.Fatalf("phase = %s, want the soft trigger held in idle", st.Phase)
	}
	e.clock.advance(31 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseHandoffRequested {
		t.Fatalf("phase = %s, want a note request once the hold ended", st.Phase)
	}
}

func TestCompact_TimeoutDoesNotHoldRequestedCycle(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	e.reachCompacting()
	e.clock.advance(100 * time.Second)
	e.tick()
	if e.state().Phase != PhaseIdle {
		t.Fatalf("phase = %s, want idle", e.state().Phase)
	}

	e.s.usage["b"] = 10
	e.s.events = append(e.s.events, stop("b"))
	if err := RequestCycle(e.paths, CycleCompact, e.clock.now); err != nil {
		t.Fatal(err)
	}
	e.tick()
	e.clock.advance(11 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseHandoffRequested {
		t.Fatalf("phase = %s, want the request to start a note request despite the hold", st.Phase)
	}
	e.finishNote()
	e.assertCompactCalls(2)
}

// TestCompact_RestartRetypesOnlyOnIdleWithNoBoundary pins that a restart in compacting reads the saved compact's outcome and sends nothing again.
// The compact is sent once more only when its id was never saved and creel journaled none.
func TestCompact_RestartRetypesOnlyOnIdleWithNoBoundary(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		// arrange leaves the compact pending as the row says and scripts the journal.
		arrange      func(e *watchEnv)
		wantCompacts int
	}{
		{"a saved id is read and not sent again", func(e *watchEnv) {}, 1},
		{"an id never saved and none journaled sends it once more", func(e *watchEnv) { e.forgetLastSend() }, 2},
		{"an id never saved and one journaled adopts it", func(e *watchEnv) { e.c.sent = []CreelSent{e.forgetLastSend()} }, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			e.reachCompacting()
			c.arrange(e)
			e.w = e.newWatcher()
			e.tick()
			e.tick()
			e.assertCompactCalls(c.wantCompacts)
			if st := e.state(); st.Phase != PhaseCompacting || !st.PhaseInjected && st.Pending == nil {
				t.Errorf("state = %+v", st)
			}
		})
	}
}

func TestCompact_RestartWithBoundaryReadTypesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name string
		// turnEndsAfter is the number of turn ends after the boundary in the transcript.
		turnEndsAfter int
	}{
		{"completes without retyping", 0},
		{"completes on a boundary followed by a turn end", 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newCompactEnv(t)
			e.reachCompacting()
			e.landBoundaryFollowedBy(e.state().PhaseEnteredAt.Add(time.Second), 150, c.turnEndsAfter)

			e.w = e.newWatcher()
			e.tick()
			e.assertCompactCalls(1)
			st := e.state()
			if st.Phase != PhaseResuming || st.CycleCount != 1 || st.LastContextTokens != 150 {
				t.Errorf("state = %+v, want the completed compaction", st)
			}
		})
	}
}

func TestCompact_DeferTurnEndChangesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	e.s.usage["DEFER"] = 10
	e.s.events = []shuttleengine.Event{stop("DEFER")}
	e.tick()
	e.clock.advance(11 * time.Second)
	e.tick()
	e.assertNoCalls()
	if st := e.state(); st.Phase != PhaseIdle || !st.LastDeferral.IsZero() || st.LastAbortReason != "" {
		t.Errorf("idle DEFER changed state: %+v", st)
	}
}

func TestCompact_DeferTurnEndWhileCompactingChangesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	e.reachCompacting()
	e.s.events = append(e.s.events, stop("DEFER"))
	e.clock.advance(time.Second)
	e.tick()
	st := e.state()
	if st.Phase != PhaseCompacting || !st.LastDeferral.IsZero() || st.LastAbortReason != "" {
		t.Errorf("DEFER in compacting changed state: %+v", st)
	}
	e.assertCompactCalls(1)
}

func TestCycleRequest_ModeFollowsRequestNotConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("clear request in compact config clears", func(t *testing.T) {
		e := newCompactEnv(t)
		e.s.usage["a"] = 10
		e.s.events = []shuttleengine.Event{stop("a")}
		if err := RequestCycle(e.paths, CycleClear, e.clock.now); err != nil {
			t.Fatal(err)
		}
		e.tick()
		e.clock.advance(11 * time.Second)
		e.tick()
		e.finishNote()
		if got := e.s.count("clear"); got != 1 {
			t.Fatalf("clear calls = %d, want 1: %v", got, e.s.calls)
		}
		e.assertCompactCalls(0)
		if st := e.state(); st.Phase != PhaseClearing || st.CycleMode != CycleClear {
			t.Errorf("state = %+v", st)
		}
	})
	t.Run("compact request in clear config compacts", func(t *testing.T) {
		e := newWatchEnv(t)
		e.s.usage["a"] = 10
		e.s.events = []shuttleengine.Event{stop("a")}
		if err := RequestCycle(e.paths, CycleCompact, e.clock.now); err != nil {
			t.Fatal(err)
		}
		e.tick()
		e.clock.advance(11 * time.Second)
		e.tick()
		e.finishNote()
		e.assertCompactCalls(1)
		if got := e.s.count("clear"); got != 0 {
			t.Errorf("clear calls = %d, want 0", got)
		}
	})
	t.Run("automatic trigger follows cycle_mode", func(t *testing.T) {
		e := newWatchEnv(t)
		e.injectHandoff()
		if st := e.state(); st.CycleMode != CycleClear || !st.CycleRequestedAt.IsZero() {
			t.Errorf("state = %+v, want clear mode and no request time", st)
		}
	})
}

func TestCompact_SoftCycleHonoursDefer(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	e.cfg.SoftThresholdTokens, e.cfg.ThresholdTokens = 500, 5000
	e.w = e.newWatcher()
	e.s.usage["a"] = 600
	e.s.events = []shuttleengine.Event{stop("a")}
	e.tick()
	e.clock.advance(61 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerSoft {
		t.Fatalf("state = %+v, want a soft note request", st)
	}
	e.reply("defer")
	e.tick()
	if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "deferred" || st.LastDeferral.IsZero() {
		t.Errorf("state = %+v, want idle after the deferral", st)
	}
	e.assertCompactCalls(0)
}

func TestCycleRequest_AbandonedWithinTimeoutOfRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("note never written, timed from the note request's read", func(t *testing.T) {
		e := newCompactEnv(t)
		e.s.usage["a"] = 10
		if err := RequestCycle(e.paths, CycleCompact, e.clock.now); err != nil {
			t.Fatal(err)
		}
		e.tick()
		// The orch ends its turn 50s after the request, and reads the note request at once.
		e.clock.advance(50 * time.Second)
		e.s.events = append(e.s.events, stop("a"))
		e.tick()
		if e.state().Phase != PhaseHandoffRequested {
			t.Fatalf("phase = %s", e.state().Phase)
		}
		e.clock.advance(99 * time.Second)
		e.tick()
		if st := e.state(); st.Phase != PhaseHandoffRequested {
			t.Fatalf("phase = %s, want the timeout measured from the read of the note request, not from the request", st.Phase)
		}
		e.clock.advance(time.Second)
		e.tick()
		if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "handoff timed out" {
			t.Errorf("state = %+v, want idle after the timeout measured from the read", st)
		}
		e.assertCompactCalls(0)
	})
	t.Run("hold never granted", func(t *testing.T) {
		e := newCompactEnv(t)
		e.c.failNext("hold", errBoom)
		e.c.failNext("hold", errBoom)
		e.s.usage["a"] = 10
		e.s.events = []shuttleengine.Event{stop("a")}
		if err := RequestCycle(e.paths, CycleClear, e.clock.now); err != nil {
			t.Fatal(err)
		}
		e.tick()
		e.clock.advance(11 * time.Second)
		e.tick()
		e.clock.advance(100 * time.Second)
		e.tick()
		if _, pending, _ := CycleRequested(e.paths); pending {
			t.Error("request still pending past the timeout")
		}
		e.clock.advance(11 * time.Second)
		e.tick()
		e.assertNoCalls()
		if st := e.state(); st.Phase != PhaseIdle {
			t.Errorf("phase = %s, want idle", st.Phase)
		}
	})
}

func TestCycleRequest_StaleMarkerRemovedAtFirstTick(t *testing.T) {
	tiergate.Require(t, 0)
	for name, write := range map[string]func(*watchEnv){
		"old request": func(e *watchEnv) {
			if err := RequestCycle(e.paths, CycleClear, e.clock.now.Add(-101*time.Second)); err != nil {
				e.t.Fatal(err)
			}
		},
		"unparseable": func(e *watchEnv) {
			if err := os.WriteFile(e.paths.CycleRequestPath, []byte("cycle\n"), 0o644); err != nil {
				e.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newWatchEnv(t)
			write(e)
			e.s.usage["a"] = 10
			e.s.events = []shuttleengine.Event{stop("a")}
			e.tick()
			e.clock.advance(11 * time.Second)
			e.tick()
			if _, pending, _ := CycleRequested(e.paths); pending {
				t.Error("stale marker was not removed")
			}
			e.assertNoCalls()
			if st := e.state(); st.Phase != PhaseIdle {
				t.Errorf("phase = %s, want idle", st.Phase)
			}
		})
	}
}

// TestCycleRequest_MarkerChangedDuringStart pins the cycle start's compare-and-remove of the marker inside the save of its first phase.
// A requested start whose marker changed during the creel hold stays idle with the hold released and nothing posted.
// A hard start enters its phase and leaves a newer marker pending, and a start bound to another strand saves nothing and leaves the marker pending.
func TestCycleRequest_MarkerChangedDuringStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// usage is the context reading of the turn end; above the threshold it starts a hard cycle.
		usage int
		// marked writes a clear request before the first tick.
		marked bool
		// duringHold runs once, inside the creel hold the start takes, with a request time later than the clock's, so a request it writes differs from the one written before the first tick.
		duringHold func(e *watchEnv, at time.Time)
		check      func(t *testing.T, e *watchEnv, at time.Time)
	}{
		{
			name: "WithdrawnRequestStaysIdleWithTheHoldReleased", usage: 10, marked: true,
			duringHold: func(e *watchEnv, at time.Time) {
				if _, err := WithdrawCycleRequest(e.paths); err != nil {
					e.t.Fatal(err)
				}
			},
			check: func(t *testing.T, e *watchEnv, at time.Time) {
				assertIdleWithHoldReleased(t, e)
				if _, pending, _ := CycleRequested(e.paths); pending {
					t.Error("a marker is pending, want none")
				}
			},
		},
		{
			name: "RefreshWrittenAfterAWithdrawRunsAsItsOwnCycleOnTheNextTick", usage: 10, marked: true,
			duringHold: func(e *watchEnv, at time.Time) {
				if _, err := WithdrawCycleRequest(e.paths); err != nil {
					e.t.Fatal(err)
				}
				if err := RequestCycle(e.paths, CycleClear, at); err != nil {
					e.t.Fatal(err)
				}
			},
			check: func(t *testing.T, e *watchEnv, at time.Time) {
				assertIdleWithHoldReleased(t, e)
				if req, pending, _ := CycleRequested(e.paths); !pending || !req.RequestedAt.Equal(at) {
					t.Fatalf("marker = %+v pending %v, want the new request pending", req, pending)
				}
				e.tick()
				if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerRequested || !st.CycleRequestedAt.Equal(at) {
					t.Errorf("state = %+v, want a requested cycle for the new request", st)
				}
			},
		},
		{
			name: "HardStartWithARefreshWrittenDuringTheHoldLeavesItPending", usage: 2000,
			duringHold: func(e *watchEnv, at time.Time) {
				if err := RequestCycle(e.paths, CycleClear, at); err != nil {
					e.t.Fatal(err)
				}
			},
			check: func(t *testing.T, e *watchEnv, at time.Time) {
				if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerHard {
					t.Errorf("state = %+v, want a hard note request", st)
				}
				if req, pending, _ := CycleRequested(e.paths); !pending || !req.RequestedAt.Equal(at) {
					t.Errorf("marker = %+v pending %v, want the refresh left pending", req, pending)
				}
			},
		},
		{
			name: "HardStartConsumesTheMarkerPendingAtItsRead", usage: 2000, marked: true,
			check: func(t *testing.T, e *watchEnv, at time.Time) {
				if st := e.state(); st.Phase != PhaseHandoffRequested || st.CycleTrigger != TriggerHard {
					t.Errorf("state = %+v, want a hard note request", st)
				}
				if _, pending, _ := CycleRequested(e.paths); pending {
					t.Error("the marker read at the start is still pending")
				}
			},
		},
		{
			name: "StartBoundToAnotherStrandSavesNothingAndLeavesTheMarker", usage: 10, marked: true,
			duringHold: func(e *watchEnv, at time.Time) {
				e.setState(func(st *State) { st.Strand, st.WatcherStopping = "s2", true })
			},
			check: func(t *testing.T, e *watchEnv, at time.Time) {
				if st := e.state(); st.Strand != "s2" || st.Phase != PhaseIdle || !st.WatcherStopping {
					t.Errorf("state = %+v, want the rebinding untouched: strand s2, idle, WatcherStopping kept", st)
				}
				if _, pending, _ := CycleRequested(e.paths); !pending {
					t.Error("the marker was removed, want it left pending")
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := newWatchEnv(t)
			e.s.usage["a"] = tt.usage
			e.s.events = []shuttleengine.Event{stop("a")}
			if tt.marked {
				if err := RequestCycle(e.paths, CycleClear, e.clock.now); err != nil {
					t.Fatal(err)
				}
			}
			held := false
			var at time.Time
			e.c.onHold = func() {
				if held {
					return
				}
				held, at = true, e.clock.now.Add(time.Second)
				if tt.duringHold != nil {
					tt.duringHold(e, at)
				}
			}
			for tick := 0; tick < 3 && !held; tick++ {
				e.tick()
				e.clock.advance(11 * time.Second)
			}
			if !held {
				t.Fatal("the cycle start never took its creel hold")
			}
			tt.check(t, e, at)
		})
	}
}

// assertIdleWithHoldReleased fails unless the watcher stayed idle after taking its creel hold: the hold released and no note request or inject sent.
func assertIdleWithHoldReleased(t *testing.T, e *watchEnv) {
	t.Helper()
	if st := e.state(); st.Phase != PhaseIdle {
		t.Errorf("phase = %s, want idle", st.Phase)
	}
	if e.c.count("release:") != 1 || len(e.c.posts) != 0 {
		t.Errorf("releases = %d note requests = %d, want the hold released and no note requested", e.c.count("release:"), len(e.c.posts))
	}
}

func TestCycleRequest_RestartedWatcherMeasuresFromTheRecordedReadTime(t *testing.T) {
	tiergate.Require(t, 0)
	e := newCompactEnv(t)
	e.s.usage["a"] = 10
	e.s.events = []shuttleengine.Event{stop("a")}
	if err := RequestCycle(e.paths, CycleCompact, e.clock.now); err != nil {
		t.Fatal(err)
	}
	e.tick()
	e.clock.advance(11 * time.Second)
	e.tick()
	if e.state().Phase != PhaseHandoffRequested {
		t.Fatalf("phase = %s", e.state().Phase)
	}
	readAt := e.clock.now
	e.tick()
	// The journal forgets the read, so only the time the first watcher recorded can time the phase out.
	e.c.reads = nil
	e.w = e.newWatcher()
	e.clock.advance(100 * time.Second)
	e.tick()
	if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != "handoff timed out" {
		t.Errorf("state = %+v, want the restarted watcher to time out from the read at %v", st, readAt)
	}
}
