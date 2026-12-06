// autonomytoggle.go implements the hidden verbs behind reed's autonomy toggle:
// `autonomy-bar`, which prints the level the toggle draws, and `autonomy-step`, which a click on it runs.

package beamcli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// autonomyStepWhy is the reason the toggle's config write records in the hub's event record.
const autonomyStepWhy = "the autonomy toggle on reed's status bar"

// autonomyStepLockName names the lock file that serialises the toggle's clicks in one worktree.
const autonomyStepLockName = "autonomy-step.lock"

// nextAutonomy returns the level a click on the toggle sets: off steps to halts, halts to full, and full back to off.
func nextAutonomy(level dobbyengine.AutonomyLevel) dobbyengine.AutonomyLevel {
	levels := stopclass.Levels()
	return levels[(slices.Index(levels, level)+1)%len(levels)]
}

// autonomyToggleWord returns the word of the toggle's state line that draws level.
func autonomyToggleWord(level dobbyengine.AutonomyLevel) string {
	words := map[dobbyengine.AutonomyLevel]string{
		dobbyengine.AutonomyOff:   reedengine.AutonomyToggleOff,
		dobbyengine.AutonomyHalts: reedengine.AutonomyToggleHalts,
		dobbyengine.AutonomyFull:  reedengine.AutonomyToggleFull,
	}
	return words[level]
}

// autonomyBarCmd returns the hidden `beam autonomy-bar` verb.
func autonomyBarCmd() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:         reedengine.AutonomyBarVerb,
		Short:       "print the autonomy level for reed's autonomy toggle",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `autonomy-bar prints, on one line for reed's status bar, the autonomy level of
the orch that runs in the worktree --dir names: autonomy-off, autonomy-halts or
autonomy-full. An empty --dir, as a task's session passes, one that is no
worktree, or a level that cannot be read prints nothing, so the bar draws no
autonomy toggle there. reed's status bar runs it at each redraw.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) || dir == "" {
				return nil
			}
			location, err := lymcwd.ResolveWorktree(dir)
			if err != nil {
				return nil
			}
			if level, read := hubgeom.AutonomyQuietly(location, location.WorktreeName); read {
				fmt.Fprintln(cmd.OutOrStdout(), autonomyToggleWord(level))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "directory of the orch whose autonomy level the bar shows, empty for a session with no such orch")
	return cmd
}

// autonomyStepCmd returns the hidden `beam autonomy-step` verb.
func autonomyStepCmd() *cobra.Command {
	var socketPath, tmuxPath, client string
	cmd := &cobra.Command{
		Use:         reedengine.AutonomyStepVerb + " --socket <path> --tmux <path> --client <name>",
		Short:       "step the autonomy level of this worktree's orch, as a click on reed's autonomy toggle asks",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `autonomy-step is what a click on reed's autonomy toggle runs, from the clicked
session's orch worktree, the prime's or a beam's. It reads the level the orch
runs at and sets the next one, off to halts, halts to full and full back to off,
through "lym config beam --set autonomy=<level>", the same write a hand edit
makes, so the change is committed and the orch reads it at its next decision.

It then shows the new level, or the failure, on the clicking client's status
bar on the server at --socket and redraws it. The click discards what the verb
prints, so the bar and the lym log are the only places the outcome shows.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			var message string
			var next dobbyengine.AutonomyLevel
			var worktree string
			dir, err := lymcwd.Getwd()
			if err == nil {
				next, worktree, err = stepAutonomy(dir, selfexec.LymBinary, nil)
			}
			if err != nil {
				logger.Warn("beam: a click on the autonomy toggle failed", "err", err)
				message = "lym: " + err.Error()
			} else {
				message = "lym: " + autonomyName() + " of " + worktree + " is now " + string(next)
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

// stepAutonomy sets the autonomy level of the orch whose worktree holds dir to the next level.
// It writes through a `config beam --set` child of the binary lymBinary resolves, run in the worktree's anchor.
// The child gets env as its environment, or this process's when env is nil, and the step waits for it to end.
// A per-worktree lock spans the read and the write, so each of two quick clicks takes its own step.
// It returns the level it set and the worktree's name.
// A failed write is an error naming the child's first line of output and the way forward.
// So is a write whose level cannot be read back.
// So is a write the orch does not read because a local override of the key wins over it.
func stepAutonomy(dir string, lymBinary func() (string, error), env []string) (next dobbyengine.AutonomyLevel, worktree string, err error) {
	location, err := lymcwd.ResolveWorktree(dir)
	if err != nil {
		return "", "", fmt.Errorf("beam: %s is no lym worktree: %w; way forward: click the autonomy toggle on the bar of the prime's or a beam's session", dir, err)
	}
	lockPath := lock.TrackedLockPath(location.AnchorPath(), autonomyStepLockName)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return "", "", fmt.Errorf("beam: create the directory of the autonomy toggle's lock: %w", err)
	}
	stepLock, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return "", "", fmt.Errorf("beam: lock the autonomy toggle's step: %w", err)
	}
	defer stepLock.Release()

	next = nextAutonomy(hubgeom.Autonomy(location, location.WorktreeName))
	exe, err := lymBinary()
	if err != nil {
		return "", "", err
	}
	setting := beamsetting.AutonomyKey + "=" + string(next)
	command := exec.Command(exe, "config", beamsetting.Module, "--set", setting, "--why", autonomyStepWhy)
	command.Dir = location.AnchorPath()
	command.Env = env
	logger.Info("beam: setting the autonomy level for the autonomy toggle", "exe", exe, "args", command.Args[1:], "dir", command.Dir)
	combined, err := command.CombinedOutput()
	logger.Info("beam: the autonomy level write ended", "output", string(combined), "err", err)
	if err != nil {
		firstLine, _, _ := strings.Cut(strings.TrimSpace(string(combined)), "\n")
		return "", "", fmt.Errorf("beam: %s was not set to %s: %v %s; way forward: run `lym config %s --set %s` in %s",
			autonomyName(), next, err, firstLine, beamsetting.Module, setting, command.Dir)
	}
	effective, _, read := hubgeom.AutonomyWithRefusal(location, location.WorktreeName)
	if !read {
		return "", "", fmt.Errorf("beam: %s was set to %s, but the level the orch reads cannot be read back; way forward: fix the cause the lym log of %s names, then click again",
			autonomyName(), next, command.Dir)
	}
	if effective != next {
		return "", "", fmt.Errorf("beam: %s was set to %s, but the orch still reads %s; way forward: unset the local override with `lym config %s --layer local --unset %s` in %s",
			autonomyName(), next, effective, beamsetting.Module, beamsetting.AutonomyKey, command.Dir)
	}
	return next, location.WorktreeName, nil
}
