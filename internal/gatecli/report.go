// report.go implements `lym gate report`, the read-only totals of this machine's tier run records.
// It totals them per slug, gate key and the machine the tiers ran on.

package gatecli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
)

// sinceLayout is the date form `lym gate report --since` takes.
const sinceLayout = "2006-01-02"

// reportCmd builds `lym gate report`.
func reportCmd() *cobra.Command {
	var slug, since string
	cmd := &cobra.Command{
		Use:         "report",
		Short:       "total this machine's tier runs per slug, gate key and host",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `report reads this machine's tier run records, from the board's gate run directory inside a hub and the worktree's own outside every hub, and prints one row per slug, gate key and host, the machine the tiers ran on; a record that names no host counts as this machine's.
A run that ended with no verdict counts apart, in no_verdict_runs, and adds nothing to the other totals.
A row holds the tier runs, the carried tiers, the partly carried tiers, the summed slot wait, the summed wall time, and the launch time with its share of the package time.
A partly carried tier ran only what no earlier pass covered; it counts in partly_carried and not in tier_runs.
The build step's records count apart, in build_runs and build_seconds, and add nothing to tier_runs or wall_seconds.
A record written after its call was cancelled counts apart, in abandoned_runs, abandoned_wait_seconds and abandoned_wall_seconds, and adds nothing to the other totals, the build step's included.
A record from before --gate has no key and groups under its tier list and scope form, such as "tiers 0,1 all".
After the rows, droppable_exemptions lists each package whose gate.package_budget_exempt entry can go: a finalize call over the whole tree measured it within gate.package_budget_sec, and the list gives the newest such time.
--slug keeps one slug's records, and --since YYYY-MM-DD drops the records started before that day.
It takes no slot and changes nothing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			var sinceTime time.Time
			if since != "" {
				parsed, err := time.Parse(sinceLayout, since)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(cmd.OutOrStdout(), fmt.Sprintf("gate report: --since %q is not a date; way forward: pass it as YYYY-MM-DD, such as 2026-10-24, then re-run the same command", since)))
					return nil
				}
				sinceTime = parsed
			}
			clihelp.SetExit(cmd.Context(), runReportVerb(cmd.Context(), cmd.OutOrStdout(), slug, sinceTime))
			return nil
		},
	}
	cmd.Flags().StringVar(&slug, "slug", "", "keep only the records of this task slug")
	cmd.Flags().StringVar(&since, "since", "", "drop the records started before this date, as YYYY-MM-DD")
	return cmd
}

// runReportVerb reads the tier run records of the location that holds the working directory from ctx and reports them.
func runReportVerb(ctx context.Context, out io.Writer, slug string, since time.Time) int {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate report: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate report: %v; way forward: re-run the same command", err))
	}
	if !inHub {
		if location, err = lymcwd.ResolveWorktree(cwd); err != nil {
			return output.Err(out, fmt.Sprintf("gate report: resolve the worktree of %s: %v; way forward: run the same command from a git worktree", cwd, err))
		}
	}
	records, err := gateslot.ReadRunRecords(runLogDirOf(location, inHub))
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate report: %v; way forward: re-run the same command", err))
	}
	caller, err := machinename.Name()
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate report: read this machine's name: %v; way forward: fix what it names, then re-run the same command", err))
	}
	return runReport(out, records, slug, since, caller)
}

// runLogDirOf returns the directory that holds the tier run records of location.
// Inside a hub it is the gate directory of the Bolt checkout; outside every hub it is the worktree's own.
func runLogDirOf(location *lymcwd.Location, inHub bool) string {
	if inHub {
		return gateslot.RunLogDir(gateslot.Dir(fabriclayout.BoltDir(location.HubPath)))
	}
	return gateslot.RunLogDir(gateslot.WaitDir(location.WorktreePath()))
}

// reportGroup is the running totals of the records of one slug, gate key and host.
type reportGroup struct {
	slug, label, host string
	runs              int
	carried           int
	// noVerdictRuns counts the runs that judged no code, which no other total holds.
	noVerdictRuns int
	// partlyCarried counts the runs of what was left of a tier an earlier pass covered in part.
	partlyCarried int
	waitSeconds   float64
	wallSeconds   float64
	// buildRuns and buildSeconds total the build step's records apart from the tier runs.
	buildRuns    int
	buildSeconds float64
	// abandonedRuns, abandonedWaitSeconds and abandonedWallSeconds total the records written after a call was cancelled.
	abandonedRuns        int
	abandonedWaitSeconds float64
	abandonedWallSeconds float64
	// launchSeconds and packageSeconds sum the launch gaps and elapsed times; hasLaunches is set once a record holds a list.
	launchSeconds  float64
	packageSeconds float64
	hasLaunches    bool
}

// recordLabel returns the key a record groups under: its gate key, else its tier list and scope form.
func recordLabel(record gateslot.RunRecord) string {
	if record.GateKey != "" {
		return record.GateKey
	}
	tiers := make([]string, len(record.TierList))
	for i, tier := range record.TierList {
		tiers[i] = strconv.Itoa(tier)
	}
	return fmt.Sprintf("tiers %s %s", strings.Join(tiers, ","), record.ScopeForm)
}

// runReport prints an ok envelope holding one row per slug, gate key and host of records, sorted in that order.
// caller is this machine's name, the host of a record that names none.
// A run that ended with no verdict counts in the row's no_verdict_runs alone.
// A non-empty slug keeps that slug's records only, and a record started before since is dropped when since is set.
// A row carries the tier runs, the carried tiers and the partly carried tiers.
// A partly carried tier is a run that names earlier passes it reuses.
// It counts apart from the tier runs.
// A row also carries the summed slot wait and wall time in seconds.
// It carries the build step's runs and seconds and the records of cancelled calls too, each counted apart;
// when a record holds a launch list, the row adds the launch time and its share of the packages' summed time.
// After the rows, droppable_exemptions lists each package whose exemption a kept record noticed can go.
// It is sorted by package, with each one's newest such measurement.
func runReport(out io.Writer, records []gateslot.RunRecord, slug string, since time.Time, caller string) int {
	var groups []*reportGroup
	droppable := map[string]droppableExemption{}
	for _, record := range records {
		if (slug != "" && record.Slug != slug) || record.Start.Before(since) {
			continue
		}
		for _, notice := range record.BudgetNotices {
			if kept, seen := droppable[notice.Package]; notice.Kind == gateslot.BudgetNoticeDroppable && (!seen || record.Start.After(kept.measured)) {
				droppable[notice.Package] = droppableExemption{notice: notice, measured: record.Start}
			}
		}
		label, host := recordLabel(record), record.HostOr(caller)
		index := slices.IndexFunc(groups, func(group *reportGroup) bool {
			return group.slug == record.Slug && group.label == label && group.host == host
		})
		if index < 0 {
			groups = append(groups, &reportGroup{slug: record.Slug, label: label, host: host})
			index = len(groups) - 1
		}
		group := groups[index]
		if record.Abandoned {
			group.abandonedRuns++
			group.abandonedWaitSeconds += record.SlotWaitSeconds()
			group.abandonedWallSeconds += record.WallSec
			continue
		}
		if record.Outcome == gateslot.OutcomeNoVerdict {
			group.noVerdictRuns++
			continue
		}
		if record.Build {
			group.buildRuns++
			group.buildSeconds += record.WallSec
			continue
		}
		switch {
		case record.Carried:
			group.carried++
		case len(record.ReusedFrom) > 0:
			group.partlyCarried++
		default:
			group.runs++
		}
		group.waitSeconds += record.SlotWaitSeconds()
		group.wallSeconds += record.WallSec
		for _, launch := range record.Launches {
			group.hasLaunches = true
			group.launchSeconds += launch.LaunchSeconds
			group.packageSeconds += launch.ElapsedSeconds
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].slug != groups[j].slug {
			return groups[i].slug < groups[j].slug
		}
		if groups[i].label != groups[j].label {
			return groups[i].label < groups[j].label
		}
		return groups[i].host < groups[j].host
	})

	rows := make([]map[string]any, len(groups))
	for i, group := range groups {
		row := map[string]any{
			"slug": group.slug, "gate_key": group.label, "host": group.host,
			"tier_runs": group.runs, "carried": group.carried, "partly_carried": group.partlyCarried, "no_verdict_runs": group.noVerdictRuns,
			"wait_seconds": group.waitSeconds, "wall_seconds": group.wallSeconds,
			"build_runs": group.buildRuns, "build_seconds": group.buildSeconds,
			"abandoned_runs": group.abandonedRuns, "abandoned_wait_seconds": group.abandonedWaitSeconds, "abandoned_wall_seconds": group.abandonedWallSeconds,
		}
		if group.hasLaunches {
			row["launch_seconds"] = group.launchSeconds
			if group.packageSeconds > 0 {
				row["launch_share"] = group.launchSeconds / group.packageSeconds
			}
		}
		rows[i] = row
	}
	exemptions := make([]map[string]any, 0, len(droppable))
	for _, pkg := range slices.Sorted(maps.Keys(droppable)) {
		kept := droppable[pkg]
		exemptions = append(exemptions, map[string]any{
			"package": pkg, "budget_sec": kept.notice.BudgetSec, "seconds": kept.notice.Seconds,
			"host": kept.notice.Host, "measured": kept.measured.Format(time.RFC3339),
		})
	}
	return output.Ok(out, map[string]any{"rows": rows, "droppable_exemptions": exemptions})
}

// droppableExemption is the newest measurement of an exempt package that ran within the default budget.
type droppableExemption struct {
	notice gateslot.BudgetNotice
	// measured is when the run that measured it started.
	measured time.Time
}
