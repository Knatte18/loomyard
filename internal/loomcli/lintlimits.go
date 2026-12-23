// lintlimits.go implements the `lint-limits` loom verb: a check of the limits that the source alone can tell are broken.
// They are a repository's cap on a command's help text and the test count of each Go test package.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/helplint"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// lintLimitsCmd builds the `lint-limits` subcommand.
// It only reads git, files and the hub's baselines, and it runs no test.
func (c *loomCLI) lintLimitsCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "lint-limits",
		Short:       "find help texts over their byte cap and packages that declare more tests than at the merge base",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `lint-limits checks the current worktree against two limits its source alone
can break, runs no test, and reports the result as one JSON envelope. It reads
the working tree, uncommitted edits and untracked files included, so a break
is found before it is committed.

A finding is a command's help text over the cap the repository declares on a
constant marked //lym:help-cap, read from the source and not from the
installed lym, or a package that declares more tests than at the merge base
with the parent branch. The test count is the one lym gate test judges, and a
rise this task stated with lym gate baseline raise passes it.

A help text known whole only at run time is measured as far as its source
tells it; the "partly_read" field names each such text within the cap, with
the bytes read and the cap. A repository with no such constant, no Go tests
or no parent branch passes that part. It takes no arguments. It runs from the worktree's anchored
directory, any directory below it, or anywhere in the worktree's records
sibling, and checks the same worktree from each.

Example:
  lym loom lint-limits`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			fail := func(step string, err error) error {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: lint limits in "+c.env.WorktreeRoot+": "+step+": "+err.Error()))
				return nil
			}

			extensions, err := c.env.CommentLintExtensions()
			if err != nil {
				return fail("read the gate config", err)
			}
			help, err := helplint.Lint(c.env.WorktreeRoot, extensions)
			if err != nil {
				return fail("measure the help texts", err)
			}
			rises, err := gatecli.TestCountRises(cmd.Context(), c.location)
			if err != nil {
				return fail("count the tests", err)
			}

			findings := help.Findings
			for _, rise := range rises {
				findings = append(findings, gateslot.TestCountRiseText(rise))
			}
			fields := map[string]any{"worktree": c.env.WorktreeRoot}
			if len(help.Unread) > 0 {
				fields["partly_read"] = help.Unread
			}
			if len(findings) > 0 {
				fields["findings"] = findings
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: the working tree breaks a limit on help text length or test count; way forward: fix each finding, then re-run the same command", fields))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}
}
