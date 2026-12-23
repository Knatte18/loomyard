// verify.go declares Verify and the verified-tree record and paths it works over.

package verifytree

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/verifyrun"
)

const (
	dirName    = "verify"
	recordName = "verified-tree.yaml"
	markerName = "running.yaml"

	landingFailureName = "landing-failure.yaml"

	logPrefix = "verify-"
	logSuffix = ".log"
)

// verifyLogKeep is how many of the newest verify logs a run's pruning keeps.
// The one the landing failure record names is kept beside them.
const verifyLogKeep = 20

// Status is the outcome of one Verify call.
type Status string

const (
	// StatusPassed means the command ran and exited 0.
	// The record names the tree the run started on, unless HEAD moved during the run.
	StatusPassed Status = "passed"
	// StatusSkipped means the record already named HEAD's tree and the same command, so nothing ran.
	StatusSkipped Status = "skipped"
	// StatusFailed means the command exited non-zero or its shell could not start.
	StatusFailed Status = "failed"
	// StatusDirty means the worktree had uncommitted changes, so nothing ran.
	StatusDirty Status = "dirty"
)

// Site names the call site and its attempt for the running marker.
type Site struct {
	// Label names the call site, such as `weave gate`, `Code-Burler-Fix gate`, `Publish`, `Finalize` or `weaver verify`.
	Label string
	// Attempt is 0 where no attempt counter applies.
	Attempt int
	// BaseCommand names the command whose record entry survives the pruning a pass performs; empty names none.
	BaseCommand string
	// Hold is the site's pause hold; nil runs Verify with no hold.
	Hold *PauseHold
}

// Pass is one recorded pass of a command.
type Pass struct {
	// Tree is the tree SHA the command passed on.
	Tree string
	// Commit is the commit SHA of HEAD at that pass.
	Commit string
	// VerifiedAt is the time of the pass.
	VerifiedAt time.Time
}

// Paths names the worktree Verify checks, the verify directory and the fixed files it keeps there.
type Paths struct {
	Worktree string
	// Dir is the verify directory, which also holds one `verify-<n>.log` per run.
	Dir    string
	Record string
	Marker string
	// LandingFailure is the landing failure record.
	LandingFailure string
}

// Result is the outcome of one Verify call.
type Result struct {
	Status Status
	// Dirty lists the dirty paths of a StatusDirty result.
	Dirty []string
	// ExitCode is the command's exit code, -1 when its shell could not start.
	ExitCode int
	// Tree is HEAD's tree SHA, empty for a dirty result.
	Tree string
	// TimedOut is set when the failed command's log holds a gate tier timeout line;
	// the status is then StatusFailed with the command's own exit code.
	TimedOut bool
	// RunnerCrash is set when the failed command's log holds the gate's runner crash line; the status stays StatusFailed.
	// It means every failed run, its one rerun included, crashed its test runner on a signal, so no test judged the code.
	RunnerCrash bool
	// MemoryPressure is set when the failed command's log holds the gate's memory pressure line;
	// the status stays StatusFailed.
	// It means the memory guard stopped runs, their one rerun included, for a memory limit other load filled,
	// and no failed run judged the code.
	MemoryPressure bool
	// ConfigRefused is set when the failed command's log holds the gate's config refusal line;
	// the status stays StatusFailed.
	// It means a gate call ran no test because its gate config did not load.
	ConfigRefused bool
	// PrebuiltLost is set when the failed command's log holds the gate's prebuilt-lost line; the status stays StatusFailed.
	// It means a failed run's prebuilt lym binary vanished while its tests used it, so they failed whatever the code.
	PrebuiltLost bool
	// FarmFault is set when the failed command's log holds the gate's farm fault line; the status stays StatusFailed.
	// It means the farm's own state kept a run and its rerun from a verdict, or no farm took the run,
	// and no failed run judged the code.
	FarmFault bool
	// BudgetFindings names, joined by ", ", the test packages over budget that the failed command's log finds.
	// Those are over their time budget, cost baseline or test count.
	// It is empty when the log holds no budget line.
	BudgetFindings string
	// OtherFailuresStand is set when the budget line states that a test, build or other failure stands beside the findings.
	OtherFailuresStand bool
	// BudgetTestsChanged names, joined by ", ", the packages of BudgetFindings whose test or fixture files the change edits.
	// It is empty when the change edits none of them, or when the budget line states nothing of their tests.
	BudgetTestsChanged string
	// BudgetTestsStated is set when the budget line states which of its packages' test or fixture files the change edits.
	BudgetTestsStated bool
	// BudgetBaselinesBehind names, joined by ", ", the packages judged against a cost baseline a landing the tree lacks set.
	// It is empty when the budget line names none.
	BudgetBaselinesBehind string
	// Detail names a shell start failure, the tier and timeout of a timed-out run, or the runs of an unjudged result.
	Detail string
	// Log is this run's own verify log, empty for a dirty or skipped result.
	Log string
}

// Unjudged reports whether the failed command judged no code, so no change to the code mends it and no fixer gets it.
func (r Result) Unjudged() bool {
	return r.RunnerCrash || r.MemoryPressure || r.ConfigRefused || r.PrebuiltLost || r.FarmFault
}

// UnjudgedStop says what stopped an unjudged result, as words that follow a possessive such as "the verify command's".
func (r Result) UnjudgedStop() string {
	switch {
	case r.MemoryPressure:
		return "run was stopped for a memory limit other load filled, as was its one rerun"
	case r.ConfigRefused:
		return "gate call ran no test, as its gate config did not load"
	case r.PrebuiltLost:
		return "run lost its prebuilt lym binary, which vanished while its tests used it"
	case r.FarmFault:
		return "run got no verdict from the farm, for the farm's own state"
	}
	return "test runner crashed in its run and its one rerun"
}

// UnjudgedAdvice is the clause that closes the way forward of running an unjudged result's command again.
func (r Result) UnjudgedAdvice() string {
	switch {
	case r.MemoryPressure:
		return "the other load has to end before that run"
	case r.ConfigRefused:
		return "when the config refuses again, take the step its refusal in the output names, the current lym binary for a build skew"
	case r.PrebuiltLost:
		return "when the binary vanishes again, find what removed it from the gate's store of prebuilt lym binaries"
	case r.FarmFault:
		return "the farm has to take runs before that run, which `lym gate status` shows"
	}
	return "when the runner crashes again, find the runtime's own fault in the output"
}

// BudgetOnly reports whether the failed command's only failures are test packages over a budget:
// their time budget, cost baseline or test count.
// No rerun mends such a result and no fixer gets it:
// cutting a package's tests, or raising its cost or test count, is a design call for the writer, never a cold fix.
func (r Result) BudgetOnly() bool { return r.BudgetFindings != "" && !r.OtherFailuresStand }

// BudgetStopLead opens the words BudgetStop says, ahead of the packages it names.
const BudgetStopLead = "only failures are test packages over their time budget, their cost baseline or their merge base's test count: "

// BudgetStop says what stopped a budget-only result, as words that follow a possessive such as "the verify command's".
// When the budget line states it, the words also say which of the packages' test or fixture files the change edits.
// A reader can then weigh a rise in a package whose tests the change left alone against the host's load.
// It also names the packages judged against a cost baseline set by a landing the branch lacks.
func (r Result) BudgetStop() string {
	stop := BudgetStopLead + r.BudgetFindings
	switch {
	case !r.BudgetTestsStated:
	case r.BudgetTestsChanged == "":
		stop += "; the change under test edits no test or fixture file of them"
	default:
		stop += "; the change under test edits the test or fixture files of " + r.BudgetTestsChanged
	}
	if r.BudgetBaselinesBehind != "" {
		stop += "; the branch lacks the landings that set the cost baselines of " + r.BudgetBaselinesBehind
	}
	return stop
}

// BudgetAdvice is the way forward of a budget-only result, which goes back to its writer.
func (r Result) BudgetAdvice() string {
	return r.BudgetAdviceReturning("resume it")
}

// BudgetAdviceReturning is the way forward of a budget-only result, closed by returnStep.
// returnStep, such as "resume it", returns the run to the stopped row once the tests are cut or the rise is stated.
// When the branch lacks the landing that set a named package's cost baseline, the way forward is a merge of the parent:
// the branch may still run the costlier tests that landing replaced.
func (r Result) BudgetAdviceReturning(returnStep string) string {
	if r.BudgetBaselinesBehind != "" {
		return "send the run back to merge its parent branch, which holds the landings that set the cost baselines of " + r.BudgetBaselinesBehind + ", then " + returnStep +
			"; cut a package's tests or state its rise only for a finding that still stands after the merge; each package's budget finding line in the output names what rose"
	}
	return "send the run back to cut each named package's tests to a few broad ones under PATTERN-test-speed, to make a new test a row or an assertion of an existing table-driven test or flow, or, for a cost or a test count the change must raise, to state it with \"lym gate baseline raise <package> --reason <why>\", then " + returnStep + "; each package's budget finding line in the output names what rose"
}

// CarriedBudget returns the budget-only result a site judges in place of a rerun's pass.
// The rerun passed every other failure of r, so r's budget findings stand alone on r's log.
func (r Result) CarriedBudget() Result {
	r.OtherFailuresStand = false
	return r
}

// record is the verified-tree record Verify writes after a pass: one entry per command.
type record struct {
	Entries []entry `yaml:"entries"`
}

// entry is the pass of one command.
type entry struct {
	Command    string    `yaml:"command"`
	Tree       string    `yaml:"tree"`
	Commit     string    `yaml:"commit"`
	VerifiedAt time.Time `yaml:"verified_at"`
}

// withPass returns the record after command passed on pass.
// Its own entry is replaced;
// every entry of another command naming a different tree is dropped, except the entry of baseCommand.
func (r record) withPass(command, baseCommand string, pass Pass) record {
	next := record{Entries: []entry{{Command: command, Tree: pass.Tree, Commit: pass.Commit, VerifiedAt: pass.VerifiedAt}}}
	for _, e := range r.Entries {
		if e.Command == command {
			continue
		}
		if e.Tree == pass.Tree || e.Command == baseCommand {
			next.Entries = append(next.Entries, e)
		}
	}
	return next
}

// find returns the entry of command.
func (r record) find(command string) (entry, bool) {
	for _, e := range r.Entries {
		if e.Command == command {
			return e, true
		}
	}
	return entry{}, false
}

// LatestPass returns the recorded pass of command, false when the record holds none.
// A record in an older format, or a malformed one, reads as none.
func LatestPass(p Paths, command string) (Pass, bool) {
	e, ok := readRecord(p.Record).find(command)
	if !ok {
		return Pass{}, false
	}
	return Pass{Tree: e.Tree, Commit: e.Commit, VerifiedAt: e.VerifiedAt}, true
}

// RemovePass drops command's entry from the verified-tree record, so the next Verify of command on the same tree runs.
// A site that halts on budget findings carried by a passing rerun of the whole command calls it.
// That pass recorded the tree as verified.
// A record with no entry of command is left as it is.
func RemovePass(p Paths, command string) error {
	rec := readRecord(p.Record)
	kept := slices.DeleteFunc(slices.Clone(rec.Entries), func(e entry) bool { return e.Command == command })
	if len(kept) == len(rec.Entries) {
		return nil
	}
	return writeRecord(p.Record, record{Entries: kept})
}

// Dir returns the verify directory under anchorRoot.
// Every teller calls it rather than joining its own, so the Lymdirs Single-Declarer Invariant holds.
func Dir(anchorRoot string) string {
	return filepath.Join(anchorRoot, lymdirs.DotLymDirName, dirName)
}

// NewPaths names the verify files inside dir for worktree.
func NewPaths(worktree, dir string) Paths {
	return Paths{
		Worktree:       worktree,
		Dir:            dir,
		Record:         filepath.Join(dir, recordName),
		Marker:         filepath.Join(dir, markerName),
		LandingFailure: filepath.Join(dir, landingFailureName),
	}
}

// IsLogPath reports whether path names a `verify-<n>.log` directly inside p.Dir.
func IsLogPath(p Paths, path string) bool {
	clean := filepath.Clean(path)
	if filepath.Dir(clean) != filepath.Clean(p.Dir) {
		return false
	}
	_, ok := logNumber(filepath.Base(clean))
	return ok
}

// logNumber returns n for a file named `verify-<n>.log` with n a positive integer in canonical decimal form.
func logNumber(name string) (int, bool) {
	digits, ok := strings.CutPrefix(name, logPrefix)
	if !ok {
		return 0, false
	}
	digits, ok = strings.CutSuffix(digits, logSuffix)
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n < 1 || strconv.Itoa(n) != digits {
		return 0, false
	}
	return n, true
}

// numberedLog is one verify log in the verify directory and its sequence number.
type numberedLog struct {
	path   string
	number int
}

// listLogs returns the verify logs in dir, newest first.
func listLogs(dir string) ([]numberedLog, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("verifytree: list verify directory %s: %w", dir, err)
	}
	var logs []numberedLog
	for _, e := range entries {
		if n, ok := logNumber(e.Name()); ok && e.Type().IsRegular() {
			logs = append(logs, numberedLog{path: filepath.Join(dir, e.Name()), number: n})
		}
	}
	slices.SortFunc(logs, func(a, b numberedLog) int { return cmp.Compare(b.number, a.number) })
	return logs, nil
}

// nextLogPath returns the path of the next run's log in dir: `verify-<n>.log`, n one above the highest existing number.
func nextLogPath(dir string) (string, error) {
	logs, err := listLogs(dir)
	if err != nil {
		return "", err
	}
	next := 1
	if len(logs) > 0 {
		next = logs[0].number + 1
	}
	return filepath.Join(dir, logPrefix+strconv.Itoa(next)+logSuffix), nil
}

// pruneLogs removes the verify logs in p.Dir beyond the newest verifyLogKeep;
// it keeps the log the landing failure record names.
func pruneLogs(p Paths) error {
	logs, err := listLogs(p.Dir)
	if err != nil {
		return err
	}
	if len(logs) <= verifyLogKeep {
		return nil
	}
	failure, _, err := ReadLandingFailure(p)
	if err != nil {
		return err
	}
	for _, log := range logs[verifyLogKeep:] {
		if failure.LogPath != "" && filepath.Clean(failure.LogPath) == log.path {
			continue
		}
		if err := os.Remove(log.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("verifytree: remove verify log %s: %w", log.path, err)
		}
	}
	return nil
}

// UncommittedFindings is the gate finding for a producing session whose turn ended with uncommitted or untracked paths.
// It names every path and asks the session to commit each one that belongs to its change, and to delete the rest.
func UncommittedFindings(paths []string) string {
	return fmt.Sprintf("Your turn ended with uncommitted or untracked paths in the worktree: %s.\nCommit each one that belongs to the change, delete the rest, such as a scratch file or a shell redirect's output, and end your turn again.", strings.Join(paths, ", "))
}

// DirtyPaths returns the paths `git status --porcelain -z` reports in worktree, ignored files excluded.
func DirtyPaths(worktree string) ([]string, error) {
	out, err := gitexec.Run([]string{"status", "--porcelain", "-z"}, worktree)
	if err != nil {
		return nil, fmt.Errorf("verifytree: git status in %s: %w", worktree, err)
	}
	return parsePorcelainZ(out), nil
}

// parsePorcelainZ returns the paths of `git status --porcelain -z` output.
// The -z form neither quotes nor escapes a path, so each comes back verbatim.
// A rename or copy entry names its destination and is followed by a record holding its source, which is skipped.
func parsePorcelainZ(out string) []string {
	var paths []string
	records := strings.Split(out, "\x00")
	for i := 0; i < len(records); i++ {
		rec := records[i]
		if len(rec) < 4 {
			continue
		}
		paths = append(paths, rec[3:])
		if strings.ContainsAny(rec[:2], "RC") {
			i++
		}
	}
	return paths
}

// Verify runs command in p.Worktree unless the tree is dirty or already verified.
// A dirty tree returns StatusDirty and runs nothing.
// A record entry of the same command naming HEAD's tree returns StatusSkipped.
// Otherwise the marker is written, and the command runs with its output in a fresh `verify-<n>.log` in p.Dir.
// The result names that log.
// The marker is removed whatever happened, and an exit 0 returns StatusPassed.
// Once the log is written, whatever the exit, every log beyond the newest verifyLogKeep is pruned.
// The log the landing failure record names is kept.
// A prune failure is logged and leaves the result unchanged.
// The command is one `lym gate test --wait` call, or such calls joined by `&&`, or one `lym gate red-first` call.
// Those calls take their own slots and bound themselves, so Verify takes no slot and applies no timeout.
// The pass writes the record only when HEAD still names the tree and commit the run started on,
// so a commit that lands mid-run costs the next call a re-run rather than recording a tree the command did not run on.
// The write replaces command's entry and drops every other entry naming a different tree, except site.BaseCommand's.
// A non-zero exit is StatusFailed with the exit code,
// and a shell that could not start is StatusFailed with exit code -1 and the cause in Detail.
// A failed command whose log holds a tier timeout line is also marked TimedOut.
// Detail names the tier and its timeout, and ExitCode stays the command's own exit code.
// One whose log holds no timeout line but the gate's runner crash line is marked RunnerCrash instead.
// Detail names the crashed runs.
// One with neither line but the gate's memory pressure line is marked MemoryPressure, and Detail names the stopped runs.
// One with none of those lines but the gate's config refusal line is marked ConfigRefused, and Detail names the cause.
// One with none of those lines but the gate's prebuilt-lost line is marked PrebuiltLost, and Detail names the run.
// One with none of those lines but the gate's farm fault line is marked FarmFault, and Detail names the runs.
// A failed command whose log holds the gate's budget line carries its packages in BudgetFindings.
// That holds whatever else marks it.
// OtherFailuresStand says whether the line states another failure beside them.
// BudgetTestsChanged names those of them whose test or fixture files the change under test edits, as the line states.
// A cancelled ctx is a returned error and writes no record.
// With a site.Hold, a covering pause holds Verify before its command,
// and it stops a running command at the pause's grace end.
// Verify then starts over from the dirty check after the resume.
// A held Verify removes its marker on every return, its dirty and skipped returns included.
func Verify(ctx context.Context, p Paths, site Site, command string) (Result, error) {
	if site.Hold != nil {
		if err := os.MkdirAll(filepath.Dir(p.Marker), 0o755); err != nil {
			return Result{}, fmt.Errorf("verifytree: create verify directory: %w", err)
		}
		defer os.Remove(p.Marker)
	}
	for {
		dirty, err := DirtyPaths(p.Worktree)
		if err != nil {
			return Result{}, err
		}
		if len(dirty) > 0 {
			return Result{Status: StatusDirty, Dirty: dirty}, nil
		}

		tree, err := HeadTree(p.Worktree)
		if err != nil {
			return Result{}, err
		}
		commit, err := headCommit(p.Worktree)
		if err != nil {
			return Result{}, err
		}
		if e, ok := readRecord(p.Record).find(command); ok && e.Tree == tree {
			return Result{Status: StatusSkipped, Tree: tree}, nil
		}

		if site.Hold != nil {
			held, err := waitOutPause(ctx, p, site, command)
			if err != nil {
				return Result{}, err
			}
			if held {
				continue
			}
		}

		result, stopped, err := runAndRecord(ctx, p, site, command, tree, commit)
		if !stopped {
			return result, err
		}
		logger.Info("verifytree: pause stopped the verify command at its grace end; it reruns after the resume", "command", command, "log", result.Log)
		if _, err := waitOutPause(ctx, p, site, command); err != nil {
			return Result{}, err
		}
	}
}

// waitOutPause writes a paused marker and waits until no pause covers the site's scope, reporting whether it had to wait.
// A marker is written only when the wait starts, so an uncovered scope costs nothing.
func waitOutPause(ctx context.Context, p Paths, site Site, command string) (bool, error) {
	held := false
	var markerErr error
	err := site.Hold.Wait(ctx, func() {
		held = true
		now := time.Now()
		marker := Marker{Site: site.Label, Attempt: site.Attempt, Command: command, Started: now, PID: os.Getpid(), State: MarkerStatePaused, WaitStarted: now}
		markerErr = writeMarker(p.Marker, marker)
	})
	if err != nil {
		return false, fmt.Errorf("verifytree: verify cancelled: %w", err)
	}
	return held, markerErr
}

// runAndRecord runs command on the tree and commit the caller read.
// It writes the running marker for the run and removes it after, and records a pass unless a commit landed mid-run.
// stopped is true when the site's hold stopped the command past a pause's grace end, while ctx itself had not ended.
// The result then names only the stopped run's log.
func runAndRecord(ctx context.Context, p Paths, site Site, command, tree, commit string) (result Result, stopped bool, err error) {
	if err := os.MkdirAll(filepath.Dir(p.Marker), 0o755); err != nil {
		return Result{}, false, fmt.Errorf("verifytree: create verify directory: %w", err)
	}
	marker := Marker{Site: site.Label, Attempt: site.Attempt, Command: command, Started: time.Now(), PID: os.Getpid(), State: MarkerStateRunning}
	if err := writeMarker(p.Marker, marker); err != nil {
		return Result{}, false, err
	}
	defer os.Remove(p.Marker)

	// The verify command runs without the strand name,
	// so a test driving `lym fabric` never meets a role guard that reads it.
	// It never inherits the prebuilt-lym variable either: its own go test builds lym once per test binary.
	env := slices.DeleteFunc(gateslot.StripPrebuilt(os.Environ()), func(entry string) bool { return strings.HasPrefix(entry, agentname.StrandNameEnv+"=") })

	logPath, err := nextLogPath(p.Dir)
	if err != nil {
		return Result{}, false, err
	}
	logFile, err := os.Create(logPath)
	if err != nil {
		return Result{}, false, fmt.Errorf("verifytree: create verify log %s: %w", logPath, err)
	}
	defer func() {
		logFile.Close()
		if err := pruneLogs(p); err != nil {
			logger.Warn("verifytree: prune verify logs", "dir", p.Dir, "cause", err)
		}
	}()

	code, pauseStopped, runErr := runUnderHold(ctx, site.Hold, command, p.Worktree, env, logFile)
	if runErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, false, fmt.Errorf("verifytree: verify cancelled: %w", ctxErr)
		}
		if pauseStopped {
			return Result{Log: logPath}, true, nil
		}
		return Result{Status: StatusFailed, ExitCode: -1, Tree: tree, Detail: runErr.Error(), Log: logPath}, false, nil
	}
	if code != 0 {
		failed := Result{Status: StatusFailed, ExitCode: code, Tree: tree, Log: logPath}
		failed.TimedOut, failed.Detail = tierTimeoutDetail(logPath)
		if !failed.TimedOut {
			failed.RunnerCrash, failed.Detail = runnerCrashDetail(logPath)
		}
		if !failed.TimedOut && !failed.RunnerCrash {
			failed.MemoryPressure, failed.Detail = memoryPressureDetail(logPath)
		}
		if !failed.TimedOut && !failed.RunnerCrash && !failed.MemoryPressure {
			failed.ConfigRefused, failed.Detail = configRefusalDetail(logPath)
		}
		if !failed.TimedOut && !failed.RunnerCrash && !failed.MemoryPressure && !failed.ConfigRefused {
			failed.PrebuiltLost, failed.Detail = prebuiltLostDetail(logPath)
		}
		if !failed.TimedOut && !failed.Unjudged() {
			failed.FarmFault, failed.Detail = farmFaultDetail(logPath)
		}
		budget := budgetLine(logPath)
		failed.BudgetFindings, failed.OtherFailuresStand = budget.Packages, budget.OthersStand
		failed.BudgetTestsChanged, failed.BudgetTestsStated = budget.TestsChanged, budget.TestsStated
		failed.BudgetBaselinesBehind = budget.BaselinesBehind
		return failed, false, nil
	}

	// A commit that landed mid-run means the command may have read a tree other than the one it started on,
	// so the pass is not recorded.
	afterTree, err := HeadTree(p.Worktree)
	if err != nil {
		return Result{}, false, err
	}
	afterCommit, err := headCommit(p.Worktree)
	if err != nil {
		return Result{}, false, err
	}
	if afterTree != tree || afterCommit != commit {
		return Result{Status: StatusPassed, Tree: tree, Log: logPath}, false, nil
	}

	next := readRecord(p.Record).withPass(command, site.BaseCommand, Pass{Tree: tree, Commit: commit, VerifiedAt: time.Now()})
	if err := writeRecord(p.Record, next); err != nil {
		return Result{}, false, err
	}
	return Result{Status: StatusPassed, Tree: tree, Log: logPath}, false, nil
}

// runUnderHold runs command through verifyrun.Run.
// With a non-nil hold, it cancels the run once hold.PastGrace reports true.
// It polls every hold.Poll, only while the command runs.
// pauseStopped reports that the hold cancelled the run.
func runUnderHold(ctx context.Context, hold *PauseHold, command, dir string, env []string, out io.Writer) (code int, pauseStopped bool, runErr error) {
	if hold == nil {
		code, runErr = verifyrun.Run(ctx, command, dir, env, out)
		return code, false, runErr
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stopped atomic.Bool
	finished := make(chan struct{})
	var watcher sync.WaitGroup
	watcher.Add(1)
	go func() {
		defer watcher.Done()
		ticker := time.NewTicker(hold.Poll)
		defer ticker.Stop()
		for {
			select {
			case <-finished:
				return
			case <-ticker.C:
				if hold.PastGrace() {
					stopped.Store(true)
					cancel()
					return
				}
			}
		}
	}()
	code, runErr = verifyrun.Run(runCtx, command, dir, env, out)
	close(finished)
	watcher.Wait()
	return code, stopped.Load(), runErr
}

// tierTimeoutDetail reports whether the log at logPath holds a gate tier timeout line.
// When it does, the detail names the tier and its timeout.
func tierTimeoutDetail(logPath string) (bool, string) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return false, ""
	}
	tier, ok := gateslot.FindTierTimeout(string(data))
	if !ok {
		return false, ""
	}
	detail := fmt.Sprintf("gate %s outlived its %s and was killed", tier, gateslot.TimeoutKeyName(tier))
	for _, line := range strings.Split(string(data), "\n") {
		_, after, found := strings.Cut(line, tier+" exceeded timeout_min ")
		if !found {
			continue
		}
		timeout, _, _ := strings.Cut(after, ";")
		detail = fmt.Sprintf("gate %s exceeded %s %s and was killed", tier, gateslot.TimeoutKeyName(tier), strings.TrimSpace(timeout))
		break
	}
	return true, detail
}

// runnerCrashDetail reports whether the log at logPath holds the gate's runner crash line.
// When it does, the detail names the crashed runs.
func runnerCrashDetail(logPath string) (bool, string) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return false, ""
	}
	runs, ok := gateslot.FindRunnerCrash(string(data))
	if !ok {
		return false, ""
	}
	return true, "gate test runner crashed with no failing test: " + runs
}

// memoryPressureDetail reports whether the log at logPath holds the gate's memory pressure line.
// When it does, the detail names the stopped runs.
func memoryPressureDetail(logPath string) (bool, string) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return false, ""
	}
	runs, ok := gateslot.FindMemoryPressureStop(string(data))
	if !ok {
		return false, ""
	}
	return true, "gate test stopped for a memory limit other load filled: " + runs
}

// prebuiltLostDetail reports whether the log at logPath holds the gate's prebuilt-lost line.
// When it does, the detail names the run that lost its binary.
func prebuiltLostDetail(logPath string) (bool, string) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return false, ""
	}
	run, ok := gateslot.FindPrebuiltLost(string(data))
	if !ok {
		return false, ""
	}
	return true, "gate test ran without its prebuilt lym binary, which vanished: " + run
}

// farmFaultDetail reports whether the log at logPath holds the gate's farm fault line.
// When it does, the detail names the runs that got no verdict.
func farmFaultDetail(logPath string) (bool, string) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return false, ""
	}
	runs, ok := gateslot.FindFarmFault(string(data))
	if !ok {
		return false, ""
	}
	return true, "gate test got no verdict from the farm: " + runs
}

// configRefusalDetail reports whether the log at logPath holds the gate's config refusal line.
// When it does, the detail names the refusal's cause.
func configRefusalDetail(logPath string) (bool, string) {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return false, ""
	}
	cause, ok := gateslot.FindConfigRefusal(string(data))
	if !ok {
		return false, ""
	}
	return true, "gate test ran no test, as its gate config did not load: " + cause
}

// budgetLine returns what the gate's budget line in the log at logPath states.
// An unreadable log, or one with no budget line, states nothing.
func budgetLine(logPath string) gateslot.BudgetLineFacts {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return gateslot.BudgetLineFacts{}
	}
	facts, _ := gateslot.FindBudgetFindings(string(data))
	return facts
}

// HeadTree returns HEAD's tree SHA in worktree, so a caller can tell whether the tree a verify judged is still HEAD's.
func HeadTree(worktree string) (string, error) {
	out, err := gitexec.Run([]string{"rev-parse", "HEAD^{tree}"}, worktree)
	if err != nil {
		return "", fmt.Errorf("verifytree: resolve HEAD tree in %s: %w", worktree, err)
	}
	return strings.TrimSpace(out), nil
}

// readRecord reads the record at path.
// An absent, unreadable, malformed or older-format record reads as an empty one, which only costs a re-run.
func readRecord(path string) record {
	data, err := os.ReadFile(path)
	if err != nil {
		return record{}
	}
	var rec record
	if err := yaml.Unmarshal(data, &rec); err != nil {
		return record{}
	}
	return rec
}

// headCommit returns HEAD's commit SHA in worktree.
func headCommit(worktree string) (string, error) {
	out, err := gitexec.Run([]string{"rev-parse", "HEAD"}, worktree)
	if err != nil {
		return "", fmt.Errorf("verifytree: resolve HEAD commit in %s: %w", worktree, err)
	}
	return strings.TrimSpace(out), nil
}

func writeRecord(path string, rec record) error {
	data, err := yaml.Marshal(rec)
	if err != nil {
		return fmt.Errorf("verifytree: encode record: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("verifytree: write record %s: %w", path, err)
	}
	return nil
}
