// engineworktree_integration_test.go drives EngineWorktree over one real hub from hubforge:
// the prime, a task pair, a beam marked through the origin record and a beam known only by the board's flag.

package hubgeom_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestEngineWorktree pins the name and kind told for each worktree of a hub.
// It pins the account directory under the Bolt's scratch tree.
// It pins the beam.account each worktree's Account reads and the file that set it:
// the prime reads the Bolt checkout's beam.yaml, never its worktree's, and a beam reads its own beam.yaml.
// A task reads the prime's file, never its own.
// A pair whose board entry carries the beam flag before any origin mark reads as a beam.
func TestEngineWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := h.Location

	const (
		taskSlug   = "ew-task"
		markedSlug = "ew-beam-marked"
		boardSlug  = "ew-beam-board"
	)
	for _, slug := range []string{taskSlug, markedSlug, boardSlug} {
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{SkipPush: true})
	}
	origin, found, err := fabricengine.ReadOriginFor(prime, markedSlug)
	if err != nil || !found {
		t.Fatalf("ReadOriginFor(%q) = found %v, error %v; want a record", markedSlug, found, err)
	}
	origin.Beam = true
	if err := fabricengine.WriteOrigin(nil, prime, markedSlug, origin); err != nil {
		t.Fatalf("WriteOrigin(%q): %v", markedSlug, err)
	}
	board := `{"version":1,"entries":[` +
		`{"id":0,"slug":"` + boardSlug + `","title":"Board beam","kind":"project","labels":["bug"],"beam":true}]}`
	if err := os.WriteFile(filepath.Join(h.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
		t.Fatalf("write board.json: %v", err)
	}
	locate := func(slug string) *lymcwd.Location {
		t.Helper()
		location, err := lymcwd.Resolve(fabricengine.WorktreePath(prime, slug))
		if err != nil {
			t.Fatalf("lymcwd.Resolve(%q): %v", slug, err)
		}
		return location
	}
	primeFile := configengine.ConfigFile(h.BoardDir(), "beam")
	markedFile := configengine.ConfigFile(locate(markedSlug).AnchorPath(), "beam")
	writeFile(t, primeFile, "account: 2\n")
	writeFile(t, configengine.ConfigFile(prime.AnchorPath(), "beam"), "account: 4\n")
	writeFile(t, markedFile, "account: 3\n")
	writeFile(t, configengine.ConfigFile(locate(taskSlug).AnchorPath(), "beam"), "account: auto\n")
	wantAccountDir := filepath.Join(fabriclayout.HubScratchDir(prime.HubPath), lymdirs.ClaudeAccountsDirName)

	tests := []struct {
		name        string
		location    *lymcwd.Location
		wantName    string
		wantKind    shuttleengine.WorktreeKind
		wantAccount shuttleengine.WorktreeAccount
	}{
		{"Prime", prime, prime.WorktreeName, shuttleengine.WorktreePrime, shuttleengine.WorktreeAccount{Value: "2", Place: primeFile}},
		{"TaskPairReadsThePrimeOverItsOwnFile", locate(taskSlug), taskSlug, shuttleengine.WorktreeTask, shuttleengine.WorktreeAccount{Value: "2", Place: primeFile}},
		{"BeamMarkedThroughTheOriginRecord", locate(markedSlug), markedSlug, shuttleengine.WorktreeBeam, shuttleengine.WorktreeAccount{Value: "3", Place: markedFile}},
		{"BeamKnownOnlyByTheBoardFlag", locate(boardSlug), boardSlug, shuttleengine.WorktreeBeam, shuttleengine.WorktreeAccount{Value: "2", Place: primeFile}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := hubgeom.EngineWorktree(tt.location)
			if got.Name != tt.wantName || got.Kind != tt.wantKind {
				t.Errorf("EngineWorktree(%q) = name %q, kind %q; want name %q, kind %q", tt.wantName, got.Name, got.Kind, tt.wantName, tt.wantKind)
			}
			if got.AccountDir != wantAccountDir {
				t.Errorf("EngineWorktree(%q).AccountDir = %q; want %q", tt.wantName, got.AccountDir, wantAccountDir)
			}
			account, err := got.Account("")
			if err != nil {
				t.Fatalf("EngineWorktree(%q).Account() error = %v; want nil", tt.wantName, err)
			}
			if account != tt.wantAccount {
				t.Errorf("EngineWorktree(%q).Account() = %+v; want %+v", tt.wantName, account, tt.wantAccount)
			}
			wantPinned := tt.wantAccount
			if tt.wantKind == shuttleengine.WorktreeTask {
				wantPinned = shuttleengine.WorktreeAccount{Value: "B", Place: "the account pin of the task's worktree on this machine"}
			}
			pinned, err := got.Account("B")
			if err != nil {
				t.Fatalf("EngineWorktree(%q).Account(%q) error = %v; want nil", tt.wantName, "B", err)
			}
			if pinned != wantPinned {
				t.Errorf("EngineWorktree(%q).Account(%q) = %+v; want %+v", tt.wantName, "B", pinned, wantPinned)
			}
		})
	}
}
