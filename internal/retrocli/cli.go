// cli.go builds `lym retro`, which files and releases the darn task that audits landed runs.

// Package retrocli provides `lym retro`.
// The verb files a task on the board that audits the runs landed since the last retro, or the runs named.
// It then releases the task, so the hub's dobby starts it as a darn run.
// It runs from the hub's prime worktree only, in a repository that holds the retro's scripts.
// The board judges the new task's slug and the calling session as it does on `lym board`.
// So a run's agent files no task through it, except a run of another hub that owns this hub as a sandbox.
// The intake agent and the triage agent file none through it either.
package retrocli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/audittask"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportcli"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/retroengine"
)

const (
	// verb is the name this command files its audits under.
	verb audittask.Verb = "retro"

	// dateLayout is the form --since and --until take.
	dateLayout = "2006-01-02"
)

// Command returns the `lym retro` verb.
func Command() *cobra.Command {
	var since, until string
	var maxRuns int
	cmd := &cobra.Command{
		Use:         "retro [<slug>...]",
		Short:       "file and release a darn task that audits landed runs from their transcripts and proposes fixes",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: fmt.Sprintf(`Can be used to learn from finished work what agents should be told or given differently.

retro files one darn task that audits landed runs, and releases it.
With no slug it covers every run landed since the last retro: the newest stamp
among the report directories under %[1]s and the retro tasks on
the board. With no earlier retro it covers the last %[2]d days. Named slugs
cover exactly those runs, each landed within the last %[3]d days, and do not
move the start of the next retro. unknown_landings in the output counts the
landings of that time whose run is unknown, which no retro covers.

The task's writer runs the scripts under %[4]s over the records and
transcripts of every run covered. It then reads a sample of at most --max-runs
runs closely, those that stand out in the figures and a few ordinary ones, and
writes a stamped report of proposals, most severe first, under
%[1]s. It files nothing on the board.

--since and --until bound the window and are not taken with slugs.

It runs from the hub's prime worktree only.`,
			retroengine.ReportDirRel, int(retroengine.DefaultWindow.Hours()/24), int(retroengine.NamedLookback.Hours()/24),
			retroengine.ToolsDirRel),
		Args: cobra.ArbitraryArgs,
		RunE: clihelp.WrapRunCtx(func(ctx context.Context, out io.Writer, args []string) int {
			window, err := parseWindow(args, since, until, maxRuns, time.Now().UTC())
			if err != nil {
				return output.Err(out, err.Error())
			}
			return fileRetro(ctx, out, window)
		}),
	}
	cmd.Flags().StringVar(&since, "since", "", "UTC date (YYYY-MM-DD) after which a run is covered, in place of the last retro")
	cmd.Flags().StringVar(&until, "until", "", "UTC date (YYYY-MM-DD) up to which a run is covered (default: now)")
	cmd.Flags().IntVar(&maxRuns, "max-runs", retroengine.DefaultMaxRuns, "the most runs the retro's writer reads closely; at least 1; the figures cover every run")
	return cmd
}

// parseWindow validates the arguments and flags and returns the retro window they give.
func parseWindow(slugs []string, since, until string, maxRuns int, now time.Time) (retroengine.Window, error) {
	window := retroengine.Window{Slugs: slugs, Now: now, MaxRuns: maxRuns}
	if len(slugs) > 0 && (since != "" || until != "") {
		return retroengine.Window{}, errors.New("retro: named runs take no --since or --until: name the runs, or give the window, not both")
	}
	if maxRuns < 1 {
		return retroengine.Window{}, fmt.Errorf("retro: --max-runs %d is too small: expected an integer of at least 1", maxRuns)
	}
	for _, flag := range []struct {
		name  string
		value string
		into  *time.Time
	}{{"--since", since, &window.Since}, {"--until", until, &window.Until}} {
		if flag.value == "" {
			continue
		}
		parsed, err := time.ParseInLocation(dateLayout, flag.value, time.UTC)
		if err != nil {
			return retroengine.Window{}, fmt.Errorf("retro: %s %q is not a date: expected YYYY-MM-DD in UTC", flag.name, flag.value)
		}
		*flag.into = parsed
	}
	// A retro stamped after now would hide the runs that land between the filing and that stamp from the next retro.
	if window.Until.After(now) {
		return retroengine.Window{}, fmt.Errorf("retro: --until %q is later than now: omit --until, or give a date no later than today", until)
	}
	return window, nil
}

// fileRetro files and releases the task of the retro over window, from the prime the context's cwd resolves to.
// It writes the outcome to out and returns the exit code.
func fileRetro(ctx context.Context, out io.Writer, window retroengine.Window) int {
	location, err := verb.Prime(ctx)
	if err != nil {
		return output.Err(out, err.Error())
	}
	worktree := location.WorktreePath()
	if _, err := os.Stat(filepath.Join(worktree, retroengine.ToolsDirRel)); err != nil {
		return output.Err(out, fmt.Sprintf("retro: this repository holds no %s, the retro's scripts: run lym retro on the hub of a repository that has them", retroengine.ToolsDirRel))
	}

	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return output.Err(out, err.Error())
	}
	names, err := reportDirNames(filepath.Join(worktree, retroengine.ReportDirRel))
	if err != nil {
		return output.Err(out, err.Error())
	}
	for _, task := range tasks {
		names = append(names, task.Slug)
	}
	last, hasLast := retroengine.LastRetro(names)

	landed, err := landedRuns(location, window.Start(last, hasLast))
	if err != nil {
		return output.Err(out, err.Error())
	}
	plan, err := retroengine.Select(landed, last, hasLast, window)
	if err != nil {
		return output.Err(out, err.Error())
	}
	task, err := plan.Task(fabriclayout.StencilsDir(location.HubPath))
	if err != nil {
		return output.Err(out, err.Error())
	}
	err = verb.File(location, task,
		"a retro ending now can be filed again a second later; a retro with --until needs another --until; a retro of named runs needs a different newest run, or --since and --until in place of names")
	if err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, map[string]any{
		"slug":             plan.Slug,
		"runs":             plan.Slugs(),
		"unknown_landings": plan.UnknownLandings,
		"from":             plan.From.UTC().Format(time.RFC3339),
		"until":            plan.Until.UTC().Format(time.RFC3339),
		"report_dir":       plan.ReportDir(),
	})
}

// reportDirNames returns the names of the entries under dir, none when dir does not exist.
func reportDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("retro: list the retro reports: %w", err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names, nil
}

// landedRuns returns the runs landed on the prime's parent branch from since on, each with its landing commit's time.
// A landing no finished run claims has an empty slug.
func landedRuns(location *lymcwd.Location, since time.Time) ([]retroengine.Run, error) {
	geometry, err := reportcli.PrimeGeometry(location)
	if err != nil {
		return nil, err
	}
	sources, err := reportengine.Open(geometry)
	if err != nil {
		return nil, err
	}
	report, err := reportengine.Compute(sources, reportengine.Options{Since: since, FreshDays: 1})
	if err != nil {
		return nil, err
	}
	runs := make([]retroengine.Run, len(report.Landings))
	for i, landing := range report.Landings {
		runs[i] = retroengine.Run{Slug: landing.Slug, Landed: landing.Committed}
	}
	return runs, nil
}
