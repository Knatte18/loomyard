// spawn.go starts the one OS process the hibernate module owns: the machine's hibernate command.
// Inside a closed area the command runs on the host through the area's supervisor instead.

package hibernatecli

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// hibernateMachine hibernates the machine.
// Inside a closed area it asks the area's supervisor on the host to hibernate, since the area's own processes may not.
// Outside an area it runs the hibernate command itself.
func hibernateMachine() error {
	hubKey, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return fmt.Errorf("find out whether hibernate runs inside an area: %w", err)
	}
	if inside {
		return areaengine.HibernateFromInside(hubKey)
	}
	return runHibernate()
}

// runHibernate runs `systemctl hibernate`, which returns once the job is queued.
// A non-zero exit returns an error carrying the exit and the last line of the output.
func runHibernate() error {
	cmd := exec.Command("systemctl", "hibernate")
	logger.Info("hibernate: running systemctl hibernate")
	output, err := cmd.CombinedOutput()
	logger.Info("hibernate: systemctl hibernate returned", "error", err)
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	return fmt.Errorf("systemctl hibernate: %w: %s", err, lines[len(lines)-1])
}
