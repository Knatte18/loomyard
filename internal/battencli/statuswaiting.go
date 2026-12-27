// statuswaiting.go names what a running batten run waits on, the "waiting" key of `lym batten status`.

package battencli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedverbs"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// waitingMinutesPlaceholder replaces the elapsed minutes in a wait note's steady form.
const waitingMinutesPlaceholder = "<minutes>"

// battenWaiting returns what a running batten run at st waits on: a dialog an agent of its running child run waits on.
// The note reads `<child producer>: <strand> waits on a dialog <minutes>`.
// It returns the zero note when no such wait is found, also when the sessions do not read.
// The error is always nil.
func (c *battenCLI) battenWaiting(st shedengine.Status) (shedverbs.WaitNote, error) {
	if st.CurrentProducer != battenrecipe.NameRunShed {
		return shedverbs.WaitNote{}, nil
	}
	child, found := c.readChildStatus()
	if !found || child.State != shedengine.StateRunning {
		return shedverbs.WaitNote{}, nil
	}
	pair, err := taskWorktreeLocation(c.location, c.slug)
	if err != nil {
		logger.Debug("batten: resolving a task worktree for the status's dialog waits failed", "slug", c.slug, "err", err)
		return shedverbs.WaitNote{}, nil
	}
	now := time.Now()
	sessions, err := shuttleengines.ReadDialogWaits(fabricengine.ConfigDirs(pair), pair.AnchorPath(), now)
	if err != nil {
		logger.Debug("batten: reading a task worktree's dialog waits for the status failed", "slug", c.slug, "err", err)
		return shedverbs.WaitNote{}, nil
	}
	if len(sessions) == 0 {
		return shedverbs.WaitNote{}, nil
	}
	note := func(minutes string) string {
		return fmt.Sprintf("%s: %s waits on a dialog %s", child.CurrentProducer, sessions[0].StrandName, minutes)
	}
	return shedverbs.WaitNote{Text: note(overviewSince(sessions[0].State.Since, now)), Steady: note(waitingMinutesPlaceholder)}, nil
}
