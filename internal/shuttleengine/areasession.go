// areasession.go runs a session started inside a closed area through the area's session verb.
// The verb narrows the session to the folders its role needs before the provider starts.

package shuttleengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shell"
)

// prepareSessionLaunch prepares engine's launch of spec in runDir,
// its provider lines run through the area's session verb when this process runs inside an area or cannot tell.
// The engine's error comes back unwrapped, so each caller names its own flow.
func prepareSessionLaunch(engine Engine, runDir string, spec Spec, cfg Config) (Launch, error) {
	launch, err := engine.Prepare(runDir, spec, cfg)
	if err != nil {
		return Launch{}, err
	}
	return inAreaSession(launch)
}

// inAreaSession returns launch with both provider lines run through the area's session verb of this lym binary.
// It does so when this process runs inside an area or cannot tell whether it does.
// When the inside test fails, the session verb fails the same way and starts no provider,
// so no session starts wider than its role allows.
// Outside an area launch is returned as it is, and every engine's lines take the same path.
// It fails when the running lym binary cannot be found.
func inAreaSession(launch Launch) (Launch, error) {
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		logger.Warn("shuttle: cannot tell whether this process runs inside an area, so the session starts through the area's session verb", "err", err)
	}
	if !inside && err == nil {
		return launch, nil
	}
	lymBinary, err := selfexec.LymBinary()
	if err != nil {
		return Launch{}, fmt.Errorf("find the running lym binary for the area's session verb: %w", err)
	}
	sh := shell.ForGOOS()
	launch.Cmd = areaengine.SessionLaunchLine(sh, lymBinary, launch.Cmd)
	launch.ResumeCmd = areaengine.SessionLaunchLine(sh, lymBinary, launch.ResumeCmd)
	return launch, nil
}
