// connection_integration_linux_test.go covers a lease that waits on the caller's Provision while a package install runs.

package farmserve

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestALeaseThatWaitsForAFailedProvisionIsRefusedWithItsCause(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	program, _ := farmkit.AptStandIn(t, []string{"held-update"}, []string{"install"})
	dpkgStatus, err := filepath.Abs(dpkgStatusRecording)
	if err != nil {
		t.Fatal(err)
	}
	farmEnd, callerEnd := callerPair(t)
	// The first wait of the update holds the Provision until the test lets it go; later waits fire at once.
	release := make(chan time.Time)
	var held atomic.Bool
	clock := &steppedClock{}
	after := func(wait time.Duration) <-chan time.Time {
		if held.CompareAndSwap(false, true) {
			return release
		}
		return clock.after(wait)
	}
	c := connectionOn(farmEnd, &machine{
		toolchains: t.TempDir(), dpkgStatus: dpkgStatus, readTools: func() (string, string) { return "", "" },
		installer: &installer{program: program, after: after, now: clock.now},
	})
	lease, err := json.Marshal(farmwire.LeaseRequest{RunID: 7, Slots: 1, Tier: "tier1"})
	if err != nil {
		t.Fatal(err)
	}

	c.beginProvision([]byte(`{"packages":["jq"]}`))
	c.requestLease(lease)

	c.mu.Lock()
	waiting := len(c.waiting)
	c.mu.Unlock()
	if waiting != 1 {
		t.Fatalf("leases waiting for the Provision = %d; want 1", waiting)
	}
	close(release)
	frames := receiveEach(t, callerEnd, farmwire.FrameLeaseAnswer, farmwire.FrameProvisionState)
	c.dialer.running.Wait()

	var answer farmwire.LeaseAnswer
	if err := json.Unmarshal(frames[farmwire.FrameLeaseAnswer].Body, &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Granted || answer.RunID != 7 || !strings.Contains(answer.Refusal, "the farm could not install jq") {
		t.Errorf("lease answer = %+v; want run 7 refused with the cause of the failed install", answer)
	}
}
