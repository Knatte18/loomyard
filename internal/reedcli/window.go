// window.go implements the `window` reed verb.
// It opens one desktop terminal window attached to a told worktree's reed session through internal/termwindow.
// Under window placement it first has `arm-window` plan the window's desktop.
// It then hands the window to the placement child.
// That child runs the machine's window command only for a window it did not move.
// Otherwise it runs that command itself through internal/desktophook.
// The command runs with the config of the worktree holding the told directory.
// It needs no acting location or engine, so the root pre-run skips it.
// With no told title it titles the window from the told directory's worktree and the hub's board.

package reedcli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/areacli"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/termwindow"
	"github.com/spf13/cobra"
)

// openTerminalWindow opens a terminal window titled title in dir, through the launcher this machine resolves.
// Its shell runs `lymPath reed attach`.
// A window to be placed has its desktop planned before the launch.
func openTerminalWindow(dir, title, lymPath string) (kwinplace.OpenedWindow, error) {
	launcher, err := termwindow.Resolve()
	if err != nil {
		return kwinplace.OpenedWindow{}, err
	}
	return kwinplace.ThisSession().OpenWindow(launcher, dir, title, lymPath, func() string { return armTerminalWindow(lymPath, dir, title) })
}

// errNoHub reports a window on a checkout that belongs to no hub, which no placement child is started for.
var errNoHub = errors.New("the window's directory belongs to no hub")

// windowWorktree returns the worktree holding the absolute dir and whether it is its hub's prime.
// A dir in no worktree has no hub to place a window for and returns a nil location.
// A checkout that belongs to no hub returns errNoHub.
func windowWorktree(dir string) (*lymcwd.Location, bool, error) {
	l, err := lymcwd.ResolveWorktree(dir)
	if err != nil {
		logger.Debug("reed window: the window's directory is in no worktree, placing no window", "dir", dir, "cause", err)
		return nil, false, nil
	}
	if fabricengine.ConfigDirs(l).Board == "" {
		logger.Debug("reed window: the window's directory is in no worktree of a hub, placing no window", "dir", dir)
		return nil, false, errNoHub
	}
	prime, err := fabricengine.IsPrimeWorktree(l)
	if err != nil {
		return nil, false, fmt.Errorf("resolve the prime: %w", err)
	}
	return l, prime, nil
}

// armTerminalWindow plans, before its launch, the desktop of the window titled title about to open on the absolute dir.
// It returns the plugin name of the script loaded to put the window there, "" when none was.
func armTerminalWindow(lymPath, dir, title string) string {
	l, prime, err := windowWorktree(dir)
	if err != nil || l == nil {
		return ""
	}
	return kwinplace.Arm(lymPath, l.HubPath, l.WorktreeName, title, prime)
}

// handTerminalWindow hands a just-opened window to the placement child.
// The window is that of process pid, titled title and opened on the absolute dir.
// armed names the script loaded before its launch, "" for none.
// A dir in no worktree has no hub to place a window for and no config naming a window command, so nothing is handed.
// A checkout that belongs to no hub is not handed either and returns errNoHub.
// Its own config may still name a window command.
func handTerminalWindow(lymPath, dir, title string, pid int, armed string) error {
	l, prime, err := windowWorktree(dir)
	if err != nil || l == nil {
		return err
	}
	return kwinplace.Spawn(lymPath, l.HubPath, l.WorktreeName, title, pid, prime, armed)
}

// placeTerminalWindow runs the machine's window command for a just-opened window on dir.
// The command runs under the config stack of the worktree holding dir.
// A dir in no worktree has no hub config to name a command, so nothing runs.
func placeTerminalWindow(dir string) error {
	l, err := lymcwd.ResolveWorktree(dir)
	if err != nil {
		logger.Debug("reed window: the window's directory is in no worktree, running no window command", "dir", dir, "cause", err)
		return nil
	}
	return desktophook.AfterWindow(fabricengine.ConfigDirs(l), dir)
}

// terminalWindowTitle returns the title of a terminal window on dir:
// the console title of the reed session of the worktree holding dir, or dir's base name when dir is in no worktree.
// A prime it cannot resolve is logged at Warn, and the worktree is then titled as a task.
func terminalWindowTitle(dir string) string {
	l, err := lymcwd.ResolveWorktree(dir)
	if err != nil {
		logger.Debug("reed window: the window's directory is in no worktree, titling it with its base name", "dir", dir, "cause", err)
		return filepath.Base(dir)
	}
	primeName, err := fabricengine.PrimeName(l)
	if err != nil {
		logger.Warn("reed window: could not resolve the prime, titling the window as a task's", "dir", dir, "cause", err)
	}
	return boardengine.ConsoleWindowTitle(l.HubPath, primeName, l.WorktreeName)
}

// windowCmd builds the `window` subcommand.
// It opens a window on any directory the caller names;
// the window runs only `lym reed attach` there, which attaches to that worktree's own reed session and nothing else.
func (c *reedCLI) windowCmd() *cobra.Command {
	var title string

	cmd := &cobra.Command{
		Use:         "window <worktree-dir>",
		Short:       "open a desktop terminal window attached to a worktree's reed session",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `window opens one desktop terminal window whose shell runs
"lym reed attach" in the told worktree directory, and returns once the
launcher process has started, so the window outlives this command. When
the machine names a window command in desktop.yaml, it runs it next, after
the configured wait, and a failure of that command only warns. Under
placement, the window's desktop is planned before its launch, so it opens
there, and the placement child runs desktop.window_command, with no wait,
only for a window it did not move, and not when the child is
ended by SIGTERM. A
checkout that belongs to no hub is not placed, and its window command runs
as without placement. The
title defaults to the console title of the worktree holding the
directory, read from the hub's board: "<T#> [<hub shortname>:<P#>] <slug>"
for a task, and "ORCH [<hub shortname>:<P#>] <slug>" for a beam, whose
sessions hold an orch. The prime's names the root project, as
"ORCH [<hub shortname>:P0] root". A part that does not exist is left out. A directory in no worktree
takes its base name. A directory that does not exist is refused before
any launcher runs, and a machine with no terminal launcher reports why
on the envelope.

Inside a closed area the verb opens no terminal itself. It asks the area's
supervisor to open the window on the worktree holding the directory, which
must lie directly under the hub root, and answers the directory and the
title the supervisor gives the window, formed from the worktree's name
alone. No hub config key applies there, the window command included, and
--title is ignored.

Example:
  lym reed window /path/to/hub/my-task`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			dir := args[0]
			if info, err := os.Stat(dir); err != nil || !info.IsDir() {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("window: %s is not an existing directory", dir)))
				return nil
			}
			// A relative path would name its worktree or hub by "." or "..".
			// It would also name another place to the placement child, which starts in the hub.
			dir, err := filepath.Abs(dir)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("window: make the directory absolute: %v", err)))
				return nil
			}
			// Inside an area the supervisor opens the window.
			// No hub config key, the window command included, applies to it.
			hubKey, inside, err := areaengine.HostProc().Self()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("window: tell whether this process runs inside an area: %v", err)))
				return nil
			}
			if inside {
				title, err := windowFromInside(hubKey, dir)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
				clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"dir": dir, "title": title}))
				return nil
			}
			// The window's title and command come from files under the directory, which an area hub's agents write.
			if err := areacli.GuardPath(dir); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("window: %v", err)))
				return nil
			}
			windowTitle := title
			if windowTitle == "" {
				formTitle := c.windowTitle
				if formTitle == nil {
					formTitle = terminalWindowTitle
				}
				windowTitle = formTitle(dir)
			}
			resolveLym := c.lymBinary
			if resolveLym == nil {
				resolveLym = selfexec.LymBinary
			}
			lymPath, err := resolveLym()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("window: resolve the running lym: %v", err)))
				return nil
			}

			open := c.openTerminal
			if open == nil {
				open = openTerminalWindow
			}
			opened, err := open(dir, windowTitle, lymPath)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("window: %v", err)))
				return nil
			}
			placing := opened.Placed
			if placing {
				hand := c.handPlacement
				if hand == nil {
					hand = handTerminalWindow
				}
				if err := hand(lymPath, dir, windowTitle, opened.PID, opened.Armed); err != nil {
					if !errors.Is(err, errNoHub) {
						logger.Warn("reed window: the window was not handed to the placement child; the window is open", "dir", dir, "cause", err)
					}
					// No child exists to run the window command.
					placing = false
				}
			}
			if !placing {
				place := c.placeWindow
				if place == nil {
					place = placeTerminalWindow
				}
				if err := place(dir); err != nil {
					logger.Warn("reed window: the window command failed; the window is open", "dir", dir, "cause", err)
				}
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"dir": dir, "title": windowTitle}))
			return nil
		},
	}

	cmd.Flags().StringVar(&title, "title", "", "window title (default: the worktree's console title, or the directory's base name outside a worktree; ignored inside an area)")

	return cmd
}
