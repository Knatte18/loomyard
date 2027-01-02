// runlog.go writes the diagnostic record and log of each tier run under the gate directory.
// It also sweeps old records and logs, and renders and finds a log's outcome lines.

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
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/lymnet/farmwire"
)

const (
	runLogDirName = "runs"

	// runStampLayout is the form of the UTC time a run's file names open with, whose text order is time order.
	runStampLayout = "20060102T150405Z"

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
)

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
// It is a domain log.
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
	// A farm attempt that ended with no result or ran short of free space has no verdict.
	// Nor does one that read a damaged file of the farm's build cache, crashed a Go toolchain program or lists FarmLacks.
	Outcome   string `json:"outcome"`
	GuardStep bool   `json:"guard_step"`
	// HandPicked is set on a record of a call whose words after `--` or whose targets pick the tests,
	// or that runs copies over its targets, so its outcome judges no whole gate.
	// A record written before the field existed lacks it whatever its call picked.
	HandPicked bool `json:"hand_picked,omitempty"`
	// Host is the machine name the tier ran on, empty for a record that names none.
	Host string `json:"host,omitempty"`
	// Tent is whether the run's commands, or the build, ran in a tent on this machine.
	// It is false for a run that started none here, and on a record written before the field existed.
	Tent bool `json:"tent"`
	// AccountLetter is the hub letter of the provider account the run's commands had on this machine.
	// It is empty for a run that started none here, and for one on no registered account that a letter maps to.
	AccountLetter string `json:"account_letter,omitempty"`
	// FarmCPUs are the CPUs the farm named for a farm attempt, by which its CPU time is judged.
	// It is absent from any other record and from one of a farm that names none.
	FarmCPUs farmwire.CPUs `json:"farm_cpus,omitzero"`
	// FarmAlone is set on a farm attempt that ended with the farm's result and had the farm to itself from start to end.
	// Work of the farm machine that is no farm run is not known to it.
	FarmAlone bool `json:"farm_alone,omitempty"`
	// TransferSec is the seconds a farm attempt spent sending the tree and the dependencies and data files the farm lacked.
	TransferSec float64 `json:"transfer_seconds,omitempty"`
	// SentDependencies lists, as `<name>@<version>`, the dependencies a farm attempt sent since the farm's cache lacked them.
	SentDependencies []string `json:"sent_dependencies,omitempty"`
	// SentData lists the `~/` paths of the tier's data files a farm attempt sent since the farm lacked their content.
	SentData []string `json:"sent_data,omitempty"`
	// FarmLacks lists the dependencies a farm attempt failed for since the farm lacks them.
	// Such an attempt had no failing test and no build failure of the code itself.
	// A Go module version reads as `<path>@<version>`, and a NuGet package as the restore error that states it.
	// An npm package reads as its tarball's URL, and a crate or a Python package as its name or requirement.
	// Such a run judged no code; the list is empty for any other run.
	FarmLacks []string `json:"farm_lacks,omitempty"`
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
	// Uncounted is set on a run whose counter reads no count of tests, so the four counts above say nothing of what ran.
	Uncounted bool `json:"uncounted,omitempty"`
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
	// Cancellation comes from a terminating signal or a passed lease.
	Abandoned bool `json:"abandoned,omitempty"`
	// RunnerCrash names the crash that ended a tier run with no failing test, or the shared build.
	// It is a signal, such as SIGABRT, or a fatal error of the test runner's runtime.
	// Such a run judged no code; the field is empty for any other run.
	RunnerCrash string `json:"runner_crash,omitempty"`
	// ToolchainCrash is set on the record of a farm attempt in which a Go toolchain program, such as the compiler, crashed.
	// Such a run judged no code, and its Host names the machine that faulted.
	// It is unset on a rerun whose crash repeats one on another machine, which is a failed run.
	ToolchainCrash bool `json:"toolchain_crash,omitempty"`
	// MemoryPressure is set on the record of a tier run, the first or the rerun, that judged no code.
	// The memory guard's only stops of such a run were for a memory limit other load filled.
	MemoryPressure bool `json:"memory_pressure,omitempty"`
	// GuardKills lists, in kill order, each test binary the memory guard killed in the run;
	// it is empty for a run in which the guard killed none.
	// A record written before the field existed lacks it whatever the guard did.
	GuardKills []GuardKill `json:"guard_kills,omitempty"`
	// PackagePeaks lists, sorted by package, the most memory each package or project was read to hold in the run.
	PackagePeaks []PackagePeak `json:"package_peaks,omitempty"`
	// MissingPeaks says which packages of the run have no such value, and why.
	// A record with neither list is of a run that ran no command.
	// A record written before the fields existed has neither list whatever it ran.
	MissingPeaks []MissingPeaks `json:"missing_peaks,omitempty"`
	// PeaksPartial is set on a run of guard tests alone, or one whose call picked its tests or changed their cost,
	// so its peaks may fall short of what its whole packages hold.
	PeaksPartial bool `json:"peaks_partial,omitempty"`
	// Rerun is set on the record of a tier's or the shared build's one rerun.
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
	// SkippedRerun is what the local runs of the tests a farm skips for what it lacks started beside and after an attempt.
	// Those runs write no record of their own, and the record's test counts include their tests.
	// It is nil on a record of a run that ran no such test on this machine.
	SkippedRerun *SkippedRerun `json:"skipped_rerun,omitempty"`
	// FarmSkips lists the tests a passing farm attempt skipped for what the farm lacks, empty when it skipped none.
	// It is nil on any other record, on one whose words filter the tests, and on one from before the field existed.
	FarmSkips []SkippedTest `json:"farm_skips,omitzero"`
	// HeldTests names the top-level tests the gate's own -skip left out of a run that lists its farm skips.
	HeldTests []string `json:"held_tests,omitempty"`
	// PackageCosts lists, sorted by package, what each package whose test binary printed its cost line cost in the run.
	PackageCosts []PackageCost `json:"package_costs,omitempty"`
	// SlowestTests lists, sorted by package, the slowest top-level tests of each package the run ran whole and passed.
	// A package with a test skipped for a missing program or host capability is left out.
	// So is one the run skipped a `//lym:watch` test of that its tier would have run.
	// It is empty for a guard step and for a narrowed run that skips any `//lym:watch` test.
	// So is it for a run whose words after `--` filter the tests or change their cost.
	// A run that skips held `//lym:only` tests keeps it.
	// It is absent from a record written before the field existed.
	SlowestTests []PackageTests `json:"slowest_tests,omitempty"`
	// CostFindings lists the packages the run fails for rising past their cost baseline, sorted by package.
	CostFindings []CostOverrun `json:"cost_findings,omitempty"`
	// TestCountFindings lists the packages the run fails for holding more tests than at the merge base, sorted by package.
	TestCountFindings []TestCountRise `json:"test_count_findings,omitempty"`
	// CostNotices lists the rises past a cost baseline that the run reports without failing on them, sorted by package.
	// They are those of packages the change under test does not touch.
	// Beside them stand those within an allowance over what the newest landing the tree holds measured.
	// So do those that count only beside a count's rise the change made and had none:
	// of the sleep time, and of the CPU time on a farm that cannot tell whether it had its baseline's CPUs.
	CostNotices []CostOverrun `json:"cost_notices,omitempty"`
	// CostUnconfirmed lists, sorted by package, the CPU rises of touched packages that the re-run repeated on a loaded host.
	// Each passes unconfirmed, as a time over its budget does on such a host.
	CostUnconfirmed []CostOverrun `json:"cost_unconfirmed,omitempty"`
	// Placement is how the run's machine was decided: the bar or cause that kept it here, and the weighing that placed it.
	// It is nil on a record of a run never placed, such as a carried tier, and on one written before the field existed.
	Placement *PlacementRecord `json:"placement,omitempty"`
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

// PackagePeak is the most resident memory one package's test processes were read to hold together in a tier run.
type PackagePeak struct {
	// Package is a Go package's import path, or the slash path of another language's project or crate below the worktree.
	Package string `json:"package"`
	// PeakMB is in MB, rounded up.
	PeakMB int64 `json:"peak_mb"`
	// Partial is set when the run skipped a `//lym:watch` test of the package that its tier would have run,
	// so the whole package may hold more.
	Partial bool `json:"partial,omitempty"`
}

// MissingPeaks is why packages of a tier run have no peak.
type MissingPeaks struct {
	Reason string `json:"reason"`
	// Packages are sorted; none stands for every package of the run that has no peak.
	Packages []string `json:"packages,omitempty"`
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
// Both files are written atomically, and a record has its log when written.
// It first applies the run log's retention to dir at now,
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
	stem := fmt.Sprintf("%s-%s-%d", now.UTC().Format(runStampLayout), name, os.Getpid())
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
	return ReadRunRecordsSince(dir, time.Time{})
}

// ReadRunRecordsSince reads the `.json` records in dir written at or after since, to the second, in file-name order.
// A file that does not decode is logged and skipped, and a directory that does not exist reads as no records.
func ReadRunRecordsSince(dir string, since time.Time) ([]RunRecord, error) {
	return new(RunRecordReader).ReadSince(dir, since)
}

// RunRecordReader reads the run records of one directory repeatedly.
// Repeated reads since a moment decode each file once.
// The zero value has read nothing yet.
// It is safe for concurrent use.
type RunRecordReader struct {
	// Keep returns what the reader holds and returns of a decoded record, so a long-lived reader can drop the large lists.
	// It is set before the first read, and nil keeps every record whole.
	Keep func(record RunRecord) RunRecord

	mu sync.Mutex
	// decoded holds the records of the latest read by file name.
	decoded map[string]RunRecord
}

// ReadSince reads the `.json` records in dir written at or after since, to the second, in file-name order.
// It includes the records written since an earlier read, and dir must be the same at every read.
// A file that does not decode is logged and skipped, and a directory that does not exist reads as no records.
func (r *RunRecordReader) ReadSince(dir string, since time.Time) ([]RunRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	oldest := since.UTC().Format(runStampLayout)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list gate run records: %w", err)
	}
	var records []RunRecord
	decoded := map[string]RunRecord{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || filepath.Ext(name) != ".json" || name < oldest {
			continue
		}
		record, known := r.decoded[name]
		if !known {
			if record, err = decodeRunRecord(filepath.Join(dir, name)); err != nil {
				logger.Warn("read gate run record", "file", name, "error", err.Error())
				continue
			}
			if r.Keep != nil {
				record = r.Keep(record)
			}
		}
		decoded[name] = record
		records = append(records, record)
	}
	r.decoded = decoded
	return records, nil
}

// LatestOfTier returns the newest count records in dir of runs of tier, a key such as tier0, that reached a verdict.
// They are in file-name order.
// A record of a carried or abandoned run, a build or a run with no verdict is none of them.
// It reads the tier's files from the newest until it holds count records, and decodes each at every call.
// A file that does not decode is logged and skipped, and a directory that does not exist reads as no records.
func (r *RunRecordReader) LatestOfTier(dir, tier string, count int) ([]RunRecord, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list gate run records: %w", err)
	}
	var names []string
	for _, entry := range entries {
		if name := entry.Name(); !entry.IsDir() && filepath.Ext(name) == ".json" && strings.Contains(name, "-"+tier+"-") {
			names = append(names, name)
		}
	}
	var records []RunRecord
	for i := len(names) - 1; i >= 0 && len(records) < count; i-- {
		record, err := decodeRunRecord(filepath.Join(dir, names[i]))
		if err != nil {
			logger.Warn("read gate run record", "file", names[i], "error", err.Error())
			continue
		}
		if !countsTowardRunTime(&record) {
			continue
		}
		if r.Keep != nil {
			record = r.Keep(record)
		}
		records = append(records, record)
	}
	slices.Reverse(records)
	return records, nil
}

// decodeRunRecord returns the run record in the file at path.
func decodeRunRecord(path string) (RunRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return RunRecord{}, err
	}
	var record RunRecord
	err = json.Unmarshal(data, &record)
	return record, err
}

// pruneRunLog removes the run records and logs in dir that fall outside the run log's retention at now.
// A failure is only logged.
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

// sweepRunLog returns, sorted, the run records and logs in dir that fall outside bounds at now.
// With apply true it removes them and returns the paths that are gone.
func sweepRunLog(dir string, bounds runLogBounds, now time.Time, apply bool) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list gate run log: %w", err)
	}
	// output is a `.log` file that its age does not remove.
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

// BuildTimeoutLine renders the line the gate prints to stderr and into the log when build outlives timeout.
// It names the build, the timeout and the way forward.
func BuildTimeoutLine(build BuildStep, timeout time.Duration) string {
	return fmt.Sprintf("%s%s%s%s; find the hang in this log; when the build is slow but healthy, rewrite the build whole from the prime with \"lym config gate --set '%s={...}'\", carrying every key of the build and the raised %s, since a dotted key under the build writes an entry the loader refuses; a session that is not the prime reports status: FAILED and the orch runs it",
		buildTimeoutPrefix, build.Name(), tierTimeoutMid, timeout, build.keyPath(), build.KeyName()+".timeout_min")
}

// FindTierTimeout returns the tier of the first tier or build timeout line in log.
// For a build line it is the build step's name; ok is false when log holds none.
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

// findLineAfter returns what follows prefix on the first line of log opening with it.
// It reports false when no line opens with prefix.
func findLineAfter(log, prefix string) (rest string, ok bool) {
	for _, line := range strings.Split(log, "\n") {
		if rest, found := strings.CutPrefix(strings.TrimRight(line, "\r"), prefix); found {
			return rest, true
		}
	}
	return "", false
}

// FailedRunsPrefix opens the stderr line that a gate call with a failed run closes with, naming each failed run.
const FailedRunsPrefix = "gate test: failed runs: "

// ScopeRefusedKey is the key of a `lym gate test` error envelope that marks a scope refusal with the value true.
// Such a call ran no tier because it could not derive its scope or scan its guard tests.
// The tree's own code can cause such a refusal.
const ScopeRefusedKey = "scope_refused"

// TierSummaryLine renders the one stderr line the gate prints after each tier run.
// A carried tier is marked with `carried` after its scope form, and names no host, since it ran nowhere.
// Any other tier names its host after its scope form, then `farm-throttled` when placed under a farm machine's throttle:
// `host local` for a record that names no host, and `host farm:<machine>` for one that names the farm machine.
// A run that had the farm to itself then adds `farm-alone`, and `threads <count>` when the farm named its CPUs.
// A run whose counter reads no count of tests adds `no tests counted` before the wait.
// The line shows the wait for the tier's gate slots and the run's own wall time as separate values,
// so the run's time reads without the contention for slots.
func TierSummaryLine(record RunRecord, logPath string) string {
	scope := record.ScopeForm
	switch {
	case record.Carried:
		scope += " carried"
	case record.Host == "":
		scope += " host local" + throttleNote(record.Placement)
	default:
		scope += " host farm:" + record.Host + throttleNote(record.Placement)
	}
	if record.FarmAlone {
		scope += " farm-alone"
		if threads := record.FarmCPUs.Allowed; threads > 0 {
			scope += fmt.Sprintf(" threads %d", threads)
		}
	}
	if record.Uncounted {
		scope += " no tests counted"
	}
	return fmt.Sprintf("gate test: tier%d %s wait %.1fs discovered %d passed %d failed %d skipped %d wall %.1fs exit %d log %s",
		record.Tier, scope, record.SlotWaitSeconds(), record.Discovered, record.Passed, record.Failed, record.Skipped, record.WallSec, record.ExitCode, logPath)
}

// BuildSummaryLine renders the one stderr line the gate prints after the build step.
// The line names the opted-in tier the build ran before.
// A build line never reads as a tier summary line.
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
