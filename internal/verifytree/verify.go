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
	"github.com/Knatte18/loomyard/internal/gitrepo"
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
	// The record names the tree the run started on, unless HEAD moved or the worktree is dirty when the run ends,
	// or the result is Uncarried.
	StatusPassed Status = "passed"
	// StatusSkipped means the record already held a pass that stands for this call, so nothing ran.
	StatusSkipped Status = "skipped"
	// StatusFailed means the command exited non-zero, a signal ended its shell, or its shell could not start.
	StatusFailed Status = "failed"
	// StatusDirty means the worktree had uncommitted changes, so nothing ran.
	StatusDirty Status = "dirty"
)

// Site names the call site and its attempt for the running marker.
type Site struct {
	// Label names the call site, such as `weave gate`.
	Label string
	// Attempt is 0 where no attempt counter applies.
	Attempt int
	// BaseCommand names the command whose record entry survives the pruning a pass performs; empty names none.
	BaseCommand string
	// Hold is the site's pause hold; nil runs Verify with no hold.
	Hold *PauseHold
	// GateConfig reads the gate config the command's calls run under, as it stands at each call.
	// Nil lets a pass stand for a later run whatever the config says.
	GateConfig func() (gateslot.Config, error)
	// FarmWait is the site's wait for a farm that gives no verdict; nil returns the first such result.
	FarmWait *FarmWait
}

// gateDeclaration returns the fingerprint of what the site's gate config has command run,
// and whether a recorded pass with that fingerprint may stand for the run.
// No pass may stand for a run under a config that does not load, so that the call itself reports the fault.
func (s Site) gateDeclaration(command string) (fingerprint string, reuses bool) {
	if s.GateConfig == nil {
		return "", true
	}
	cfg, err := s.GateConfig()
	if err != nil {
		logger.Warn("verifytree: could not read the gate config, so the verify command runs", "command", command, "cause", err)
		return "", false
	}
	return cfg.VerifyFingerprint(command)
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
	// ExitCode is the command's exit code, -1 when its shell could not start or a signal ended it.
	ExitCode int
	// Tree is HEAD's tree SHA, empty for a dirty result.
	Tree string
	// TimedOut is set when the failed command's log holds a gate tier timeout line;
	// the status is then StatusFailed with the command's own exit code.
	TimedOut bool
	// Cause is the reason the failed command's log gives for judging no code, so no change to the code mends it.
	// It is empty for any other result, a timed-out one included; the status stays StatusFailed.
	Cause gateslot.UnjudgedCause
	// Uncarried is set when the passed command's log says that a run's pass is not carried, or cannot be read.
	// The pass counts for this call alone, and no later call may stand on it.
	Uncarried bool
	// FarmWaited is how long the call paused for the farm before this result, whatever its status.
	FarmWaited time.Duration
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
	// BudgetBaselinesBehind names, joined by ", ", the packages whose cost finding names a landing the tree lacks.
	// It is empty when the budget line names none.
	BudgetBaselinesBehind string
	// Detail names a shell start failure, the tier and timeout of a timed-out run, or the runs of an unjudged result.
	Detail string
	// Log is this run's own verify log, empty for a dirty or skipped result.
	Log string
}

// UnjudgedStop says what stopped a result with a Cause, as words that follow a possessive such as "the verify command's".
// For a farm fault they add how long the call waited for the farm, if it did.
func (r Result) UnjudgedStop() string {
	stop := r.Cause.Stop()
	if r.Cause == gateslot.CauseFarmFault && r.FarmWaited > 0 {
		stop += fmt.Sprintf(", and none came in the %s the gate waited and ran again", r.FarmWaited)
	}
	return stop
}

// BudgetOnly reports whether the failed command's only failures are test packages over a budget:
// their time budget, cost baseline or test count.
// No rerun mends such a result,
// and cutting a package's tests, or raising its cost or test count, is a design call for the writer, never a cold fix.
func (r Result) BudgetOnly() bool { return r.BudgetFindings != "" && !r.OtherFailuresStand }

// BudgetStopLead opens the words BudgetStop says, ahead of the packages it names.
const BudgetStopLead = "only failures are test packages over their time budget, their cost baseline or their merge base's test count: "

// BudgetStop says what stopped a budget-only result, as words that follow a possessive such as "the verify command's".
// When the budget line states it, the words also say which of the packages' test or fixture files the change edits.
// A reader can then weigh a rise in a package whose tests the change left alone against the host's load.
// It also names the packages whose cost finding names a landing the branch lacks.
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
		stop += "; the branch lacks landings that the cost findings of these packages name: " + r.BudgetBaselinesBehind
	}
	return stop
}

// BudgetAdvice returns the way forward of a budget-only result, which goes back to its writer.
func (r Result) BudgetAdvice() string {
	return r.BudgetAdviceReturning("resume it")
}

// BudgetAdviceReturning returns the way forward of a budget-only result, closed by returnStep.
// returnStep, such as "resume it", returns the run to the stopped row once the tests are cut or the rise is stated.
// When the branch lacks a landing that a named package's cost finding names, the way forward is a merge of the parent:
// the rise may be the parent's rather than the change's own.
func (r Result) BudgetAdviceReturning(returnStep string) string {
	if r.BudgetBaselinesBehind != "" {
		return "send the run back to merge its parent branch, which holds the landings that the cost findings of " + r.BudgetBaselinesBehind + " name, then " + returnStep +
			"; cut a package's tests or state its rise only for a finding that still stands after the merge; each package's budget finding line in the output names what rose"
	}
	return "send the run back to cut each named package's tests to a few broad ones under PATTERN-test-speed, to make a new test a row or an assertion of an existing table-driven test or flow, or, for a cost or a test count the change must raise, to state it with \"lym gate baseline raise <package> --reason <why>\", then " + returnStep + "; each package's budget finding line in the output names what rose"
}

// CarriedBudget returns the budget-only result to judge in place of a rerun's pass.
// The rerun passed every other failure of r, so r's budget findings stand alone on r's log.
func (r Result) CarriedBudget() Result {
	r.OtherFailuresStand = false
	return r
}

// record is the verified-tree record, written after a pass: one entry per command.
type record struct {
	Entries []entry `yaml:"entries"`
}

// entry is the pass of one command.
type entry struct {
	Command string `yaml:"command"`
	Tree    string `yaml:"tree"`
	Commit  string `yaml:"commit"`
	// GateFingerprint identifies what the gate config had the command run; empty for a site told no gate config.
	GateFingerprint string    `yaml:"gate_fingerprint,omitempty"`
	VerifiedAt      time.Time `yaml:"verified_at"`
}

// withPass returns the record after the pass passed describes.
// The entry of its command is replaced;
// every entry of another command naming a different tree is dropped, except the entry of baseCommand.
func (r record) withPass(passed entry, baseCommand string) record {
	next := record{Entries: []entry{passed}}
	for _, e := range r.Entries {
		if e.Command == passed.Command {
			continue
		}
		if e.Tree == passed.Tree || e.Command == baseCommand {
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
// It is for a halt on budget findings carried by a passing rerun of the whole command:
// that pass may have recorded the tree as verified.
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
// Use it rather than joining the path yourself, so that the Lymdirs Single-Declarer Invariant holds.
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

// UncommittedFindings returns the gate finding for a producing session whose turn ended with uncommitted or untracked paths.
// It names every path and asks the session to commit each one that belongs to its change, and to delete the rest.
func UncommittedFindings(paths []string) string {
	return fmt.Sprintf("Your turn ended with uncommitted or untracked paths in the worktree: %s.\nCommit each one that belongs to the change, delete the rest, such as a scratch file or a shell redirect's output, and end your turn again.\n%s", NamePaths(paths), SetAsideHint)
}

// SetAsideVerb is the name of the `lym loom` verb that moves untracked files a run left out of its worktree.
const SetAsideVerb = "set-aside"

// SetAsideHint tells a session how to clear a file it may not delete.
const SetAsideHint = "When rm is refused for a file's name, `lym loom " + SetAsideVerb + "` lists the file with an id and moves it away by that id."

// UndoVerb is the name of the `lym loom` verb that puts tracked files back as the last commit holds them.
const UndoVerb = "undo"

// UndoHint tells a session how to throw away its uncommitted changes of a tracked file.
const UndoHint = "`lym loom " + UndoVerb + " <file>` and then `git add -- <file>` put a changed or deleted tracked file back as the last commit holds it."

// NamePaths returns paths as one comma-separated text.
// A path holding a blank, a quote or a character that does not print stands in Go quotes, so the reader can see it.
func NamePaths(paths []string) string {
	named := make([]string, len(paths))
	for i, path := range paths {
		named[i] = path
		if quoted := strconv.Quote(path); strings.Contains(path, " ") || quoted != `"`+path+`"` {
			named[i] = quoted
		}
	}
	return strings.Join(named, ", ")
}

// DirtyPaths returns the paths with uncommitted changes in worktree, untracked ones included and ignored ones not.
// Each comes back verbatim, and a renamed file is named by its new path.
func DirtyPaths(worktree string) ([]string, error) {
	entries, err := gitrepo.New(worktree).Status(gitrepo.StatusQuery{})
	if err != nil {
		return nil, fmt.Errorf("verifytree: %w", err)
	}
	var paths []string
	for _, entry := range entries {
		paths = append(paths, entry.Path)
	}
	return paths, nil
}

// Verify runs command in p.Worktree unless the tree is dirty, which returns StatusDirty,
// or a recorded pass stands for the run, which returns StatusSkipped.
// A pass stands for a run of the same command on the same tree.
// For that, site.GateConfig must declare the same tiers and gate keys for it, and no key it names may set reuse to false.
// command is one `lym gate test --wait` call, or such calls joined by `&&`, or one `lym gate red-first` call.
// Those calls take their own slots and bound themselves, so Verify takes no slot and applies no timeout.
//
// A run writes its output to a fresh `verify-<n>.log` in p.Dir, which the result names,
// and p.Marker holds the running marker until the run ends.
// Whatever the exit, older logs in p.Dir are then pruned:
// the newest ones are kept, and so is the one the landing failure record names.
// A prune failure is only logged.
//
// An exit 0 returns StatusPassed.
// The pass is recorded only when HEAD still names the tree and commit the run started on and the worktree is clean,
// so a commit that lands mid-run, or an edit still uncommitted at the run's end, costs the next call a re-run.
// So does a pass whose log says it is not carried, such as one that skipped tests for a missing program.
// Recording it replaces command's entry and drops every other entry naming a different tree, except site.BaseCommand's.
//
// A non-zero exit, a shell a signal ended, or a shell that could not start returns StatusFailed.
// After a non-zero exit or a signal, a timeout line in the log sets TimedOut, or else a cause line sets Cause.
// Detail then names the tier and its timeout, or the cause and what the line names.
// The budget fields carry what the log's budget line states, whatever else marks the result.
//
// With a site.Hold, a covering pause holds Verify before its command,
// and it stops a running command at the pause's grace end.
// After the resume, the dirty and already-verified checks apply anew.
// No return then leaves the marker behind, the dirty and skipped returns included.
//
// With a site.FarmWait, a result of a farm fault is not returned until the wait's limit is spent.
// The command runs again after each pause, from the dirty check on.
// Any other result returns at once.
func Verify(ctx context.Context, p Paths, site Site, command string) (verified Result, err error) {
	outage := farmOutage{wait: site.FarmWait}
	defer func() { verified.FarmWaited = outage.waited }()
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

		tree, commit, err := headTreeAndCommit(p.Worktree)
		if err != nil {
			return Result{}, err
		}
		fingerprint, reuses := site.gateDeclaration(command)
		if e, ok := readRecord(p.Record).find(command); ok && reuses && e.Tree == tree && e.GateFingerprint == fingerprint {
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

		result, stopped, err := runAndRecord(ctx, p, site, entry{Command: command, Tree: tree, Commit: commit, GateFingerprint: fingerprint})
		if !stopped {
			if err != nil || result.Cause != gateslot.CauseFarmFault {
				return result, err
			}
			pause := outage.nextPause()
			if pause <= 0 {
				return result, nil
			}
			if err := outage.hold(ctx, p, site, command, result.Log, pause); err != nil {
				return Result{}, err
			}
			continue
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

// runAndRecord runs the command of run, whose tree, commit and gate fingerprint the caller read.
// It writes the running marker for the run and removes it after.
// It records a pass as run, stamped with its time.
// It records none that is uncarried, that a commit landed during, or that leaves the worktree dirty.
// stopped is true when the site's hold stopped the command past a pause's grace end, while ctx itself had not ended.
// The result then names only the stopped run's log.
func runAndRecord(ctx context.Context, p Paths, site Site, run entry) (result Result, stopped bool, err error) {
	command, tree := run.Command, run.Tree
	if err := os.MkdirAll(filepath.Dir(p.Marker), 0o755); err != nil {
		return Result{}, false, fmt.Errorf("verifytree: create verify directory: %w", err)
	}
	marker := Marker{Site: site.Label, Attempt: site.Attempt, Command: command, Started: time.Now(), PID: os.Getpid(), State: MarkerStateRunning}
	if err := writeMarker(p.Marker, marker); err != nil {
		return Result{}, false, err
	}
	defer os.Remove(p.Marker)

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

	code, pauseStopped, runErr := runUnderHold(ctx, site.Hold, command, p.Worktree, commandEnv(), logFile)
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
		// A log that cannot be read marks the result with nothing.
		if log, err := os.ReadFile(logPath); err == nil {
			failed.markFromLog(string(log))
		}
		return failed, false, nil
	}

	// A commit or an edit made mid-run means the command may have read a tree other than the one it started on,
	// so the pass is not recorded.
	unchanged, err := cleanAt(p.Worktree, tree, run.Commit)
	if err != nil {
		return Result{}, false, err
	}
	uncarried := passUncarried(logPath)
	if unchanged && !uncarried {
		run.VerifiedAt = time.Now()
		if err := writeRecord(p.Record, readRecord(p.Record).withPass(run, site.BaseCommand)); err != nil {
			return Result{}, false, err
		}
	}
	return Result{Status: StatusPassed, Tree: tree, Log: logPath, Uncarried: uncarried}, false, nil
}

// passUncarried reports whether the log at logPath of a passing command says that a run's pass is not carried.
// A log that cannot be read counts as saying so, which only costs a re-run.
func passUncarried(logPath string) bool {
	log, err := os.ReadFile(logPath)
	if err != nil {
		logger.Warn("verifytree: could not read the log of a passing verify command, so its pass is not recorded", "log", logPath, "cause", err)
		return true
	}
	return gateslot.NamesUncarriedPass(string(log))
}

// commandEnv returns the environment a verify command runs in.
func commandEnv() []string {
	// The verify command runs without the strand name,
	// so a test driving `lym fabric` never meets a role guard that reads it.
	// It never inherits the prebuilt-lym variable either: its own go test builds lym once per test binary.
	env := slices.DeleteFunc(gateslot.StripPrebuilt(os.Environ()), func(entry string) bool { return strings.HasPrefix(entry, agentname.StrandNameEnv+"=") })
	return append(env, gateslot.OwnCallEntry)
}

// cleanAt reports whether HEAD of worktree names tree and commit and the worktree has no uncommitted changes.
func cleanAt(worktree, tree, commit string) (bool, error) {
	dirty, err := DirtyPaths(worktree)
	if err != nil {
		return false, err
	}
	if len(dirty) > 0 {
		return false, nil
	}
	headTree, headCommit, err := headTreeAndCommit(worktree)
	if err != nil {
		return false, err
	}
	return headTree == tree && headCommit == commit, nil
}

// runUnderHold runs command.
// With a non-nil hold, it cancels the running command within hold.Poll of hold.PastGrace turning true.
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

// markFromLog sets on r, a failed command's result, what the command's log states:
// a timeout or else the reason it judged no code, with the detail of either, and the fields of its budget line.
func (r *Result) markFromLog(log string) {
	if detail, timedOut := findTimeoutDetail(log); timedOut {
		r.TimedOut, r.Detail = true, detail
	} else if unjudged, found := gateslot.FindUnjudged(log); found {
		r.Cause, r.Detail = unjudged.Cause, unjudged.Detail()
	}
	budget, _ := gateslot.FindBudgetFindings(log)
	r.BudgetFindings, r.OtherFailuresStand = budget.Packages, budget.OthersStand
	r.BudgetTestsChanged, r.BudgetTestsStated = budget.TestsChanged, budget.TestsStated
	r.BudgetBaselinesBehind = budget.BaselinesBehind
}

// findTimeoutDetail returns the words that name the tier of the gate tier timeout line in log and its timeout.
func findTimeoutDetail(log string) (detail string, ok bool) {
	tier, ok := gateslot.FindTierTimeout(log)
	if !ok {
		return "", false
	}
	detail = fmt.Sprintf("gate %s outlived its %s and was killed", tier, gateslot.TimeoutKeyName(tier))
	for _, line := range strings.Split(log, "\n") {
		_, after, found := strings.Cut(line, tier+" exceeded timeout_min ")
		if !found {
			continue
		}
		timeout, _, _ := strings.Cut(after, ";")
		detail = fmt.Sprintf("gate %s exceeded %s %s and was killed", tier, gateslot.TimeoutKeyName(tier), strings.TrimSpace(timeout))
		break
	}
	return detail, true
}

// headTreeAndCommit returns the SHAs of HEAD's tree and of its commit in worktree.
func headTreeAndCommit(worktree string) (tree, commit string, err error) {
	repo := gitrepo.New(worktree)
	if tree, err = repo.HeadTree(); err != nil {
		return "", "", fmt.Errorf("verifytree: resolve HEAD tree in %s: %w", worktree, err)
	}
	if commit, err = repo.CurrentSHA(); err != nil {
		return "", "", fmt.Errorf("verifytree: resolve HEAD commit in %s: %w", worktree, err)
	}
	return tree, commit, nil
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

// writeRecord writes rec as YAML to the file at path, replacing what the file held.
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
