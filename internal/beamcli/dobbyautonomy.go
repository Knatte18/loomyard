// dobbyautonomy.go wires the autonomy module into a dobby.

package beamcli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// dobbyAutonomyModule builds the autonomy module of the dobby of geom, whose worktree is worktree, over the hub of prime.
// client is the dobby's creel client signed as its scoped AUTONOMY program, which the module mails the orch through.
// The module reads the level of the dobby's own worktree at each tick.
// It runs its lym verbs in worktree under the unscoped `<shortname>:AUTONOMY`.
// It never runs them under the scoped name, which the board would read as a run agent's.
// Nor does it run them under the name of the session that started the dobby.
// It mails triage lines to worktree's own live orch and every other line to the nearest live orch up the beam chain.
// record appends its hub events.
func dobbyAutonomyModule(prime, worktree *lymcwd.Location, geom dobbyengine.Geometry, client *creelcli.GoClient, record dobbyengine.EventRecorder) (*autonomyengine.Module, error) {
	sender, err := agentname.FormatScopedProgram(client.Shortname(), geom.Slug, autonomyengine.ProgramName)
	if err != nil {
		return nil, fmt.Errorf("name the autonomy module's sender: %w", err)
	}
	strand, err := agentname.FormatProgram(client.Shortname(), autonomyengine.ProgramName)
	if err != nil {
		return nil, fmt.Errorf("name the autonomy module's verb caller: %w", err)
	}
	var recordFailures logger.EpisodeSet
	return autonomyengine.New(autonomyengine.Deps{
		Sender: sender,
		Mail: func(receiver, line string) error {
			_, err := client.PostTagged(receiver, line, creelengine.PostTags{})
			return err
		},
		Orch:     nearestLiveOrch(worktree, sender),
		LineOrch: ownLiveOrchStrand(worktree),
		Level: func() stopclass.Reading {
			reading, _ := hubgeom.AutonomyWithRefusal(worktree, worktree.WorktreeName)
			return reading
		},
		Verb: func(ctx context.Context, envelope any, args ...string) error {
			return runLymVerbAs(ctx, worktree, strand, envelope, args...)
		},
		IsSketch:    boardengine.IsSketch,
		StencilsDir: fabriclayout.StencilsDir(prime.HubPath),
		Paths:       autonomyengine.PathsAt(worktree.AnchorPath()),
		Record: func(draft hubevents.Draft) {
			if err := record(draft); err != nil {
				recordFailures.Fail(sender, "beamcli: an autonomy module event was not recorded", "sender", sender, "error", err)
				return
			}
			recordFailures.Recover(sender, "beamcli: the autonomy module's events record again", "sender", sender)
		},
	}), nil
}
