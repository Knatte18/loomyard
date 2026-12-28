// add.go implements the `add` reed verb: a thin flag-to-spec mapper over `reedengine.AddStrand`.
// The CLI validates only the closed --anchor vocabulary here;
// guid generation, worktree stamping, and name resolution belong to the engine, not this file.

package reedcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/spf13/cobra"
)

// addCmd builds the `add` subcommand.
func (c *reedCLI) addCmd() *cobra.Command {
	var (
		cmdFlag   string
		role      string
		name      string
		resumeCmd string
		parent    string
		anchor    string
		focus     bool
	)

	cmd := &cobra.Command{
		Use:         "add",
		Short:       "add a new strand to the reed layout",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to run a program in this worktree's session, where it can be watched, listed and stopped by name.

add registers a new strand and, unless --anchor hidden, gives it a window
of its own and runs --cmd in it.

The strand's name is formed by reed as <shortname>:<slug>:<role> in a task
worktree, <shortname>:<role> in the prime and in a standalone run. The role is
--role (default "strand"), numbered -2, -3 when this worktree already holds
it. --name gives an explicit role segment or full name instead; it is never
renumbered, and an add naming one another strand holds is refused. It prints
the guid and name, for a later --parent or "lym reed remove".

add runs --cmd verbatim. Do not open an agent session through add: use
lym shuttle open --role <role>.

Example:
  lym reed add --cmd "htop" --role monitor`,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			// The CLI accepts no other anchor, overview included.
			switch render.Anchor(anchor) {
			case render.AnchorHidden, render.AnchorOwnWindow:
			default:
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("invalid --anchor %q; want own-window|hidden", anchor)))
				return nil
			}

			spec := reedengine.AddSpec{
				Role:         role,
				NameOverride: name,
				Cmd:          cmdFlag,
				ResumeCmd:    resumeCmd,
				Parent:       parent,
				Display: render.Display{
					Anchor: render.Anchor(anchor),
					Focus:  focus,
				},
			}

			strand, err := c.eng.AddStrand(spec)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"guid": strand.GUID,
				"name": strand.Name,
			}))
			return nil
		},
	}

	cmd.Flags().StringVar(&cmdFlag, "cmd", "", "command to launch in the strand's pane (required)")
	cmd.Flags().StringVar(&role, "role", "", "role segment of the strand's name, numbered -2, -3 when taken (default strand)")
	cmd.Flags().StringVar(&name, "name", "", "explicit role segment or full name, never renumbered; refused when another strand holds it")
	cmd.Flags().StringVar(&resumeCmd, "resume-cmd", "", `command "lym reed resume" replays instead of --cmd`)
	cmd.Flags().StringVar(&parent, "parent", "", "guid of the strand this one belongs under; removing that strand then needs --recursive, which removes this one too")
	cmd.Flags().StringVar(&anchor, "anchor", string(render.AnchorOwnWindow), "placement: own-window|hidden")
	cmd.Flags().BoolVar(&focus, "focus", false, "give this strand tmux input focus")
	if err := cmd.MarkFlagRequired("cmd"); err != nil {
		// MarkFlagRequired errors only when the named flag is not registered on cmd,
		// so an error here is a wiring mistake.
		panic(fmt.Sprintf("reedcli: mark --cmd required: %v", err))
	}

	return cmd
}
