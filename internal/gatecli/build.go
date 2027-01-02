// build.go runs the tiers' shared build steps for the test gate, each distinct step once per call.
// A build runs inside the slots of the first tier that opts into it,
// and it reports the tiers that a failed build blocks.

package gatecli

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// scopeBuild labels the run record of the build step.
const scopeBuild = "build"

// buildAttempt is one run of a build command: its run record and its output.
type buildAttempt struct {
	record gateslot.RunRecord
	log    []byte
	// tentRefused is set when no tent started for the build, so its command never ran.
	tentRefused bool
}

// buildOutcome is how a build step of the call ended.
type buildOutcome struct {
	// name is the step's name as the tier that ran it declares it.
	name string
	// failureLog is the build's log path once it failed or timed out, empty for a build that passed.
	failureLog string
	// exit is the build's exit code.
	exit int
	// unjudged is the reason of a build that did not find a program it needs, empty for a build that ended otherwise.
	unjudged []gateslot.Unjudged
}

// buildOutcome returns how the build step of run's tier ended, and whether it has run in the call.
func (e *execution) buildOutcome(run tierRun) (buildOutcome, bool) {
	defer e.shared.hold()()
	built, done := e.builds[e.cfg.BuildOf(run.tier).ID()]
	return built, done
}

// runBuild runs the build command of run's tier, with env followed by the build's own env.
// The command gets no word the call gave after `--`, and runs in the build's directory.
// Each run of it is bounded by the build's own timeout_min, counted from its start.
// Its output goes to the call's output and to the build's log.
// Each run is recorded and summarized.
// A build whose shell started is marked done, so no later tier with the same build runs it again.
// A build the toolchain crashes runs once more after the call's rerun delay, and that rerun's result is the build's.
// ok is true when the build passed, so run may run its command.
// When ok is false, result holds the outcome for the tier.
// A build that failed or timed out blocks the tiers that opt into it, and records its log path and exit code.
// A build that never started stays undone for the next tier that opts into it.
func (e *execution) runBuild(run tierRun, env []string) (result tierResult, ok bool) {
	attempt, refusal := e.attemptBuild(run, env, nil)
	if refusal != "" {
		return tierResult{refusal: refusal, tentRefused: attempt.tentRefused}, false
	}
	attempt.record.RunnerCrash = e.buildCrash(attempt.record)
	logPath := e.recordBuild(attempt)
	if attempt.record.RunnerCrash != "" {
		if again, rerun := e.rerunCrashedBuild(run, env, attempt.record); rerun {
			attempt, logPath = again, e.recordBuild(again)
		}
	}
	step := e.cfg.BuildOf(run.tier)
	built := buildOutcome{name: step.Name(), exit: attempt.record.ExitCode}
	if built.exit != 0 {
		built.failureLog = logPath
		built.unjudged = lackedProgram(e.missingToolchainOf(run, attempt.record, attempt.log))
		e.failed = append(e.failed, buildFailedRun(built.name, built.exit, attempt.record.TimedOut, logPath, attempt.log))
	}
	e.builtHere = true
	defer e.shared.hold()()
	if e.builds == nil {
		e.builds = map[gateslot.BuildID]buildOutcome{}
	}
	e.builds[step.ID()] = built
	return tierResult{buildFailed: built.exit != 0}, built.exit == 0
}

// buildCrash returns the name of the crash signal that ended the build of record, and "" for any other end.
// A build of a cancelled call reports none, since the cancellation's kill ended it.
func (e *execution) buildCrash(record gateslot.RunRecord) string {
	if e.ctx.Err() != nil {
		return ""
	}
	return crashSignalOf(record.ExitCode)
}

// rerunCrashedBuild runs the build before run once more, after the call's rerun delay.
// The line announcing the rerun goes to stderr and opens the rerun's log.
// The rerun's record is marked a rerun, and names its own crash signal when it crashed too.
// It reports whether the rerun ran; when it did not, the crash stands.
func (e *execution) rerunCrashedBuild(run tierRun, env []string, crashed gateslot.RunRecord) (buildAttempt, bool) {
	line := fmt.Sprintf("gate test: the build before %s crashed (exit %d, %s), which judges no code; running it once more in %s",
		tierName(run.number), crashed.ExitCode, crashed.RunnerCrash, e.request.rerunDelay)
	printLine(e.request.stderr, line)
	logger.Warn("gate test: rerunning a crashed build", "before", tierName(run.number), "signal", crashed.RunnerCrash, "delay", e.request.rerunDelay)
	timer := time.NewTimer(e.request.rerunDelay)
	defer timer.Stop()
	select {
	case <-e.ctx.Done():
		return buildAttempt{}, false
	case <-timer.C:
	}
	again, refusal := e.attemptBuild(run, env, []byte(line+"\n"))
	if refusal != "" {
		logger.Warn("gate test: the crashed build's rerun could not start, so the crash stands", "before", tierName(run.number), "refusal", refusal)
		printLine(e.request.stderr, fmt.Sprintf("gate test: the rerun of the build before %s could not start, so its crash stands: %s", tierName(run.number), refusal))
		return buildAttempt{}, false
	}
	again.record.Rerun = true
	again.record.RunnerCrash = e.buildCrash(again.record)
	return again, true
}

// recordBuild writes the run record of attempt, prints its summary line and returns the path of its log.
func (e *execution) recordBuild(attempt buildAttempt) string {
	logPath := e.writeRecord(attempt.record, attempt.log, "build")
	printLine(e.request.stderr, gateslot.BuildSummaryLine(attempt.record, logPath))
	return logPath
}

// attemptBuild runs the build command of run's tier once before run, with preface opening its log.
// The build runs where run does, in a tent or outside, and env is the environment of a command there.
// It returns how the build ended, or a refusal in place of the outcome.
func (e *execution) attemptBuild(run tierRun, env []string, preface []byte) (buildAttempt, string) {
	step := e.cfg.BuildOf(run.tier)
	dir := resolveRunDir(e.request.root, step.Dir)
	timeout := time.Duration(step.TimeoutMin) * e.request.timeoutUnit
	started := time.Now()

	elapsed, after := elapsedSinceNow(), time.After
	if e.buildClock != nil {
		elapsed, after = e.buildClock()
	}
	buildCtx, cancel := withTimeoutMin(e.ctx, timeout, elapsed, after)
	defer cancel()

	var logBuffer bytes.Buffer
	logBuffer.Write(preface)
	buildEnv := slices.Concat(env, renderBuildEnv(step))
	cmd := gaterun.NewShellChild(buildCtx, step.Command)
	cmd.Dir = dir
	cmd.Env = buildEnv
	output := io.MultiWriter(e.out, &logBuffer)
	cmd.Stdout, cmd.Stderr = output, output
	logger.Info("gate test: spawning the build", "before", tierName(run.number), "dir", dir, "command", step.Command)
	tent := e.request.tents.of(run.number)
	stay, runErr := tent.Enter(buildCtx, cmd)
	carriedCapKilled := false
	if runErr == nil {
		_, carriedCapKilled, runErr = gaterun.RunTiedChild(cmd, e.request.pipeWaitDelay, e.request.niceness, 0, nil)
		runErr = stay.End(runErr)
	}
	exit := gaterun.TierExitCode(runErr)
	logger.Info("gate test: the build ended", "before", tierName(run.number), "exit", exit, "error", runErr)
	if tentrun.IsRefusal(runErr) {
		return buildAttempt{tentRefused: true}, tentRefusal("the "+step.Name()+" for "+tierName(run.number), runErr)
	}
	if errors.Is(runErr, proc.ErrMemoryCap) && e.ctx.Err() == nil {
		return buildAttempt{}, gaterun.ScopeStartRefusal("the "+step.Name(), dir, runErr)
	}
	if cmd.Process == nil && buildCtx.Err() == nil {
		return buildAttempt{}, fmt.Sprintf("gate test: could not start the shell for the %s in %s: %v; way forward: make %s.dir an existing directory and put the platform shell on PATH, then re-run the same command", step.Name(), dir, runErr, step.KeyName())
	}

	if carriedCapKilled {
		line := gaterun.CarriedCapKillLine("the "+step.Name(), "", configengine.KeyName(reedengine.ConfigSpec().Name, reedengine.PaneMemoryMaxKey))
		logger.Warn("gate test: the kernel killed a process of the build at the session's memory cap", "before", tierName(run.number), "exit", exit)
		logBuffer.WriteString(line + "\n")
		printLine(e.request.stderr, line)
	}

	timedOut := gatecore.TimedOut(gatecore.TimeoutFacts{
		CallCancelled: e.ctx.Err() != nil, CauseIsTimeout: errors.Is(context.Cause(buildCtx), errTimeoutMinPassed), Exit: exit,
	})
	if timedOut {
		exit = 1
		line := gateslot.BuildTimeoutLine(step, timeout)
		logBuffer.WriteString(line + "\n")
		printLine(e.request.stderr, line)
	}

	end := time.Now()
	record := gateslot.RunRecord{
		Tier: run.number, Command: step.Command, RunDir: dir, ScopeForm: scopeBuild, Slots: run.tier.Slots,
		Start: started, End: end, WallSec: end.Sub(started).Seconds(), ExitCode: exit, TimedOut: timedOut, Outcome: gatecore.RunOutcome(exit), Build: true,
		Tent: tent != nil,
	}
	return buildAttempt{record: record, log: logBuffer.Bytes()}, ""
}

// reportBlocked writes the run record of a tier whose own opted-in build failed, so it ran no command.
// The record's outcome is failed, with the build's exit code and the build's log as blocked_by.
// It names the tier and the log on stderr, and prints no tier summary line.
// It returns the build's exit code with the tier marked blocked.
func (e *execution) reportBlocked(run tierRun) runEnd {
	now := time.Now()
	built, _ := e.buildOutcome(run)
	record := gateslot.RunRecord{
		Tier: run.number, ScopeForm: run.scopeForm, Slots: run.tier.Slots, GuardStep: run.guardStep,
		WaitStart: now, Start: now, End: now, ExitCode: built.exit, Outcome: "failed", BlockedBy: built.failureLog,
	}
	line := fmt.Sprintf("gate test: %s did not run, since the %s failed; see %s", tierName(run.number), built.name, built.failureLog)
	e.writeRecord(record, []byte(line+"\n"), tierName(run.number))
	printLine(e.request.stderr, line)
	if e.request.observer.Ended != nil {
		e.request.observer.Ended(record)
	}
	return runEnd{code: built.exit, halt: e.ctx.Err() != nil, ran: true, blockedBy: built.name, unjudged: built.unjudged}
}

// buildsFirst reports whether run needs its tier's build before its command:
// it opts into the build and is no guard or vet step.
func buildsFirst(run tierRun) bool {
	return gatecore.PlanBuild(gatecore.BuildFacts{OptsIn: run.tier.SharedBuild, GuardStep: run.guardStep, VetStep: run.vetStep}).Needed
}

// buildPlan returns run's part in its tier's shared build, given whether the build has started and whether it failed.
func (e *execution) buildPlan(run tierRun) gatecore.BuildPlan {
	built, done := e.buildOutcome(run)
	return gatecore.PlanBuild(gatecore.BuildFacts{
		OptsIn: run.tier.SharedBuild, GuardStep: run.guardStep, VetStep: run.vetStep, Done: done, Failed: built.failureLog != "",
	})
}

// farmBuildKey returns the name the farm keeps the call's build of step under.
// It is the call's id with a digest of the step.
func (e *execution) farmBuildKey(step gateslot.BuildStep) string {
	id := step.ID()
	sum := sha256.Sum256([]byte(id.Command + "\x00" + id.Dir))
	return e.callID + "-" + hex.EncodeToString(sum[:8])
}

// languageBuildLine returns the POSIX shell line of the first build step of the hub's language row named row.
// It is empty when the row has none.
// anchorRel is the hub's anchor directory relative to a worktree root.
// from is the directory the user runs the line in, relative to the worktree root too.
func languageBuildLine(cfg gateslot.Config, row, anchorRel, from string) string {
	builds := cfg.LanguageBuilds(row)
	if len(builds) == 0 {
		return ""
	}
	return buildCommandLine(builds[0], anchorRel, from)
}

// buildCommandLine returns the POSIX shell line that does by hand what the build step does.
// anchorRel is the hub's anchor directory relative to a worktree root, where a step with no dir runs.
// from is the directory the user runs the line in, relative to the worktree root too.
// A step with no env that runs in from is its command alone.
func buildCommandLine(step gateslot.BuildStep, anchorRel, from string) string {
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
