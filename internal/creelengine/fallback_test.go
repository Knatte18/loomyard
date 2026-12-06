// fallback_test.go pins the fallback sweep: mail a program stops tending moves to the strand it would have reached.

package creelengine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// postPlainRerouted posts a plain message from the strand from to the program receiver with a Fallback naming the orch.
func (e *env) postPlainRerouted(t *testing.T, from, receiver, body string) int64 {
	t.Helper()
	posted, err := e.store.PostWith(strand(from), receiver, body, creelengine.PostOptions{Tags: creelengine.PostTags{Fallback: orch}})
	if err != nil {
		t.Fatalf("PostWith(%s -> %s): %v", from, receiver, err)
	}
	return posted.ID
}

// movedToFallback reports whether the log of message id shows a move to its fallback strand.
func (e *env) movedToFallback(id int64) bool {
	return slices.Contains(eventsOf(e.store.Log(creelengine.LogFilter{ID: id})), "fell-back")
}

func TestScheduler_FallbackMovesAStaleProgramHeldPost(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const fallbackAfter = 5 * time.Minute
	e := newEnv(t)
	e.store.SetFallbackAfter(fallbackAfter)
	// A read makes the program's mailbox known, so it can hold mail.
	e.readBodies(t, program(autonomyProgram), "")
	question := e.postRerouted(t, autonomyProgram)
	readPlain := e.postPlainRerouted(t, beta, autonomyProgram, "read by the program")
	e.readBodies(t, program(autonomyProgram), "")
	unreadPlain := e.postPlainRerouted(t, beta, autonomyProgram, "never read")
	noFallback := e.post(t, strand(alpha), autonomyProgram, "no fallback")
	e.start(t)

	if err := e.store.MarkHeld(strand(alpha), []int64{question}); err == nil || !strings.Contains(err.Error(), "only a program") {
		t.Errorf("MarkHeld by a strand = %v; want a refusal saying only a program marks", err)
	}
	// The program marks the question before each sweep until the bound has passed since the posts.
	posted := e.clock.Now()
	var lastMark time.Time
	marksAsked := 0
	for e.clock.Now().Sub(posted) < fallbackAfter {
		if err := e.store.MarkHeld(program(autonomyProgram), []int64{question, 999}); err != nil {
			t.Fatalf("MarkHeld: %v", err)
		}
		marksAsked++
		lastMark = e.clock.Now()
		e.sweepStep()
	}
	// A mark younger than a quarter of the bound stands, so the journal holds fewer marks than the program asked for.
	// The log never lists a mark, so the journal's text is counted.
	marksJournaled := strings.Count(journalText(t, e.geom), `"event":"marked"`)
	if marksJournaled == 0 || marksJournaled >= marksAsked {
		t.Errorf("the journal holds %d marks of #%d after %d marks asked for; want some, and fewer", marksJournaled, question, marksAsked)
	}
	wantMoved := func(stage string, moved map[int64]bool) {
		t.Helper()
		for id, want := range moved {
			if got := e.movedToFallback(id); got != want {
				t.Errorf("%s: message #%d moved to its fallback = %v; want %v", stage, id, got, want)
			}
		}
	}
	wantMoved("after the program marked the question each sweep",
		map[int64]bool{unreadPlain: true, question: false, readPlain: false, noFallback: false})

	// The marks stop; each sweep leaves the question with the program until the bound has passed since the last mark.
	// The last mark asked for may have left an older one standing, up to a quarter of the bound before it.
	for e.clock.Now().Sub(lastMark) < fallbackAfter {
		e.sweepStep()
		if e.clock.Now().Sub(lastMark) < fallbackAfter-fallbackAfter/4 {
			wantMoved("before the bound since the last mark", map[int64]bool{question: false})
		}
	}
	wantMoved("the bound after the last mark",
		map[int64]bool{unreadPlain: true, question: true, readPlain: false, noFallback: false})

	got := e.readBodies(t, strand(orch), "")
	slices.Sort(got)
	if want := []string{"never read", "which schema?"}; !slices.Equal(got, want) {
		t.Errorf("the orch read %q; want %q", got, want)
	}
	e.chaseTicks(16)
	e.awaitEvent(t, question, "chased")
}
