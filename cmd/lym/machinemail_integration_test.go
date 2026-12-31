// machinemail_integration_test.go is the contract of netkit's machine mail stand-in:
// the stand-in and lym's carrier take, refuse, hand out and settle the same letters alike.

package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/netkit"

	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// startMachineMailDaemon runs the creel daemon of h in process, on delivery, as a machine called machine.
func startMachineMailDaemon(t *testing.T, h *hubforge.Hub, machine string, delivery *creelfake.Delivery) {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("ProcessRoot() = %v", err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v", err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatalf("MakeCreelSocketDir() = %v", err)
	}
	epoch := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- creelengine.Run(ctx, creelengine.Options{
			Geometry: geometry, Delivery: delivery, Clock: creelfake.NewClock(epoch), PollClock: creelfake.NewClock(epoch),
			ParentPID: proc.ParentPID, Bridge: creelfake.NewBridge(machine), Ready: func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the daemon did not listen")
	}
}

func TestMachineMail_TheStandInAnswersAsTheCarrierDoes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.NewHub(t, ".")
	stateDir := t.TempDir()
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := records.Record(hubregistry.Entry{HubPath: h.Path, Shortname: hubforge.TestShortname, RecordedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	orch := hubforge.TestShortname + ":orch"
	// The test process is the pane of the hub's orch, so the daemon takes its strand claim as the orch's.
	delivery := creelfake.NewDelivery()
	strand := creelfake.LiveStrand(orch)
	strand.PanePID = os.Getpid()
	delivery.SetStrands(strand)
	startMachineMailDaemon(t, h, "beta", delivery)

	posted := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)
	hello := farmwire.PeerMail{From: "zz:orch", ID: 7, To: orch, Body: "hello", Posted: posted}
	carrier := creelcli.PeerMail{State: func() (string, error) { return stateDir, nil }}
	standIn := &netkit.StandInMachineMail{Orchs: []string{orch}}
	// The rows run in order: the second offers the first's letter again.
	for _, row := range []struct {
		name      string
		letter    farmwire.PeerMail
		wantError bool
	}{
		{"ToTheHubsOrch", hello, false},
		{"TheSameLetterAgain", hello, false},
		{"ToAnOrchOfAShortnameNoHubHolds", farmwire.PeerMail{From: "zz:orch", ID: 8, To: "nohub:orch", Body: "for no hub", Posted: posted}, true},
		{"ToAnAgentOfTheHubThatIsNoOrch", farmwire.PeerMail{From: "zz:orch", ID: 9, To: hubforge.TestShortname + ":driver", Body: "for a driver", Posted: posted}, false},
	} {
		got, gotErr := carrier.Deliver("alpha", false, row.letter)
		want, wantErr := standIn.Deliver("alpha", false, row.letter)
		if (gotErr != nil) != row.wantError || (wantErr != nil) != row.wantError {
			t.Errorf("%s: the carrier answered the error %v and the stand-in %v; want both to answer an error: %v", row.name, gotErr, wantErr, row.wantError)
			continue
		}
		if gotErr == nil && (got == "") != (want == "") {
			t.Errorf("%s: the carrier refused with %q and the stand-in with %q; want both to take it or both to refuse it", row.name, got, want)
		}
	}

	during := farmwire.PeerMail{From: "zz:orch", ID: 10, To: orch, Body: "during a passing fault", Posted: posted}
	delivery.SetStrandsError(errors.New("the multiplexer does not answer"))
	if refusal, err := carrier.Deliver("alpha", false, during); refusal != "" || err == nil {
		t.Errorf("Deliver with an unreadable strand list = (%q, %v); want no refusal and an error, so the letter is offered again", refusal, err)
	}
	delivery.SetStrandsError(nil)
	if refusal, err := carrier.Deliver("alpha", false, during); refusal != "" || err != nil {
		t.Errorf("Deliver once the strand list reads again = (%q, %v); want the letter taken", refusal, err)
	}

	poster, err := creelcli.NewStrandClient(h.Location, orch)
	if err != nil {
		t.Fatalf("NewStrandClient() = %v", err)
	}
	bodies := []string{"delivered over the link", "refused over the link"}
	for _, body := range bodies {
		if _, err := poster.Post("alpha::"+orch, body); err != nil {
			t.Fatalf("Post(%q) = %v", body, err)
		}
	}
	letters, err := carrier.Outbound("alpha")
	if err != nil {
		t.Fatalf("the carrier's Outbound = %v", err)
	}
	if len(letters) != len(bodies) {
		t.Fatalf("the carrier's Outbound = %+v; want one letter per post", letters)
	}
	for i, letter := range letters {
		if letter.From != orch || letter.To != orch || letter.Body != bodies[i] {
			t.Errorf("the carrier's letter %d = %+v; want %q from %s to %s", i, letter, bodies[i], orch, orch)
		}
	}
	standIn.Hold("alpha", letters...)
	for name, answer := range map[string]func(string) ([]farmwire.PeerMail, error){"carrier": carrier.Outbound, "stand-in": standIn.Outbound} {
		if other, err := answer("gamma"); err != nil || len(other) != 0 {
			t.Errorf("the %s's Outbound for another machine = (%+v, %v); want no letter", name, other, err)
		}
	}
	if held, err := standIn.Outbound("alpha"); err != nil || !slices.Equal(held, letters) {
		t.Errorf("the stand-in's Outbound = (%+v, %v); want the letters the carrier handed out", held, err)
	}

	for i, refusal := range []string{"", "creel: zz:orch takes no such message"} {
		if err := carrier.Settle("alpha", letters[i], refusal); err != nil {
			t.Fatalf("the carrier's Settle(%q) = %v", refusal, err)
		}
		if err := standIn.Settle("alpha", letters[i], refusal); err != nil {
			t.Fatalf("the stand-in's Settle(%q) = %v", refusal, err)
		}
	}
	for name, answer := range map[string]func(string) ([]farmwire.PeerMail, error){"carrier": carrier.Outbound, "stand-in": standIn.Outbound} {
		if left, err := answer("alpha"); err != nil || len(left) != 0 {
			t.Errorf("the %s's Outbound after both settles = (%+v, %v); want no letter", name, left, err)
		}
	}

	// A letter is settled by its hub's shortname, so one from a shared shortname would be sent again at each round.
	if _, err := poster.Post("alpha::"+orch, "posted before the shortname was shared"); err != nil {
		t.Fatalf("Post() = %v", err)
	}
	if alone, err := carrier.Outbound("alpha"); err != nil || len(alone) != 1 {
		t.Fatalf("the carrier's Outbound of the one hub = (%+v, %v); want its letter", alone, err)
	}
	twin := hubforge.NewHub(t, ".")
	if err := records.Record(hubregistry.Entry{HubPath: twin.Path, Shortname: hubforge.TestShortname, RecordedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if shared, err := carrier.Outbound("alpha"); err != nil || len(shared) != 0 {
		t.Errorf("the carrier's Outbound with two hubs of one shortname = (%+v, %v); want no letter", shared, err)
	}
}
