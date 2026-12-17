// linttiers.go implements the `lint-tiers` loom verb: a tier rule lint of the test files the current change touches.
// It calls `tierlint.Lint`, the check a gate key's `tiers` lint step also runs inside `lym gate test`.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/tierlint"
	"github.com/spf13/cobra"
)

// lintTiersCmd builds the `lint-tiers` subcommand.
// It only reads git and files; a finding fails the gate whose command runs it, never the run.
func (c *loomCLI) lintTiersCmd() *cobra.Command {
	var base string

	cmd := &cobra.Command{
		Use:         "lint-tiers",
		Short:       "find the test files the current change touches that break the test tier rule",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `lint-tiers runs tierlint.Lint over the current worktree -- the check
a gate key's tiers lint step also runs inside lym gate test -- and reports the result as one JSON
envelope. It lints the _test.go files the working tree changes, uncommitted
edits and untracked files included, so a fix is checked before it is
committed: against HEAD without --base, and against that commit with --base.
A finding is a changed test file with a test function that does not open
with tiergate.Require naming its tier (tiercheck.Require in the network
module), test functions naming two tiers, an Example function, or a build
constraint naming a tier tag; the envelope lists each as the file's path and
the break. It takes no arguments.

Example:
  lym loom lint-tiers
  lym loom lint-tiers --base 1a2b3c4`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			failures, err := tierlint.Lint(c.env.WorktreeRoot, base)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: lint test tiers in "+c.env.WorktreeRoot+": "+err.Error()))
				return nil
			}
			if len(failures) > 0 {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: changed test files break the test tier rule; "+tierlint.WayForward, map[string]any{
					"findings": failures,
				}))
				return nil
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"worktree": c.env.WorktreeRoot,
			}))
			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "", "lint the working tree against this commit instead of against HEAD")

	return cmd
}
