// digest.go implements the `report digest` verb.
// It reads a span of the hub's event record and the board, and prints the engine's digest grouped by entry.

package reportcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/spf13/cobra"
)

// defaultDigestSpan is how far back from now the digest opens when --since is not given.
const defaultDigestSpan = 12 * time.Hour

// parseDigestSince reads --since as an RFC 3339 time, or as a positive duration back from now;
// empty opens defaultDigestSpan before now.
// The refusal names the flag, the value given and the forms accepted.
func parseDigestSince(since string, now time.Time) (time.Time, error) {
	if since == "" {
		return now.Add(-defaultDigestSpan), nil
	}
	if parsed, err := time.Parse(time.RFC3339, since); err == nil {
		return parsed.UTC(), nil
	}
	if span, err := time.ParseDuration(since); err == nil && span > 0 {
		return now.Add(-span), nil
	}
	return time.Time{}, fmt.Errorf("report: --since %q is neither an RFC 3339 time nor a duration back from now: expected a time such as 2026-12-03T08:00:00Z or a duration such as 8h", since)
}

// digestCommand returns the `report digest` verb.
func digestCommand() *cobra.Command {
	var since, format string
	var important bool
	cmd := &cobra.Command{
		Use:         "digest",
		Short:       "summarize a span of the hub's event record, grouped by entry",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `digest reads the hub's event record and the board and prints a short summary of
a span, grouped by entry: what landed, what runs or stands halted and at which
row, what was chosen and why, and what waits for the operator: the span's posts
of a knock-off, a held run, a beam ready to merge or a split ready for
approval whose entry is still open on the board. Events with no entry, such as
config changes, form a group of their own. A span that opens before the
record's earliest event shows what the record holds and says where it starts.

  --since <when>      an RFC 3339 time, or a duration back from now such as 8h
                      (default 12h)
  --important         show only the important events: knock-offs, landings,
                      run starts, refused releases, and the calls of the
                      operator, the orch, the arbiter, the tackler, the
                      piecer and the triage agent, and the agents that
                      settle stops alone
  --format <form>     json (default) or markdown

The digest also counts, per event class, the events that woke the orch, the
events left for the batched report and how many of those a report mail named
(the "deliveries" list); the counts cover the whole span, with or without
--important.

It runs from the hub's prime worktree only and reads git history, with the
archive tags the records repository or its origin holds, fetching the commits
only origin holds.

Example:
  lym report digest --since 8h --format markdown`,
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

			opens, err := parseDigestSince(since, time.Now().UTC())
			if err != nil {
				return fail(err)
			}
			if format != formatJSON && format != formatMarkdown {
				return fail(fmt.Errorf("report: --format %q is not a report form: expected %s or %s", format, formatJSON, formatMarkdown))
			}

			location, err := resolvePrime(ctx, "digest")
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
			board, err := reportengine.BoardTasks(sources)
			if err != nil {
				return fail(err)
			}
			span, err := hubevents.ReadSpan(geometry.BoardRepo, opens)
			if err != nil {
				return fail(fmt.Errorf("report: read the hub's event record: %w", err))
			}
			digest := reportengine.ComputeDigest(span, board, opens, important)

			if format == formatMarkdown {
				fmt.Fprint(out, reportengine.RenderDigestMarkdown(digest))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"since":           digest.Since,
				"record_start":    digest.RecordStart,
				"predates_record": digest.PredatesRecord,
				"deliveries":      digest.Deliveries,
				"entries":         digest.Entries,
				"no_entry":        digest.NoEntry,
			}))
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "an RFC 3339 time, or a duration back from now such as 8h (default 12h)")
	cmd.Flags().BoolVar(&important, "important", false, "show only the important events: knock-offs, landings, run starts, refused releases, and the calls of the operator, the orch, the arbiter, the tackler, the piecer and the triage agent, and the agents that settle stops alone")
	cmd.Flags().StringVar(&format, "format", formatJSON, "output form: json or markdown")
	return cmd
}
