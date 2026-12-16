// lintpattern.go implements the `lint-pattern` loom verb, which checks the PATTERN overview against its headroom line.
// It calls `patternlint.Lint`, the check a gate key's `pattern` lint step also runs inside `lym gate test`.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/spf13/cobra"
)

// lintPatternCmd builds the `lint-pattern` subcommand.
// It only reads git and files; a finding fails the gate whose command runs it, never the run.
func (c *loomCLI) lintPatternCmd() *cobra.Command {
	var base string

	cmd := &cobra.Command{
		Use:         "lint-pattern",
		Short:       "find growth of the PATTERN overview past its headroom line in the current change",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `lint-pattern runs patternlint.Lint over the current worktree -- the check
a gate key's pattern lint step also runs inside lym gate test -- and reports the result as one JSON
envelope. It compares the working tree's PATTERN.md with HEAD's, or with that
of the --base commit. A finding is an overview that grew past the headroom
line below its size cap; the envelope lists it with the bytes to cut. An
overview that stays above the line or shrinks passes. With --base, the size a
merge of the parent left passes too, up to the size cap. It takes no arguments.

Example:
  lym loom lint-pattern
  lym loom lint-pattern --base 1a2b3c4`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			finding, found, err := patternlint.Lint(c.env.WorktreeRoot, c.env.AnchorPath, base)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: lint pattern in "+c.env.WorktreeRoot+": "+err.Error()))
				return nil
			}
			if found {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: PATTERN.md grew past its headroom line; "+patternlint.WayForward, map[string]any{
					"findings": []string{finding.Message},
				}))
				return nil
			}

			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
				"worktree": c.env.WorktreeRoot,
			}))
			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "", "compare the working tree's overview with this commit's instead of HEAD's")

	return cmd
}
