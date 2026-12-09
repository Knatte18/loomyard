// cli.go builds the cobra command tree for the report module.
// The convergence verb validates its flags, resolves the prime's geometry once, and hands it to the report engine.
// The prime resolution every verb shares lives here too.

package reportcli

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/spf13/cobra"
)

const (
	formatJSON     = "json"
	formatMarkdown = "markdown"

	// sinceLayout is the date form --since takes.
	sinceLayout = "2006-01-02"

	// defaultSinceWeeks is how many weeks before now the report opens when --since is not given.
	defaultSinceWeeks = 12

	defaultFreshDays = 3
)

// Command returns the cobra command for the report module.
// The bare `report` group holds the verbs convergence, timing, cost, raddle, replies, landed, fixers and digest.
func Command() *cobra.Command {
	report := &cobra.Command{
		Use:   "report",
		Short: "reports over the hub's records and history",
		Long: `report holds the reports lym computes from the records it already
writes: convergence, which asks whether the orch's work converges, timing,
which asks where run time went, cost, which asks what landed runs cost in
dollars and hours, raddle, which asks what each filed Sketch's parts cost
against its proposal's prediction, and replies, which asks which roles often
need chasing for a reply, landed, which lists and extracts landed runs'
kept records, fixers, which asks how archived runs' gate fixers ended and
how long they took, and digest, which summarizes a span of the hub's event
record grouped by entry. Every verb runs from the hub's prime worktree only and
changes no branch or tag; every verb but replies reads the archive tags the
records repository or its origin holds, fetching the commits only origin holds.`,
		RunE: clihelp.GroupRunE,
	}
	report.AddCommand(convergenceCommand())
	report.AddCommand(timingCommand())
	report.AddCommand(costCommand())
	report.AddCommand(raddleCommand())
	report.AddCommand(repliesCommand())
	report.AddCommand(landedCommand())
	report.AddCommand(fixersCommand())
	report.AddCommand(digestCommand())
	return report
}

// resolvePrime resolves the cwd the context carries to the hub's prime worktree for the verb named verb.
// The refusals for a worktree that is not drivable and for a worktree that is not the prime name `lym report <verb>`.
// A cwd that is no worktree is refused by lymcwd.Resolve.
func resolvePrime(ctx context.Context, verb string) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return nil, err
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, err
	}
	if err := fabricengine.RequireDrivableWorktree(location); err != nil {
		return nil, fmt.Errorf("report: lym report %s runs from the hub's prime worktree only: %w", verb, err)
	}
	primeName, primeNameErr := fabricengine.PrimeName(location)
	if err := refuseNonPrime(verb, location.WorktreeName, primeName, primeNameErr); err != nil {
		return nil, err
	}
	return location, nil
}

// convergenceCommand returns the `report convergence` verb.
func convergenceCommand() *cobra.Command {
	var since, format string
	var freshDays int
	cmd := &cobra.Command{
		Use:         "convergence",
		Short:       "report what woke the orch, what stopped runs and how landings fared, per run and per week",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `convergence reads the hub's finished runs and the parent branch's landings and
reports, per run and per ISO week, the answers to four board questions:
do orch wakes per run fall, do the same stop and failure classes recur, does the
share of fixes that repair freshly landed code fall, and do review rounds per
segment fall. A record a run lacks is reported absent, never as zero.
It also reports, per stop class, how many stops handed back to the orch it
settled, how many of those took longer than the chase threshold, which is the
prime worktree's beam.halt_chase_min, and the median settle time (the
"orch_settles" list).

  --since <date>      UTC date (YYYY-MM-DD) before which a run is left out
                      (default: twelve weeks ago)
  --fresh-days <n>    days a fix may trail the landing it repairs and still
                      count as repairing fresh code; at least 1 (default 3)
  --format <form>     json (default) or markdown

It runs from the hub's prime worktree only and reads git history, with the
archive tags the records repository or its origin holds, fetching the commits
only origin holds.

Example:
  lym report convergence --format markdown`,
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

			now := time.Now().UTC()
			options, err := parseOptions(since, freshDays, format, now)
			if err != nil {
				return fail(err)
			}

			location, err := resolvePrime(ctx, "convergence")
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
			beam, err := dobbyengine.LoadConfig(fabricengine.ConfigDirs(location))
			if err != nil {
				return fail(fmt.Errorf("report: read beam.halt_chase_min from the prime worktree: %w", err))
			}
			options.HaltChaseMin = beam.HaltChaseMin
			report, err := reportengine.Compute(sources, options)
			if err != nil {
				return fail(err)
			}

			if format == formatMarkdown {
				fmt.Fprint(out, reportengine.RenderMarkdown(report))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"selection":    report.Selection,
				"runs":         report.Runs,
				"partial":      report.Partial,
				"landings":     report.Landings,
				"weeks":        report.Weeks,
				"orch_settles": report.OrchSettles,
				"absent":       report.Absent,
				"findings":     report.Findings,
			}))
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "", "UTC date (YYYY-MM-DD) before which a run is left out (default: twelve weeks ago)")
	cmd.Flags().IntVar(&freshDays, "fresh-days", defaultFreshDays, "days a fix may trail the landing it repairs and still count as repairing fresh code; at least 1")
	cmd.Flags().StringVar(&format, "format", formatJSON, "output form: json or markdown")
	return cmd
}

// parseOptions validates the flags before anything is read.
// Each refusal names the flag, the value given and the form accepted.
func parseOptions(since string, freshDays int, format string, now time.Time) (reportengine.Options, error) {
	options := reportengine.Options{FreshDays: freshDays}
	if since == "" {
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		options.Since = today.AddDate(0, 0, -7*defaultSinceWeeks)
	} else {
		parsed, err := time.ParseInLocation(sinceLayout, since, time.UTC)
		if err != nil {
			return reportengine.Options{}, fmt.Errorf("report: --since %q is not a date: expected YYYY-MM-DD in UTC", since)
		}
		options.Since = parsed
	}
	if freshDays < 1 {
		return reportengine.Options{}, fmt.Errorf("report: --fresh-days %d is too small: expected an integer of at least 1", freshDays)
	}
	if format != formatJSON && format != formatMarkdown {
		return reportengine.Options{}, fmt.Errorf("report: --format %q is not a report form: expected %s or %s", format, formatJSON, formatMarkdown)
	}
	return options, nil
}

// PrimeGeometry resolves the checkouts and branches a report reads from the prime worktree's location.
func PrimeGeometry(location *lymcwd.Location) (reportengine.Geometry, error) {
	codeRepo := location.WorktreePath()
	parentBranch, err := gitrepo.New(codeRepo).CurrentBranch()
	if err != nil {
		return reportengine.Geometry{}, fmt.Errorf("report: read the prime's branch: %w", err)
	}
	recordsRepo, err := fabricengine.RecordsRepoRoot(location)
	if err != nil {
		return reportengine.Geometry{}, err
	}
	boltRepo := fabriclayout.BoltDir(location.HubPath)
	boardBranch, err := gitrepo.New(boltRepo).CurrentBranch()
	if err != nil {
		return reportengine.Geometry{}, fmt.Errorf("report: read the board's branch: %w", err)
	}
	return reportengine.Geometry{
		CodeRepo:      codeRepo,
		RecordsRepo:   recordsRepo,
		BoardRepo:     boltRepo,
		ParentBranch:  parentBranch,
		RecordsBranch: fabriclayout.RecordsBranchName(parentBranch),
		BoardBranch:   boardBranch,
	}, nil
}
