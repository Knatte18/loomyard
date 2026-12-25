// cutoffstart.go ends the sessions of cold agents whose start was cut off before it finished.

package dobbyengine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/frictionengine"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// cutOffStartLinePrefix opens the line that names a cold agent whose start was cut off.
const cutOffStartLinePrefix = "[dobby cut-off start] "

// cutOffStartRoles are the cold agents' roles in a dobby's or a driven beam's worktree that no other process resumes.
var cutOffStartRoles = []string{
	intakeagent.Role, triageagent.Role, BoardTidyRole, BeamDescribeRole, PiecerRole, frictionengine.ReflectionRole,
	agentname.RoleAnswerer,
}

// CutOffStartShuttle finds and ends the sessions whose start was cut off.
type CutOffStartShuttle interface {
	// CutOffStarts lists the open sessions of roles whose start was cut off.
	// The sessions returned beside an error are cut off too.
	CutOffStarts(roles []string) ([]shuttleengine.CutOffStart, error)
	// StopStrand ends the strand guid names, one that CutOffStarts last listed.
	StopStrand(guid string) error
}

// cutOffStartMemory is what the dobby keeps of the cut-off starts it found, in memory only.
type cutOffStartMemory struct {
	// cutOffPosted holds the strand GUIDs whose line went out.
	cutOffPosted map[string]bool
	// cutOffFailures is the failure episode of the step.
	cutOffFailures logger.Episode
}

// cutOffStartStep ends each cold agent's session whose start was cut off, on a probe tick.
// It first sends the nearest live orch one line naming the agent, and ends the session only once that line has gone out.
func (d *daemon) cutOffStartStep(ctx context.Context, now time.Time) error {
	shuttle := d.deps.CutOffStarts
	if shuttle == nil || d.deps.Notice == nil || !d.probeDue {
		return nil
	}
	cut, err := shuttle.CutOffStarts(cutOffStartRoles)
	var failures []error
	if err != nil {
		failures = append(failures, err)
	}
	for _, start := range cut {
		if !d.cutOffPosted[start.StrandGUID] {
			line := cutOffStartLine(start)
			if err := d.deps.Notice(ctx, line); err != nil {
				failures = append(failures, fmt.Errorf("post the line of a cut-off start: %w", err))
				continue
			}
			if d.cutOffPosted == nil {
				d.cutOffPosted = map[string]bool{}
			}
			d.cutOffPosted[start.StrandGUID] = true
			d.logLine(now, line)
		}
		if err := shuttle.StopStrand(start.StrandGUID); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// cutOffStartLine words the line that names start and what to do about it.
func cutOffStartLine(start shuttleengine.CutOffStart) string {
	wayForward := "none needed, since lym starts such an agent again while its work is due"
	if start.Role == intakeagent.Role {
		wayForward = "start it again with `" + intakeStartVerb + "`, unless an intake agent already runs, and check the board for notes it may have filed"
	}
	return fmt.Sprintf("%sthe start of the agent %s was cut off before it finished, so no record names the agent and lym ends its session; "+
		"it may already have begun its task; way forward: %s",
		cutOffStartLinePrefix, cmp.Or(start.StrandName, start.StrandGUID), wayForward)
}
