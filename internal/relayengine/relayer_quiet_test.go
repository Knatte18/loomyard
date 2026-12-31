// relayer_quiet_test.go pins the mail the relay keeps from the orch when there is nothing to settle.
// It runs over a real creel store driven in process.

package relayengine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRelay_MailsTheOrchNothingForAnAgentWaitingOnItsAnswer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	w := newRelayWorld(t, stopclass.LevelOn)
	module := w.newRelay()
	// A first tick reads the relay's mailbox, which makes its program a receiver creel knows.
	w.tick(module)

	// The orch answers the agent's question by telling it to wait,
	// and the agent then ends its turns held.
	holdAnswered := func(answeredAt time.Time) {
		t.Helper()
		question := w.post("where are the farm results?", true)
		w.tickAt(module, answeredAt)
		forward := w.forwardOf("[relay] question p: ")
		if _, err := w.store.ReplyWith(creelengine.StrandSender(orchStrand), forward.ID, "wait, I will forward them"); err != nil {
			t.Fatalf("ReplyWith(orch) = %v; want nil", err)
		}
		w.tickAt(module, answeredAt)
		if replies := w.readAll(askerStrand); len(replies) != 1 || replies[0].ReplyTo != question {
			t.Fatalf("the asker's mail = %+v; want the relayed reply to #%d", replies, question)
		}
		w.postHeldNotice("waiting for the forwarded results")
	}
	answeredAt := w.clock.Now()
	holdAnswered(answeredAt)

	w.tickAt(module, answeredAt.Add(30*time.Minute))
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch got %+v within the wait's bound; want nothing", mail)
	}
	if !slices.ContainsFunc(w.events, func(event hubevents.Draft) bool { return event.Delivery == hubevents.DeliveryBatched }) {
		t.Errorf("hub events = %+v; want the held-turn notice recorded for the batched report", w.events)
	}
	const runPostPrefix = "[relay] run-post p: "
	// One listing that lacks the agent's strand does not end the wait.
	w.del.SetStrands(creelfake.HookStrand(orchStrand))
	w.tickAt(module, answeredAt.Add(40*time.Minute))
	w.del.SetStrands(creelfake.HookStrand(orchStrand), creelfake.HookStrand(askerStrand))
	w.tickAt(module, answeredAt.Add(61*time.Minute))
	w.forwardOf(runPostPrefix)

	// The notice of an agent whose strand is gone by the wait's bound never reaches the orch.
	answeredAt = answeredAt.Add(2 * time.Hour)
	holdAnswered(answeredAt)
	w.tickAt(module, answeredAt.Add(time.Minute))
	w.del.SetStrands(creelfake.HookStrand(orchStrand))
	w.tickAt(module, answeredAt.Add(61*time.Minute))
	w.tickAt(module, answeredAt.Add(62*time.Minute))
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch got %+v about an agent that ended; want nothing", mail)
	}

	// A new agent under the name of one that ended waits for nothing, so its own notice goes out at once and alone.
	w.del.SetStrands(creelfake.HookStrand(orchStrand), creelfake.HookStrand(askerStrand))
	answeredAt = answeredAt.Add(2 * time.Hour)
	holdAnswered(answeredAt)
	w.tickAt(module, answeredAt.Add(time.Minute))
	successor := creelfake.HookStrand(askerStrand)
	successor.GUID = "guid-successor"
	w.del.SetStrands(creelfake.HookStrand(orchStrand), successor)
	w.postHeldNotice("the new agent stopped early")
	w.tickAt(module, answeredAt.Add(2*time.Minute))
	if got := forwardFileOf(t, w.forwardOf(runPostPrefix), runPostPrefix); !strings.Contains(got, "the new agent stopped early") {
		t.Errorf("the forward of the new agent's notice lacks its words:\n%s", got)
	}
	w.tickAt(module, answeredAt.Add(61*time.Minute))
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch got %+v of the agent that ended; want nothing", mail)
	}
}
