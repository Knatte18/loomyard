// relayer_quiet_test.go pins the mail the relay keeps from the orch when there is nothing to settle.
// It runs over a real creel store driven in process.

package relayengine_test

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRelay_MailsTheOrchNothingForAnAgentWaitingOnItsAnswer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	w := newRelayWorld(t, stopclass.LevelFull)
	module := w.newRelay()
	// A first tick reads the relay's mailbox, which makes its program a receiver creel knows.
	w.tick(module)

	// The orch answers the agent's question by telling it to wait,
	// and the agent then ends its turns held.
	question := w.post("where are the farm results?", true)
	w.tick(module)
	forward := w.forwardOf("[relay] question p: ")
	if _, err := w.store.ReplyWith(creelengine.StrandSender(orchStrand), forward.ID, "wait, I will forward them"); err != nil {
		t.Fatalf("ReplyWith(orch) = %v; want nil", err)
	}
	answeredAt := w.clock.Now()
	w.tickAt(module, answeredAt)
	if replies := w.readAll(askerStrand); len(replies) != 1 || replies[0].ReplyTo != question {
		t.Fatalf("the asker's mail = %+v; want the relayed reply to #%d", replies, question)
	}
	w.postHeldNotice("waiting for the forwarded results")

	w.tickAt(module, answeredAt.Add(30*time.Minute))
	if mail := w.readAll(orchStrand); len(mail) != 0 {
		t.Errorf("the orch got %+v within the wait's bound; want nothing", mail)
	}
	if !slices.ContainsFunc(w.events, func(event hubevents.Draft) bool { return event.Delivery == hubevents.DeliveryBatched }) {
		t.Errorf("hub events = %+v; want the held-turn notice recorded for the batched report", w.events)
	}
	w.tickAt(module, answeredAt.Add(61*time.Minute))
	w.forwardOf("[relay] run-post p: ")
}
