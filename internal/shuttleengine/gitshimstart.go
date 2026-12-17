// gitshimstart.go starts a session with lym's git shim first on its PATH and no tenter, while the switch is at shim.
// The shim sends the session's git writes to its code store through the strand broker, as it does for a tented session.
// Nothing confines the session, so a call of the real git by its path skips the shim and writes the store itself.

package shuttleengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// launchWithShim returns launch with its pane lines run outside tenter with lym's git shim first on their PATH.
// It serves a launch while the tenting switch is at shim.
// With no lym binary to run the shim, it logs a warning and returns launch unchanged;
// on a runner RequireTenter set, it returns an error naming the way forward instead.
// A start shimWrapper refuses is an error too, and no session starts.
func (r *Runner) launchWithShim(launch Launch) (Launch, error) {
	lymBinary := r.tenter.look()
	if lymBinary == "" {
		if r.tenter.required {
			return Launch{}, tenterRequiredError(TentingSwitchShim, "no session starts")
		}
		logger.Warn("shuttle: "+keyName(TentingKey)+" is shim but "+tenting.Absence()+", so the session starts without the git shim", "key", TentingKey)
		return launch, nil
	}
	wrap, err := shimWrapper(r.cfg, r.worktreeRoot, lymBinary, r.tenter)
	if err != nil {
		return Launch{}, err
	}
	sh := shell.ForGOOS()
	launch.Cmd = wrap(sh, launch.Cmd)
	launch.ResumeCmd = wrap(sh, launch.ResumeCmd)
	return launch, nil
}

// reviveWithShim answers a revival's rewrite of line while the tenting switch is at shim, and what the line starts.
// line is the stored line with its wrap removed, and it runs outside tenter with lym's git shim first on its PATH.
// The worktree at worktreeRoot is the session's, and cfg holds the hub's Bolt checkout.
// With no lym binary to run the shim, it logs a warning and the line runs as it is.
// With seams.required set, that is an error instead, and the line starts nothing.
// A start shimWrapper refuses is an error too.
func reviveWithShim(sh shell.Shell, cfg Config, worktreeRoot, line string, seams tenterSeams) (string, revivalOutcome, bool, error) {
	lymBinary := seams.look()
	if lymBinary == "" {
		if seams.required {
			return "", revivalStartsNothing, false, tenterRequiredError(TentingSwitchShim, "the session is not revived")
		}
		logger.Warn("shuttle: "+keyName(TentingKey)+" is shim but "+tenting.Absence()+", so the revived session starts without the git shim", "key", TentingKey)
		return line, revivalUntented, false, nil
	}
	wrap, err := shimWrapper(cfg, worktreeRoot, lymBinary, seams)
	if err != nil {
		return "", revivalStartsNothing, false, err
	}
	return wrap(sh, line), revivalUntented, false, nil
}

// shimWrapper checks a start from the worktree at worktreeRoot with the git shim of the lym binary at lymBinary.
// It answers the rewrite that runs a pane line, in a shell's dialect, with that shim first on its PATH.
// The line's programs also get the worktree root and, when its git data resolves, the code store it belongs to:
// the shim routes that store's writes to the broker.
// A rewritten line that ends by exiting the pane's shell keeps that exit outside.
// A line that starts nothing comes back unchanged.
// The prime's checkout is the code store itself, in which the broker runs no git,
// so there the rewrite leaves every line as it is and the session runs as with the switch off.
// Made outside every tent from a git checkout in a hub, the check refuses a host git policy missing or not approved.
// The broker runs the shim's writes under that policy, and the error names how the operator installs and approves it.
// The shim directory's script is written first, and a failed write is an error.
func shimWrapper(cfg Config, worktreeRoot, lymBinary string, seams tenterSeams) (func(sh shell.Shell, line string) string, error) {
	geometry, gitErr := dotgit.Read(worktreeRoot)
	if gitErr == nil && geometry.GitDir == geometry.CommonDir {
		return func(_ shell.Shell, line string) string { return line }, nil
	}
	if err := checkHostGit(cfg, worktreeRoot, lymBinary, seams); err != nil {
		return nil, err
	}
	shimDir, err := seams.shimDir(lymBinary)
	if err != nil {
		return nil, fmt.Errorf("shuttle: prepare the git shim a session at %s starts with: %w", keyName(TentingKey), err)
	}
	env := map[string]string{tenting.GitShimDirEnv: shimDir, tenting.WorktreeEnv: worktreeRoot}
	if gitErr == nil {
		env[tenting.CodeStoreEnv] = filepath.Clean(geometry.CommonDir)
	}
	return func(sh shell.Shell, line string) string {
		return wrapPaneLine(sh, line, func(body string) string { return tenting.ShimLine(sh, env, shimDir, body) })
	}, nil
}

// shimDir answers the git shim directory of the lym binary at lymBinary for a start with the shim and no tenter.
// The real one writes the directory's script first, since no tenter policy's placeholder writes it for such a start.
func (s tenterSeams) shimDir(lymBinary string) (string, error) {
	if s.gitShimDir != nil {
		return s.gitShimDir(lymBinary)
	}
	return tenting.EnsureGitShimDir(lymBinary)
}
