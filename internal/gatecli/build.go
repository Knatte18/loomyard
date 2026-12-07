// build.go runs the hub's shared build step for `lym gate test`, once per call.
// The build runs inside the slots of the first tier that opts into it,
// and it reports the tiers that a failed build blocks.

package gatecli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
)

// scopeBuild labels the run record of the build step.
const scopeBuild = "build"

// runBuild runs the hub's build command in the build's dir, as a tied child of the platform shell.
// It runs inside the tier holds of run, with env followed by the build's own env, and no word the call gave after `--`.
// Its output passes to the call's stdout and into its log,
// and the build is bounded by its own gate.build.timeout_min counted from now.
// It writes the build's run record, scope form build, for the tier it precedes, and prints its summary line.
// A kernel kill at the session's memory cap adds a line to stderr and the log, and leaves the exit code to decide.
// A build whose shell started is marked done, so no later tier runs it again.
// ok is false when the tier must not run its command.
// The result then holds a refusal when the shell could not start,
// and the build stays undone, so the next tier that opts into it runs it.
// It marks the tier blocked when the build failed or timed out, and records the log path and exit code.
func (e *execution) runBuild(run tierRun, env []string) (result tierResult, ok bool) {
	step := e.cfg.Build
	dir := resolveRunDir(e.request.root, step.Dir)
	timeout := time.Duration(step.TimeoutMin) * e.request.timeoutUnit
	started := time.Now()

	buildCtx, cancel := withTimeoutMin(e.ctx, timeout, elapsedSinceNow(), time.After)
	defer cancel()

	var logBuffer bytes.Buffer
	cmd := gaterun.NewShellChild(buildCtx, step.Command)
	cmd.Dir = dir
	cmd.Env = slices.Concat(env, renderBuildEnv(step))
	cmd.Stdout = io.MultiWriter(e.out, &logBuffer)
	cmd.Stderr = io.MultiWriter(e.out, &logBuffer)
	logger.Info("gate test: spawning the build", "before", tierName(run.number), "dir", dir, "command", step.Command)
	_, carriedCapKilled, runErr := gaterun.RunTiedChild(cmd, e.request.pipeWaitDelay, e.request.niceness, 0, nil)
	exit := exitCodeOf(runErr)
	logger.Info("gate test: the build ended", "before", tierName(run.number), "exit", exit, "error", runErr)
	if errors.Is(runErr, proc.ErrMemoryCap) && e.ctx.Err() == nil {
		return tierResult{refusal: gaterun.ScopeStartRefusal("the build", dir, runErr)}, false
	}
	if cmd.Process == nil && e.ctx.Err() == nil {
		return tierResult{refusal: fmt.Sprintf("gate test: could not start the shell for the build in %s: %v; way forward: make build.dir an existing directory and put the platform shell on PATH, then re-run the same command", dir, runErr)}, false
	}
	e.buildDone = true

	if carriedCapKilled {
		line := gaterun.CarriedCapKillLine("the build", "", configengine.KeyName(reedengine.ConfigSpec().Name, reedengine.PaneMemoryMaxKey))
		logger.Warn("gate test: the kernel killed a process of the build at the session's memory cap", "before", tierName(run.number), "exit", exit)
		logBuffer.WriteString(line + "\n")
		printLine(e.request.stderr, line)
	}

	timedOut := gatecore.TimedOut(gatecore.TimeoutFacts{
		CallCancelled: e.ctx.Err() != nil, CauseIsTimeout: errors.Is(context.Cause(buildCtx), errTimeoutMinPassed), Exit: exit,
	})
	if timedOut {
		exit = 1
		line := gateslot.BuildTimeoutLine(timeout)
		logBuffer.WriteString(line + "\n")
		printLine(e.request.stderr, line)
	}

	end := time.Now()
	record := gateslot.RunRecord{
		Tier: run.number, Command: step.Command, RunDir: dir, ScopeForm: scopeBuild, Slots: run.tier.Slots,
		Start: started, End: end, WallSec: end.Sub(started).Seconds(), ExitCode: exit, TimedOut: timedOut, Outcome: gatecore.RunOutcome(exit), Build: true,
	}
	logPath := e.writeRecord(record, logBuffer.Bytes(), "build")
	printLine(e.request.stderr, gateslot.BuildSummaryLine(record, logPath))
	if exit == 0 {
		return tierResult{}, true
	}
	e.failed = append(e.failed, buildFailedRun(exit, timedOut, logPath, logBuffer.Bytes()))
	e.buildFailure, e.buildExit = logPath, exit
	return tierResult{buildFailed: true}, false
}

// reportBlocked writes the run record of a tier that opts into the failed build and ran no command.
// The record's outcome is failed, with the build's exit code and the build's log as blocked_by.
// It names the tier and the log on stderr, and prints no tier summary line.
// It returns the build's exit code with the tier marked blocked.
func (e *execution) reportBlocked(run tierRun) runEnd {
	now := time.Now()
	record := gateslot.RunRecord{
		Tier: run.number, ScopeForm: run.scopeForm, Slots: run.tier.Slots, GuardStep: run.guardStep,
		WaitStart: now, Start: now, End: now, ExitCode: e.buildExit, Outcome: "failed", BlockedBy: e.buildFailure,
	}
	line := fmt.Sprintf("gate test: %s did not run, since the build failed; see %s", tierName(run.number), e.buildFailure)
	e.writeRecord(record, []byte(line+"\n"), tierName(run.number))
	printLine(e.request.stderr, line)
	if e.request.observer.Ended != nil {
		e.request.observer.Ended(record)
	}
	return runEnd{code: e.buildExit, halt: e.ctx.Err() != nil, ran: true, blocked: true}
}

// buildsFirst reports whether run needs the hub's build before its command:
// it opts into the build and is no guard or vet step.
func buildsFirst(run tierRun) bool {
	return gatecore.PlanBuild(gatecore.BuildFacts{OptsIn: run.tier.SharedBuild, GuardStep: run.guardStep, VetStep: run.vetStep}).Needed
}

// buildPlan returns run's part in the call's shared build, given whether the build has started and whether it failed.
func (e *execution) buildPlan(run tierRun) gatecore.BuildPlan {
	return gatecore.PlanBuild(gatecore.BuildFacts{
		OptsIn: run.tier.SharedBuild, GuardStep: run.guardStep, VetStep: run.vetStep, Done: e.buildDone, Failed: e.buildFailure != "",
	})
}

// buildCommandLine returns the POSIX shell line that does by hand what the build step does.
// It is "" for a hub with no build step.
// anchorRel is the hub's anchor directory relative to a worktree root, where a step with no dir runs.
// from is the directory the user runs the line in, relative to the worktree root too.
// A step with no env that runs in from is its command alone.
func buildCommandLine(step gateslot.BuildStep, anchorRel, from string) string {
	if step.Command == "" {
		return ""
	}
	quote := shell.Posix().Quote
	dir := cmp.Or(step.Dir, anchorRel)
	if !filepath.IsAbs(dir) {
		relative, err := filepath.Rel(from, dir)
		if err != nil {
			panic(fmt.Sprintf("gate test: no path from %q to the build's dir %q: %v", from, dir, err))
		}
		dir = relative
	}
	var setup []string
	if dir != "." {
		setup = append(setup, "cd "+quote(filepath.ToSlash(dir))+" || exit")
	}
	for _, entry := range renderBuildEnv(step) {
		key, value, _ := strings.Cut(entry, "=")
		setup = append(setup, "export "+key+"="+quote(value))
	}
	if len(setup) == 0 {
		return step.Command
	}
	// The subshell keeps the directory and the env out of the user's shell, and they reach every part of the command.
	return "(" + strings.Join(setup, "; ") + "; " + step.Command + ")"
}

// renderBuildEnv returns the build's env as KEY=VALUE entries in key order.
func renderBuildEnv(step gateslot.BuildStep) []string {
	keys := make([]string, 0, len(step.Env))
	for key := range step.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	entries := make([]string, len(keys))
	for i, key := range keys {
		entries[i] = key + "=" + step.Env[key]
	}
	return entries
}
