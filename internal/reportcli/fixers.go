// fixers.go is the `report fixers` verb.
// It validates its flags, resolves the prime and hands the options to the report engine.

package reportcli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportengine"
)

// fixersCommand returns the `report fixers` verb.
func fixersCommand() *cobra.Command {
	var since, format string
	cmd := &cobra.Command{
		Use:         "fixers",
		Short:       "report each archived run's gate fixers: how many ran, how they ended, how long they took and how many the gate handed back",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `fixers reads the gate fixer records every archived run keeps and reports, per
run and row, how many fixers ran, how many replied and how many ended without a
reply, with the timeouts and interruptions among them, how many the gate then
passed over and how many it handed back to the writer, and the fixers' summed
time. A total over every run follows.

  --since <date>      UTC date (YYYY-MM-DD) the window opens at
                      (default: seven days ago)
  --format <form>     json (default) or markdown

It runs from the hub's prime worktree only and reads git history, with the
archive tags the records repository or its origin holds, fetching the commits
only origin holds.

Example:
  lym report fixers --since 2026-11-25 --format markdown`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			windowed, err := parseCostOptions(since, format, time.Now().UTC())
			if err != nil {
				return fail(err)
			}
			location, err := resolvePrime(ctx, "fixers")
			if err != nil {
				return fail(err)
			}
			geometry, err := PrimeGeometry(location)
			if err != nil {
				return fail(err)
			}
			sources, err := reportengine.Open(geometry)
			if err != nil {
				return fail(err)
			}
			report, err := reportengine.ComputeFixers(sources, reportengine.FixerOptions{Since: windowed.Since})
			if err != nil {
				return fail(err)
			}

			if format == formatMarkdown {
				fmt.Fprint(out, reportengine.RenderFixerMarkdown(report))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"selection": report.Selection,
				"runs":      report.Runs,
				"total":     report.Total,
				"findings":  report.Findings,
			}))
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "UTC date (YYYY-MM-DD) the window opens at (default: seven days ago)")
	cmd.Flags().StringVar(&format, "format", formatJSON, "output form: json or markdown")
	return cmd
}
