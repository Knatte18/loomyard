// autonomytoggle.go implements the hidden `autonomy-set` verb that a click on one of reed's autonomy buttons runs.

package beamcli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// autonomySetWhy is the reason the click's config write records in the hub's event record.
const autonomySetWhy = "an autonomy button on reed's status bar"

// autonomySetLockName names the lock file that serialises the autonomy buttons' clicks in one worktree.
const autonomySetLockName = "autonomy-set.lock"

// autonomyButtonLevels maps the word of each autonomy button on reed's status bar to the level a click on it sets.
var autonomyButtonLevels = map[string]dobbyengine.AutonomyLevel{
	reedengine.AutonomyButtonOff:   dobbyengine.AutonomyOff,
	reedengine.AutonomyButtonHalts: dobbyengine.AutonomyHalts,
	reedengine.AutonomyButtonFull:  dobbyengine.AutonomyFull,
}

// autonomySetCmd returns the hidden `beam autonomy-set` verb.
func autonomySetCmd() *cobra.Command {
	var socketPath, tmuxPath, client string
	cmd := &cobra.Command{
		Use:         reedengine.AutonomySetVerb + " <button> --socket <path> --tmux <path> --client <name>",
		Short:       "set the autonomy level of this worktree's orch to the level of the clicked autonomy button on reed's bar",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `autonomy-set is what a click on one of reed's autonomy buttons, off, halts or
full, runs, from the clicked session's orch worktree, the prime's or a beam's.
<button> is the clicked button's word, as the bar names its range. The verb sets
the orch's level to that button's level through
"lym config beam --set autonomy=<level>", the same write a hand edit makes, so
the change is committed and the orch reads it at its next decision. A click on
the level the orch already runs at writes nothing.

It then asks reed's watchdog to push the level to the bar at once, and shows the
level, or the failure, on the clicking client's status bar on the server at
--socket and redraws it. The click discards what the verb prints, so the bar and
the lym log are the only places the outcome shows.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			var worktree, hubPath string
			level, known := autonomyButtonLevels[args[0]]
			err := fmt.Errorf("beam: no autonomy button %q; way forward: click off, halts or full on the bar of the prime's or a beam's session", args[0])
			if known {
				var dir string
				dir, err = lymcwd.Getwd()
				if err == nil {
					worktree, hubPath, err = setAutonomy(dir, level, selfexec.LymBinary, nil)
				}
			}
			if hubPath != "" {
				reedengine.RequestBarRefresh(hubPath)
			}
			message := "lym: " + autonomyName() + " of " + worktree + " is now " + string(level)
			if err != nil {
				logger.Warn("beam: a click on an autonomy button failed", "err", err)
				message = "lym: " + err.Error()
			}
			reedengine.ShowToggleOutcome(tmuxPath, socketPath, client, message)
			return nil
		},
	}
	cmd.Flags().StringVar(&socketPath, "socket", "", "socket path of the tmux server whose bar was clicked")
	cmd.Flags().StringVar(&tmuxPath, "tmux", "", "path of the tmux binary")
	cmd.Flags().StringVar(&client, "client", "", "the clicking tmux client")
	for _, flag := range []string{"socket", "tmux", "client"} {
		_ = cmd.MarkFlagRequired(flag)
	}
	return cmd
}

// setAutonomy sets the autonomy level of the orch whose worktree holds dir to level.
// It writes through a `config beam --set` child of the binary lymBinary resolves, run in the worktree's anchor.
// The child gets env as its environment, or this process's when env is nil, and the set waits for it to end.
// When the orch already reads level, it writes nothing.
// A per-worktree lock spans the read and the write, so two quick clicks never interleave their write and read-back.
// It returns the worktree's name and the path of the worktree's hub.
// The hub path is empty only when dir resolves to no worktree.
// A failed write is an error naming the child's first line of output and the way forward.
// So is a write whose level cannot be read back.
// So is a write the orch does not read because a local override of the key wins over it.
func setAutonomy(dir string, level dobbyengine.AutonomyLevel, lymBinary func() (string, error), env []string) (worktree, hubPath string, err error) {
	location, err := lymcwd.ResolveWorktree(dir)
	if err != nil {
		return "", "", fmt.Errorf("beam: %s is no lym worktree: %w; way forward: click an autonomy button on the bar of the prime's or a beam's session", dir, err)
	}
	hubPath = location.HubPath
	lockPath := lock.TrackedLockPath(location.AnchorPath(), autonomySetLockName)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return "", hubPath, fmt.Errorf("beam: create the directory of the autonomy buttons' lock: %w", err)
	}
	setLock, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return "", hubPath, fmt.Errorf("beam: lock the autonomy buttons' write: %w", err)
	}
	defer setLock.Release()

	if current, _ := hubgeom.AutonomyWithRefusal(location, location.WorktreeName); current.Read && current.Level == level {
		logger.Info("beam: the orch already reads the clicked autonomy level, writing nothing", "level", level, "worktree", location.WorktreeName)
		return location.WorktreeName, hubPath, nil
	}
	exe, err := lymBinary()
	if err != nil {
		return "", hubPath, err
	}
	setting := beamsetting.AutonomyKey + "=" + string(level)
	command := exec.Command(exe, "config", beamsetting.Module, "--set", setting, "--why", autonomySetWhy)
	command.Dir = location.AnchorPath()
	command.Env = env
	logger.Info("beam: setting the autonomy level an autonomy button asks for", "exe", exe, "args", command.Args[1:], "dir", command.Dir)
	combined, err := command.CombinedOutput()
	logger.Info("beam: the autonomy level write ended", "output", string(combined), "err", err)
	if err != nil {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(string(combined)), "\n")
		return "", hubPath, fmt.Errorf("beam: %s was not set to %s: %v %s; way forward: run `lym config %s --set %s` in %s",
			autonomyName(), level, err, firstLine, beamsetting.Module, setting, command.Dir)
	}
	effective, _ := hubgeom.AutonomyWithRefusal(location, location.WorktreeName)
	if !effective.Read {
		return "", hubPath, fmt.Errorf("beam: %s was set to %s, but the level the orch reads cannot be read back; way forward: fix the cause the lym log of %s names, then click again",
			autonomyName(), level, command.Dir)
	}
	if effective.Level != level {
		return "", hubPath, fmt.Errorf("beam: %s was set to %s, but the orch still reads %s; way forward: unset the local override with `lym config %s --layer local --unset %s` in %s",
			autonomyName(), level, effective.Level, beamsetting.Module, beamsetting.AutonomyKey, command.Dir)
	}
	return location.WorktreeName, hubPath, nil
}
