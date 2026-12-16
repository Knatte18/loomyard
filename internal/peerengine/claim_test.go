// claim_test.go covers the claim hubs of one machine take on the port a peer pins for a shared origin.

package peerengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAForwardClaimedByOneHubNamesItToAnother(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dirs := machineDirs(t, 0, false)
	releaseFirst, err := peerengine.ClaimForward(dirs, "septim", 42100, "hub-one")
	if err != nil {
		t.Fatalf("ClaimForward() first error = %v; want the claim", err)
	}

	if _, err := peerengine.ClaimForward(dirs, "septim", 42100, "hub-two"); err == nil || !strings.Contains(err.Error(), "hub-one") {
		t.Errorf("ClaimForward() of a claimed port error = %v; want a refusal naming hub-one", err)
	}
	releaseOther, err := peerengine.ClaimForward(dirs, "septim", 42101, "hub-two")
	if err != nil {
		t.Errorf("ClaimForward() of another port error = %v; want the claim", err)
	} else {
		releaseOther()
	}

	releaseFirst()
	releaseSecond, err := peerengine.ClaimForward(dirs, "septim", 42100, "hub-two")
	if err != nil {
		t.Fatalf("ClaimForward() after the release error = %v; want the claim", err)
	}
	releaseSecond()
}
