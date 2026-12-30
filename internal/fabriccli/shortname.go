// shortname.go implements `lym fabric shortname [<shortname>]`: it prints the hub's recorded shortname,
// or records one on a hub that has none.

package fabriccli

import (
	"context"
	"io"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/output"
)

// runShortname prints the hub's recorded shortname when given no argument.
// Given a valid shortname, it records it when the hub has none, and commits the record when it is uncommitted.
// It then pushes what the board still owes origin.
// The hub's shortname is repo-wide, so the verb reads and writes the Bolt checkout, reached from any worktree of the hub.
func runShortname(ctx context.Context, out io.Writer, args []string) int {
	// Nothing has been mutated yet at cwd/location resolution: a bare output.Err carries no record.
	_, l, err := resolveWarpLocation(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}
	boltDir := fabriclayout.BoltDir(l.HubPath)
	if len(args) == 0 {
		recorded, found := fabricengine.ReadShortname(boltDir)
		if !found {
			return output.Err(out, "this hub records no repo shortname; way forward: run `lym fabric shortname <shortname>`, 2-6 characters matching [a-z][a-z0-9]{1,5}")
		}
		return output.Ok(out, map[string]any{"shortname": recorded})
	}

	shortname := args[0]
	if err := agentname.ValidateShortname(shortname); err != nil {
		return output.Err(out, err.Error())
	}

	// The board is live, so the record is committed alone under the board write lock rather than through Bolt.Commit.
	// Bolt.Commit would sweep any pending board change into this commit.
	rec := fabricengine.NewMutations(l.HubPath)
	if _, _, err := fabricengine.CommitShortname(l.HubPath, shortname, "fabric shortname: record the repo's shortname", rec); err != nil {
		return errWithRecord(out, rec.Snapshot(), err)
	}
	// The push records no branch_pushed entry: it returns nil both when a push landed and when nothing was unpushed.
	// Such an entry would claim a push this call did not observe,
	// but a seed-commit drop behind it is recorded in rec.
	if err := fabricengine.NewBolt(boltDir).PushRecorded(fabricengine.SyncOptions{}, rec); err != nil {
		return errWithRecord(out, rec.Snapshot(), err)
	}
	boardengine.SettleOwedPush(boltDir)
	return okWithRecord(out, rec.Snapshot(), map[string]any{"shortname": shortname})
}
