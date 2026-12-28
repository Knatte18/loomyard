// cli.go builds `lym hindsight`, which files and releases the darn task that audits a stretch of time in the hub.

// Package hindsightcli provides `lym hindsight`.
// The verb files a task on the board that audits everything the hub did in one stretch of time.
// It then releases the task, so the hub's dobby starts it as a darn run.
// It runs from the hub's prime worktree only, in a repository of any language.
// The board judges the new task's slug and the calling session as it does on `lym board`.
package hindsightcli

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/audittask"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hindsightengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/stretchengine"
)

// verb is the name this command files its audits under.
const verb audittask.Verb = "hindsight"

// Command returns the `lym hindsight` verb.
func Command() *cobra.Command {
	var since, until string
	cmd := &cobra.Command{
		Use:         "hindsight",
		Short:       "file and release a darn task that audits what the hub did in a stretch of time and proposes fixes",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: fmt.Sprintf(`hindsight files one darn task that audits everything the hub did in a stretch
of time, and releases it. It covers what lies between the runs too: the stops
and what they held, the orch's turns, the gate's slots and queue, the places
used and the starts held back. lym retro audits what the agents of landed runs
did.

The task's writer computes the figures with lym report stretch, reads what they
point at, and writes a report of proposals, most severe first, under
%s. It files nothing on the board, and the report
never quotes the operator's messages.

  --since <when>     an RFC 3339 time, or a duration back from now such as 8h,
                     at which the stretch opens (needed)
  --until <when>     the same, at which it ends (default: now)

It runs from the hub's prime worktree only.

Example:
  lym hindsight --since 12h`, hindsightengine.ReportDirRel),
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, _ []string) int {
			stretch, err := stretchengine.ParseSpan(since, until, time.Now().UTC())
			if err != nil {
				return output.Err(out, fmt.Sprintf("%s: %v", verb, err))
			}
			return fileHindsight(ctx, out, stretch)
		}),
	}
	cmd.Flags().StringVar(&since, "since", "", "the time the stretch opens, in RFC 3339, or a duration back from now such as 8h (needed)")
	cmd.Flags().StringVar(&until, "until", "", "the time the stretch ends, in the same form (default: now)")
	return cmd
}

// fileHindsight files and releases the task of the hindsight over stretch, from the prime the context's cwd resolves to.
// It writes the outcome to out and returns the exit code.
func fileHindsight(ctx context.Context, out io.Writer, stretch reportengine.Interval) int {
	location, err := verb.Prime(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}
	task, err := hindsightengine.Task(stretch, fabriclayout.StencilsDir(location.HubPath))
	if err != nil {
		return output.Err(out, err.Error())
	}
	if err := verb.File(location, task, "give an --until a second earlier or later"); err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, map[string]any{
		"slug":       task.Slug,
		"from":       stretch.From.Format(time.RFC3339),
		"until":      stretch.To.Format(time.RFC3339),
		"report_dir": hindsightengine.ReportDir(stretch),
	})
}
