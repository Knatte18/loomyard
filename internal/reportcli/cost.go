// cost.go implements the `report cost` verb, whose minimum run count comes from the report config.

package reportcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportconfig"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/spf13/cobra"
)

// costCommand returns the `report cost` verb.
func costCommand() *cobra.Command {
	var since, by, format string
	cmd := &cobra.Command{
		Use:         "cost",
		Short:       "report what landed runs cost in dollars and hours, per recipe, profile and stored record, with a fixed cost and a cost per 100 changed lines, and the spend split by role and model",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to learn what landed work costs, so as to budget work ahead and see where the spend goes.

cost reads the usage records every run keeps and reports, per recipe, profile
and stored-record flag, what the landed runs cost: the mean dollars and hours,
and, over the runs that landed code, a least-squares fit of a fixed cost plus a
cost per 100 changed lines, in dollars and in hours, with each fit's correlation.
A cell with fewer runs than ` + costMinRunsName() + ` reads "too few runs" and
carries no figure. A run with an unknown session cost enters no dollar figure.
--by splits each cell by the Claude Code or Codex version, or the lym build,
its runs' sessions ran on; a run on several joins them with +, and a run whose
records name none reads "unknown".

It also splits the same runs' spend by session role, by model and by both: per
group the runs it appears in, its cost, its share of the window's cost and its
mean known cost over every run it appears in, unpriced sessions included. A
fork a session's record lists counts under the session's role with -fork, or
-subagent for a subagent started with a fresh context (fork or subagent alone
for a session with no role); one with no forks list counts under its role. A
known cost adds its dollars even when another cost of the same run is unknown,
while such a run gives the cells no dollar figure, so the split can total more
than the cells over the same window. A part of unknown cost adds no dollars
and counts its session as unpriced. Each model with unpriced sessions gives a
warning: the price table lacks the model, its engine prices no message or a
transcript was not read.

It runs from the hub's prime worktree only and reads git history, with the
archive tags the records repository or its origin holds, fetching the commits
only origin holds.

Example:
  lym report cost --since 2026-10-01 --format markdown`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			options, err := parseCostOptions(since, format, time.Now().UTC())
			if err != nil {
				return fail(err)
			}
			if options.By, err = parseVersionGrouping(by); err != nil {
				return fail(err)
			}
			location, err := resolvePrime(ctx, "cost")
			if err != nil {
				return fail(err)
			}
			config, err := reportconfig.LoadConfig(fabricengine.ConfigDirs(location))
			if err != nil {
				return fail(err)
			}
			options.MinRuns = config.CostMinRuns
			geometry, err := PrimeGeometry(location)
			if err != nil {
				return fail(err)
			}
			sources, err := reportengine.Open(geometry)
			if err != nil {
				return fail(err)
			}
			report, err := reportengine.ComputeCost(sources, options)
			if err != nil {
				return fail(err)
			}

			if format == formatMarkdown {
				fmt.Fprint(out, reportengine.RenderCostMarkdown(report))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"selection":     report.Selection,
				"cells":         report.Cells,
				"by_role":       report.ByRole,
				"by_model":      report.ByModel,
				"by_role_model": report.ByRoleModel,
				"warnings":      report.Warnings,
				"findings":      report.Findings,
			}))
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "UTC date (YYYY-MM-DD) the window opens at (default: seven days ago)")
	cmd.Flags().StringVar(&by, "by", "", "version to split each cell by: engine-version or lym-build (default: none)")
	cmd.Flags().StringVar(&format, "format", formatJSON, "output form: json or markdown")
	return cmd
}

// parseCostOptions validates the flags before anything is read.
// An absent --since opens the window seven days before today, UTC.
func parseCostOptions(since, format string, now time.Time) (reportengine.CostOptions, error) {
	var options reportengine.CostOptions
	if since == "" {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		options.Since = today.AddDate(0, 0, -defaultTimingDays)
	} else {
		parsed, err := time.ParseInLocation(sinceLayout, since, time.UTC)
		if err != nil {
			return reportengine.CostOptions{}, fmt.Errorf("report: --since %q is not a date: expected YYYY-MM-DD in UTC", since)
		}
		options.Since = parsed
	}
	if format != formatJSON && format != formatMarkdown {
		return reportengine.CostOptions{}, fmt.Errorf("report: --format %q is not a report form: expected %s or %s", format, formatJSON, formatMarkdown)
	}
	return options, nil
}
