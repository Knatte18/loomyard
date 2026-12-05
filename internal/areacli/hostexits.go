// hostexits.go gives the area's supervisor the functions behind its window and hibernate verbs.
// Each runs on the host, outside the area, and takes no command line from the area.

package areacli

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/termwindow"
)

// The host programs a host exit runs, found on the supervisor's PATH.
const (
	konsoleName   = "konsole"
	systemctlName = "systemctl"
)

// The names of the host form of the reed attach verb a window runs, and of the flags it takes.
// The reed module parses the verb by these names, so each is declared once, here.
const (
	// HostAttachCommand is the command group of the attach verb.
	HostAttachCommand = "reed"
	// HostAttachVerb is the attach verb.
	HostAttachVerb = "attach"
	// HostAttachHubFlag names the flag that tells the attach its hub root.
	HostAttachHubFlag = "hub"
	// HostAttachHubKeyFlag names the flag that tells the attach its hub's key.
	HostAttachHubKeyFlag = "hub-key"
	// HostAttachWorktreeFlag names the flag that tells the attach its worktree.
	HostAttachWorktreeFlag = "worktree"
)

// wireHostExits fills the window and hibernate functions of cfg, whose hub, state directory and lym binary are set.
// placement is the mode the area file places the area's windows with.
func wireHostExits(cfg *areaengine.SuperviseConfig, placement string) {
	cfg.OpenWindow = func(name, title string) error { return openHostWindow(*cfg, placement, name, title) }
	cfg.Hibernate = hibernateMachine
}

// openHostWindow opens a Konsole window in a process of its own, titled title.
// The window runs the host's `lym reed attach` for the worktree name, with no shell after it.
// It then starts the placement child for that window, which places it with the mode placement.
// Neither process is waited on: the supervisor, a child subreaper, collects them when they exit.
// A failure to start the placement child is logged and not returned, since the window is open and attaching.
func openHostWindow(cfg areaengine.SuperviseConfig, placement, name, title string) error {
	konsole, err := exec.LookPath(konsoleName)
	if err != nil {
		return fmt.Errorf("find %s on PATH: %w", konsoleName, err)
	}
	attach := []string{
		cfg.LymBinary, HostAttachCommand, HostAttachVerb,
		"--" + HostAttachHubFlag, cfg.HubRoot, "--" + HostAttachHubKeyFlag, cfg.HubKey, "--" + HostAttachWorktreeFlag, name,
	}
	window, err := startHostProcess(append([]string{konsole}, termwindow.KonsoleSeparateArguments(title, attach)...), cfg.StateDir)
	if err != nil {
		return err
	}
	place := []string{
		cfg.LymBinary, groupName, placeWindowVerb,
		"--" + pidFlag, strconv.Itoa(window), "--" + worktreeFlag, name, "--" + titleFlag, title, "--" + placementFlag, placement,
	}
	if _, err := startHostProcess(place, cfg.StateDir); err != nil {
		logger.Warn("area: the window is open but its placement child did not start", "worktree", name, "konsolePid", window, "err", err)
	}
	return nil
}

// startHostProcess starts argv detached in dir and answers its pid, without waiting for it.
func startHostProcess(argv []string, dir string) (int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	proc.Detach(cmd)
	logger.Info("area: start a host process", "argv", cmd.Args, "dir", dir)
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", argv[0], err)
	}
	return cmd.Process.Pid, nil
}

// hibernateMachine runs `systemctl hibernate`, which returns once the job is queued.
// A failure carries the exit and the last line of the output.
func hibernateMachine() error {
	cmd := exec.Command(systemctlName, "hibernate")
	logger.Info("area: run systemctl hibernate")
	output, err := cmd.CombinedOutput()
	logger.Info("area: systemctl hibernate returned", "err", err)
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	return fmt.Errorf("systemctl hibernate: %w: %s", err, lines[len(lines)-1])
}
