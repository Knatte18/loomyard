// watcher_replies_test.go tests how the refusal of a `defer` reply and the note gate work together.

package orchengine

import (
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertRefusals checks that the note request was followed by n refusals to the orch.
// Each must name the note and its template, and differ from the note request.
func (e *watchEnv) assertRefusals(n int) {
	e.t.Helper()
	bodies := e.c.postBodies(fakeOrchStrandName)
	if len(bodies) != n+1 {
		e.t.Fatalf("posts to the orch = %q, want the note request and %d refusals", bodies, n)
	}
	for _, body := range bodies[1:] {
		if body == bodies[0] {
			e.t.Errorf("refusal %q repeats the note request", body)
		}
		for _, want := range []string{e.state().PendingHandoff, e.paths.NoteTemplatePath} {
			if !strings.Contains(body, want) {
				e.t.Errorf("refusal %q must contain %q", body, want)
			}
		}
	}
}

// TestWatcher_DeferRefusalAndNoteGate drives a refused defer to the end of the note phase in both cycle modes.
func TestWatcher_DeferRefusalAndNoteGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	modes := []struct {
		name   string
		newEnv func(*testing.T) *watchEnv
		next   Phase
	}{
		{"Clear", newWatchEnv, PhaseClearing},
		{"Compact", newCompactEnv, PhaseCompacting},
	}
	aborts := []struct {
		name    string
		trigger func(*watchEnv)
		reason  string
	}{
		{"Question", func(e *watchEnv) { e.s.events = append(e.s.events, ask("which note?")) }, "session asked a question during the handoff"},
		{"Timeout", func(e *watchEnv) { e.clock.advance(101 * time.Second) }, "handoff timed out"},
	}
	for _, mode := range modes {
		t.Run(mode.name+"_ReadRefusalNeedsALaterTurnEnd", func(t *testing.T) {
			t.Parallel()
			e := mode.newEnv(t)
			e.injectHandoff()
			e.reply("defer")
			e.tick()
			e.tick()
			e.assertRefusals(1)
			// A turn end recorded just before the orch read the refusal, so the note is half written in the turn the refusal started.
			e.writeHandoff()
			e.s.events = append(e.s.events, shuttleengine.Event{Kind: shuttleengine.EventStop, Message: "defer turn", At: e.clock.now})
			e.tick()
			if st := e.state(); st.Phase != PhaseHandoffRequested || len(e.c.injects) != 0 {
				t.Fatalf("phase = %s injects = %+v, want the gate shut until the refusal's turn ends", st.Phase, e.c.injects)
			}
			e.endTurn("note")
			if st := e.state(); st.Phase != mode.next || len(e.c.injects) != 1 {
				t.Fatalf("phase = %s injects = %+v, want %s with its step sent", st.Phase, e.c.injects, mode.next)
			}
			if n := e.c.count("withdraw:"); n != 0 {
				t.Errorf("withdraws = %d, want none for a refusal the orch read", n)
			}
		})
		t.Run(mode.name+"_UnreadRefusalIsWithdrawnBeforeTheStep", func(t *testing.T) {
			t.Parallel()
			e := mode.newEnv(t)
			e.injectHandoff()
			e.c.unreadPosts = true
			e.reply("defer")
			e.tick()
			e.assertRefusals(1)
			refusal := e.c.posts[1].ID
			e.c.failNext("withdraw", errBoom)
			e.finishNote()
			if st := e.state(); st.Phase != PhaseHandoffRequested || len(e.c.injects) != 0 || st.Stuck != errBoom.Error() {
				t.Fatalf("state = %+v, want the gate held by the failed withdraw", st)
			}
			e.tick()
			if st := e.state(); st.Phase != mode.next || len(e.c.injects) != 1 || !e.c.withdrawnPosts[refusal] {
				t.Fatalf("state = %+v withdrawn = %v, want %s with refusal %d withdrawn", st, e.c.withdrawnPosts, mode.next, refusal)
			}
		})
		t.Run(mode.name+"_LostWithdrawAnswerStillPassesTheGate", func(t *testing.T) {
			t.Parallel()
			e := mode.newEnv(t)
			e.injectHandoff()
			e.c.unreadPosts = true
			e.reply("defer")
			e.tick()
			e.assertRefusals(1)
			refusal := e.c.posts[1].ID
			e.c.failNext("withdrawlost", errBoom)
			e.finishNote()
			if st := e.state(); st.Phase != PhaseHandoffRequested || !e.c.withdrawnPosts[refusal] || len(e.c.injects) != 0 {
				t.Fatalf("state = %+v withdrawn = %v, want the gate held with refusal %d withdrawn", st, e.c.withdrawnPosts, refusal)
			}
			e.tick()
			if st := e.state(); st.Phase != mode.next || len(e.c.injects) != 1 {
				t.Fatalf("state = %+v injects = %+v, want %s once the journal shows the withdrawn refusal", st, e.c.injects, mode.next)
			}
		})
		for _, abort := range aborts {
			t.Run(mode.name+"_"+abort.name+"AbortWithdrawsTheUnreadRefusal", func(t *testing.T) {
				t.Parallel()
				e := mode.newEnv(t)
				e.injectHandoff()
				e.c.unreadPosts = true
				e.reply("defer")
				e.tick()
				e.assertRefusals(1)
				refusal := e.c.posts[1].ID
				abort.trigger(e)
				e.tick()
				if st := e.state(); st.Phase != PhaseIdle || st.LastAbortReason != abort.reason || !e.c.withdrawnPosts[refusal] {
					t.Fatalf("state = %+v withdrawn = %v, want idle by %q with refusal %d withdrawn", st, e.c.withdrawnPosts, abort.reason, refusal)
				}
			})
		}
	}
}

// TestWatcher_DeferRefusalIsPostedOncePerDefer pins how many refusals reach the orch across failures and repeated defers.
func TestWatcher_DeferRefusalIsPostedOncePerDefer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("FailedPostIsSentAgain", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.injectHandoff()
		e.reply("defer")
		e.c.failNext("post", errBoom)
		e.tick()
		e.assertRefusals(0)
		e.w = e.newWatcher()
		e.tick()
		e.tick()
		e.assertRefusals(1)
	})
	t.Run("JournaledPostIsAdopted", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.injectHandoff()
		e.reply("defer")
		e.c.journalFails = []error{errBoom}
		e.tick()
		e.tick()
		e.assertRefusals(0)
		if len(e.c.sent) != 1 || e.state().RequestID != e.c.sent[0].ID {
			t.Errorf("sent = %+v state = %+v, want the one journaled refusal adopted", e.c.sent, e.state())
		}
	})
	t.Run("UnacknowledgedReplyIsRefusedOnce", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.injectHandoff()
		e.reply("defer")
		e.c.failNext("acknowledge", errBoom)
		e.tick()
		e.tick()
		e.assertRefusals(1)
	})
	t.Run("DeferOfTheRefusalIsRefusedToo", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.injectHandoff()
		e.reply("defer")
		e.tick()
		e.reply("defer")
		e.tick()
		e.assertRefusals(2)
	})
	t.Run("DeferAfterTheNoteIsNotRefused", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.injectHandoff()
		e.writeHandoff()
		e.reply("defer")
		e.tick()
		e.assertRefusals(0)
		e.endTurn("note")
		if st := e.state(); st.Phase != PhaseClearing {
			t.Errorf("phase = %s, want clearing", st.Phase)
		}
	})
	t.Run("WithdrawnResumeLineHasItsMarkCleared", func(t *testing.T) {
		t.Parallel()
		e := newWatchEnv(t)
		e.injectHandoff()
		e.noticedResumedEntry()
		e.c.unreadPosts = true
		e.reply("defer")
		e.tick()
		e.c.withdrawn = []CreelWithdrawn{{ID: 5, Subject: pauserecord.ResumeLine}}
		e.finishNote()
		if st := e.state(); st.Phase != PhaseClearing || st.ResumeLineWithdrawn {
			t.Fatalf("state = %+v, want clearing with no resume line left to settle", st)
		}
		for _, session := range e.orchSessions() {
			if session.ResumeNoticed {
				t.Errorf("session = %+v, want the withdrawn resume line's mark cleared", session)
			}
		}
	})
}
