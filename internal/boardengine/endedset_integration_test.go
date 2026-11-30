// endedset_integration_test.go covers which runs a Bolt pull reads as ended from the board's run ledger on origin.
// Its hubs are hubforge hubs, and the other machine writes the board's file on the hub's records origin.

package boardengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestEndedSetOnOrigin drives a Bolt pull of a board whose local commit re-adds a run origin pruned.
// Each row names the engine read it alone guards.
func TestEndedSetOnOrigin(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "a"
	const stamp = `,"created":"2026-01-02T03:04:05Z"`
	tests := []struct {
		name string
		// added are the extra fields of the run's entry as origin first holds it.
		added string
	}{
		// The ended set is read from origin's ref: the local tip holds the run live.
		{"AnEntryPrunedOnOriginIsEndedEvenAfterLocalBoltFastForwardedPastTheRemoval", stamp},
		// The run is found only by walking the ledger's history.
		{"AnEntryDoneAndThenPrunedOnOriginIsEnded", stamp + `,"status":"done"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			boardkit.InstallReplay(t)
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			board := h.BoardDir()
			branch := gitkit.CurrentBranch(t, board)
			onOrigin := func(message string, entries ...string) {
				gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), boardkit.BoardFile(entries...), message)
			}
			onOrigin("add the run", entryJSON(slug, tt.added), entryJSON("b", ""))
			onOrigin("prune the run", entryJSON("b", ""))
			gitkit.Git(t, board, "pull", "--ff-only")
			local := gitkit.CommitFile(t, board, boardengine.BoardFileRel(),
				boardkit.BoardFile(entryJSON(slug, stamp), entryJSON("b", "")), "a local write of the pruned run")
			gitkit.CommitOnBare(t, h.RecordsBare, branch, "notes/up.md", "up\n", "upstream work")

			skip, detail, err := fabricengine.NewBolt(board).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(h.Path))

			if err != nil || skip != "" {
				t.Fatalf("Pull() = %q, %q, %v; want the board brought up to date", skip, detail, err)
			}
			tag := "set-aside/" + slug + "/" + local[:12]
			if got := gitkit.Git(t, board, "tag", "--list", "set-aside/*"); got != tag {
				t.Errorf("set-aside tags = %q; want %q", got, tag)
			}
		})
	}
}
