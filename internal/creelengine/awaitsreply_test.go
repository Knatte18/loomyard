// `awaitsreply_test.go` pins awaits-reply: which questions a strand still waits on, in the store and through the daemon.
// It also pins open-questions: the hub's questions still open.
// It also pins unread-since: how long a strand has left its mail unread.
// It also pins settle-unanswered: a program settling a question it holds.

package creelengine_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// autonomyProgram is a program that holds rerouted questions.
const autonomyProgram = "ly:AUTONOMY"

// postRerouted posts a question from the asking strand to receiver, a program, with a fallback to the orchestrator, and returns its id.
func (e *env) postRerouted(t *testing.T, receiver string) int64 {
	t.Helper()
	posted, err := e.store.PostWith(strand(alpha), receiver, "which schema?", creelengine.PostOptions{
		ExpectReply: true, Tags: creelengine.PostTags{Fallback: orch},
	})
	if err != nil {
		t.Fatalf("PostWith(%s -> %s): %v", alpha, receiver, err)
	}
	return posted.ID
}

func TestStore_AwaitsReply(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// setup brings the store to the state the row asks alpha about.
		setup func(t *testing.T, e *env)
		want  bool
	}{
		{"AQuestionAStrandHoldsUnansweredIsAwaited", func(t *testing.T, e *env) {
			e.postMarked(t, strand(alpha), orch, "which schema?")
		}, true},
		{"AnAnswerTheAskerHasNotReadIsStillAwaited", func(t *testing.T, e *env) {
			id := e.postMarked(t, strand(alpha), orch, "which schema?")
			e.readBodies(t, strand(orch), "")
			if _, err := e.store.Reply(strand(orch), id, "v2"); err != nil {
				t.Fatalf("Reply: %v", err)
			}
		}, true},
		{"AnAnswerTheAskerReadEndsTheWait", func(t *testing.T, e *env) {
			id := e.postMarked(t, strand(alpha), orch, "which schema?")
			e.readBodies(t, strand(orch), "")
			if _, err := e.store.Reply(strand(orch), id, "v2"); err != nil {
				t.Fatalf("Reply: %v", err)
			}
			e.readBodies(t, strand(alpha), "")
		}, false},
		{"APlainMessageIsNoQuestion", func(t *testing.T, e *env) {
			e.post(t, strand(alpha), orch, "fyi")
		}, false},
		{"AQuestionAProgramHoldsIsNeverChasedSoItIsNotCounted", func(t *testing.T, e *env) {
			// A read makes batten's mailbox known, so it can hold mail.
			e.readBodies(t, program(batten), "")
			e.postMarked(t, strand(alpha), batten, "which schema?")
		}, false},
		{"AReroutedQuestionAProgramHoldsAndReadsIsAwaited", func(t *testing.T, e *env) {
			e.readBodies(t, program(autonomyProgram), "")
			e.postRerouted(t, autonomyProgram)
			e.readBodies(t, program(autonomyProgram), "")
		}, true},
		{"AReroutedQuestionAProgramReadIsStillAwaitedAfterRetentionAndARestart", func(t *testing.T, e *env) {
			e.readBodies(t, program(autonomyProgram), "")
			e.postRerouted(t, autonomyProgram)
			e.readBodies(t, program(autonomyProgram), "")
			e.clock.Advance(9 * 24 * time.Hour)
			if err := e.store.RollDay(); err != nil {
				t.Fatalf("RollDay: %v", err)
			}
			if awaits, err := e.store.AwaitsReply(alpha); err != nil || !awaits {
				t.Errorf("AwaitsReply(%s) after the roll = %v, %v; want true", alpha, awaits, err)
			}
			e.reopen(t)
		}, true},
		{"AQuestionAProgramHoldsWithNoFallbackIsNotAwaited", func(t *testing.T, e *env) {
			e.readBodies(t, program(autonomyProgram), "")
			e.postMarked(t, strand(alpha), autonomyProgram, "which schema?")
			e.readBodies(t, program(autonomyProgram), "")
		}, false},
		{"AnotherStrandsQuestionIsNotTheAskers", func(t *testing.T, e *env) {
			e.postMarked(t, strand(beta), orch, "which schema?")
		}, false},
		{"AQuestionSettledUnansweredEndsTheWait", func(t *testing.T, e *env) {
			e.writeJournal(t, "2026-10-01",
				`{"event":"posted","at":"2026-10-01T12:00:00Z","id":1,"from":"`+alpha+`","to":"`+orch+`","kind":"mail","body":"which schema?","expect_reply":true}`,
				`{"event":"read","at":"2026-10-01T12:00:00Z","id":1,"by":"`+orch+`"}`,
				`{"event":"unanswered","at":"2026-10-01T12:30:00Z","id":1,"reason":"`+creelengine.UnansweredNoReply+`"}`,
			)
			e.reopen(t)
		}, false},
		{"AQuestionReturnedUnreadToItsAskerIsNotAwaited", func(t *testing.T, e *env) {
			e.writeJournal(t, "2026-10-01",
				`{"event":"posted","at":"2026-10-01T12:00:00Z","id":1,"from":"`+alpha+`","to":"`+orch+`","kind":"mail","body":"which schema?","expect_reply":true}`,
				`{"event":"returned","at":"2026-10-01T12:30:00Z","id":1,"to":"`+alpha+`","receiver":"`+orch+`"}`,
			)
			e.reopen(t)
		}, false},
		{"UnreadMailAnsweringAnotherStrandsQuestionIsNotTheAskers", func(t *testing.T, e *env) {
			id := e.postMarked(t, strand(beta), orch, "which schema?")
			e.readBodies(t, strand(orch), "")
			replyID, err := e.store.Reply(strand(orch), id, "v2")
			if err != nil {
				t.Fatalf("Reply: %v", err)
			}
			e.reopenForwarded(t, replyID, beta, alpha)
		}, false},
		{"AQuestionThatLostItsFallbackStrandTooIsNotAwaitedAndItsAskerIsTold", func(t *testing.T, e *env) {
			e.store.SetFallbackAfter(5 * time.Minute)
			e.readBodies(t, program(autonomyProgram), "")
			id := e.postRerouted(t, autonomyProgram)
			e.start(t)
			for !e.movedToFallback(id) {
				e.sweepStep()
			}
			e.del.SetStrands(creelfake.LiveStrand(alpha), creelfake.LiveStrand(beta))
			e.sweepStep()
			e.sweepLast()
			e.awaitEvent(t, id, "undelivered")
			var notices []string
			for _, entry := range e.store.Log(creelengine.LogFilter{From: "ly:CREEL", To: alpha}) {
				if entry.Event == "posted" {
					notices = append(notices, entry.Subject)
				}
			}
			if len(notices) != 1 || !strings.Contains(notices[0], fmt.Sprintf("Message #%d to %s ended undelivered", id, orch)) {
				t.Errorf("notices to the asker = %q; want one that question #%d ended undelivered", notices, id)
			}
		}, false},
		{"AQuestionItsRemovedAskerLeftIsNoLongerAwaited", func(t *testing.T, e *env) {
			_, waiter, err := e.store.PostWait(strand(alpha), orch, "which schema?")
			if err != nil {
				t.Fatalf("PostWait: %v", err)
			}
			e.start(t)
			e.del.SetStrands(creelfake.LiveStrand(beta), creelfake.LiveStrand(orch))
			e.sweepStep()
			e.sweepLast()
			if outcome := awaitOutcome(t, waiter); outcome.Kind != creelengine.OutcomeUnanswered {
				t.Fatalf("wait answered %v; want unanswered", outcome.Kind)
			}
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			tt.setup(t, e)
			got, err := e.store.AwaitsReply(alpha)
			if err != nil {
				t.Fatalf("AwaitsReply(%q): %v", alpha, err)
			}
			if got != tt.want {
				t.Errorf("AwaitsReply(%q) = %v; want %v", alpha, got, tt.want)
			}
		})
	}

	t.Run("AnEmptyStrandIsRefused", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		_, err := e.store.AwaitsReply("")
		wantErr(t, err, "names no strand", "way forward")
	})
}

func TestStore_OpenQuestions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	e := newEnv(t)
	// A read makes batten's mailbox known, so it can hold mail.
	e.readBodies(t, program(batten), "")
	e.postMarked(t, strand(alpha), batten, "held by a program")
	e.readBodies(t, program(autonomyProgram), "")
	rerouted := e.postRerouted(t, autonomyProgram)
	e.post(t, strand(alpha), orch, "fyi")
	answered := e.postMarked(t, strand(beta), orch, "answered")
	open := e.postMarked(t, strand(alpha), orch, "still open")
	e.readBodies(t, strand(orch), "")
	if _, err := e.store.Reply(strand(orch), answered, "yes"); err != nil {
		t.Fatalf("Reply: %v", err)
	}

	got, err := e.store.OpenQuestions()
	if err != nil {
		t.Fatalf("OpenQuestions: %v", err)
	}
	want := []creelengine.OpenQuestion{{ID: rerouted, From: alpha, Posted: epoch}, {ID: open, From: alpha, Posted: epoch}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("OpenQuestions() mismatch (-want +got):\n%s", diff)
	}
	// The orch has read its mail, though it still owes an answer.
	if since, err := e.store.UnreadSince(orch); err != nil || !since.IsZero() {
		t.Errorf("UnreadSince(%q) = %v, %v; want zero after the read", orch, since, err)
	}
}

func TestStore_SettleUnanswered(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("AProgramSettlesTheReroutedQuestionItHolds", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		e.readBodies(t, program(autonomyProgram), "")
		id := e.postRerouted(t, autonomyProgram)
		if err := e.store.SettleUnanswered(program(autonomyProgram), id); err != nil {
			t.Fatalf("SettleUnanswered(%d): %v", id, err)
		}

		if awaits, err := e.store.AwaitsReply(alpha); err != nil || awaits {
			t.Errorf("AwaitsReply(%q) = %v, %v; want false after the settle", alpha, awaits, err)
		}
		if open, err := e.store.OpenQuestions(); err != nil || len(open) != 0 {
			t.Errorf("OpenQuestions() = %v, %v; want none after the settle", open, err)
		}
		var reasons []string
		for _, entry := range e.store.Log(creelengine.LogFilter{ID: id}) {
			if entry.Event == "unanswered" {
				reasons = append(reasons, entry.Reason)
			}
		}
		if len(reasons) != 1 || reasons[0] != creelengine.UnansweredHolderSettled {
			t.Errorf("unanswered reasons of #%d = %q; want [%q]", id, reasons, creelengine.UnansweredHolderSettled)
		}
		wantNotice := fmt.Sprintf("Message #%d to %s was settled unanswered by its holder; way forward: lym creel log --id %d shows its path, then ask again or decide without the answer", id, autonomyProgram, id)
		wantBodies(t, e.readBodies(t, strand(alpha), ""), wantNotice)
	})

	refusals := []struct {
		name string
		// setup returns who settles and which id.
		setup func(t *testing.T, e *env) (creelengine.Sender, int64)
		want  []string
	}{
		{"AStrandIsRefused", func(t *testing.T, e *env) (creelengine.Sender, int64) {
			e.readBodies(t, program(autonomyProgram), "")
			return strand(orch), e.postRerouted(t, autonomyProgram)
		}, []string{"only a program", "lym creel post --reply"}},
		{"AnIdNoMessageHoldsIsRefused", func(t *testing.T, e *env) (creelengine.Sender, int64) {
			return program(autonomyProgram), 999
		}, []string{"no longer in the pool", "lym creel log"}},
		{"AQuestionAnotherProgramHoldsIsRefused", func(t *testing.T, e *env) (creelengine.Sender, int64) {
			e.readBodies(t, program(batten), "")
			return program(autonomyProgram), e.postRerouted(t, batten)
		}, []string{"not yours to settle", "lym creel log --id"}},
		{"ASecondSettleIsRefused", func(t *testing.T, e *env) (creelengine.Sender, int64) {
			e.readBodies(t, program(autonomyProgram), "")
			id := e.postRerouted(t, autonomyProgram)
			if err := e.store.SettleUnanswered(program(autonomyProgram), id); err != nil {
				t.Fatalf("SettleUnanswered(%d): %v", id, err)
			}
			return program(autonomyProgram), id
		}, []string{"no open question", "already settled"}},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			sender, id := tt.setup(t, e)
			wantErr(t, e.store.SettleUnanswered(sender, id), tt.want...)
		})
	}
}

func TestDaemon_AwaitsReplyAnswersThroughTheProtocol(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	r := newRig(t, true)
	r.start()
	c := r.client(strandClaim(alpha), nil, creelfake.NewClock(epoch))
	mustCall(t, c, creelengine.Request{Verb: creelengine.VerbPost, Receiver: orch, Text: "which schema?", ExpectReply: true})
	for _, tt := range []struct {
		strand string
		want   bool
	}{{alpha, true}, {beta, false}} {
		if got := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbAwaitsReply, From: tt.strand}).AwaitsReply; got != tt.want {
			t.Errorf("awaits-reply for %q = %v; want %v", tt.strand, got, tt.want)
		}
	}
	open := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbOpenQuestions}).OpenQuestions
	if len(open) != 1 || open[0].From != alpha {
		t.Errorf("open-questions = %+v; want the one question of %q", open, alpha)
	}
	for _, tt := range []struct {
		strand string
		want   time.Time
	}{{orch, epoch}, {beta, time.Time{}}} {
		if got := mustCall(t, c, creelengine.Request{Verb: creelengine.VerbUnreadSince, From: tt.strand}).UnreadSince; !got.Equal(tt.want) {
			t.Errorf("unread-since for %q = %v; want %v", tt.strand, got, tt.want)
		}
	}
}
