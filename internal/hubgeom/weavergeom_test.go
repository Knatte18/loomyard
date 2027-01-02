// weavergeom_test.go pins WeaverGeometry against the weaverengine accessors and the other packages' joins.
// The fixture keeps the hub, the worktree root and the anchor path in three distinct directories,
// so a field mix-up inside WeaverGeometry surfaces instead of passing silently.

package hubgeom

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

//testtiming:keep pins every WeaverGeometry directory against the accessors of the packages that own them, which the integration test covering its blocks never reads
func TestWeaverGeometry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		anchorRel string
	}{
		{"subpath-anchored fixture", filepath.Join("sub", "dir")},
		{"unanchored fixture", "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hub := filepath.Join(t.TempDir(), "some-hub-LYMHUB")
			worktreeName := "some-worktree"
			worktreeRoot := filepath.Join(hub, worktreeName)
			anchorPath := filepath.Join(worktreeRoot, tt.anchorRel)
			l := &lymcwd.Location{
				RepoName:     "distinct-repo-name",
				HubPath:      hub,
				WorktreeName: worktreeName,
				AnchorRel:    tt.anchorRel,
			}

			got := WeaverGeometry(l)

			checks := []struct {
				field     string
				got, want string
			}{
				{"AnchorRoot", got.AnchorRoot, anchorPath},
				{"WorktreeRoot", got.WorktreeRoot, worktreeRoot},
				{"PaneCwd", got.PaneCwd, anchorPath},
				{"RunDir", got.RunDir, weaverengine.Dir(anchorPath)},
				{"ReportsDir", got.ReportsDir, weaverengine.ReportsDir(anchorPath)},
				{"ScratchDir", got.ScratchDir, weaverengine.ScratchDir(anchorPath)},
				{"PromptsDir", got.PromptsDir, weaverengine.PromptsDir(anchorPath)},
				{"StencilsDir", got.StencilsDir, fabriclayout.StencilsDir(hub)},
				{"SpecsDir", got.SpecsDir, fabriclayout.SpecsDir(hub)},
				{"PlanDir", got.PlanDir, planparser.PlanDir(anchorPath)},
				{"VerifyDir", got.VerifyDir, verifytree.Dir(anchorPath)},
				{"GateWaitDir", got.GateWaitDir, gateslot.WaitDir(anchorPath)},
				{"DecisionRecordPath", got.DecisionRecordPath, loomengine.DiscussionDecisionRecord(l)},
			}
			for _, c := range checks {
				if c.got != c.want {
					t.Errorf("WeaverGeometry(l).%s = %q; want %q", c.field, c.got, c.want)
				}
			}
			if got.GateSlots == nil {
				t.Fatal("WeaverGeometry(l).GateSlots = nil; want the hub's pool")
			}
			if want := gateslot.Dir(fabriclayout.BoardDir(hub)); got.GateSlots.Dir != want {
				t.Errorf("WeaverGeometry(l).GateSlots.Dir = %q; want %q", got.GateSlots.Dir, want)
			}
			boardDir := fabriclayout.BoardDir(hub)
			gateConfig := configengine.ConfigFile(boardDir, "gate")
			// No board directory exists yet, so the error gives the standalone way forward.
			if _, err := got.GateSlots.Limits(); err == nil || !strings.Contains(err.Error(), gateConfig) || !strings.Contains(err.Error(), `run "lym config gate"`) || !strings.Contains(err.Error(), "_lym directory") {
				t.Errorf("GateSlots.Limits() before gate.yaml exists = %v; want an error naming %q, lym config gate and the _lym directory", err, gateConfig)
			}
			if err := os.MkdirAll(filepath.Dir(gateConfig), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(gateConfig, []byte("slots: 0\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := got.GateSlots.Limits(); err == nil || !strings.Contains(err.Error(), gateConfig) || !strings.Contains(err.Error(), `fix it with "lym config gate" from the prime`) {
				t.Errorf("GateSlots.Limits() over slots: 0 = %v; want an error naming %q and lym config gate", err, gateConfig)
			}
			if err := os.WriteFile(gateConfig, []byte("slots: 3\nbusy_quit_sec: 9\ntiers: {tier0: {command: x, timeout_min: 5, counter: vstest, parallel: 5}}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			wantLimits := gateslot.Limits{Slots: 3, Tier0Parallel: 5, BusyQuit: 9 * time.Second}
			if limits, err := got.GateSlots.Limits(); err != nil || limits != wantLimits {
				t.Errorf("GateSlots.Limits() = (%+v, %v); want the board dir's gate.yaml as %+v", limits, err, wantLimits)
			}

			// The fixture anchor has no _lym/, so this also pins that the machine layer loads from such an anchor.
			machineConfig := configengine.MachineFile(boardDir, "gate")
			if err := os.MkdirAll(filepath.Dir(machineConfig), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(machineConfig, []byte("tier_parallel: {tier0: 0}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			wantNamed := "load " + gateConfig + " and " + machineConfig
			if _, err := got.GateSlots.Limits(); err == nil || !strings.Contains(err.Error(), wantNamed) {
				t.Errorf("GateSlots.Limits() over a machine tier_parallel.tier0: 0 = %v; want an error holding %q", err, wantNamed)
			}
			if err := os.WriteFile(machineConfig, []byte("slots: 1\ntier_parallel: {tier0: 8}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			wantLimits = gateslot.Limits{Slots: 1, Tier0Parallel: 8, BusyQuit: 9 * time.Second}
			if limits, err := got.GateSlots.Limits(); err != nil || limits != wantLimits {
				t.Errorf("GateSlots.Limits() with a machine override = (%+v, %v); want %+v", limits, err, wantLimits)
			}
			if got.GateConfig == nil {
				t.Fatal("WeaverGeometry(l).GateConfig = nil; want the hub's gate config reader")
			}
			if cfg, err := got.GateConfig(); err != nil || cfg.Slots != 1 || cfg.TierParallel["tier0"] != 8 {
				t.Errorf("GateConfig() = (slots %d, tier_parallel %v, %v); want the hub file under this machine's override, slots 1 and tier0 parallel 8", cfg.Slots, cfg.TierParallel, err)
			}
			loads := 0
			counted := gateSlotsLoadedBy(l, func(dirs configengine.Dirs) (gateslot.Config, error) {
				loads++
				return gateslot.LoadConfig(dirs)
			})
			for range 3 {
				if limits, err := counted.Limits(); err != nil || limits != wantLimits {
					t.Errorf("Limits() of the counted pool = (%+v, %v); want %+v", limits, err, wantLimits)
				}
			}
			if loads != 1 {
				t.Errorf("3 reads of an unchanged config loaded it %d times; want 1", loads)
			}
			if err := os.WriteFile(machineConfig, []byte("slots: 2\ntier_parallel: {tier0: 8}\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			wantLimits.Slots = 2
			if limits, err := counted.Limits(); err != nil || limits != wantLimits || loads != 2 {
				t.Errorf("Limits() after an edit = (%+v, %v) with %d loads; want %+v with 2", limits, err, loads, wantLimits)
			}
			lease, err := got.GateSlots.Acquire(context.Background(), gateslot.Holder{Worktree: worktreeName, Site: "weavergeom_test"})
			if err != nil {
				t.Fatalf("GateSlots.Acquire() = %v; want a lease", err)
			}
			t.Cleanup(func() { _ = lease.Release() })
		})
	}
}
