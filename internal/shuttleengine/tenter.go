// tenter.go starts every session a runner launches inside tenter, the standalone confinement program.
// The shuttle config's tenting switch turns it on.

package shuttleengine

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// TentingKey is the shuttle.yaml key that switches starting LLM sessions and gate runs inside tenter.
const TentingKey = "tenting"

// tenterSeams replaces how a runner finds tenter and checks a start in it; a nil field keeps the real one.
type tenterSeams struct {
	// find answers the path of tenter, "" for none.
	find func() string
	// check makes a check start of tenter under a confinement from a directory.
	check func(tenting.Confinement, string) (tenting.Check, error)
}

// prepareLaunch prepares engine's launch of spec in runDir and runs it inside tenter while the tenting switch is on.
// Where spec asks for it, the launch's lines mark the session's end.
func (r *Runner) prepareLaunch(engine Engine, runDir string, spec Spec) (Launch, error) {
	launch, err := engine.Prepare(runDir, spec, r.cfg)
	if err != nil {
		return Launch{}, fmt.Errorf("shuttle: prepare run: %w", err)
	}
	launch, err = r.launchWithTenter(spec.Role, launch)
	if err != nil {
		return Launch{}, err
	}
	return withSessionEnd(spec, runDir, launch), nil
}

// launchWithTenter returns launch with its pane lines run inside tenter while the tenting switch is on.
// role names the session in the notice of layers tenter does not enforce.
// tenter is looked up at each launch, so a tenter installed or removed meanwhile takes effect at the next one.
// The session reads the policy in the hub's Bolt checkout, with this machine's paths as its placeholders' values.
// A check start of tenter comes first.
// A start it refuses, such as one on a config not approved, is an error naming the operator's approval.
// No session starts then.
// A start tenter lets go on without some layers is logged at Warn and noticed to the run's parent.
// The strand's status bar button then names the missing layers.
// The switch is read again at each launch, so a runner that outlives a change of it launches under the new value;
// a read that fails keeps the value the runner loaded and logs a warning.
// With the switch on and no tenter found, it logs a warning and returns launch unchanged.
// With the switch off, it returns launch unchanged whether or not tenter is installed.
func (r *Runner) launchWithTenter(role string, launch Launch) (Launch, error) {
	on, err := r.cfg.tentingNow()
	if err != nil {
		logger.Warn("shuttle: "+keyName(TentingKey)+" could not be read again, so the launch keeps the value the runner loaded", "error", err)
		on = r.cfg.Tenting
	}
	if !on {
		return launch, nil
	}
	tenterPath := r.findTenter()
	if tenterPath == "" {
		logger.Warn("shuttle: "+keyName(TentingKey)+" is on but "+tenting.Absence()+", so the session starts without tenter", "key", TentingKey, "program", tenting.Program)
		return launch, nil
	}
	confinement, report, err := r.checkTenterStart(tenterPath)
	if err != nil {
		return Launch{}, err
	}
	if report.NotEnforced != "" {
		r.noticeNotEnforced(role, report.NotEnforced)
		launch.Warning = tenting.Program + " lacks " + strings.Join(tenting.LayerNames(report.NotEnforced), ",")
	}
	launch = launchInTenter(shell.ForGOOS(), confinement, launch)
	launch.Tented = true
	return launch, nil
}

// checkTenterStart resolves the confinement a session started now runs in under the tenter at tenterPath.
// It then makes a check start of tenter under it from the pane's working directory.
// It answers the confinement and what the check reported.
// A start tenter refuses, such as one on a config not approved, is an error matching tenting.ErrRefused.
// That error names the operator's approval as the way forward.
// A confinement that cannot be resolved, or a check that cannot start tenter, is an error too.
func (r *Runner) checkTenterStart(tenterPath string) (tenting.Confinement, tenting.Check, error) {
	confinement, err := tenting.ForAgent(tenterPath, r.cfg.BoltDir, r.worktreeRoot)
	if err != nil {
		return tenting.Confinement{}, tenting.Check{}, fmt.Errorf("shuttle: resolve the tenter the session starts in: %w", err)
	}
	check := r.tenter.check
	if check == nil {
		check = tenting.Confinement.Check
	}
	report, err := check(confinement, r.paneCwd)
	if errors.Is(err, tenting.ErrRefused) {
		return tenting.Confinement{}, tenting.Check{}, fmt.Errorf("shuttle: %w, so no session starts under it; way forward: for a config not approved or a layer missing since its approval, review and approve it with %s from your own terminal, outside tenter; for any other refusal, fix what tenter names", err, confinement.ApproveLine())
	}
	if err != nil {
		return tenting.Confinement{}, tenting.Check{}, fmt.Errorf("shuttle: check the session's tenter start: %w", err)
	}
	return confinement, report, nil
}

// findTenter answers the path of tenter to start sessions in, "" for none.
func (r *Runner) findTenter() string {
	if r.tenter.find != nil {
		return r.tenter.find()
	}
	return tenting.Look()
}

// noticeNotEnforced logs that role's session starts with layers tenter does not enforce, and notices it to the parent.
// A notice that fails to send is logged, and the session starts all the same.
func (r *Runner) noticeNotEnforced(role, layers string) {
	line := fmt.Sprintf("[tenter] the %q session starts under %s, which does not enforce: %s", role, tenting.Program, layers)
	logger.Warn("shuttle: "+line, "role", role, "layers", layers)
	if r.notifier == nil {
		return
	}
	if err := r.notifier(line); err != nil {
		logger.Warn("shuttle: the notice of layers tenter does not enforce failed to send", "role", role, "error", err)
	}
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
