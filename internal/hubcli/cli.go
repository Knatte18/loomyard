// cli.go builds the `lym hub` cobra group with its `move` verb.

package hubcli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubmove"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
)

// Command returns the cobra command for the hub module.
func Command() *cobra.Command {
	parent := &cobra.Command{
		Use:   "hub",
		Short: "act on a whole hub folder from outside it",
		RunE:  clihelp.GroupRunE,
	}
	parent.AddCommand(moveCmd())
	return parent
}

// moveCmd returns the `hub move` verb.
func moveCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "move <hub-folder> <new-parent-folder>",
		Short:       "move a stopped hub into another folder and mend what named its old place",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to give a hub another place on this machine, or to mend one that was moved by hand.

It renames <hub-folder> into <new-parent-folder>, where the hub keeps its folder name.
Then it mends what still names the old place: git's links between the worktrees, the
links _lym, .lym and .scratch, the lists of hubs, Claude's session folders and the paths
that lym stored for its sessions, runs, helper agents, pushes and approvals. It deletes
the launch scripts of the old place, which the next launch writes anew. Claude's own
settings files that hold the old path are named and never written. So are the Python
environments and Rust target folders in the worktrees that work only in the old place.

Run it from a folder outside the hub, in a shell outside any lym session.

It refuses, with nothing changed, when:
  - something of the hub runs: a daemon, a gate, a run, an action, the tmux server or its
    tent camp
  - a run is unfinished, a halted or paused one included
  - the new place is taken, lies inside the hub or lies on another filesystem
  - the new parent folder's path holds a single quote

After a move that was cut off or had a failed step, or one made by hand, run it with
the folder the hub stood in and the folder it stands in now: it moves nothing and mends
the hub. Until that call has finished, "lym s" refuses to start the hub.
A further call changes nothing.

It prints what it changed by kind and count, and what it could not mend with the way
forward for each; it exits non-zero when anything is left. A program that works in
the hub's folder is a warning and stops nothing.

Example:
  lym hub move ~/Code/shop-LYMHUB ~/Projects`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			clihelp.SetExit(cmd.Context(), move(cmd, args[0], args[1]))
			return nil
		},
	}
}

// move runs the move of the folder hub into newParent, prints its report and returns the exit code.
func move(cmd *cobra.Command, hub, newParent string) int {
	out := cmd.OutOrStdout()
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return output.Err(out, fmt.Sprintf("lym hub move: read the working directory: %v; way forward: run it from a folder that exists, outside the hub", err))
	}
	report, err := hubmove.Move(hubmove.Request{
		Hub:          absolute(cwd, hub),
		NewParent:    absolute(cwd, newParent),
		Cwd:          cwd,
		AgentSession: os.Getenv(agentname.StrandNameEnv),
	}, hubmove.ProductionDeps())
	if err != nil {
		return output.Err(out, fmt.Sprintf("lym hub move: %v", err))
	}
	fields := map[string]any{"result": report}
	if len(report.Left) > 0 {
		return output.ErrFields(out, fmt.Sprintf("lym hub move: the hub stands at %s, but %d of its parts could not be mended; way forward: follow the way forward of each entry in left",
			report.To, len(report.Left)), fields)
	}
	return output.Ok(out, fields)
}

// absolute returns path as an absolute path, read from cwd when it is relative.
func absolute(cwd, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(cwd, path)
}
