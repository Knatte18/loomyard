// report.go implements `lym gate report`, the totals of this machine's tier run records per slug, gate key and host,
// with test counts, package costs, slowest tests and row gate fixer tallies.

package gatecli

import (
	"cmp"
	"context"
	"errors"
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
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testcost"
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
		Long: `Can be used to find where gate time goes, and which tests or packages are worth speeding up.
It reads this machine's tier run records, from the board's gate run directory inside a hub and the worktree's own outside every hub, and prints one row per slug, gate key and host; a record that names no host counts as this machine's.
A row holds the tier runs, carried and partly carried tiers, slot wait, wall time and launch time.
Runs with no verdict, cancelled calls and build steps count apart from those totals.
calls gives each gate call's test counts, oldest first.
tier_runs gives each tier run's host, start, wall_seconds and cpu_seconds, and in skipped_rerun_start when the tests the farm skips started on this machine.
A farm run's row adds transfer_seconds, the time spent sending the worktree, packages and data files, and sent_dependencies and sent_data, the packages and data files sent because the farm lacked them.
A recorded farm attempt with no verdict that sent something has a row marked no_verdict.
A run recorded after its call was cancelled has no row.
transfer_seconds leaves out the send of a budget re-run.
cpu_seconds sums the record's package_costs, so it leaves out builds, vet and packages that print no cost line.
slowest_tests gives per tier the slowest top-level tests of the newest whole-tree run that measured each package, one of scope all that reuses no earlier pass.
droppable_exemptions lists each gate.package_budget_exempt package that a whole-tree finalize call measured within gate.package_budget_sec with no //lym:watch test skipped.
package_costs gives each package's baseline per tier inside a hub, its stated rises, newest cost and newest memory peak.
Inside a hub, fixers tallies the gate fixers of each reported slug, and fixer_findings lists what that tally cannot read.
--since also drops the fixers spawned before its day.
The fixer tally fetches the commits only the records repository's origin holds.
It takes no slot and changes no branch or tag.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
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

// runReportVerb reads the tier run records of the location that holds the working directory from ctx,
// reports them to out and returns the exit code.
// A plain git worktree of a hub's repository reads the hub's records.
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
		if hubLocation, found := hubOfRepository(cwd); found {
			location, inHub = hubLocation, true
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
	fixers := fixerSection{tallies: []reportengine.SlugFixers{}, findings: []reportengine.Finding{}}
	if slugs := reportedSlugs(records, slug, since); inHub && len(slugs) > 0 {
		if fixers, err = readSlugFixers(location, slugs, since); err != nil {
			return output.Err(out, fmt.Sprintf("gate report: %v; way forward: re-run the same command", err))
		}
	}
	var baselines gateslot.PackageBaselines
	if inHub {
		path := gateslot.BaselinesPath(hubGateDirOf(location, inHub))
		baselines, err = gateslot.ReadBaselines(path)
		switch {
		// The next gate call or raise replaces a malformed record, so the report goes on without it.
		case errors.Is(err, state.ErrDecode):
			logger.Warn("gate report: the cost baseline record does not decode, so no baseline is shown", "path", path, "cause", err)
			baselines = gateslot.PackageBaselines{}
		case err != nil:
			return output.Err(out, fmt.Sprintf("gate report: read the cost baselines %s: %v; way forward: re-run the same command", path, err))
		}
	}
	return runReport(out, records, slug, since, caller, fixers, baselines)
}

// fixerSection is the row gate fixer tallies a report shows after its rows, with the records that did not read.
type fixerSection struct {
	tallies  []reportengine.SlugFixers
	findings []reportengine.Finding
}

// readSlugFixers tallies the row gate fixers the runs of slugs kept, from the records repository of location's hub.
// The tally covers the slugs' archive tags the records repository or its origin holds,
// and fetches the commits only origin holds.
// A fixer spawned before since is dropped.
func readSlugFixers(location *lymcwd.Location, slugs []string, since time.Time) (fixerSection, error) {
	root, err := fabricengine.RecordsRepoRoot(location)
	if err != nil {
		return fixerSection{}, fmt.Errorf("resolve the hub's records repository: %w", err)
	}
	tags, err := fabricengine.RecordsArchiveTags(root, slugs...)
	if err != nil {
		return fixerSection{}, fmt.Errorf("list the archive tags of %s: %w", root, err)
	}
	branches, err := gitrepo.New(root).BranchRefs()
	if err != nil {
		return fixerSection{}, fmt.Errorf("list the branches of %s: %w", root, err)
	}
	records := fabricengine.NewAnchoredRecords(root, location.AnchorRel)
	tallies, findings, err := reportengine.ComputeSlugFixers(records, tags, branches, slugs, since)
	if err != nil {
		return fixerSection{}, err
	}
	return fixerSection{tallies: tallies, findings: findings}, nil
}

// reportedSlugs returns the non-empty slugs of the records the report keeps, sorted and each once.
func reportedSlugs(records []gateslot.RunRecord, slug string, since time.Time) []string {
	seen := map[string]bool{}
	for _, record := range records {
		if record.Slug != "" && reportKeeps(record, slug, since) {
			seen[record.Slug] = true
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// reportKeeps reports whether a report filtered to slug and since keeps record.
// An empty slug and a zero since filter nothing.
func reportKeeps(record gateslot.RunRecord, slug string, since time.Time) bool {
	return (slug == "" || record.Slug == slug) && !record.Start.Before(since)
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
	// toolchainCrashes counts the no-verdict runs in which a Go toolchain program crashed on the row's host.
	toolchainCrashes int
	// partlyCarried counts the runs of what was left of a tier an earlier pass covered in part.
	partlyCarried int
	// farmFirstRuns counts the runs that farm-first placed on the farm for its free slots.
	farmFirstRuns int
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

// runReport prints to out an ok envelope holding one row per slug, gate key and host of records, sorted in that order,
// and returns the exit code.
// caller is this machine's name, the host of a record that names none.
// Of a row's totals, a run that ended with no verdict counts in no_verdict_runs alone.
// One in which a Go toolchain program crashed also counts in toolchain_crashes.
// A non-empty slug keeps that slug's records only, and a record started before since is dropped when since is set.
// A row carries the tier runs, the carried tiers and the partly carried tiers.
// A partly carried tier is a run that names earlier passes it reuses.
// It counts apart from the tier runs.
// farm_first_runs counts the tier runs that farm-first placed on the farm for its free slots.
// A row also carries the summed slot wait and wall time in seconds.
// It carries the build step's runs and seconds and the records of cancelled calls too, each counted apart;
// when a record holds a launch list, the row adds the launch time and its share of the packages' summed time.
// After the rows, calls lists the test counts of each gate call whose id a kept tier run record carries.
// It is sorted by the call's earliest record start and then by id.
// A tier run counts toward it where it counts toward a row's tier runs, carried or partly carried tiers.
// A rerun that counts so replaces its first attempt in the call, while the row counts both.
// A call also counts apart the tests and test binaries of its local runs of the tests a farm run skipped.
// tier_runs lists, in record order, the figures of each run a row counts among its tier runs or partly carried tiers.
// It also lists each recorded farm attempt with no verdict that sent something, marked no_verdict.
// A run recorded after its call was cancelled is not listed, and transfer_seconds leaves out the send of a budget re-run.
// slowest_tests lists per tier the slowest tests of the newest whole-tree run of each package, up to a fixed cap.
// A whole-tree run is one of scope form all that is no guard step and reuses no earlier pass.
// droppable_exemptions lists each package whose exemption a kept record noticed can go.
// It is sorted by package, with each one's newest such measurement.
// package_costs joins baselines with the newest cost and memory peak each package has in a kept record of a tier.
// A tier run counts toward it where it counts toward a row's figures.
// fixers and fixer_findings carry fixers' tallies and findings as they are.
func runReport(out io.Writer, records []gateslot.RunRecord, slug string, since time.Time, caller string, fixers fixerSection, baselines gateslot.PackageBaselines) int {
	var groups []*reportGroup
	calls := map[string]*callCounts{}
	droppable := map[string]droppableExemption{}
	latest := map[costKey]latestCost{}
	peaks := map[costKey]latestPeak{}
	newestTests := map[costKey]packageTestTimes{}
	tierRuns := []tierRunFigures{}
	rerun := map[callRun]bool{}
	for _, record := range records {
		if record.Rerun && !record.Abandoned && record.Outcome != gateslot.OutcomeNoVerdict && !record.Build {
			rerun[callRunOf(record)] = true
		}
	}
	for _, record := range records {
		if !reportKeeps(record, slug, since) {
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
			if record.ToolchainCrash {
				group.toolchainCrashes++
			}
			if record.TransferSec > 0 || len(record.SentDependencies) > 0 || len(record.SentData) > 0 {
				figures := tierRunFiguresOf(record, label, host)
				figures.NoVerdict = true
				tierRuns = append(tierRuns, figures)
			}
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
		if placement := record.Placement; placement != nil && placement.Machine == gateslot.MachineFarm.String() && placement.Choice != nil && placement.Choice.FarmFirst {
			group.farmFirstRuns++
		}
		group.waitSeconds += record.SlotWaitSeconds()
		group.wallSeconds += record.WallSec
		if !record.Carried {
			tierRuns = append(tierRuns, tierRunFiguresOf(record, label, host))
		}
		if record.ScopeForm == scopeAll && !record.GuardStep && len(record.ReusedFrom) == 0 {
			for _, pkg := range record.SlowestTests {
				key := costKey{pkg: pkg.Package, tier: record.Tier}
				if kept, seen := newestTests[key]; !seen || record.Start.After(kept.measured) {
					newestTests[key] = packageTestTimes{tests: pkg.Tests, host: host, measured: record.Start}
				}
			}
		}
		for _, cost := range record.PackageCosts {
			key := costKey{pkg: cost.Package, tier: record.Tier}
			if kept, seen := latest[key]; !seen || record.Start.After(kept.Measured) {
				latest[key] = latestCost{Cost: cost.Cost, Host: host, Measured: record.Start}
			}
		}
		if !record.PeaksPartial {
			for _, peak := range record.PackagePeaks {
				key := costKey{pkg: peak.Package, tier: record.Tier}
				if kept, seen := peaks[key]; !peak.Partial && (!seen || record.Start.After(kept.Measured)) {
					peaks[key] = latestPeak{PeakMB: peak.PeakMB, Host: host, Measured: record.Start}
				}
			}
		}
		for _, launch := range record.Launches {
			group.hasLaunches = true
			group.launchSeconds += launch.LaunchSeconds
			group.packageSeconds += launch.ElapsedSeconds
		}
		if record.CallID != "" {
			call, seen := calls[record.CallID]
			if !seen {
				call = &callCounts{slug: record.Slug, label: label, start: record.Start}
				calls[record.CallID] = call
			}
			if record.Start.Before(call.start) {
				call.start = record.Start
			}
			// A replaced first attempt still dates the call.
			if record.Rerun || !rerun[callRunOf(record)] {
				call.discovered += record.Discovered
				call.passed += record.Passed
				call.failed += record.Failed
				call.skipped += record.Skipped
				if record.Uncounted {
					call.uncountedRuns++
				}
				if moved := record.SkippedRerun; moved != nil {
					call.skippedRerunTests += moved.Tests
					call.skippedRerunBinaries += moved.Binaries
				}
			}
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
			"toolchain_crashes": group.toolchainCrashes, "farm_first_runs": group.farmFirstRuns,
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
	callIDs := slices.SortedFunc(maps.Keys(calls), func(a, b string) int {
		if order := calls[a].start.Compare(calls[b].start); order != 0 {
			return order
		}
		return strings.Compare(a, b)
	})
	callRows := make([]map[string]any, len(callIDs))
	for i, id := range callIDs {
		call := calls[id]
		callRows[i] = map[string]any{
			"call_id": id, "slug": call.slug, "gate_key": call.label, "start": call.start.Format(time.RFC3339),
			"discovered": call.discovered, "passed": call.passed, "failed": call.failed, "skipped": call.skipped,
			"uncounted_runs":      call.uncountedRuns,
			"skipped_rerun_tests": call.skippedRerunTests, "skipped_rerun_binaries": call.skippedRerunBinaries,
		}
	}
	exemptions := make([]map[string]any, 0, len(droppable))
	for _, pkg := range slices.Sorted(maps.Keys(droppable)) {
		kept := droppable[pkg]
		exemptions = append(exemptions, map[string]any{
			"package": pkg, "budget_sec": kept.notice.BudgetSec, "seconds": kept.notice.Seconds,
			"host": kept.notice.Host, "measured": kept.measured.Format(time.RFC3339),
		})
	}
	return output.Ok(out, map[string]any{
		"rows": rows, "calls": callRows, "tier_runs": tierRuns, "slowest_tests": slowestTestRows(newestTests),
		"droppable_exemptions": exemptions, "package_costs": packageCostRows(baselines, latest, peaks),
		"fixers": fixers.tallies, "fixer_findings": fixers.findings,
	})
}

// tierRunFigures is one row of a report's tier_runs: the figures of one tier run.
type tierRunFigures struct {
	Slug          string `json:"slug"`
	GateKey       string `json:"gate_key"`
	CallID        string `json:"call_id,omitempty"`
	Tier          int    `json:"tier"`
	ScopeForm     string `json:"scope_form"`
	GuardStep     bool   `json:"guard_step,omitempty"`
	PartlyCarried bool   `json:"partly_carried,omitempty"`
	// NoVerdict is set for a run that judged no code.
	NoVerdict   bool    `json:"no_verdict,omitempty"`
	Host        string  `json:"host"`
	Start       string  `json:"start"`
	WallSeconds float64 `json:"wall_seconds"`
	// CPUSeconds sums the user and system time of the package costs the record holds; it is nil when it holds none.
	CPUSeconds *float64 `json:"cpu_seconds,omitempty"`
	// SkippedRerunStart is when the first local run of the tests a farm skips started; it is empty for a run with none.
	SkippedRerunStart string `json:"skipped_rerun_start,omitempty"`
	// TransferSeconds is how long a farm run spent sending the worktree and the dependencies and data files the farm lacked.
	TransferSeconds float64 `json:"transfer_seconds,omitempty"`
	// SentDependencies names each dependency a farm run sent, as `<name>@<version>`.
	SentDependencies []string `json:"sent_dependencies,omitempty"`
	// SentData names each of the tier's data files a farm run sent, by its `~/` path.
	SentData []string `json:"sent_data,omitempty"`
}

// tierRunFiguresOf returns the figures of the tier run of record, which groups under label and ran on host.
func tierRunFiguresOf(record gateslot.RunRecord, label, host string) tierRunFigures {
	figures := tierRunFigures{
		Slug: record.Slug, GateKey: label, CallID: record.CallID, Tier: record.Tier, ScopeForm: record.ScopeForm,
		GuardStep: record.GuardStep, PartlyCarried: len(record.ReusedFrom) > 0, Host: host,
		Start: record.Start.Format(time.RFC3339), WallSeconds: record.WallSec,
		TransferSeconds: record.TransferSec, SentDependencies: record.SentDependencies, SentData: record.SentData,
	}
	if len(record.PackageCosts) > 0 {
		var cpu float64
		for _, cost := range record.PackageCosts {
			cpu += cost.CPUSeconds()
		}
		figures.CPUSeconds = &cpu
	}
	if moved := record.SkippedRerun; moved != nil && !moved.Start.IsZero() {
		figures.SkippedRerunStart = moved.Start.Format(time.RFC3339)
	}
	return figures
}

// slowestTestsReported caps the tests a report's slowest_tests lists per tier.
const slowestTestsReported = 20

// packageTestTimes is the slowest tests of one package in one tier that the newest whole-tree run measuring them kept.
// It holds that run's host and start too.
type packageTestTimes struct {
	tests    []gateslot.TestTime
	host     string
	measured time.Time
}

// slowTestRow is one row of a report's slowest_tests.
type slowTestRow struct {
	Tier     int     `json:"tier"`
	Package  string  `json:"package"`
	Test     string  `json:"test"`
	Seconds  float64 `json:"seconds"`
	Host     string  `json:"host"`
	Measured string  `json:"measured"`
}

// slowestTestRows returns the slowest tests of each tier newest holds, up to a fixed cap per tier.
// The rows come by tier, then slowest first, then by package and test among equals.
func slowestTestRows(newest map[costKey]packageTestTimes) []slowTestRow {
	rows := []slowTestRow{}
	for key, kept := range newest {
		for _, test := range kept.tests {
			rows = append(rows, slowTestRow{
				Tier: key.tier, Package: key.pkg, Test: test.Test, Seconds: test.Seconds, Host: kept.host, Measured: kept.measured.Format(time.RFC3339),
			})
		}
	}
	slices.SortFunc(rows, func(a, b slowTestRow) int {
		return cmp.Or(cmp.Compare(a.Tier, b.Tier), cmp.Compare(b.Seconds, a.Seconds), strings.Compare(a.Package, b.Package), strings.Compare(a.Test, b.Test))
	})
	listed := map[int]int{}
	return slices.DeleteFunc(rows, func(row slowTestRow) bool {
		listed[row.Tier]++
		return listed[row.Tier] > slowestTestsReported
	})
}

// costKey names one package's runs of one tier.
type costKey struct {
	pkg  string
	tier int
}

// latestCost is the newest cost a kept record measured of one package in one tier, with that run's host and start.
type latestCost struct {
	testcost.Cost
	Host     string    `json:"host"`
	Measured time.Time `json:"measured"`
}

// latestPeak is the newest memory peak a kept record holds of one package in one tier, with that run's host and start.
type latestPeak struct {
	PeakMB   int64     `json:"peak_mb"`
	Host     string    `json:"host"`
	Measured time.Time `json:"measured"`
}

// packageCostRow is one row of a report's package_costs.
// A row of a package and tier holds its baselines, newest cost and newest memory peak where they exist,
// and the package's stated rises.
// A package a stated rise holds with none of these in any tier gets one row with no tier.
type packageCostRow struct {
	Package  string                      `json:"package"`
	Tier     *int                        `json:"tier,omitempty"`
	Baseline *gateslot.TierBaseline      `json:"baseline,omitempty"`
	Skipping []gateslot.SkippingBaseline `json:"skipping,omitempty"`
	Raise    []gateslot.BaselineRaise    `json:"raise,omitempty"`
	Latest   *latestCost                 `json:"latest,omitempty"`
	Peak     *latestPeak                 `json:"latest_peak,omitempty"`
}

// packageCostRows joins baselines with latest and peaks into the report's rows, sorted by package and then tier.
func packageCostRows(baselines gateslot.PackageBaselines, latest map[costKey]latestCost, peaks map[costKey]latestPeak) []packageCostRow {
	keys := map[costKey]bool{}
	for pkg, entry := range baselines.Packages {
		for tier := range entry.Tiers {
			keys[costKey{pkg: pkg, tier: tier}] = true
		}
		for tier := range entry.Skipping {
			keys[costKey{pkg: pkg, tier: tier}] = true
		}
	}
	for key := range latest {
		keys[key] = true
	}
	for key := range peaks {
		keys[key] = true
	}
	rows := []packageCostRow{}
	for key := range keys {
		entry := baselines.Packages[key.pkg]
		row := packageCostRow{Package: key.pkg, Tier: &key.tier, Skipping: entry.Skipping[key.tier], Raise: entry.Raise}
		if baseline, found := entry.Tiers[key.tier]; found {
			row.Baseline = &baseline
		}
		if cost, found := latest[key]; found {
			row.Latest = &cost
		}
		if peak, found := peaks[key]; found {
			row.Peak = &peak
		}
		rows = append(rows, row)
	}
	for pkg, entry := range baselines.Packages {
		if len(entry.Raise) > 0 && !slices.ContainsFunc(rows, func(row packageCostRow) bool { return row.Package == pkg }) {
			rows = append(rows, packageCostRow{Package: pkg, Raise: entry.Raise})
		}
	}
	slices.SortFunc(rows, func(a, b packageCostRow) int {
		if order := strings.Compare(a.Package, b.Package); order != 0 || a.Tier == nil || b.Tier == nil {
			return order
		}
		return *a.Tier - *b.Tier
	})
	return rows
}

// callRun identifies one run of a tier within a gate call, which its first attempt and its rerun share.
// A call can run one tier twice over, such as whole and as a guard step, so the tier number alone does not identify it.
type callRun struct {
	callID    string
	tier      int
	guardStep bool
	scopeForm string
}

// callRunOf returns the run of record's call that record is an attempt of.
func callRunOf(record gateslot.RunRecord) callRun {
	return callRun{callID: record.CallID, tier: record.Tier, guardStep: record.GuardStep, scopeForm: record.ScopeForm}
}

// callCounts is the running test counts of one gate call's tier runs.
// A gate call runs under one slug and one gate key, which label holds as a row's gate key does.
// start is the earliest start among the call's tier run records, a replaced first attempt's included.
// skippedRerunTests and skippedRerunBinaries are what the call's local runs of the tests a farm run skipped started.
// The test counts include those tests.
type callCounts struct {
	slug, label                             string
	start                                   time.Time
	discovered, passed, failed, skipped     int
	uncountedRuns                           int
	skippedRerunTests, skippedRerunBinaries int
}

// droppableExemption is the newest measurement of an exempt package that ran within the default budget.
type droppableExemption struct {
	notice gateslot.BudgetNotice
	// measured is when the run that measured it started.
	measured time.Time
}
