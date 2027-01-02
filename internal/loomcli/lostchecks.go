// lostchecks.go reads what the task's committed change takes away from the tests.
// It implements the `lost-checks` loom verb, which prints it.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lostchecks"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// lostChecksVerb is the name of the verb that lists the checks a change takes away.
const lostChecksVerb = "lost-checks"

// lostChecksReader returns the reader of the checks that the commits at l since reviewBase take away from the tests.
// reviewBase is nil for a run that records no parent branch, whose change is not known, so it takes nothing away.
// The reader reads commits alone, so an uncommitted edit counts for nothing, and it opens nothing before it is called.
func lostChecksReader(l *lymcwd.Location, reviewBase func() (string, error)) func() (lostchecks.Report, error) {
	return func() (lostchecks.Report, error) {
		if reviewBase == nil {
			return lostchecks.Report{}, nil
		}
		base, err := reviewBase()
		if err != nil {
			return lostchecks.Report{}, err
		}
		handle, err := fabricengine.Open(l)
		if err != nil {
			return lostchecks.Report{}, err
		}
		head, err := handle.HeadSHA()
		if err != nil {
			return lostchecks.Report{}, err
		}
		paths, err := handle.ChangedPathsBothSides(base, head)
		if err != nil {
			return lostchecks.Report{}, err
		}
		table := langtable.Shipped()
		var files []lostchecks.File
		for _, path := range paths {
			if !lostchecks.MayHoldTests(table, path) {
				continue
			}
			before, _, err := handle.CodeFileAt(base, path)
			if err != nil {
				return lostchecks.Report{}, err
			}
			after, _, err := handle.CodeFileAt(head, path)
			if err != nil {
				return lostchecks.Report{}, err
			}
			files = append(files, lostchecks.File{Path: path, Base: string(before), Head: string(after)})
		}
		messages, err := handle.CommitMessages(base, head)
		if err != nil {
			return lostchecks.Report{}, err
		}
		return lostchecks.Compare(table, files, driftengine.LoosenedTrailerLines(messages)), nil
	}
}

// lostChecksCmd builds the `lost-checks` subcommand.
// It only reads git.
func (c *loomCLI) lostChecksCmd() *cobra.Command {
	return &cobra.Command{
		Use:         lostChecksVerb,
		Short:       "list the tests the task's commits remove, the skips they add and the assertions they drop",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see which checks a change takes away from the tests, before the run's Lost-Checks row holds on them.

It compares the committed branch with its merge base with the parent branch,
in every language of lym's language table. An uncommitted edit is not read.

"lost_tests" and "new_skips" are removed tests and skips put on a test that
stood before. "named" tells whether a Loosened-Check trailer on a commit of
the branch names the test or its file. The verb fails while one is unnamed.

"kept_tests" are tests that moved, were renamed, or whose lines other tests
took over, each with the test that holds them now. They are judged by likeness,
so check a pair that looks wrong. A "replaced" one is a name its file holds
twice, under which a test that reads little like it now stands.

"dropped_assertions" are assertion lines gone from a test that stays, a
reworded one included. Nothing holds on them: they are for the review.

Example:
  lym loom lost-checks`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			report, err := lostChecksReader(c.location, taskMergeBase(c.location))()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, "loom: list the lost checks of "+c.env.WorktreeRoot+": "+err.Error()))
				return nil
			}
			fields := map[string]any{
				"worktree":           c.env.WorktreeRoot,
				"lost_tests":         report.LostTests,
				"new_skips":          report.NewSkips,
				"kept_tests":         report.KeptTests,
				"dropped_assertions": report.DroppedAssertions,
			}
			if reason := loomshed.LostChecksReason(report, driftengine.LoosenedCheckTrailerKey); reason != "" {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: "+reason+", then re-run the same command", fields))
				return nil
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			return nil
		},
	}
}
