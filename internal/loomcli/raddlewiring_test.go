// raddlewiring_test.go pins the history rule that gives Raddle-Write a fresh start.
// It also pins the done marker Raddle-File reads from the raddle store, and how the board it files on judges a write.

package loomcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// Not parallel: it sets the state directory and the session's name in the process environment.
func TestOpenHubBoard_JudgesWaitsAndGateCallsButNoSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv(standalonestate.StateHomeEnv, t.TempDir())
	t.Setenv("BOARD_SKIP_GIT", "1")
	// A board that took this name would refuse the session every task it makes.
	t.Setenv(agentname.StrandNameEnv, "ab:pair:weaver")
	hub := boardkit.HubWithBoardConfig(t)
	bolt := fabriclayout.BoltDir(hub)
	if err := fabricengine.WriteShortname(bolt, "ab"); err != nil {
		t.Fatalf("WriteShortname() = %v; want nil", err)
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() = %v; want nil", err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatalf("hubregistry.Open() = %v; want nil", err)
	}
	if err := records.Record(hubregistry.Entry{HubPath: hub, Shortname: "ab"}); err != nil {
		t.Fatalf("Record() = %v; want nil", err)
	}
	tmuxTier := []yamlengine.KV{{
		Key: "tiers.tier2", Value: `{command: "go test {targets}", all_targets: ./..., timeout_min: 1, counter: go-json, tmux: true}`,
	}}
	if err := configengine.Set(configengine.Dirs{Board: bolt}, gateslot.ConfigSpec(), configengine.LayerDefault, tmuxTier); err != nil {
		t.Fatalf("set the hub's tiers: %v", err)
	}
	board, err := openHubBoard(&lymcwd.Location{HubPath: hub, WorktreeName: "pair", AnchorRel: "."})
	if err != nil {
		t.Fatalf("openHubBoard() = %v; want nil", err)
	}

	tests := []struct {
		slug      string
		dependsOn []string
		body      string
		// wantError and wantWarning are parts of the refusal and of the steps warning; empty wants none.
		wantError   string
		wantWarning string
	}{
		{slug: "plain"},
		{slug: "listed-hub", dependsOn: []string{"ab:elsewhere"}},
		{slug: "unlisted-hub", dependsOn: []string{"zz:elsewhere"}, wantError: "lym creel hubs"},
		{slug: "whole-tmux-tier", body: "Run `lym gate test --tier 2 --all`.", wantWarning: "`lym gate test --tier 2 --all`"},
	}
	for _, tt := range tests {
		result, err := board.UpsertTaskReporting(map[string]any{
			"slug": tt.slug, "title": tt.slug, "kind": boardengine.KindTask, "labels": []string{boardengine.LabelBug},
			"depends_on": tt.dependsOn, "body": tt.body,
		})
		if (err != nil) != (tt.wantError != "") || err != nil && !strings.Contains(err.Error(), tt.wantError) {
			t.Errorf("%s: UpsertTaskReporting() = %v; want an error containing %q", tt.slug, err, tt.wantError)
		}
		if (result.StepsWarning != "") != (tt.wantWarning != "") || !strings.Contains(result.StepsWarning, tt.wantWarning) {
			t.Errorf("%s: steps warning = %q; want one containing %q", tt.slug, result.StepsWarning, tt.wantWarning)
		}
	}
}

func TestFreshRaddleEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		history      []shedengine.HistoryEntry
		wantFresh    bool
		wantPosition int
	}{
		{"NoHistory", nil, false, 0},
		{"EntryFromRecordWrite", []shedengine.HistoryEntry{{Producer: loomshed.NameRecordWrite, Outcome: shedengine.Done}}, false, 0},
		{
			"ReturnFromRaddleFile",
			[]shedengine.HistoryEntry{
				{Producer: loomshed.NameRecordWrite, Outcome: shedengine.Done},
				{Producer: loomshed.NameRaddleWrite, Outcome: shedengine.Done},
				{Producer: loomshed.NameRaddleFile, Outcome: shedengine.Stuck, RoutedTo: loomshed.NameRaddleWrite},
			},
			true, 3,
		},
		{
			"GotoIntoTheRow",
			[]shedengine.HistoryEntry{
				{Producer: loomshed.NameRaddleFile, Outcome: shedengine.Stuck},
				{Producer: loomshed.NameRaddleWrite, Outcome: shedengine.OutcomeGoto},
			},
			true, 2,
		},
		{"GotoElsewhere", []shedengine.HistoryEntry{{Producer: loomshed.NameRecordWrite, Outcome: shedengine.OutcomeGoto}}, false, 0},
		{"RaddleFileStuckRoutedElsewhere", []shedengine.HistoryEntry{{Producer: loomshed.NameRaddleFile, Outcome: shedengine.Stuck, RoutedTo: loomshed.NameRecordWrite}}, false, 0},
		{"StuckAtTheRowItself", []shedengine.HistoryEntry{{Producer: loomshed.NameRaddleWrite, Outcome: shedengine.Stuck}}, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fresh, position := freshRaddleEntry(tt.history)
			if fresh != tt.wantFresh || position != tt.wantPosition {
				t.Errorf("freshRaddleEntry() = %v, %d; want %v, %d", fresh, position, tt.wantFresh, tt.wantPosition)
			}
		})
	}
}

func TestRaddleWriteEnvStoreCold(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		mode loomengine.RaddleMode
		want bool
	}{
		{"AutoModeStores", loomengine.RaddleModeAuto, true},
		{"ParentModeSkips", loomengine.RaddleModeParent, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
			proposalPath := loomengine.RaddleProposal(location)
			if err := os.MkdirAll(filepath.Dir(proposalPath), 0o755); err != nil {
				t.Fatalf("create the raddle directory: %v", err)
			}
			if err := os.WriteFile(proposalPath, []byte("proposal"), 0o644); err != nil {
				t.Fatalf("write the proposal: %v", err)
			}
			statePath, lockPath := loomengine.RaddleStatePath(location), loomengine.RaddleStateLockPath(location)
			if _, err := loomshed.UpdateRaddleState(statePath, lockPath, func(stored *loomshed.RaddleState) { stored.Mode = tt.mode }); err != nil {
				t.Fatalf("UpdateRaddleState() = %v; want nil", err)
			}

			env := raddleWriteEnv(location, loomengine.Config{}, "", "", modelspec.Registry{}, "pair", nil)
			if err := env.Deps.StoreCold(); err != nil {
				t.Fatalf("StoreCold() = %v; want nil", err)
			}

			cold, err := os.ReadFile(loomengine.RaddleColdProposal(location))
			stored := err == nil && string(cold) == "proposal"
			recorded, err := loomshed.ReadRaddleState(statePath, lockPath)
			if err != nil {
				t.Fatalf("ReadRaddleState() = %v; want nil", err)
			}
			if stored != tt.want || recorded.ColdStored != tt.want {
				t.Errorf("in %s mode the cold proposal stored = %v and cold_stored = %v; want both %v", tt.mode, stored, recorded.ColdStored, tt.want)
			}
		})
	}
}

func TestRaddleFileDepsStoreDone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	created := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// storeSketch is the Sketch the store.json under the board directory belongs to, empty for a store with none.
		storeSketch  string
		storedHash   string
		askedCreated time.Time
		askedHash    string
		want         bool
	}{
		{"MatchingCreatedStampAndHash", "plan", "hash-1", created, "hash-1", true},
		{"AnotherHash", "plan", "hash-1", created, "hash-2", false},
		{"AnotherCreatedStamp", "plan", "hash-1", created.Add(time.Hour), "hash-1", false},
		{"AnotherSketchSlug", "other", "hash-1", created, "hash-1", false},
		{"EmptyStore", "", "", created, "hash-1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			location := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "pair", AnchorRel: "."}
			if tt.storeSketch != "" {
				// Filed names the run's slug too, so the closure must tell a Sketch that filed that slug from the run's own Sketch.
				data, err := json.Marshal(boardengine.RaddleStoreEntry{Created: created, Hash: tt.storedHash, Filed: []string{"plan", "part-a"}})
				if err != nil {
					t.Fatalf("marshal the store record: %v", err)
				}
				dir := boardengine.RaddleStoreDir(fabriclayout.BoardDir(location.HubPath), tt.storeSketch)
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatalf("create the store directory: %v", err)
				}
				if err := os.WriteFile(filepath.Join(dir, "store.json"), data, 0o644); err != nil {
					t.Fatalf("write store.json: %v", err)
				}
			}

			got, err := raddleFileDeps(location, "plan").StoreDone(tt.askedCreated, tt.askedHash)
			if err != nil || got != tt.want {
				t.Errorf("StoreDone(%v, %q) = %t, %v; want %t, nil", tt.askedCreated, tt.askedHash, got, err, tt.want)
			}
		})
	}
}
