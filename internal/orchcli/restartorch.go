// restartorch.go starts a worktree's orch anew while its dobby runs on.

package orchcli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// RestartOrch stops the orch of the worktree at location, if one runs, and brings the worktree up again.
// The new orch resumes the recorded session where this machine holds its transcript.
// The worktree's dobby and its runs are left running.
// It returns ErrBeamUpUnderTest, stopping and starting nothing, in a test binary.
// Any other error means that no orch came up.
func RestartOrch(location *lymcwd.Location) error {
	if testing.Testing() {
		return ErrBeamUpUnderTest
	}
	if err := RefuseMovedHub(location.HubPath); err != nil {
		return fmt.Errorf("orch: %w", err)
	}
	c := &orchCLI{}
	if err := wireCLI(c, location); err != nil {
		return err
	}
	if err := c.refuseUnderStop(); err != nil {
		return err
	}
	if _, _, err := c.stopOrch(); err != nil {
		return fmt.Errorf("orch: stop the orch of %s: %w", location.WorktreeName, err)
	}
	_, endErr := c.endOrch()
	// An orch process that would not end must not leave the worktree without an orch.
	if _, err := c.beamUp(BeamUpOptions{}); err != nil {
		return errors.Join(endErr, err)
	}
	if endErr != nil {
		logger.Warn("orch: the old orch's process did not end, and the new one is up", "worktree", location.WorktreeName, "error", endErr)
	}
	return nil
}
