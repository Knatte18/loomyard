// dobbyevents.go holds two seams of the dobby's wiring that reach out of the process:
// the line to the orch, and the hub event recorder that names the dobby as actor.

package beamcli

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
)

// scopedOrchNotice returns the post of one line from the dobby of the beam slug, in worktree, to the nearest live orch.
// It fails when no orch strand is recorded to take the line.
func scopedOrchNotice(worktree *lymcwd.Location, slug string) func(line string) error {
	return func(line string) error {
		return requirePosted(orchcli.NotifyFromScoped(worktree, slug, dobbyProgram, line))
	}
}

// dobbyEventRecorder returns the recorder that appends the dobby's events to the event record of the Bolt at boardDir.
// The hub at hubRoot names the dobby of the beam slug, empty for the prime's, as the actor of each draft with none.
func dobbyEventRecorder(hubRoot, boardDir, slug string) dobbyengine.EventRecorder {
	return func(drafts ...hubevents.Draft) {
		actor := dobbyActor(hubRoot, slug)
		for i := range drafts {
			if drafts[i].Actor == "" {
				drafts[i].Actor = actor
			}
		}
		boardengine.RecordEvents(boardDir, drafts...)
	}
}
