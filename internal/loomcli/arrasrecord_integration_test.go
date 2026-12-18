// arrasrecord_integration_test.go holds the helpers that plant a run's decision record state on a hub pair.
// It also drives the decision verbs' Record-Seed path over a real hub copy.
// TestLoomVerbsOverABadReedPair uses the helpers for the first start's stored-record check.
// It uses them for the Record-Seed Stuck recoveries too.

package loomcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// upsertBoardEntry writes a released task entry for slug on loc's hub board.
// A non-nil record is stored as the entry's decision record, which flags it discussed.
func upsertBoardEntry(t *testing.T, loc *lymcwd.Location, slug string, record []byte) {
	t.Helper()
	boardDir := fabriclayout.BoardDir(loc.HubPath)
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: boardDir}, "board")
	if err != nil {
		t.Fatalf("load the board config: %v", err)
	}
	cfg.Path = boardDir
	board := boardengine.New(cfg)
	if _, err := board.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": "task", "labels": []string{"bug"}}); err != nil {
		t.Fatalf("UpsertTask(%s): %v", slug, err)
	}
	if err := board.SetStatus(slug, nil); err != nil {
		t.Fatalf("SetStatus(%s, nil): %v", slug, err)
	}
	if record == nil {
		return
	}
	if err := board.StoreDecisionRecord(slug, record); err != nil {
		t.Fatalf("StoreDecisionRecord(%s): %v", slug, err)
	}
}

// writeRunStatus writes status as loc's self-run status file.
func writeRunStatus(t *testing.T, loc *lymcwd.Location, status shedengine.Status) {
	t.Helper()
	lockPath := shedrun.StatusLock(loc, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create the status lock directory: %v", err)
	}
	if err := state.WriteJSON(shedrun.StatusFile(loc, shedrun.SelfRunID), lockPath, status); err != nil {
		t.Fatalf("write the run status: %v", err)
	}
}

// readRunStatus reads loc's self-run status file, failing the test when it is absent.
func readRunStatus(t *testing.T, loc *lymcwd.Location) shedengine.Status {
	t.Helper()
	status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID))
	if err != nil || !found {
		t.Fatalf("read the run status: found=%v err=%v", found, err)
	}
	return status
}

// TestDecisionAdd_ArrasRunTakesTheRecordSeedPath drives `decision add` on an arras run before and past Record-Seed.
// Before it, a run with no record is sent to resume; past it, an uncommitted record is sent to the Record-Seed goto.
// The rows share one hub copy and run in order.
// It runs without t.Parallel: the strand environment variable is process-global.
func TestDecisionAdd_ArrasRunTakesTheRecordSeedPath(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv(agentname.StrandNameEnv, "")

	hub := copyHubTemplate(t, pairHubRegistration)
	pair, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("resolve the pair: %v", err)
	}
	seedGoRun(t, pair, shedrun.RecipeArras)

	tests := []struct {
		name string
		row  string
		// writeRecord leaves a decision record on disk, uncommitted.
		writeRecord bool
		want        []string
	}{
		{name: "BeforeRecordSeed", row: loomshed.NamePreflight, want: []string{"no decision record", "once Record-Seed has run", `run "lym loom resume"`}},
		{name: "PastRecordSeedWithAnUncommittedRecord", row: loomshed.NamePlanWrite, writeRecord: true, want: []string{"not committed at HEAD", `"lym loom goto --to Record-Seed"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeRunStatus(t, pair, shedengine.Status{State: shedengine.StateBlocked, CurrentProducer: tt.row})
			if tt.writeRecord {
				record := runRecordOf(pair, shedrun.RecipeArras)
				if err := os.MkdirAll(record.dir, 0o755); err != nil {
					t.Fatalf("create the discussion directory: %v", err)
				}
				if err := os.WriteFile(record.path, []byte(decisionPriorRecord), 0o644); err != nil {
					t.Fatalf("write the decision record: %v", err)
				}
			}

			var out bytes.Buffer
			code := clihelp.ExecuteIn(Command(), pair.WorktreePath(), &out, []string{"decision", "add", "--by", "operator", "--title", "T", "--decision", "D.", "--rationale", "R."})

			if code != 1 {
				t.Fatalf("decision add exit = %d; want 1; output: %s", code, out.String())
			}
			for _, want := range tt.want {
				envelope.RequireErr(t, out.String(), want)
			}
			if strings.Contains(out.String(), loomshed.NameRecordWrite) {
				t.Errorf("decision add output names %s; want the arras run's own Record-Seed; output: %s", loomshed.NameRecordWrite, out.String())
			}
		})
	}
}
