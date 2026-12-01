// relay_test.go covers what a lease refuses before it sends the held farm anything.

package farmlisten

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLeaseOfAFarmOfAnotherProtocolIsRefused(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	farms := newHub(Options{}, State{})
	// The held farm has no connection, so a request that is sent anyway panics.
	farms.held = &heldFarm{farm: Farm{Machine: "septim", Protocol: 1}}

	relay, _, err := farms.lease(context.Background(), farmwire.LeaseRequest{Slots: 1}, io.Discard)

	if relay != nil || err == nil {
		t.Fatalf("lease() = %+v, %v; want a refusal", relay, err)
	}
	for _, want := range []string{"speaks protocol 1", "this listener protocol 4", "`lym gate farm pair`"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("lease() error = %q; want it to name %q", err, want)
		}
	}
}
