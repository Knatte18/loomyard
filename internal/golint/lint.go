// lint.go runs the pinned golangci-lint over the changed packages of a worktree and reads its answer.

package golint

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gocmdenv"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// The files at the root of a worktree that say what is judged, and with which version of the program.
const (
	ConfigFile = ".golangci.yml"
	ModFile    = ".golangci.mod"
)

// ErrProgramMissing is in the error of a machine that cannot start the pinned program.
var ErrProgramMissing = errors.New("this machine lacks the " + program)

// WayForward is the fix a finding calls for.
const WayForward = "fix each named line: give a call that can wait the form that takes a context, with a deadline; " +
	"where the finding is wrong for the line, such as a process that must outlive its starter, " +
	"end the line with `//nolint:<linter> // <reason>`"

const (
	// program is the name of the tool that ModFile pins.
	program = "golangci-lint"
	// sumFile holds the checksums of what ModFile pins.
	sumFile = ".golangci.sum"
	// runTimeout bounds one run of the program, the build of a program not yet built included.
	runTimeout = 15 * time.Minute
	// pipeWait bounds the wait for the output of a run that has ended.
	pipeWait = 10 * time.Second
	// slotSite names the lint in its slot holder record and its wait record.
	slotSite = "go lint"
	// diffFilterWarning is in the program's warning that it could not filter its findings to the changed lines.
	diffFilterWarning = "by diff processor"
)

// Request says what to lint, and under which limits of the hub.
type Request struct {
	// Worktree is the absolute root of the worktree.
	Worktree string
	// Base is the commit whose later changes are judged; empty is HEAD.
	Base string
	// Slots is the pool the lint takes one slot of; nil runs it with no slot.
	Slots *gateslot.Pool
	// Limits are the limits used when those of Slots do not read; the zero value means none.
	Limits gateslot.Limits
	// Priority is the rank the lint waits for its slot with.
	Priority gateslot.Priority
	// WaitDir is the directory of the wait record, used only with Slots.
	WaitDir string
	// Tent returns the tent the program runs in, or nil for none; a nil Tent runs it outside a tent.
	Tent func() (*tentrun.Tent, error)
}

// Lint returns one line per finding on the lines request's worktree changed, by module and then in the program's order.
// Each line opens with the file's worktree-relative path and the line number.
// A worktree that changed no Go file starts no program and takes no slot.
func Lint(ctx context.Context, request Request) ([]string, error) {
	request.Base = cmp.Or(request.Base, "HEAD")
	packages, err := changedPackages(ctx, request.Worktree, request.Base)
	if err != nil || len(packages) == 0 {
		return nil, err
	}
	for _, name := range []string{ConfigFile, ModFile} {
		if _, err := os.Stat(filepath.Join(request.Worktree, name)); err != nil {
			return nil, fmt.Errorf("golint: the go lint needs %s and %s at the root of the worktree: %w; "+
				"way forward: add the file, or take the go lint off the gate key", ConfigFile, ModFile, err)
		}
	}

	lease, parallel, err := request.holdSlot(ctx)
	if err != nil {
		return nil, err
	}
	if lease != nil {
		defer func() {
			if err := lease.Release(); err != nil {
				logger.Warn("golint: release the gate slot", "worktree", request.Worktree, "error", err)
			}
		}()
	}
	var tent *tentrun.Tent
	if request.Tent != nil {
		if tent, err = request.Tent(); err != nil {
			return nil, fmt.Errorf("golint: read the gate tent: %w", err)
		}
	}
	runner := toolRunner{
		worktree: request.Worktree, tent: tent, parallel: parallel,
		env: gateslot.HolderEnv(gocmdenv.LocalReadOnly(tent.Environ()), lease, parallel),
	}

	var findings []string
	for _, module := range slices.Sorted(maps.Keys(packages)) {
		found, err := runner.lintModule(ctx, module, packages[module], request.Base)
		if err != nil {
			return nil, err
		}
		findings = append(findings, found...)
	}
	return findings, nil
}

// holdSlot takes one slot of the pool, waiting until one frees or ctx ends, and returns the pool's parallel limit too.
// The lease is nil without a pool, and inside the slot of an enclosing run.
func (r Request) holdSlot(ctx context.Context) (*gateslot.Lease, int, error) {
	if r.Slots == nil {
		return nil, 0, nil
	}
	limits, err := r.Slots.Limits()
	if err != nil {
		if r.Limits == (gateslot.Limits{}) {
			return nil, 0, fmt.Errorf("golint: read the gate limits: %w", err)
		}
		logger.Warn("golint: the gate limits did not read, so the lint keeps those it was given", "worktree", r.Worktree, "error", err)
		limits = r.Limits
	}
	if inherited := os.Getenv(gateslot.InheritEnv); inherited != "" && r.Slots.Inherited(inherited) {
		return nil, limits.Tier0Parallel, nil
	}
	waitPath, err := gateslot.WriteWait(r.WaitDir, gateslot.Wait{Site: slotSite, PID: os.Getpid(), Started: time.Now()})
	if err != nil {
		logger.Warn("golint: could not write the gate wait record", "worktree", r.Worktree, "error", err)
	} else {
		defer os.Remove(waitPath)
	}
	lease, err := r.Slots.Acquire(ctx, gateslot.Holder{Worktree: r.Worktree, Site: slotSite, Priority: r.Priority})
	if err != nil {
		return nil, 0, fmt.Errorf("golint: acquire a gate slot: %w", err)
	}
	return lease, limits.Tier0Parallel, nil
}

// toolRunner runs the pinned program for one worktree.
type toolRunner struct {
	worktree string
	// tent is the tent the program runs in, nil for none.
	tent *tentrun.Tent
	// env is the whole environment of a run, less its PWD.
	env []string
	// parallel caps the CPUs of a run; 0 sets no cap.
	parallel int
}

// answer is the part of the program's JSON report that is read.
type answer struct {
	Issues []struct {
		FromLinter string
		Text       string
		Pos        struct {
			Filename string
			Line     int
		}
	}
	Report struct {
		Error    string
		Warnings []struct{ Text string }
	}
}

// lintModule returns the findings on the lines changed since base in the package directories dirs.
// module is worktree-relative, and dirs are relative to it.
func (r toolRunner) lintModule(ctx context.Context, module string, dirs []string, base string) ([]string, error) {
	args := []string{
		"run", "--config", filepath.Join(r.worktree, ConfigFile), "--new-from-rev", base,
		"--allow-parallel-runners", "--show-stats=false", "--output.json.path=stdout",
		// The program keeps the bound itself too, since it can outlive a killed process that started it.
		"--timeout", runTimeout.String(),
	}
	if r.parallel > 0 {
		args = append(args, "--concurrency", strconv.Itoa(r.parallel))
	}
	for _, dir := range dirs {
		args = append(args, "./"+dir)
	}
	stdout, stderr, runErr := r.runProgram(ctx, module, args...)
	if tentrun.IsRefusal(runErr) || ctx.Err() != nil {
		return nil, didNotEnd(cmp.Or(runErr, ctx.Err()))
	}

	var report answer
	if err := json.NewDecoder(bytes.NewReader(stdout)).Decode(&report); err != nil {
		if _, said, err := r.runProgram(ctx, module, "version"); err != nil {
			if tentrun.IsRefusal(err) || ctx.Err() != nil {
				return nil, didNotEnd(err)
			}
			return nil, r.startError(ctx, base, said, err)
		}
		return nil, fmt.Errorf("golint: %s gave no report: %w: %s", program, cmp.Or(runErr, err), stderr)
	}
	// The program exits non-zero for findings as well, so the report tells a failure apart.
	if report.Report.Error != "" || runErr != nil && len(report.Issues) == 0 {
		return nil, fmt.Errorf("golint: %s failed in %s: %s", program, module, cmp.Or(report.Report.Error, stderr))
	}
	// A diff filter that fails keeps every finding, those on older lines too, and the program only warns.
	for _, warning := range report.Report.Warnings {
		if strings.Contains(warning.Text, diffFilterWarning) {
			return nil, fmt.Errorf("golint: %s could not tell the changed lines from the old ones in %s: %s", program, module, warning.Text)
		}
	}
	findings := make([]string, len(report.Issues))
	for i, issue := range report.Issues {
		// The program gives a path relative to its config file, which stands at the root, and not to the module.
		findings[i] = fmt.Sprintf("%s:%d: %s (%s)",
			filepath.ToSlash(issue.Pos.Filename), issue.Pos.Line, issue.Text, issue.FromLinter)
	}
	return findings, nil
}

// didNotEnd returns the error of a run that cause kept from its end.
func didNotEnd(cause error) error {
	return fmt.Errorf("golint: %s did not run to its end: %w", program, cause)
}

// startError returns the error of a pinned program that go cannot start.
// said is what go wrote, and cause how it ended.
// The machine is at fault, and the error holds ErrProgramMissing, unless the changes since base edit the pin.
func (r toolRunner) startError(ctx context.Context, base, said string, cause error) error {
	changed, err := impactset.ChangedPaths(ctx, r.worktree, base)
	if err != nil {
		return err
	}
	if slices.Contains(changed, ModFile) || slices.Contains(changed, sumFile) {
		return fmt.Errorf("golint: go could not start the %s that %s pins, which the change edits: %w: %s; "+
			"way forward: correct %s and %s until `go tool -modfile=%s %s version` runs",
			program, ModFile, cause, said, ModFile, sumFile, ModFile, program)
	}
	return fmt.Errorf("golint: %w that %s pins, and go could not fetch or build it: %w: %s; "+
		"way forward: run `go tool -modfile=%s %s version` in %s once, with the network up",
		ErrProgramMissing, ModFile, cause, said, ModFile, program, r.worktree)
}

// runProgram runs the program with args in the module at the worktree-relative directory module.
// It returns the standard output, the trimmed standard error and how the run ended.
func (r toolRunner) runProgram(ctx context.Context, module string, args ...string) (stdout []byte, stderr string, err error) {
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	words := slices.Concat([]string{"tool", "-modfile=" + filepath.Join(r.worktree, ModFile), program}, args)
	cmd := exec.CommandContext(ctx, "go", words...)
	cmd.Dir = filepath.Join(r.worktree, filepath.FromSlash(module))
	cmd.Env = append(slices.Clone(r.env), "PWD="+cmd.Dir)
	cmd.WaitDelay = pipeWait
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	logger.Info("golint: spawning the linter", "dir", cmd.Dir, "args", args)
	stay, err := r.tent.Enter(ctx, cmd)
	if err == nil {
		// A tied start kills the whole process group when ctx ends, and the started process when this one dies.
		tied, startErr := proc.StartTied(cmd)
		if startErr == nil {
			startErr = tied.Wait()
		}
		err = stay.End(startErr)
	}
	logger.Info("golint: the linter ended", "dir", cmd.Dir, "error", err)
	// ErrWaitDelay means the run exited 0 and only a program it left behind still held the output.
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("stopped after at most %s: %w", runTimeout, err)
	}
	return out.Bytes(), strings.TrimSpace(errOut.String()), err
}
