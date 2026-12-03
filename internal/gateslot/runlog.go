// runlog.go writes the diagnostic record and log of each tier run under the gate directory.
// It also renders and finds the timeout, runner crash, memory pressure, budget and tier summary lines of a log.
// It renders the line of one package's budget finding too.

package gateslot

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	runLogDirName = "runs"

	// runRecordMaxAge is how long a run record is kept; reports over the run log read the records alone.
	runRecordMaxAge = 14 * 24 * time.Hour
	// runOutputMaxAge is how long a run's full output is kept, which is read only to diagnose a recent run.
	runOutputMaxAge = 3 * 24 * time.Hour
	// runOutputMaxBytes caps the total size of the kept outputs, since a busy day's outputs add up to GBs.
	runOutputMaxBytes = 4 << 30

	tierTimeoutPrefix = "lym gate test: tier timeout: "
	tierTimeoutMid    = " exceeded timeout_min "

	buildTimeoutPrefix = "lym gate test: build timeout: "
	buildTierName      = "build"

	runnerCrashPrefix = "lym gate test: runner crash: "

	memoryPressurePrefix = "lym gate test: memory pressure stop: "

	configRefusalPrefix = "lym gate test: config refusal: "
)

// ConfigRefusalLine renders the line a gate call closes with when it ran no test because its gate config did not load.
// cause is the load's error, written on the line with every run of whitespace as one space.
// A site reads the line as a call that judged no code, since a call that cannot read its config runs no test.
func ConfigRefusalLine(cause string) string {
	return configRefusalPrefix + strings.Join(strings.Fields(cause), " ")
}

// FindConfigRefusal returns the cause the first config refusal line in log names, and false when log holds none.
func FindConfigRefusal(log string) (cause string, ok bool) {
	for _, line := range strings.Split(log, "\n") {
		if cause, found := strings.CutPrefix(strings.TrimRight(line, "\r"), configRefusalPrefix); found {
			return cause, true
		}
	}
	return "", false
}

// The tier patterns take whatever stands between the tier and `discovered`.
// A field added to the line goes there, so a log and a reader built from different versions still agree.
var (
	tierSummaryPattern  = regexp.MustCompile(`^gate test: tier(\d+) .* discovered \d+ passed \d+ failed \d+ skipped \d+ wall \S+s exit (-?\d+) log .*$`)
	buildSummaryPattern = regexp.MustCompile(`^gate test: build before tier(\d+) wall \S+s exit (-?\d+) log .*$`)
	// tierDiscoveredPattern captures the number of tests a tier summary line reports as discovered.
	tierDiscoveredPattern = regexp.MustCompile(`^gate test: tier\d+ .* discovered (\d+) passed \d+ failed \d+ skipped \d+ wall \S+s exit -?\d+ log .*$`)
)

// OutcomeNoVerdict is the Outcome of a run on another machine that judged no code.
const OutcomeNoVerdict = "no-verdict"

// RunRecord is the diagnostic record of one tier run.
// It is a domain log: no run reads it to proceed.
type RunRecord struct {
	Worktree string `json:"worktree"`
	// Slug is the task slug of the worktree, empty when it has none.
	Slug     string `json:"slug"`
	TierList []int  `json:"tier_list"`
	// GateKey is the gate key a --gate call ran, empty for a run with manual flags.
	GateKey   string    `json:"gate_key,omitempty"`
	Tier      int       `json:"tier"`
	Command   string    `json:"command"`
	RunDir    string    `json:"run_dir"`
	ScopeForm string    `json:"scope_form"`
	Slots     int       `json:"slots"`
	WaitStart time.Time `json:"wait_start"`
	// SlotsHeld ends the wait that began at WaitStart: the run held its slots, or was found to need none.
	// It is zero on a record that marks no such moment, whose wait then ends at Start.
	SlotsHeld time.Time `json:"slots_held,omitzero"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	WallSec   float64   `json:"wall_seconds"`
	ExitCode  int       `json:"exit_code"`
	TimedOut  bool      `json:"timed_out"`
	// Outcome is "passed", "failed" or OutcomeNoVerdict.
	// A farm attempt that ended with no result, or ran short of free space, has no verdict.
	Outcome   string `json:"outcome"`
	GuardStep bool   `json:"guard_step"`
	// Host is the machine name the tier ran on, empty for a record that names none.
	Host string `json:"host,omitempty"`
	// TransferSec is the seconds a farm attempt spent sending the tree.
	TransferSec float64 `json:"transfer_seconds,omitempty"`
	// SentDependencies lists, as `<name>@<version>`, the dependencies a farm attempt sent since the farm's cache lacked them.
	SentDependencies []string `json:"sent_dependencies,omitempty"`
	// Carried marks a tier the green record held green over an unchanged tree: one that took no slot and ran no command.
	Carried bool `json:"carried,omitempty"`
	// ReusedFrom names, by log path, the earlier passes a tier carried whole or in part reuses;
	// "" stands for a pass that named no log.
	// It is empty on a record that reuses nothing, and on a record written before the field existed.
	ReusedFrom []string `json:"reused_from,omitempty"`
	// Build is set on the record of the build step.
	// Its Tier is the first opted-in tier the build ran before, and its ScopeForm is build.
	Build bool `json:"build,omitempty"`
	// BlockedBy is the log path of the failed build that kept this tier from running, or empty when no build did.
	BlockedBy  string `json:"blocked_by,omitempty"`
	Discovered int    `json:"discovered"`
	Passed     int    `json:"passed"`
	Failed     int    `json:"failed"`
	Skipped    int    `json:"skipped"`
	// Launches lists, per package whose test binary ran, how long the binary took to launch.
	// It is empty for a tier that reads no packages and for a run that launched none,
	// and it is absent from a record written before the field existed.
	Launches []PackageLaunch `json:"launches,omitempty"`
	// Failures lists the failed tests of the tier run in the order they failed, empty for a run that failed no test.
	// A go-json tier's list holds leaf tests only, so a test whose subtest failed is left out.
	// A VSTest tier's tests carry no package.
	Failures []TestFailure `json:"failures,omitempty"`
	// CallID identifies the gate call that wrote the record.
	// Every record of one call carries the same id; a record written before the field has none.
	CallID string `json:"call_id,omitempty"`
	// Abandoned is set on a record written after its call was cancelled.
	// Cancellation comes from a terminating signal or a passed lease, and reports count such a record apart.
	Abandoned bool `json:"abandoned,omitempty"`
	// RunnerCrash names the signal, such as SIGABRT, that ended a tier run with no failing test.
	// Such a run judged no code; the field is empty for any other run.
	RunnerCrash string `json:"runner_crash,omitempty"`
	// MemoryPressure is set on the record of a tier run, the first or the rerun, that judged no code.
	// The memory guard's only stops of such a run were for a memory limit other load filled.
	MemoryPressure bool `json:"memory_pressure,omitempty"`
	// GuardKills lists, in kill order, each test binary the memory guard killed in the run;
	// it is empty for a run in which the guard killed none.
	// A record written before the field existed lacks it whatever the guard did.
	GuardKills []GuardKill `json:"guard_kills,omitempty"`
	// Rerun is set on the record of a tier's one rerun.
	// The rerun follows a first run that judged no code:
	// a runner crash, a resource shortage or a stop for a memory limit other load filled.
	// The first run has its own record.
	Rerun bool `json:"rerun,omitempty"`
	// BudgetFindings lists the Go test packages the run fails for running over their time budget, sorted by package.
	BudgetFindings []BudgetFinding `json:"budget_findings,omitempty"`
	// BudgetNotices lists the packages whose time the run reports without failing on it, sorted by package.
	BudgetNotices []BudgetNotice `json:"budget_notices,omitempty"`
	// BudgetRerun lists the launches of the run's budget re-run of the touched packages over their budget.
	// The re-run writes no record of its own, and its launches are never in Launches.
	BudgetRerun []PackageLaunch `json:"budget_rerun,omitempty"`
}

// BudgetFinding is one Go test package that ran over its time budget in a tier run and in that run's budget re-run.
// A re-run that judged no time leaves the first run's time standing.
type BudgetFinding struct {
	Package string `json:"package"`
	// BudgetSec is the budget the package was judged against.
	BudgetSec int `json:"budget_sec"`
	// Exempt says the budget is the package's own gate.package_budget_exempt entry rather than the default.
	Exempt bool `json:"exempt,omitempty"`
	// FirstSeconds is the package's time in the tier run, and FirstHost the machine it ran on.
	FirstSeconds float64 `json:"first_seconds"`
	FirstHost    string  `json:"first_host"`
	// RerunSeconds is the package's time in the re-run, and RerunHost the machine it ran on; unset when RerunVoid is set.
	RerunSeconds float64 `json:"rerun_seconds,omitempty"`
	RerunHost    string  `json:"rerun_host,omitempty"`
	// RerunVoid says why the re-run judged no time of the package, such as a kill or a failed test; empty when it did.
	RerunVoid string `json:"rerun_void,omitempty"`
	// SlowestTests are the slowest top-level tests of the measurement whose time counted, slowest first.
	SlowestTests []TestTime `json:"slowest_tests,omitempty"`
}

// TestTime is one top-level test's elapsed time in a tier run.
type TestTime struct {
	Test    string  `json:"test"`
	Seconds float64 `json:"seconds"`
}

// The kinds of a BudgetNotice.
const (
	// BudgetNoticeUntouched is a package over its budget that the change under test touches no file of, so it passes.
	BudgetNoticeUntouched = "untouched"
	// BudgetNoticeRerunUnder is a touched package over its budget whose re-run came in within it, so it passes.
	BudgetNoticeRerunUnder = "rerun-under"
	// BudgetNoticeDroppable is an exempt package a whole Finalize call measured within the default budget,
	// so its exemption can go.
	BudgetNoticeDroppable = "droppable"
)

// BudgetNotice is one Go test package whose time a tier run reports without failing on it.
type BudgetNotice struct {
	Package string `json:"package"`
	// Kind is BudgetNoticeUntouched, BudgetNoticeRerunUnder or BudgetNoticeDroppable.
	Kind string `json:"kind"`
	// Seconds is the package's time in the tier run, and Host the machine it ran on.
	Seconds float64 `json:"seconds"`
	Host    string  `json:"host"`
	// RerunSeconds and RerunHost are its time in the budget re-run and that machine, set for BudgetNoticeRerunUnder alone.
	RerunSeconds float64 `json:"rerun_seconds,omitempty"`
	RerunHost    string  `json:"rerun_host,omitempty"`
	// BudgetSec is the budget the package was judged against, its exemption's for BudgetNoticeDroppable.
	BudgetSec int `json:"budget_sec"`
	// Exempt says BudgetSec is the package's own gate.package_budget_exempt entry.
	Exempt bool `json:"exempt,omitempty"`
}

// SlotWaitSeconds returns how long the run waited for its gate slots.
// Work done inside the held slots before the command starts is no part of it.
// A record with no wait start waited for none and returns 0.
func (r RunRecord) SlotWaitSeconds() float64 {
	if r.WaitStart.IsZero() {
		return 0
	}
	held := r.SlotsHeld
	if held.IsZero() {
		held = r.Start
	}
	return held.Sub(r.WaitStart).Seconds()
}

// HostOr returns the machine the run ran on, or caller for a record that names none.
func (r RunRecord) HostOr(caller string) string {
	if r.Host == "" {
		return caller
	}
	return r.Host
}

// GuardKill is one test binary the memory guard killed in a tier run, together with every process it started.
type GuardKill struct {
	// Binary is the killed test binary's file name, such as `gaterun.test`.
	Binary string `json:"binary"`
	PID    int    `json:"pid"`
	// Dir is the binary's working directory, its package's own under go test, and is empty when it could not be read.
	Dir string `json:"dir,omitempty"`
	// Filter is the binary's -test.run value, empty when it was given none.
	Filter string `json:"filter,omitempty"`
	// HeldMB is the resident memory, in MB, that the binary and the processes it started held together when killed.
	HeldMB int64 `json:"held_mb"`
	// SlicePressure is set when other load filled the memory limit that drove the kill, so the kill judged no code.
	SlicePressure bool `json:"slice_pressure,omitempty"`
}

// TestFailure is one failed test of a tier run.
// FirstLine is the first line the test printed other than go test's own `=== ` and `--- ` status lines, trimmed.
// It is where an error, a fatal or a panic states its cause, and it is empty when the test printed nothing else.
type TestFailure struct {
	Package   string `json:"package"`
	Test      string `json:"test"`
	FirstLine string `json:"first_line,omitempty"`
}

// PackageLaunch is one package's launch timing in a go-json tier run.
// LaunchSeconds is the gap from the package's `start` event to its next event.
// The `start` event marks the test binary about to be executed, as `go doc cmd/test2json` defines it.
// The gap covers the binary's exec, any host-scanner hold on it, its init and its `TestMain` setup.
// ElapsedSeconds is the package's own elapsed time from its closing event.
type PackageLaunch struct {
	Package        string  `json:"package"`
	LaunchSeconds  float64 `json:"launch_seconds"`
	ElapsedSeconds float64 `json:"elapsed_seconds"`
}

// RunLogDir returns the directory under gateDir that keeps the run records and logs.
func RunLogDir(gateDir string) string {
	return filepath.Join(gateDir, runLogDirName)
}

// WriteRunRecord writes record in dir and returns the path of the record file.
// The file is named `<stamp>-tier<N>-<pid>.json`, or `<stamp>-build-<pid>.json` for a build record.
// The run's full output goes beside it as the same stem with `.log`.
// Both files are written atomically, the log first, so a record has its log when written.
// It first applies the run log's retention at now, as SweepRunLog does with apply set,
// so a log may go before its record.
// A failed removal is logged and never returned.
func WriteRunRecord(dir string, record RunRecord, output []byte, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create gate run log directory: %w", err)
	}
	pruneRunLog(dir, now)

	name := fmt.Sprintf("tier%d", record.Tier)
	if record.Build {
		name = buildTierName
	}
	stem := fmt.Sprintf("%s-%s-%d", now.UTC().Format("20060102T150405Z"), name, os.Getpid())
	if err := fsx.AtomicWriteBytes(filepath.Join(dir, stem+".log"), output); err != nil {
		return "", fmt.Errorf("write gate run log: %w", err)
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return "", fmt.Errorf("encode gate run record: %w", err)
	}
	path := filepath.Join(dir, stem+".json")
	if err := fsx.AtomicWriteBytes(path, data); err != nil {
		return "", fmt.Errorf("write gate run record: %w", err)
	}
	return path, nil
}

// ReadRunRecords reads every `.json` record in dir in file-name order, which is start order.
// A file that does not decode is logged and skipped.
// A directory that does not exist, as on a machine that has run no gate, reads as no records.
func ReadRunRecords(dir string) ([]RunRecord, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list gate run records: %w", err)
	}
	var records []RunRecord
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			logger.Warn("read gate run record", "file", entry.Name(), "error", err.Error())
			continue
		}
		var record RunRecord
		if err := json.Unmarshal(data, &record); err != nil {
			logger.Warn("decode gate run record", "file", entry.Name(), "error", err.Error())
			continue
		}
		records = append(records, record)
	}
	return records, nil
}

func pruneRunLog(dir string, now time.Time) {
	if _, err := SweepRunLog(dir, now, true); err != nil {
		logger.Warn("prune gate run log", "dir", dir, "error", err.Error())
	}
}

// runLogBounds holds the limits that decide which files of a run log a sweep removes.
type runLogBounds struct {
	recordMaxAge   time.Duration
	outputMaxAge   time.Duration
	outputMaxBytes int64
}

// SweepRunLog returns, sorted, the run records and logs in dir that fall outside the run log's retention at now.
// A dry run lists what an apply would remove;
// with apply true it removes them and returns the paths that are gone.
// A `.json` record goes once it is two weeks old.
// A `.log` output goes once it is three days old, or once the newer outputs' sizes add up past a cap of 4 GiB.
// No other file is touched, and an absent dir holds nothing to remove.
// A failed removal is returned once every other path has been tried.
func SweepRunLog(dir string, now time.Time, apply bool) ([]string, error) {
	return sweepRunLog(dir, runLogBounds{recordMaxAge: runRecordMaxAge, outputMaxAge: runOutputMaxAge, outputMaxBytes: runOutputMaxBytes}, now, apply)
}

func sweepRunLog(dir string, bounds runLogBounds, now time.Time, apply bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list gate run log: %w", err)
	}
	type output struct {
		path    string
		modTime time.Time
		size    int64
	}
	var doomed []string
	var outputs []output
	for _, entry := range entries {
		ext := filepath.Ext(entry.Name())
		if entry.IsDir() || (ext != ".json" && ext != ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		switch {
		case ext == ".json":
			if info.ModTime().Before(now.Add(-bounds.recordMaxAge)) {
				doomed = append(doomed, path)
			}
		case info.ModTime().Before(now.Add(-bounds.outputMaxAge)):
			doomed = append(doomed, path)
		default:
			outputs = append(outputs, output{path: path, modTime: info.ModTime(), size: info.Size()})
		}
	}
	slices.SortFunc(outputs, func(a, b output) int {
		if order := b.modTime.Compare(a.modTime); order != 0 {
			return order
		}
		return strings.Compare(b.path, a.path)
	})
	var kept int64
	for _, o := range outputs {
		kept += o.size
		if kept > bounds.outputMaxBytes {
			doomed = append(doomed, o.path)
		}
	}
	slices.Sort(doomed)
	if !apply {
		return doomed, nil
	}
	var removed []string
	var failures []error
	for _, path := range doomed {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
			continue
		}
		removed = append(removed, path)
	}
	return removed, errors.Join(failures...)
}

// TierTimeoutLine renders the line the gate prints to stderr and into the log when tier outlives timeout.
// It names the tier, the timeout and the way forward.
func TierTimeoutLine(tier string, timeout time.Duration) string {
	return fmt.Sprintf("%s%s%s%s; find the hang in this log; when the tier is slow but healthy, rewrite the tier whole from the prime with \"lym config gate --set 'tiers.%s={...}'\", carrying every key of the tier and the raised %s, since a dotted key under the tier writes an entry the loader refuses; a session that is not the prime reports status: FAILED and the orch runs it",
		tierTimeoutPrefix, tier, tierTimeoutMid, timeout, tier, keyName("tiers."+tier+".timeout_min"))
}

// BuildTimeoutLine renders the line the gate prints to stderr and into the log when the build step outlives timeout.
// It names the timeout and the way forward.
func BuildTimeoutLine(timeout time.Duration) string {
	return fmt.Sprintf("%s%s%s%s; find the hang in this log; when the build is slow but healthy, rewrite the build whole from the prime with \"lym config gate --set 'build={...}'\", carrying every key of the build and the raised %s, since a dotted key under the build writes an entry the loader refuses; a session that is not the prime reports status: FAILED and the orch runs it",
		buildTimeoutPrefix, buildTierName, tierTimeoutMid, timeout, keyName("build.timeout_min"))
}

// FindTierTimeout returns the tier of the first tier or build timeout line in log.
// The tier is `build` for a build line; ok is false when log holds none.
func FindTierTimeout(log string) (tier string, ok bool) {
	for _, line := range strings.Split(log, "\n") {
		rest, found := strings.CutPrefix(line, tierTimeoutPrefix)
		if !found {
			rest, found = strings.CutPrefix(line, buildTimeoutPrefix)
		}
		if !found {
			continue
		}
		if tier, _, found := strings.Cut(rest, tierTimeoutMid); found {
			return tier, true
		}
	}
	return "", false
}

// RunnerCrashLine renders the line a gate call closes with when every failed run crashed its test runner on a signal.
// Each such run and its one rerun ended on a signal with no failing test, so no test judged the code.
// runs names each such run with its exit code and signal, and holds no semicolon.
// The line names the way forward, since no change to the code under test mends a runtime's crash.
func RunnerCrashLine(runs string) string {
	return fmt.Sprintf("%s%s; every failed run ended on a signal with no failing test, in its run and its one rerun, so no test judged the code; way forward: re-run the same command, and when the runner crashes again, look in the runs' logs for a fault of the runtime itself, such as a .NET CLR or Go runtime error",
		runnerCrashPrefix, runs)
}

// FindRunnerCrash returns the runs the first runner crash line in log names, and false when log holds none.
func FindRunnerCrash(log string) (runs string, ok bool) {
	return findClosingRuns(log, runnerCrashPrefix)
}

// MemoryPressureLine renders the line a gate call closes with when no failed run judged the code,
// and the memory guard stopped runs of it in their run and their one rerun for a memory limit other load filled.
// runs names each such run with its exit code, and holds no semicolon.
// The line names the way forward, since no change to the code under test frees memory other processes hold.
func MemoryPressureLine(runs string) string {
	return fmt.Sprintf("%s%s; the memory guard killed a test binary of each in its run and its one rerun because other load had nearly filled the memory limit the call runs under, so no test judged the code; way forward: wait for that load to end, then re-run the same command",
		memoryPressurePrefix, runs)
}

// FindMemoryPressureStop returns the runs the first memory pressure line in log names, and false when log holds none.
func FindMemoryPressureStop(log string) (runs string, ok bool) {
	return findClosingRuns(log, memoryPressurePrefix)
}

// budgetFindingsPrefix opens the budget line, which FindBudgetFindings documents.
const budgetFindingsPrefix = "budget findings: "

// budgetOthersClause opens the budget line's second clause, which states whether another failure stands.
const budgetOthersClause = " other failures: "

// budgetOthersNone is the second clause's word when no other failure stands beside the findings.
const budgetOthersNone = "none"

// budgetOthersStand is the second clause's word when another failure stands beside the findings.
const budgetOthersStand = "stand"

// budgetFindingPrefix opens the line of one package's budget finding.
const budgetFindingPrefix = "gate test: budget finding: "

// budgetWayForward is the way forward of a budget finding and of the budget line.
// It names no exemption, since a run's agent cannot write one.
const budgetWayForward = "cut each over-budget package's tests to fewer, broader ones, as PATTERN-test-speed asks, until it runs within its time budget"

// BudgetLine renders the budget line a gate call prints for a result holding a budget finding.
// packages are the import paths of the packages over their budget, which the line names sorted and once each.
// othersStand says another failure stands beside the findings, such as a failed test, build or lint step.
func BudgetLine(packages []string, othersStand bool) string {
	others := budgetOthersNone
	if othersStand {
		others = budgetOthersStand
	}
	named := slices.Compact(slices.Sorted(slices.Values(packages)))
	return fmt.Sprintf("%s%s;%s%s; way forward: %s", budgetFindingsPrefix, strings.Join(named, ", "), budgetOthersClause, others, budgetWayForward)
}

// BudgetFindingLine renders the line of finding in the tier or guard run labelled run.
// It names the package, each measured time with its host, the budget and the slowest tests of the time that counted.
// It never ends with a colon, so no failure report reader takes it for a failed test.
func BudgetFindingLine(run string, finding BudgetFinding) string {
	took := fmt.Sprintf("%s took %.1fs on %s", finding.Package, finding.FirstSeconds, finding.FirstHost)
	if finding.RerunVoid != "" {
		took += fmt.Sprintf(" and its re-run judged no time, since %s, so that time stands", finding.RerunVoid)
	} else {
		took += fmt.Sprintf(" and %.1fs on %s in its re-run", finding.RerunSeconds, finding.RerunHost)
	}
	slowest := "no top-level test of it passed"
	if len(finding.SlowestTests) > 0 {
		tests := make([]string, len(finding.SlowestTests))
		for i, test := range finding.SlowestTests {
			tests[i] = fmt.Sprintf("%s %.1fs", test.Test, test.Seconds)
		}
		slowest = "slowest tests: " + strings.Join(tests, ", ")
	}
	return fmt.Sprintf("%s%s %s, over its budget of %ds, %s; %s; way forward: %s",
		budgetFindingPrefix, run, took, finding.BudgetSec, budgetSource(finding.Exempt), slowest, budgetWayForward)
}

// budgetSource names where a budget comes from: the package's own exemption or the default.
func budgetSource(exempt bool) string {
	if exempt {
		return "its exemption"
	}
	return "the default"
}

// FindBudgetFindings reads the first budget line in log.
// A gate call prints it for every result holding a test package over its time budget, with or without other failures.
// The line opens with budgetFindingsPrefix and names the over-budget packages' import paths joined by ", ".
// It goes on with `; other failures: none` or `; other failures: stand`, then `; way forward: ` and the way forward.
// The package list holds no semicolon.
// packages is that list, and othersStand reports whether another failure stands beside the findings;
// a second clause naming neither word reads as standing, so a malformed line never hides a failure.
// ok is false when log holds no budget line.
func FindBudgetFindings(log string) (packages string, othersStand bool, ok bool) {
	for _, line := range strings.Split(log, "\n") {
		rest, found := strings.CutPrefix(strings.TrimRight(line, "\r"), budgetFindingsPrefix)
		if !found {
			continue
		}
		packages, rest, _ = strings.Cut(rest, ";")
		others, _, _ := strings.Cut(strings.TrimPrefix(rest, budgetOthersClause), ";")
		return packages, others != budgetOthersNone, true
	}
	return "", false, false
}

// WithoutBudgetLines returns log with every budget line and every budget finding's line left out.
// That includes the indented ones of a failure report.
// It serves a reader that must never act on one, such as a cold fixer handed the test failures beside it.
func WithoutBudgetLines(log string) string {
	lines := strings.SplitAfter(log, "\n")
	lines = slices.DeleteFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, budgetFindingsPrefix) || strings.HasPrefix(strings.TrimLeft(line, " "), budgetFindingPrefix)
	})
	return strings.Join(lines, "")
}

// findClosingRuns returns the runs the first line of log opening with prefix names, up to its first semicolon.
// It reports false when no line opens with prefix.
func findClosingRuns(log, prefix string) (runs string, ok bool) {
	for _, line := range strings.Split(log, "\n") {
		rest, found := strings.CutPrefix(strings.TrimRight(line, "\r"), prefix)
		if !found {
			continue
		}
		runs, _, _ = strings.Cut(rest, ";")
		return runs, true
	}
	return "", false
}

// FailedRunsPrefix opens the stderr line that a gate call with a failed run closes with, naming each failed run.
// A reader of the call's output finds the failed runs by it.
const FailedRunsPrefix = "gate test: failed runs: "

// FailureReportHeader opens the failure report a failing `lym gate test` call prints before its closing line.
const FailureReportHeader = "gate test: failure report, every failure of this call:"

// failureReportEnd opens each line the gate prints after the failure report's runs, such as the closing line.
const failureReportEnd = "gate test: "

// ReportCutPrefix opens the line that closes a failure report cut at its line cap.
const ReportCutPrefix = "... "

// HiddenLinesMid follows the count in the line that counts a failure's lines the report does not show.
// That line opens with ReportCutPrefix.
const HiddenLinesMid = " more lines of this failure;"

// ReportOutputLine, indented under a run, opens the output lines no test event carried; it names no failure.
const ReportOutputLine = "its output:"

// ReportOutsideAnyTestSuffix ends the package a failure report names as failed outside any test, before its colon.
const ReportOutsideAnyTestSuffix = ", failed outside any test"

// leakedProcessOpen opens the line a Go package's test main prints for a process its tests left running.
// leakedProcessMid follows that process's id in it.
// Such a line fails a package whose tests all passed, so a rerun of the package need not repeat the failure.
const (
	leakedProcessOpen = "tmuxkit: process "
	leakedProcessMid  = " left running by the package in "
)

// The openings of the package-level output lines that fail a package for nothing of their own:
// go test's exit status line, and the notes a package's test main prints about the machine and its run directory.
const (
	exitStatusOpen         = "exit status "
	machineFindingOpen     = "tmuxkit: machine finding, this package is not failed for it:"
	removeRunDirectoryOpen = "tmuxkit: remove run directory "
)

// IsLeakedProcessLine reports whether line, trimmed of its indent, names a process a package's tests left running.
func IsLeakedProcessLine(line string) bool {
	rest, found := strings.CutPrefix(strings.TrimSpace(line), leakedProcessOpen)
	return found && strings.Contains(rest, leakedProcessMid)
}

// isNonFailingPackageLine reports whether line, trimmed of its indent, is a package-level output line that fails nothing.
// Such a line is go test's exit status, a note on the machine or the run directory, or the count of hidden lines.
func isNonFailingPackageLine(line string) bool {
	text := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(text, exitStatusOpen), strings.HasPrefix(text, machineFindingOpen), strings.HasPrefix(text, removeRunDirectoryOpen):
		return true
	}
	return strings.HasPrefix(text, ReportCutPrefix) && strings.Contains(text, HiddenLinesMid)
}

// leakedOutsideAnyTest reports whether report[i] names a package failed outside any test by a process left running.
// The package's own output lines must name such a process, and every other line of them must fail nothing.
// A race report, a socket finding or a compile error beside the leak line makes it false.
// report holds a failure report's lines after its header, and report[i] is a line indented two spaces.
func leakedOutsideAnyTest(report []string, i int) bool {
	failure, isFailure := reportFailureLine(report[i])
	if !isFailure || !strings.HasSuffix(failure, ReportOutsideAnyTestSuffix) {
		return false
	}
	leaked := false
	for _, line := range report[i+1:] {
		if !strings.HasPrefix(line, "    ") {
			break
		}
		switch {
		case IsLeakedProcessLine(line):
			leaked = true
		case !isNonFailingPackageLine(line):
			return false
		}
	}
	return leaked
}

// FailedTest is one failed test a failure report names.
type FailedTest struct {
	// Tier is the number of the tier or guard run that failed the test.
	Tier int
	// Package is the test's import path.
	Package string
	// Test is the top-level test, so a failed subtest names the test that holds it.
	Test string
}

// FailedTests returns the failed tests the first failure report in log names, each once, in report order.
// ok is false unless every failure of the report is a named test of a tier or guard run.
// So a build, vet or lint step, a run that names no failed test and a failure outside any test give false.
// So do a cause line such as a timeout, output no test event carried, a cut report and a log with no report.
// A budget finding line names no failure and is passed over, so a run that also failed a test still gives that test.
func FailedTests(log string) (failed []FailedTest, ok bool) {
	return failedTargets(log, false)
}

// RerunTargets returns what a rerun of the first failure report in log runs, each once, in report order.
// Those are the report's failed tests, and each package whose only failure outside any test is a process left running.
// Such a package comes as a FailedTest with no Test, to be run whole.
// ok is false unless every failure of the report is one of those under a tier or guard run.
// Every other report reads as it does for FailedTests.
func RerunTargets(log string) (targets []FailedTest, ok bool) {
	return failedTargets(log, true)
}

// failedTargets reads the first failure report in log for FailedTests and RerunTargets.
// With leakedPackages set, a package failed outside any test by a process left running counts as a target of its own.
func failedTargets(log string, leakedPackages bool) (failed []FailedTest, ok bool) {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil, false
	}
	report := lines[start+1:]
	tier, named, budgetLines, namedTotal := -1, 0, 0, 0
	for i, line := range report {
		if line == "" || strings.HasPrefix(line, failureReportEnd) {
			break
		}
		switch {
		case strings.HasPrefix(strings.TrimLeft(line, " "), budgetFindingPrefix):
			// A budget finding is no failed test, and it leaves the run's failed tests as they are.
			budgetLines++
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			test, isTest := reportTestLine(line)
			if !isTest && leakedPackages && leakedOutsideAnyTest(report, i) {
				failure, _ := reportFailureLine(line)
				test, isTest = FailedTest{Package: strings.TrimSuffix(failure, ReportOutsideAnyTestSuffix)}, true
			}
			if !isTest || tier < 0 {
				return nil, false
			}
			test.Tier = tier
			named++
			namedTotal++
			if !slices.Contains(failed, test) {
				failed = append(failed, test)
			}
		default:
			number, isRun := reportRunTier(line)
			if !isRun || (tier >= 0 && named == 0 && budgetLines == 0) {
				return nil, false
			}
			tier, named, budgetLines = number, 0, 0
		}
	}
	if namedTotal == 0 || (named == 0 && budgetLines == 0) {
		return nil, false
	}
	return failed, true
}

// NamedFailedTests returns the failed tests the first failure report in log names, each once, in report order.
// It reads every `  <package> <test>:` line up to the report's end or its cut line, and passes over every other line.
// So a report that also holds a cause line or unparsed output still yields its named tests.
// So does one that names a package failed outside any test.
// A test under a run that is no tier or guard run has Tier -1.
// A log with no report yields none.
func NamedFailedTests(log string) []FailedTest {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil
	}
	var failed []FailedTest
	tier := -1
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			if test, isTest := reportTestLine(line); isTest {
				test.Tier = tier
				if !slices.Contains(failed, test) {
					failed = append(failed, test)
				}
			}
		default:
			number, isRun := reportRunTier(line)
			if !isRun {
				number = -1
			}
			tier = number
		}
	}
	return failed
}

// ReportedFailure is one failed Go test, or one package failed outside any test, that a failure report names.
type ReportedFailure struct {
	// Package is the import path of the failed package, or of the package holding the failed test.
	Package string
	// Test is the failed test's path, subtests included, and is empty for a package failed outside any test.
	Test string
	// Lines are the failure's own output lines as the report prints them, without their indent.
	Lines []string
}

// ReportedFailures returns, in report order, the Go failures of the first failure report in log.
// It reads only the failures named under a tier or guard run.
// complete is false when the report was cut at its line cap, or one of its tier or guard runs names no such failure.
// It says nothing of a package that has a failed test and also crashed, which a report does not name again.
// A log with no report yields none and false.
func ReportedFailures(log string) (failures []ReportedFailure, complete bool) {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil, false
	}
	complete = true
	underTier, named, inFailure := false, false, false
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) {
			break
		}
		if strings.HasPrefix(line, ReportCutPrefix) {
			complete = false
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			text := strings.TrimPrefix(line, "    ")
			hiddenCount := strings.HasPrefix(text, ReportCutPrefix) && strings.Contains(text, HiddenLinesMid)
			if inFailure && !hiddenCount {
				last := &failures[len(failures)-1]
				last.Lines = append(last.Lines, text)
			}
		case strings.HasPrefix(line, "  "):
			var failure ReportedFailure
			failure, inFailure = reportedFailure(line)
			inFailure = inFailure && underTier
			if inFailure {
				failures = append(failures, failure)
				named = true
			}
		default:
			if underTier && !named {
				complete = false
			}
			_, underTier = reportRunTier(line)
			named, inFailure = false, false
		}
	}
	if underTier && !named {
		complete = false
	}
	return failures, complete
}

// reportedFailure returns the Go failure a failure report's `  <failure>:` line names.
// A test with no package, a test of another language and a cause line name none.
func reportedFailure(line string) (ReportedFailure, bool) {
	text, ok := reportFailureLine(line)
	if !ok {
		return ReportedFailure{}, false
	}
	if pkg, outside := strings.CutSuffix(text, ReportOutsideAnyTestSuffix); outside {
		return ReportedFailure{Package: pkg}, true
	}
	fields := strings.Fields(text)
	if len(fields) != 2 {
		return ReportedFailure{}, false
	}
	for _, prefix := range []string{"Test", "Fuzz", "Example"} {
		if strings.HasPrefix(fields[1], prefix) {
			return ReportedFailure{Package: fields[0], Test: fields[1]}, true
		}
	}
	return ReportedFailure{}, false
}

// reportRunTier returns the tier of a failure report's run header, such as `tier1 (exit 1), log <path>:`.
// A guard run's header names its tier too; any other run, such as a build, vet or lint step, names none.
func reportRunTier(line string) (int, bool) {
	label, _, found := strings.Cut(line, " (")
	digits, isTier := strings.CutPrefix(strings.TrimPrefix(label, "guard "), "tier")
	if !found || !isTier {
		return 0, false
	}
	number, err := strconv.Atoi(digits)
	return number, err == nil && number >= 0
}

// reportTestLine returns the failed test a failure report's `  <package> <test>:` line names.
// Any other line under a run, such as a failure outside any test or a cause, names none.
func reportTestLine(line string) (FailedTest, bool) {
	fields := strings.Fields(line)
	if len(fields) != 2 || !strings.HasSuffix(fields[1], ":") {
		return FailedTest{}, false
	}
	top, _, _ := strings.Cut(strings.TrimSuffix(fields[1], ":"), "/")
	if !strings.HasPrefix(top, "Test") {
		return FailedTest{}, false
	}
	return FailedTest{Package: fields[0], Test: top}, true
}

// TierRunFailures returns the failures the first failure report in log names, each opened by its run's label.
// A failed test reads as `tier0 example.com/m/a TestA` or `tier0 Ns.Tests.A`.
// A run that names no failure is listed by its label and outcome, such as `tier1 (exit 1)`.
// ok is false unless the report lists at least one run and every run it lists is a tier or guard run.
// A build, vet or lint step and a log with no report therefore give false.
// So does a package that failed outside any test, such as by a compile error, which a rerun repeats.
// A package whose only failure there is a process its tests left running is listed instead.
// It reads `tier0 example.com/m/b, failed outside any test`, since a rerun need not repeat a leak.
// A cut report lists the failures above its cut line.
func TierRunFailures(log string) (failures []string, ok bool) {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil, false
	}
	report := lines[start+1:]
	var label, header string
	named := false
	closeRun := func() {
		if header != "" && !named {
			failures = append(failures, header)
		}
	}
	for i, line := range report {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			if failure, isFailure := reportFailureLine(line); isFailure {
				if strings.HasSuffix(failure, ReportOutsideAnyTestSuffix) && !leakedOutsideAnyTest(report, i) {
					return nil, false
				}
				failures = append(failures, label+" "+failure)
				named = true
			}
		default:
			if _, isRun := reportRunTier(line); !isRun {
				return nil, false
			}
			closeRun()
			label, _, _ = strings.Cut(line, " (")
			outcome, _, _ := strings.Cut(line, ")")
			header, named = outcome+")", false
		}
	}
	closeRun()
	return failures, header != ""
}

// TierFailureNames returns the failures the first failure report in log names under a tier or guard run.
// Each comes once, in report order, as the text of its `  <failure>:` line:
// a Go test reads as `<package> <test>`, and a VSTest test as the name its results give it.
// A package that failed outside any test, a cause line and a failure under any other run name none.
// A log with no report names none, and a cut report names only the failures above its cut line.
func TierFailureNames(log string) []string {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil
	}
	var names []string
	underTier := false
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		switch {
		case strings.HasPrefix(line, "    "):
			// A failure's own output.
		case strings.HasPrefix(line, "  "):
			failure, isFailure := reportFailureLine(line)
			if underTier && isFailure && !strings.HasSuffix(failure, ReportOutsideAnyTestSuffix) && !slices.Contains(names, failure) {
				names = append(names, failure)
			}
		default:
			_, underTier = reportRunTier(line)
		}
	}
	return names
}

// PackagesFailedOutsideTests returns the packages the first failure report in log names as failed outside any test.
// Each comes once, in report order; a compile error of a package's tests is such a failure.
// A log with no report, and a report cut at its line cap past the last such line, name only what they hold.
func PackagesFailedOutsideTests(log string) []string {
	lines := strings.Split(strings.ReplaceAll(log, "\r\n", "\n"), "\n")
	start := slices.Index(lines, FailureReportHeader)
	if start < 0 {
		return nil
	}
	var packages []string
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, failureReportEnd) || strings.HasPrefix(line, ReportCutPrefix) {
			break
		}
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "    ") {
			continue
		}
		failure, isFailure := reportFailureLine(line)
		pkg, outside := strings.CutSuffix(failure, ReportOutsideAnyTestSuffix)
		if isFailure && outside && !slices.Contains(packages, pkg) {
			packages = append(packages, pkg)
		}
	}
	return packages
}

// reportFailureLine returns the failure a failure report's `  <failure>:` line under a run names, without its colon.
// A failed test, a test with no package and a package that failed outside any test each end with a colon.
// A cause line and the line that opens unparsed output name none.
func reportFailureLine(line string) (string, bool) {
	text := strings.TrimSpace(line)
	failure, isFailure := strings.CutSuffix(text, ":")
	if !isFailure || text == ReportOutputLine {
		return "", false
	}
	return failure, true
}

// TierSummaryLine renders the one stderr line the gate prints after each tier run.
// A carried tier is marked with `carried` after its scope form, and names no host, since it ran nowhere.
// Any other tier names the host it ran on after its scope form:
// `host local` for a record that names no host, and `host farm:<machine>` for one that names the farm machine.
// The line shows the wait for the tier's gate slots and the run's own wall time as separate values,
// so a caller reads the run's time without the contention for slots.
func TierSummaryLine(record RunRecord, logPath string) string {
	scope := record.ScopeForm
	switch {
	case record.Carried:
		scope += " carried"
	case record.Host == "":
		scope += " host local"
	default:
		scope += " host farm:" + record.Host
	}
	return fmt.Sprintf("gate test: tier%d %s wait %.1fs discovered %d passed %d failed %d skipped %d wall %.1fs exit %d log %s",
		record.Tier, scope, record.SlotWaitSeconds(), record.Discovered, record.Passed, record.Failed, record.Skipped, record.WallSec, record.ExitCode, logPath)
}

// BuildSummaryLine renders the one stderr line the gate prints after the build step.
// The line names the opted-in tier the build ran before.
// No tier summary reader matches it, so a build line never reads as a tier line.
func BuildSummaryLine(record RunRecord, logPath string) string {
	return fmt.Sprintf("gate test: build before tier%d wall %.1fs exit %d log %s", record.Tier, record.WallSec, record.ExitCode, logPath)
}

// FailedTier returns the tier number of the first tier or build summary line in log whose exit code is not 0.
// build reports whether that line is the build's, whose tier is then the first opted-in tier the failed build blocked.
// ok is false when log holds no such line.
// A gate call that ran several failed runs exits with the first one's code,
// so the first line names the run that code belongs to.
func FailedTier(log string) (tier int, build bool, ok bool) {
	for _, line := range strings.Split(log, "\n") {
		line = strings.TrimRight(line, "\r")
		match := tierSummaryPattern.FindStringSubmatch(line)
		isBuild := false
		if match == nil {
			match = buildSummaryPattern.FindStringSubmatch(line)
			isBuild = true
		}
		if match == nil || match[2] == "0" {
			continue
		}
		number, err := strconv.Atoi(match[1])
		if err != nil {
			continue
		}
		return number, isBuild, true
	}
	return 0, false, false
}

// TierDiscovered returns the number of tests the tier summary lines in log report as discovered, added up.
// found is false when log holds no tier summary line; a build summary line is no tier line.
func TierDiscovered(log string) (discovered int, found bool) {
	for _, line := range strings.Split(log, "\n") {
		match := tierDiscoveredPattern.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if match == nil {
			continue
		}
		count, _ := strconv.Atoi(match[1])
		discovered += count
		found = true
	}
	return discovered, found
}
