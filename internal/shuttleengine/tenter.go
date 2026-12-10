// tenter.go starts every session a runner launches inside tenter, the standalone confinement program.
// The shuttle config's tenting switch turns it on.

package shuttleengine

import (
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentingKey is the shuttle.yaml key that switches starting LLM sessions and gate runs inside tenter.
const TentingKey = "tenting"

// launchWithTenter returns launch with its pane lines run inside tenter while the tenting switch is on.
// tenter is looked up at each launch, so a tenter installed or removed meanwhile takes effect at the next one.
// With the switch on and no tenter found, it logs a warning and returns launch unchanged.
// With the switch off, it returns launch unchanged whether or not tenter is installed.
func (r *Runner) launchWithTenter(launch Launch) Launch {
	if !r.cfg.Tenting {
		return launch
	}
	find := r.findTenter
	if find == nil {
		find = tenting.Look
	}
	tenterPath := find()
	if tenterPath == "" {
		logger.Warn("shuttle: "+keyName(TentingKey)+" is on but "+tenting.Absence()+", so the session starts without tenter", "key", TentingKey, "program", tenting.Program)
		return launch
	}
	return launchInTenter(shell.ForGOOS(), tenting.Confinement{Tenter: tenterPath}, launch)
}

// launchInTenter returns launch with Cmd and ResumeCmd run inside confinement, in sh's dialect.
func launchInTenter(sh shell.Shell, confinement tenting.Confinement, launch Launch) Launch {
	launch.Cmd = lineInTenter(sh, confinement, launch.Cmd)
	launch.ResumeCmd = lineInTenter(sh, confinement, launch.ResumeCmd)
	return launch
}

// lineInTenter returns the pane line that runs line inside confinement.
// tenter starts from the pane's working directory,
// so the worktree that directory lies in is the confinement's start root.
// A line that ends by exiting the pane's shell keeps that exit outside tenter, so the pane's shell still exits after it.
// An empty line, or one that only exits the pane's shell, starts no session and is returned unchanged.
func lineInTenter(sh shell.Shell, confinement tenting.Confinement, line string) string {
	if line == "" || line == sh.Exit() {
		return line
	}
	const probe = "x"
	exitTail := strings.TrimPrefix(sh.Chain(probe, sh.Exit()), probe)
	body, endsWithExit := strings.CutSuffix(line, exitTail)
	wrapped := confinement.Line(sh, body)
	if endsWithExit {
		return sh.Chain(wrapped, sh.Exit())
	}
	return wrapped
}
