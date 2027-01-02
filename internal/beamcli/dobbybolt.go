// dobbybolt.go holds the dobby's pull of the hub's Bolt from origin,
// and the actor name the pull records its lost local changes under.

package beamcli

import (
	"context"
	"errors"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// pullBolt brings the Bolt at boardDir, in the hub at hubRoot, up to date from origin, for the dobby of the beam slug.
// It gives up with an error after a bounded time, so a lock that stays held does not hold the caller.
// Each local change the pull's replay lost or refused is recorded in the hub's event record, with the dobby as actor.
func pullBolt(hubRoot, boardDir, slug string) error {
	ctx, cancel := context.WithTimeout(context.Background(), dobbyengine.BoltPullBound)
	defer cancel()
	options := fabricengine.EnvSyncOptions()
	options.Context = ctx
	rec := fabricengine.NewMutations(hubRoot)
	skip, detail, err := fabricengine.NewBolt(boardDir).Pull(options, rec)
	if losses := rec.TakeReplayLosses(); len(losses) > 0 {
		boardengine.AppendReplayLosses(boardDir, dobbyActor(hubRoot, slug), losses)
	}
	if err != nil {
		return err
	}
	if skip != "" {
		return errors.New(detail)
	}
	return nil
}

// dobbyActor returns the program name the dobby of the beam slug, in the hub at hubRoot, records its events under.
// It returns empty, which records the session's own actor, when the hub's shortname does not read.
func dobbyActor(hubRoot, slug string) string {
	shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(hubRoot))
	if !found {
		return ""
	}
	name, err := agentname.FormatScopedProgram(shortname, slug, dobbyProgram)
	if err != nil {
		return ""
	}
	return name
}
