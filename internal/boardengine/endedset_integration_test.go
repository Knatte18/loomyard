// endedset_integration_test.go covers which runs a Bolt pull reads as ended from the board's run ledger on origin.
// Its hub is a hubforge hub, and the other machine writes the board's file on the hub's records origin.

package boardengine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestEndedSetOnOrigin drives Bolt pulls of a board whose local commit re-adds a run origin pruned.
// The rows run one after another on one hub, each on a run slug of its own;
// a row starts from the board the previous pull left level with origin.
// Each row names the engine read it alone guards.
func TestEndedSetOnOrigin(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const stamp = `,"created":"2026-01-02T03:04:05Z"`
	tests := []struct {
		name string
		slug string
		// added are the extra fields of the run's entry as origin first holds it.
		added string
	}{
		// The ended set is read from origin's ref: the local tip holds the run live.
		{"AnEntryPrunedOnOriginIsEndedEvenAfterLocalBoltFastForwardedPastTheRemoval", "a", stamp},
		// The run is found only by walking the ledger's history.
		{"AnEntryDoneAndThenPrunedOnOriginIsEnded", "c", stamp + `,"status":"done"`},
	}

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	board := h.BoardDir()
	branch := gitkit.CurrentBranch(t, board)
	onOrigin := func(t *testing.T, message string, entries ...string) {
		t.Helper()
		gitkit.CommitOnBare(t, h.RecordsBare, branch, boardengine.BoardFileRel(), boardkit.BoardFile(entries...), message)
	}
	var madeTags []string
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			onOrigin(t, "add the run", entryJSON(tt.slug, tt.added), entryJSON("b", ""))
			onOrigin(t, "prune the run", entryJSON("b", ""))
			gitkit.Git(t, board, "pull", "--ff-only")
			local := gitkit.CommitFile(t, board, boardengine.BoardFileRel(),
				boardkit.BoardFile(entryJSON(tt.slug, stamp), entryJSON("b", "")), "a local write of the pruned run")
			gitkit.CommitOnBare(t, h.RecordsBare, branch, "notes/up-"+tt.slug+".md", "up\n", "upstream work")

			skip, detail, err := fabricengine.NewBolt(board).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(h.Path))

			if err != nil || skip != "" {
				t.Fatalf("Pull() = %q, %q, %v; want the board brought up to date", skip, detail, err)
			}
			madeTags = append(madeTags, "set-aside/"+tt.slug+"/"+local[:12])
			want := slices.Sorted(slices.Values(madeTags))
			if got := strings.Fields(gitkit.Git(t, board, "tag", "--list", "set-aside/*")); !slices.Equal(got, want) {
				t.Errorf("set-aside tags after the %s row = %q; want %q", tt.slug, got, want)
			}
		})
	}
}
