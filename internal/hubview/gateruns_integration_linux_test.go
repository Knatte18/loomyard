// gateruns_integration_linux_test.go reads a hub's farm queue through a running farm listener with a built farm server.

package hubview

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/farmkit"
)

func TestGateRows_ShowTheHubsRunOfItsListenersQueueReport(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The listener's socket lies below the hub, so the hub's path is short.
	hubPath := farmkit.ShortDir(t)
	farm := farmkit.ConnectFarm(t, lymbin.InstallFarm(t, lymbin.Build(t)), 2, lymbin.StartFarm, lymbin.FarmServerAt,
		func(opts *farmlisten.Options) { opts.Paths = farmlisten.NewPaths(fabriclayout.HubScratchDir(hubPath)) })
	for _, worktree := range []string{filepath.Join(hubPath, "ours"), "/elsewhere/hub/theirs"} {
		lease, err := farmlisten.RequestFarmLease(t.Context(), farm.Paths.Socket,
			farmwire.LeaseRequest{Slots: 1, Tier: "tier1", Worktree: worktree, ExpectedSeconds: 120})
		if err != nil {
			t.Fatalf("RequestFarmLease(%s) error = %v", worktree, err)
		}
		t.Cleanup(func() { _ = lease.Release() })
	}
	state := farmkit.WaitState(t, farm.Paths, func(s farmlisten.State) bool { return s.Queue != nil && len(s.Queue.Holders) == 2 })
	machine, err := machinename.Name()
	if err != nil {
		t.Fatal(err)
	}

	gate, err := readHubGate(Hub{Shortname: "aa", Path: hubPath})
	if err != nil {
		t.Fatalf("readHubGate() error = %v", err)
	}
	rows := gateRows(gate, "here", time.Now(), "")

	if len(rows) != 1 {
		t.Fatalf("gateRows() = %+v; want the run of this hub's worktree alone", rows)
	}
	if row := rows[0]; row.Name != "ours" || row.Tier != "tier1" || row.Host != machine || row.State != gateRunning || !row.InFlight {
		t.Errorf("row = %+v; want ours running tier1 on %s", row, machine)
	}
	if got := rows[0].Progress; !got.Bar || !strings.HasSuffix(got.Text, " / 2m0s") {
		t.Errorf("progress = %+v; want a bar against the two minutes its caller sent", got)
	}
	if threads := state.Farms[0].Threads; threads == 0 || gate.farm.Threads != threads {
		t.Errorf("the farm's threads = %d; want the %d its record names, above zero", gate.farm.Threads, threads)
	}
}
