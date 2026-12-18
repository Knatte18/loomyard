// module_quiet_test.go pins the mail the module keeps from the orch when there is nothing to settle,
// over a real creel store driven in process.

package autonomyengine_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestModule_MailsTheOrchNothingForAReleasedDraftOrAnAgentWaitingOnItsAnswer(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	w := newModuleWorld(t, stopclass.LevelFull)
	boardDir := filepath.Join(t.TempDir(), "board")
	boardkit.WriteBoard(t, boardDir,
		`{"id":1,"slug":"lone","title":"Lone","kind":"task","labels":["bug"],"depends_on":[],"status":"draft"}`,
		`{"id":2,"slug":"proj","title":"Project","kind":"project","labels":["feature"],"depends_on":[]}`,
		`{"id":3,"slug":"member","title":"Member","kind":"task","labels":["bug"],"depends_on":[],"status":"draft","project":"proj"}`,
	)
	config := boardengine.Config{
		Path: boardDir, Readme: "Home.md", DesignPrefix: "proposal-", SkipGit: true, StrandName: moduleSender,
		Types: []boardengine.Label{{Name: "feature"}, {Name: "bug"}},
	}
	board := boardengine.New(config)
	level := func(slug string) stopclass.Reading {
		if w.onLevel != nil {
			w.onLevel(slug)
		}
		return stopclass.Reading{Level: w.level, Read: true}
	}
	w.releaseOffers = func() (autonomyengine.ReleasePlan, error) {
		return autonomyengine.PlanReleases(board, config, "", level)
	}
	module := w.newModule()

	// The offers wait out their quiet window from a tick one window back.
	// Then the orch releases lone, and proj's last draft member, while the module reads their levels to plan its offers.
	w.tickAt(module, w.clock.Now().Add(-autonomyengine.OfferQuietWindow))
	releasedOnRead := map[string]string{"lone": "lone", "proj": "member"}
	w.onLevel = func(slug string) {
		if released, releases := releasedOnRead[slug]; releases {
			// The plan is read again as the offer is mailed, so each draft is released at its first read alone.
			delete(releasedOnRead, slug)
			if err := board.SetStatus(released, nil); err != nil {
				t.Errorf("SetStatus(%s, released) = %v; want nil", released, err)
			}
		}
	}
	w.tick(module)
	for _, message := range w.readAll(orchStrand) {
		if strings.HasPrefix(message.Body, "[autonomy] draft-offer") {
			t.Errorf("the orch got %q; want no offer of a draft released while the offers were planned", message.Body)
		}
	}
	w.onLevel = nil

	// The orch answers the agent's question by telling it to wait, and the agent then ends its turns held.
	question := w.post("where are the farm results?", true)
	w.tick(module)
	forward := w.forwardOf("[autonomy] question p: ")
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
	w.forwardOf("[autonomy] run-post p: ")
}
