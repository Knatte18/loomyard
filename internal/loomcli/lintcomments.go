// lintcomments.go implements the `lint-comments` loom verb: a lint of the comment lines in the current change.
package loomcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/commentlint"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// renderCommentFindings renders each finding as `file:line: rule: text`.
func renderCommentFindings(findings []commentlint.Finding) []string {
	rendered := make([]string, 0, len(findings))
	for _, f := range findings {
		rendered = append(rendered, f.String())
	}
	return rendered
}

// lintCommentsCmd builds the `lint-comments` subcommand.
// It only reads git and files.
// A clean answer that read no file carries a "linted" field saying so.
// No file is read in a hub with no language whose row takes Go's gate extras.
func (c *loomCLI) lintCommentsCmd() *cobra.Command {
	var base string

	cmd := &cobra.Command{
		Use:         "lint-comments",
		Short:       "find fixed-column-wrapped breaks and over-long lines in the comments the current change creates",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `lint-comments runs commentlint.Lint over the current worktree -- the check
a gate key's comments lint step also runs inside lym gate test -- and reports the result as one JSON
envelope. It lints the working tree, uncommitted edits and untracked source
files included, so a fix is checked before it is committed: against HEAD without
--base, and against that commit with --base. It reads the source files of the
hub's language that takes Go's gate extras, and none on a hub with no such language; a clean
answer that read no file carries a "linted" field saying so. A finding is
a line of a // comment block that a new break leaves ending in the middle of
a sentence, or a new or changed line whose text reaches the comment
line-length limit; the envelope lists each as file:line: rule: text. It
takes no arguments. It runs from the worktree's anchored directory, any
directory below it, or anywhere in the worktree's records sibling, and lints
the same worktree from each, which a clean answer and a findings answer name in
their "worktree" field.

Example:
  lym loom lint-comments
  lym loom lint-comments --base 1a2b3c4`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()

			extensions, err := c.env.CommentLintExtensions()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: lint comments: read the gate config: "+err.Error()))
				return nil
			}
			findings, err := commentlint.Lint(c.env.WorktreeRoot, base, extensions)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: lint comments in "+c.env.WorktreeRoot+": "+err.Error()))
				return nil
			}
			if len(findings) > 0 {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: comment lines wrap at a fixed column or run past the line-length limit", map[string]any{
					"findings": renderCommentFindings(findings),
					"worktree": c.env.WorktreeRoot,
				}))
				return nil
			}

			fields := map[string]any{"worktree": c.env.WorktreeRoot}
			if len(extensions) == 0 {
				fields["linted"] = "no file: no language row of the hub takes Go's gate extras, or the worktree has no gate config"
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}

	cmd.Flags().StringVar(&base, "base", "", "lint the working tree against this commit instead of against HEAD")

	return cmd
}
