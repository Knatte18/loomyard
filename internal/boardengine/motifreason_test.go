// motifreason_test.go covers the check in motifreason.go through the Board facade:
// which writes leave a bug or enhancement task on the motif recipe, and which sessions state the reason.

package boardengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newMotifReasonBoard returns a board written by strandName, and its path.
// The draft bug task fix runs darn.
// The draft bug task legacy runs motif with no reason, and the draft bug task reasoned runs motif with a reason.
// The enhancement note idea waits to be promoted, and the draft feature task design runs darn.
func newMotifReasonBoard(t *testing.T, strandName string) (*boardengine.Board, string) {
	t.Helper()
	configDir := writeBoardConfig(t, "readme: Home.md\ndesign_prefix: proposal-\ndefault_recipe: darn\n"+
		"types:\n  bug: Broken\n  enhancement: Better\n  feature: New\nlabels:\n  undecided: Not decided\n")
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: configDir}, "board")
	if err != nil {
		t.Fatalf("LoadConfig() error = %v; want nil", err)
	}
	cfg.Path = t.TempDir()
	cfg.SkipGit = true
	cfg.StrandName = strandName
	seedBoardJSON(t, cfg.Path,
		`{"id":1,"slug":"fix","title":"F","kind":"task","labels":["bug"],"recipe":"darn","status":"draft"}`,
		`{"id":2,"slug":"legacy","title":"L","kind":"task","labels":["bug"],"recipe":"motif","status":"draft"}`,
		`{"id":3,"slug":"reasoned","title":"R","kind":"task","labels":["bug"],"recipe":"motif","status":"draft","motif_reason":"new store"}`,
		`{"id":4,"slug":"idea","title":"I","kind":"note","labels":["enhancement"]}`,
		`{"id":5,"slug":"design","title":"D","kind":"task","labels":["feature"],"recipe":"darn","status":"draft"}`,
	)
	return boardengine.New(cfg), cfg.Path
}

// TestMotifReasonGuard pins that a bug or enhancement task runs motif only with a stated reason,
// and that no run's agent states one.
// A task that stood on motif with no reason before the write still takes other writes.
// A refused row leaves board.json byte-identical.
func TestMotifReasonGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		orch     = "ly:orch"
		runAgent = "ly:other:darn"
	)

	tests := []struct {
		name       string
		strandName string
		act        func(b *boardengine.Board) error
		// refusal lists the texts the refusal holds; nil means the write passes.
		refusal []string
		// wantReasons maps a slug to the motif reason the passing write leaves on it.
		wantReasons map[string]string
	}{
		{name: "the operator moves a bug task to motif with no reason", refusal: []string{`"fix"`, "motif_reason", "lym board entry-types"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "fix", "recipe": "motif"})
				return err
			}},
		{name: "the operator moves a bug task to motif with a reason", wantReasons: map[string]string{"fix": "needs a new store"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "fix", "recipe": "motif", "motif_reason": "  needs a new store  "})
				return err
			}},
		{name: "the orch moves a bug task to motif with a reason", strandName: orch, wantReasons: map[string]string{"fix": "new design"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "fix", "recipe": "motif", "motif_reason": "new design"})
				return err
			}},
		{name: "a run agent states a reason", strandName: runAgent, refusal: []string{runAgent, `"fix"`, "orch", "lym board entry-types"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "fix", "recipe": "motif", "motif_reason": "new design"})
				return err
			}},
		{name: "a run agent clears a stated reason", strandName: runAgent, refusal: []string{runAgent, `"reasoned"`, "clear the reason"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "reasoned", "recipe": "darn", "motif_reason": ""})
				return err
			}},
		{name: "a run agent moves a bug task to motif with no reason", strandName: runAgent,
			refusal: []string{`"fix"`, "give it recipe darn", "report to the orch", "lym board entry-types"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "fix", "recipe": "motif"})
				return err
			}},
		{name: "the operator promotes an enhancement note to motif with no reason", refusal: []string{`"idea"`, "motif_reason"},
			act: func(b *boardengine.Board) error {
				_, err := b.PromoteTo("idea", "motif", "", nil)
				return err
			}},
		{name: "the operator clears the reason of a bug task on motif", refusal: []string{`"reasoned"`, "motif_reason"},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "reasoned", "motif_reason": ""})
				return err
			}},
		{name: "the operator moves a feature task to motif with no reason", wantReasons: map[string]string{"design": ""},
			act: func(b *boardengine.Board) error {
				_, err := b.UpsertTask(map[string]any{"slug": "design", "recipe": "motif"})
				return err
			}},
		{name: "a run agent edits bug tasks already on motif", strandName: runAgent,
			wantReasons: map[string]string{"legacy": "", "reasoned": "new store"},
			act: func(b *boardengine.Board) error {
				if _, err := b.UpsertTask(map[string]any{"slug": "legacy", "body": "more"}); err != nil {
					return err
				}
				_, err := b.UpsertTask(map[string]any{"slug": "reasoned", "body": "more"})
				return err
			}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b, boardPath := newMotifReasonBoard(t, tt.strandName)
			boardFile := filepath.Join(boardPath, "board.json")
			before, err := os.ReadFile(boardFile)
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}

			err = tt.act(b)

			if tt.refusal == nil {
				if err != nil {
					t.Fatalf("write refused: %v", err)
				}
				for slug, want := range tt.wantReasons {
					task, found, err := b.GetTask(slug)
					if err != nil || !found {
						t.Fatalf("GetTask(%s) = found %v, %v; want the entry", slug, found, err)
					}
					if task.MotifReason != want {
						t.Errorf("motif reason of %s = %q; want %q", slug, task.MotifReason, want)
					}
				}
				return
			}
			if err == nil {
				t.Fatal("write passed; want it refused")
			}
			for _, want := range tt.refusal {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal %q lacks %q", err.Error(), want)
				}
			}
			after, readErr := os.ReadFile(boardFile)
			if readErr != nil {
				t.Fatalf("read board.json: %v", readErr)
			}
			if string(after) != string(before) {
				t.Errorf("board.json changed on a refused write:\n%s\nwant:\n%s", after, before)
			}
		})
	}
}
