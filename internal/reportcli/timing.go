// timing.go is the `report timing` verb.
// It validates the flags, resolves the prime and the hub's live pairs, and hands the inputs to the report engine.
// It reads the machine's sleep from the systemd journal, or the hub's pauses when the journal cannot be read.

package reportcli

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/sleepjournal"
	"github.com/spf13/cobra"
)

// defaultTimingDays is how many days before today's UTC date the timing report opens when --since is not given.
const defaultTimingDays = 7

// timingCommand returns the `report timing` verb.
func timingCommand() *cobra.Command {
	var since, by, format string
	cmd := &cobra.Command{
		Use:         "timing",
		Short:       "report where run time went, per run, per phase and per day or week, with machine sleep and waits apart",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `timing reads the hub's runs, the finished ones and the ones in flight, and
reports where their time went: per run, per phase, and per day or week, with
machine sleep and the time spent waiting on someone else counted apart, and who
settled each stop. A phase a run holds no row of is reported absent, never as zero.

  --since <date>      UTC date (YYYY-MM-DD) the window opens at
                      (default: seven days ago)
  --by <width>        day (default) or week, the bucket width
  --format <form>     json (default) or markdown

It runs from the hub's prime worktree only and reads the systemd journal and
git history, with the archive tags the records repository or its origin holds,
fetching the commits only origin holds. When the journal cannot be read, the hub's
recorded pauses stand in for machine sleep, and the sleep note says the
figures may include sleep.

Example:
  lym report timing --by week --format markdown`,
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

			options, err := parseTimingOptions(since, by, format, time.Now().UTC())
			if err != nil {
				return fail(err)
			}
			location, err := resolvePrime(ctx, "timing")
			if err != nil {
				return fail(err)
			}
			report, err := ComputeTiming(ctx, location, options)
			if err != nil {
				return fail(err)
			}

			if format == formatMarkdown {
				fmt.Fprint(out, reportengine.RenderTimingMarkdown(report))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"selection":  report.Selection,
				"runs":       report.Runs,
				"phases":     report.Phases,
				"buckets":    report.Buckets,
				"sleep_note": report.SleepNote,
				"findings":   report.Findings,
			}))
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "UTC date (YYYY-MM-DD) the window opens at (default: seven days ago)")
	cmd.Flags().StringVar(&by, "by", reportengine.BucketDay, "bucket width: day or week")
	cmd.Flags().StringVar(&format, "format", formatJSON, "output form: json or markdown")
	return cmd
}

// parseTimingOptions validates the flags before anything is read.
// Each refusal names the flag, the value given and the form accepted.
// A since date after today is accepted and gives an empty report.
func parseTimingOptions(since, by, format string, now time.Time) (reportengine.TimingOptions, error) {
	options := reportengine.TimingOptions{By: by}
	if since == "" {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		options.Since = today.AddDate(0, 0, -defaultTimingDays)
	} else {
		parsed, err := time.ParseInLocation(sinceLayout, since, time.UTC)
		if err != nil {
			return reportengine.TimingOptions{}, fmt.Errorf("report: --since %q is not a date: expected YYYY-MM-DD in UTC", since)
		}
		options.Since = parsed
	}
	if by != reportengine.BucketDay && by != reportengine.BucketWeek {
		return reportengine.TimingOptions{}, fmt.Errorf("report: --by %q is not a bucket: expected %s or %s", by, reportengine.BucketDay, reportengine.BucketWeek)
	}
	if format != formatJSON && format != formatMarkdown {
		return reportengine.TimingOptions{}, fmt.Errorf("report: --format %q is not a report form: expected %s or %s", format, formatJSON, formatMarkdown)
	}
	return options, nil
}

// ComputeTiming computes the timing report of the hub whose prime is location, over the window and buckets options name.
// It fills options' live pairs and machine sleeps itself:
// the sleeps come from the systemd journal, or from the hub's recorded pauses when the journal cannot be read.
func ComputeTiming(ctx context.Context, location *lymcwd.Location, options reportengine.TimingOptions) (reportengine.TimingReport, error) {
	geometry, err := PrimeGeometry(location)
	if err != nil {
		return reportengine.TimingReport{}, err
	}
	if options.Live, err = livePairs(location); err != nil {
		return reportengine.TimingReport{}, err
	}
	sources, err := reportengine.Open(geometry)
	if err != nil {
		return reportengine.TimingReport{}, err
	}
	pause, err := hubgeom.PauseGeometry(location)
	if err != nil {
		return reportengine.TimingReport{}, err
	}
	options.Sleeps, options.SleepNote = machineSleeps(ctx, pause.RecordPath, time.Now().UTC())
	return reportengine.ComputeTiming(sources, options)
}

// livePairs returns the slugs whose pair is live: the base names of the hub's code worktrees other than the main one.
// The engine reads the record branch of any pair whose slug is not among them as abandoned.
func livePairs(location *lymcwd.Location) ([]string, error) {
	worktrees, err := fabricengine.CodeWorktrees(location.WorktreePath())
	if err != nil {
		return nil, fmt.Errorf("report: list the hub's code worktrees: %w", err)
	}
	var slugs []string
	for _, worktree := range worktrees {
		if !worktree.Main {
			slugs = append(slugs, filepath.Base(worktree.Path))
		}
	}
	return slugs, nil
}

// machineSleeps runs journalctl once for the machine's sleeps.
// It returns the idle intervals and the note that says where they came from.
// A journalctl that is not on PATH is handed on as the run error without a spawn.
func machineSleeps(ctx context.Context, pauseRecordPath string, now time.Time) ([]reportengine.Interval, string) {
	path, err := exec.LookPath("journalctl")
	if err != nil {
		return sleepsFromJournal(nil, nil, err, pauseRecordPath, now)
	}
	logger.Info("report: spawning journalctl for the machine's sleep", "path", path)
	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, sleepjournal.Args()...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	logger.Info("report: journalctl finished", "bytes", len(out), "error", err)
	return sleepsFromJournal(out, stderr.Bytes(), err, pauseRecordPath, now)
}

// sleepsFromJournal maps one journalctl run to the intervals the report leaves out.
// It also returns the note that the report's sleep_note carries.
// A journal that was read gives its sleeps, and without them the note says why no machine sleep is subtracted.
// A journal that could not be read gives the hub-wide pauses of the pause record at pauseRecordPath instead.
// A live pause runs to now, since a hub pause holds every run.
// The note then names why the journal was not read and says the figures may include sleep no pause covers.
func sleepsFromJournal(out, stderr []byte, runErr error, pauseRecordPath string, now time.Time) ([]reportengine.Interval, string) {
	read, clause, journalRead := sleepjournal.Read(out, stderr, runErr)
	if journalRead {
		if clause != "" {
			return nil, "No machine sleep is subtracted: " + clause + "."
		}
		sleeps := make([]reportengine.Interval, len(read))
		for i, sleep := range read {
			sleeps[i] = reportengine.Interval{From: sleep.From.UTC(), To: sleep.To.UTC()}
		}
		return sleeps, "Machine sleep, read from the systemd journal, is left out of every interval."
	}

	unread := "Machine sleep could not be read from the systemd journal: " + clause
	coverage, err := pauserecord.ReadCoverage(pauseRecordPath, "", now)
	if err != nil {
		return nil, unread + ", and the hub's pauses could not be read either (" + err.Error() + "), so nothing is left out and the figures may include sleep."
	}
	if len(coverage.Intervals) == 0 {
		return nil, unread + ", and the hub records no pause, so nothing is left out and the figures may include sleep."
	}
	pauses := make([]reportengine.Interval, len(coverage.Intervals))
	for i, pause := range coverage.Intervals {
		pauses[i] = reportengine.Interval{From: pause.Start.UTC(), To: pause.End.UTC()}
	}
	return pauses, unread + ". The hub's recorded pauses stand in for it and are left out of every interval, so the figures may include sleep no hub pause covers."
}
