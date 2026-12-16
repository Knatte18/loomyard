// relay_test.go covers what a lease refuses before it sends the held farm anything.
// It also covers how much of a run a relay buffers for a client that lags behind.

package farmlisten

import (
	"context"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRelayBuffersForALaggingClient(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// laggingRelay returns the relay of a run whose client takes nothing, since no drain runs.
	laggingRelay := func() *runRelay {
		return &runRelay{hub: newHub(Options{}, State{}), farm: &heldFarm{}, more: make(chan struct{}, 1), over: make(chan struct{})}
	}
	cancelled := func(relay *runRelay) bool {
		select {
		case <-relay.done():
			return true
		default:
			return false
		}
	}

	t.Run("AWholeResultsFileIsBuffered", func(t *testing.T) {
		t.Parallel()
		relay := laggingRelay()
		chunk, err := json.Marshal(farmwire.ResultsChunk{Data: make([]byte, farmwire.MaxChunkBytes)})
		if err != nil {
			t.Fatal(err)
		}

		for range farmwire.MaxResultsFileBytes / farmwire.MaxChunkBytes {
			relay.receive(farmwire.Frame{Type: farmwire.FrameResultsChunk, Body: chunk})
		}

		if cancelled(relay) {
			t.Errorf("relay after a results file of %d bytes is cancelled; want it buffered", farmwire.MaxResultsFileBytes)
		}
	})

	t.Run("OutputPastItsBoundCancelsTheRun", func(t *testing.T) {
		t.Parallel()
		relay := laggingRelay()
		output := make([]byte, farmwire.RunBufferBytes/2)

		relay.receive(farmwire.Frame{Type: farmwire.FrameRunData, Body: output})
		relay.receive(farmwire.Frame{Type: farmwire.FrameRunData, Body: output})
		if cancelled(relay) {
			t.Fatalf("relay after %d bytes of output is cancelled; want it buffered", farmwire.RunBufferBytes)
		}
		relay.receive(farmwire.Frame{Type: farmwire.FrameRunData, Body: []byte("x")})

		if !cancelled(relay) {
			t.Errorf("relay after output past %d bytes is not cancelled; want it cancelled", farmwire.RunBufferBytes)
		}
	})
}

func TestAListenerOfOnePeerHoldsItsFarmAndOneThatNamesNoPeer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farms := newHub(Options{Peers: []string{"farm-a", "farm-b"}}, State{})
	for _, tt := range []struct {
		peer string
		want bool
	}{{"farm-a", true}, {"farm-b", true}, {"", true}, {"farm-c", false}} {
		if got := farms.admits(Farm{Peer: tt.peer}); got != tt.want {
			t.Errorf("admits(farm of peer %q) = %v; want %v", tt.peer, got, tt.want)
		}
	}
}

func TestLeaseOfAFarmThatIsDownNamesItsCauseBeforeTheProtocol(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farms := newHub(Options{}, State{})
	farms.links[0].held = &heldFarm{farm: Farm{Machine: "septim", Protocol: 1, Down: "the farm runs lym build aaaa"}}

	relay, _, err := farms.lease(context.Background(), farmwire.LeaseRequest{Slots: 1}, io.Discard)

	if relay != nil || err == nil {
		t.Fatalf("lease() = %+v, %v; want a refusal", relay, err)
	}
	if !strings.Contains(err.Error(), "the farm runs lym build aaaa") || strings.Contains(err.Error(), "speaks protocol") {
		t.Errorf("lease() error = %q; want it to name the down cause and not the protocol", err)
	}
}

func TestLeaseOfAFarmOfAnotherProtocolIsRefused(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farms := newHub(Options{}, State{})
	// The held farm has no connection, so a request that is sent anyway panics.
	farms.links[0].held = &heldFarm{farm: Farm{Machine: "septim", Protocol: 1}}

	relay, _, err := farms.lease(context.Background(), farmwire.LeaseRequest{Slots: 1}, io.Discard)

	if relay != nil || err == nil {
		t.Fatalf("lease() = %+v, %v; want a refusal", relay, err)
	}
	for _, want := range []string{"speaks protocol 1", "this listener protocol " + strconv.Itoa(farmwire.ProtocolVersion), "peer setup script"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("lease() error = %q; want it to name %q", err, want)
		}
	}
}
