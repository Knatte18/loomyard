// tierrun.go runs one tier, once or as copies, whose gate slots are already held:
// under its counter and timeout, and with a check for the files it leaves in the worktree.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

// runTier runs the tier of run in ctx with its slots held, once or as copies.
// A request with copiesRun above 0 runs that many copies of the tier side by side, each under the same bounds.
// A run with an invocation fails when it leaves a new untracked, non-ignored file in the worktree.
// A worktree whose untracked files cannot be listed goes unchecked, with a warning on stderr.
// A run with an invocation first prints which variables of the tier's env the session sets to another value.
// The line is printed once, whatever the copies, and heads the result's log.
func runTier(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest) tierResult {
	before, listed, warning := untrackedBeforeRun(run, request)
	return withUncheckedWarning(runTierChecked(ctx, out, run, env, request, before, listed), warning)
}

// runTierChecked runs the tier of run in ctx with its slots held, once or as copies, and fails it on a stray file.
// before is the worktree's untracked, non-ignored files from before the tier's first attempt.
// listed is false when that listing could not be taken, and the run then goes unchecked.
// A caller that reruns the tier passes the same listing to every attempt,
// so a file an earlier attempt left still fails the run.
// A stray file is one the listing did not hold.
// The line naming them goes to stderr and the log, joins the causes and is kept in strayLine.
// The run's exit code turns to 1 when it was passing, and stays otherwise.
// A listing that cannot be taken after the run leaves the result's outcome as it is;
// the warning that the run is not checked then goes to stderr and the log.
func runTierChecked(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest, before map[string]bool, listed bool) tierResult {
	envLine := ""
	if len(run.invocations) > 0 {
		envLine = envOverrideLine(tierName(run.number), renderTierEnv(run.tier), request.sessionEnv)
	}
	if envLine != "" {
		printLine(request.stderr, envLine)
	}
	var result tierResult
	if request.copiesRun > 0 {
		result = runTierCopies(ctx, run, env, request)
	} else {
		result = runTierCommands(ctx, out, run, env, request)
	}
	if envLine != "" && result.refusal == "" {
		result.log = append([]byte(envLine+"\n"), result.log...)
	}
	if !listed || result.refusal != "" {
		return result
	}
	line, err := gaterun.StrayLine(before, request.root, tierName(run.number))
	if err != nil {
		result.log = append(result.log, warnUnchecked(request, tierName(run.number), err)+"\n"...)
		return result
	}
	if line == "" {
		return result
	}
	result.failOnStrayFiles(request.stderr, line)
	return result
}

// runTierCommands runs the tier of run once in ctx with its slots held.
// It prebuilds `lym` when the tier asks and a test the run executes may use it.
// Each invocation's command then runs through the platform shell as a tied child.
// The run stops at the first non-zero exit, bar a run of explicit targets, which goes on over the other targets.
// The tier's gate.tiers.<tier>.timeout_min bounds the prebuild and every invocation together, counted from the call;
// a tier that outlives it has its process tree killed, exits 1 and prints and logs the line saying it timed out.
// env is the environment every command gets, before the tier's own env is added.
// When the resulting GOFLAGS of a tier Go's extras act on carries `-trimpath`, it logs a line saying so.
// That line, logged before the first command, is left in the result's trimpathNote, not printed.
// The tier's own command, and each covered tier's share, gets env with its tier's env and test cache flag.
// A passing invocation that reported no test may print a line naming it to stderr and the log.
// It fails the run when a project it tests was never built, and the line is then among the causes.
// A failed run prints and logs each run-level message its test results files report, such as a test host crash.
// It counts each among the causes.
// A run with no invocation passes at once with nothing discovered.
func runTierCommands(ctx context.Context, out io.Writer, run tierRun, env []string, request testRequest) tierResult {
	started := time.Now()
	timeout := tierTimeout(run, request)

	var logBuffer bytes.Buffer
	counter, err := newCounter(run.tier.Counter, io.MultiWriter(out, &logBuffer))
	if err != nil {
		return tierResult{refusal: fmt.Sprintf("gate test: %v; way forward: fix the counter of %s with \"lym config gate\" from the prime%s", err, tierName(run.number), roleClause)}
	}

	tierCtx, cancel := withTimeoutMin(ctx, timeout, elapsedSinceNow(), time.After)
	defer cancel()

	tierEnv := slices.Concat(env, renderTierEnv(run.tier))
	trimpathNote := ""
	if len(run.invocations) > 0 && run.getsGoNotices(request) {
		trimpathNote = trimpathLine(tierName(run.number), tierEnv)
	}
	if trimpathNote != "" {
		logBuffer.WriteString(trimpathNote + "\n")
	}
	notice := func(line string) {
		logBuffer.WriteString(line + "\n")
		printLine(request.stderr, line)
	}
	lastQuiet := ""
	quiet := quietWatch(request, tierName(run.number), counter, counterKindOf(run.tier).repeatsRunning, localCommandsClause,
		func(line string) { lastQuiet = line })
	end, refusal := runInvocations(tierCtx, run, counter, env, request, quiet, notice)
	if refusal != "" {
		return tierResult{refusal: refusal, tentRefused: end.tentRefused}
	}
	end.started, end.timeout, end.trimpathNote, end.lastQuiet = started, timeout, trimpathNote, lastQuiet
	end.timedOut = gatecore.TimedOut(gatecore.TimeoutFacts{
		CallCancelled: ctx.Err() != nil, CauseIsTimeout: errors.Is(context.Cause(tierCtx), errTimeoutMinPassed), Exit: end.exit,
	})
	result := finishTierRun(run, request, counter, end, &logBuffer)
	result.record.Tent = request.tents.of(run.number) != nil && len(end.commands) > 0
	return result
}

// guardStepRun returns the guard step of one tier group for the module at moduleDir.
// The step runs the command of the tier numbered number, with the guard packages of guards as {targets}.
// Its {args} are the call's own words followed by `-run '^(<names>)$'`.
func guardStepRun(cfg gateslot.Config, moduleDir string, number int, guards map[string][]string, request testRequest) (tierRun, error) {
	tier, err := cfg.Tier(number)
	if err != nil {
		return tierRun{}, fmt.Errorf("gate test: %w", err)
	}
	packages, args := gatecore.GuardStepArgs(guards, request.args)
	return tierRun{
		number:      number,
		tier:        tier,
		scopeForm:   scopeGuard,
		invocations: []invocation{{dir: moduleDir, targets: packages}},
		args:        args,
		guardStep:   true,
	}, nil
}

// resolveRunDir returns dir as an absolute path: itself when absolute, else joined to root.
func resolveRunDir(root, dir string) string {
	if filepath.IsAbs(dir) {
		return dir
	}
	return filepath.Join(root, dir)
}

// printLine writes line and a newline to w, doing nothing for a nil w.
func printLine(w io.Writer, line string) {
	if w == nil {
		return
	}
	if _, err := io.WriteString(w, line+"\n"); err != nil {
		logger.Warn("gate test: could not write a line to stderr", "cause", err)
	}
}
