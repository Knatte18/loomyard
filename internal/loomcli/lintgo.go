// lintgo.go implements the `lint-go` loom verb: golangci-lint over the Go lines the current change touches.

package loomcli

import (
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/golint"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/output"
)

// lintGoCmd builds the `lint-go` subcommand.
func (c *loomCLI) lintGoCmd() *cobra.Command {
	var base string

	cmd := &cobra.Command{
		Use:         "lint-go",
		Short:       "run golangci-lint on the Go lines the current change touches",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to find what the repository's Go linters say of a change before it is committed.

It is the check a gate key's go lint step also runs inside lym gate test.
It judges the lines the working tree changes, uncommitted edits and untracked
files included: against HEAD without --base, and against that commit with
--base. Older lines give no finding.
The linters stand in .golangci.yml at the worktree's root, and the program's
version in .golangci.mod beside it. Go fetches the program once per machine.
The call waits for a gate slot.

Example:
  lym loom lint-go
  lym loom lint-go --base 1a2b3c4`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			// The linter runs in a process group of its own, which a terminal's signal does not reach.
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
			defer stop()
			findings, err := golint.Lint(ctx, golint.Request{
				Worktree: c.env.WorktreeRoot,
				Base:     base,
				Slots:    hubgeom.GateSlots(c.location),
				WaitDir:  gateslot.WaitDir(c.location.AnchorPath()),
				Tent:     gateTentOf(c.location),
			})
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: lint Go in "+c.env.WorktreeRoot+": "+err.Error()))
				return nil
			}
			if len(findings) > 0 {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: changed Go lines have lint findings; "+golint.WayForward, map[string]any{
					"findings": findings,
				}))
				return nil
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"worktree": c.env.WorktreeRoot,
			}))
			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "", "judge the lines changed since this commit instead of since HEAD")

	return cmd
}
