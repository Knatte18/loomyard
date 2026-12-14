// brokerrun.go implements loom's hidden `broker-run` verb, the host runner of one brokered start or relaunch.
// It reads the run directory the broker wrote, runs the request's kind whole, and records the run's result there.

package loomcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/strandbroker"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/webstercli"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// The outcomes a brokered run's result records.
// A run a shuttle session ran records that session's own outcome instead.
const (
	brokerOutcomeDone   = string(shuttleengine.OutcomeDone)
	brokerOutcomeFailed = "failed"
)

// failedRun builds the result of a run that ended with the failure the format and arguments describe.
func failedRun(format string, args ...any) strandbroker.RunResult {
	return strandbroker.RunResult{Outcome: brokerOutcomeFailed, Error: fmt.Sprintf(format, args...)}
}

// brokerRunCmd builds the hidden `broker-run` subcommand, which the broker spawns detached outside every tent.
func (c *loomCLI) brokerRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:         strandbroker.RunnerVerb + " <run-directory>",
		Hidden:      true,
		Short:       "hold one brokered strand start or relaunch and record its result (spawned by the strand broker)",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `broker-run is the host runner of one brokered strand start or relaunch, spawned by the
strand broker. It reads the request and prompt in the broker run directory it is given, runs the
request's kind whole, and always records the run's result in that directory, a refusal included,
so a caller joining the run reads how it ended.

It exits 0 once the result is written, and 1 when the result itself cannot be written.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			dir := args[0]
			var result strandbroker.RunResult
			request, prompt, err := strandbroker.ReadRunRequest(dir)
			if err != nil {
				result = failedRun("%v", err)
			} else {
				result = c.runBrokered(cmd.Context(), dir, request, prompt)
			}
			if err := strandbroker.WriteRunResult(dir, result); err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(cmd.OutOrStdout(), err.Error()))
				return nil
			}
			output.Ok(cmd.OutOrStdout(), map[string]any{"outcome": result.Outcome})
			return nil
		},
	}
}

// runBrokered runs the request's kind whole for its target worktree and answers how the run ended.
// dir is the broker run directory, where an ungated start records its strand.
// A failure of any step is the failed result and never an error, since the caller records the result either way.
// It refuses, before the kind runs, when no tenter is found.
// So no ungated start, account relaunch or replay launches a session outside tenter.
func (c *loomCLI) runBrokered(ctx context.Context, dir string, request strandbroker.RunRequest, prompt string) strandbroker.RunResult {
	location, err := lymcwd.NamedWorktree(request.Hub, request.Worktree)
	if err == nil {
		// NamedWorktree builds the location without reading the worktree, so a worktree that is gone shows only here.
		_, err = os.Stat(location.AnchorPath())
	}
	if err != nil {
		return failedRun("resolve the target worktree %q of the hub at %s: %v; way forward: start the run again from a worktree of that hub", request.Worktree, request.Hub, err)
	}
	if tenting.Look() == "" {
		tentingKey := configengine.KeyName(shuttleengine.ConfigSpec().Name, shuttleengine.TentingKey)
		return failedRun("%s; way forward: restart creel's daemon from a host shell once the running lym binary's path resolves, or turn %s off", tenting.Absence(), tentingKey)
	}
	// The refusal envelopes the kinds' restart checks write record an exit code on the context they are given.
	// The verb's own exit code says only whether the result was written, so those checks get a context with none.
	quiet := context.Background()
	switch {
	case request.Kind == strandbroker.KindWebster:
		return runBrokeredWebster(location)
	case request.Kind == strandbroker.KindLoomStep:
		return c.runBrokeredLoomStep(ctx, location, request.Attempt)
	case request.Kind == strandbroker.KindLoomArbiter:
		return c.runBrokeredLoomArbiter(location, request.Envelope, request.Report)
	case request.Kind == strandbroker.KindLoomDriver:
		return c.runBrokeredLoomDriver(quiet, location)
	case request.Kind == strandbroker.KindFabricMerge:
		result := runBrokeredFabricMerge(location, request.Step, request.Paths)
		logHostOperation(request, "step", request.Step, result)
		return result
	case request.Kind == strandbroker.KindWebsterReset:
		result := runBrokeredWebsterReset(location, request.Batch)
		logHostOperation(request, "batch", request.Batch, result)
		return result
	case request.Kind != "":
		return failedRun("the gated kind %q is not one the runner knows; way forward: start the run again with a kind the broker lists", request.Kind)
	case request.Relaunch == strandbroker.RelaunchLoomResume:
		return c.runBrokeredLoomResume(quiet, location, request.TargetGUID)
	case request.Relaunch == strandbroker.RelaunchReplay:
		return c.runBrokeredReplay(location, request.TargetGUID)
	case request.Relaunch == strandbroker.RelaunchAccount:
		return c.runBrokeredAccount(location, request.TargetGUID)
	case request.Relaunch != "":
		return failedRun("the relaunch kind %q is not one the runner knows; way forward: relaunch again with replay, account or loom-resume", request.Relaunch)
	}
	return c.runBrokeredUngatedStart(location, dir, request, prompt)
}

// runBrokeredWebster runs webster's run of the target worktree and commits its records, as `lym webster run` does.
func runBrokeredWebster(location *lymcwd.Location) strandbroker.RunResult {
	result, err := webstercli.RunAndSync(location)
	if err != nil {
		return failedRun("%v", err)
	}
	answer, err := json.Marshal(map[string]any{
		"outcome":       result.Outcome,
		"stuck_reason":  result.StuckReason,
		"batches_done":  result.BatchesDone,
		"summary_title": result.SummaryTitle,
	})
	if err != nil {
		return failedRun("encode webster's result: %v", err)
	}
	return websterRunResult(result, answer)
}

// runBrokeredFabricMerge runs one step of a merge in the target worktree for a confined session.
// The step is one of the broker's merge steps, and paths are those of a stage step.
// The answer carries the merge envelope's fields, and a merge that conflicts is a done run that names its conflicts.
// Its git creates no reflog, since it writes a tree the confined session can plant a link in.
func runBrokeredFabricMerge(location *lymcwd.Location, step string, paths []string) strandbroker.RunResult {
	restore := gitexec.StopReflogs()
	defer restore()

	var merge func(*lymcwd.Location) (fabriclayout.MergeResult, error)
	switch step {
	case strandbroker.MergeStepStage:
		if _, err := fabricengine.HostMergeStage(location, paths); err != nil {
			return failedRun("%v", err)
		}
		return answeredRun(map[string]any{"staged": paths})
	case strandbroker.MergeStepIn:
		merge = fabricengine.HostMergeIn
	case strandbroker.MergeStepContinue:
		merge = fabricengine.HostMergeContinue
	case strandbroker.MergeStepAbort:
		merge = fabricengine.HostMergeAbort
	default:
		return failedRun("the merge step %q is not one the runner knows; way forward: start the run again with merge-in, merge-stage, merge --continue or merge --abort", step)
	}
	merged, err := merge(location)
	if err != nil {
		failure := failedRun("%v", err)
		// A refused continue still knows its unresolved paths, which the tented verb prints as the in-process one does.
		if len(merged.Conflicts) > 0 {
			failure.Answer = answeredRun(map[string]any{"unresolved": merged.Conflicts}).Answer
		}
		return failure
	}
	return answeredRun(map[string]any{
		"conflicts":          merged.Conflicts,
		"committed":          merged.Committed,
		"already_up_to_date": merged.AlreadyUpToDate,
	})
}

// answeredRun builds the result of a done run whose answer is fields.
func answeredRun(fields map[string]any) strandbroker.RunResult {
	answer, err := json.Marshal(fields)
	if err != nil {
		return failedRun("encode the run's answer: %v", err)
	}
	return strandbroker.RunResult{Outcome: brokerOutcomeDone, Answer: answer}
}

// runBrokeredWebsterReset resets the target worktree's webster run to the report head of batch for a confined session.
// The answer is the reset's envelope, on a failed reset too.
// Its git creates no reflog, since it writes a tree the confined session can plant a link in.
func runBrokeredWebsterReset(location *lymcwd.Location, batch int) strandbroker.RunResult {
	restore := gitexec.StopReflogs()
	defer restore()

	envelope, err := webstercli.ResetForTent(location, batch)
	if err != nil {
		failure := failedRun("%v", err)
		failure.Answer = envelope
		return failure
	}
	return strandbroker.RunResult{Outcome: brokerOutcomeDone, Answer: envelope}
}

// logHostOperation logs the one line that names an operation served on the host and how it ended.
// detailKey and detail name what the request's kind was asked to do.
func logHostOperation(request strandbroker.RunRequest, detailKey string, detail any, result strandbroker.RunResult) {
	logger.Info("loom: served a confined session's operation on the host",
		"starter", request.Starter, "kind", request.Kind, detailKey, detail, "outcome", result.Outcome, "error", result.Error)
}

// websterRunResult builds the result of a webster run from its outcome and its encoded answer.
// A gated run records its verify gate's verdict, "pass" or "fail"; a run with no gate records none.
func websterRunResult(result websterengine.RunResult, answer []byte) strandbroker.RunResult {
	recorded := strandbroker.RunResult{Outcome: result.Outcome, Answer: answer}
	switch {
	case result.Gate == nil:
	case result.Gate.Passed:
		recorded.GateVerdict = strandbroker.GateVerdictPass
	default:
		recorded.GateVerdict = strandbroker.GateVerdictFail
	}
	return recorded
}

// armFor arms the CLI for the target worktree's self run with verb, as the pre-run arms the invoked verb.
// An arm that fails is the failed result, which carries the arm's refusal.
func (c *loomCLI) armFor(location *lymcwd.Location, verb string) (strandbroker.RunResult, bool) {
	return c.armForRecipe(location, verb, true)
}

// armForRecipe is armFor with the loom-only recipe refusals on or off.
func (c *loomCLI) armForRecipe(location *lymcwd.Location, verb string, servesLoomOnly bool) (strandbroker.RunResult, bool) {
	armed, err := c.armServing(location.AnchorPath(), verb, nil, servesLoomOnly)
	if err != nil {
		return failedRun("%v", err), false
	}
	*c.spec = armed
	return strandbroker.RunResult{}, true
}

// runBrokeredLoomStep runs one --until-stop step of the target run with the arbiter attempt it consumes.
// The envelope the step prints is the answer.
func (c *loomCLI) runBrokeredLoomStep(ctx context.Context, location *lymcwd.Location, attempt int) strandbroker.RunResult {
	if refused, ok := c.armFor(location, "step"); !ok {
		return refused
	}
	arbiterAttempt := ""
	if attempt > 0 {
		arbiterAttempt = strconv.Itoa(attempt)
	}
	envelope, err := c.driverStep(ctx, arbiterAttempt)
	if err != nil {
		return failedRun("loom step: %v; way forward: read the run with `lym loom status` and start the step again", err)
	}
	return strandbroker.RunResult{Outcome: brokerOutcomeDone, Answer: envelope}
}

// runBrokeredLoomArbiter settles the target run's stop over its stop envelope and the driver's report.
// It answers the arbiter's envelope.
func (c *loomCLI) runBrokeredLoomArbiter(location *lymcwd.Location, envelopePath, reportPath string) strandbroker.RunResult {
	if refused, ok := c.armFor(location, "arbiter"); !ok {
		return refused
	}
	deps, err := c.arbiterDepsFor()
	if err != nil {
		return failedRun("%v", err)
	}
	input := shedarbiter.Input{
		RunID:        shedrun.ResolveRunID(location, c.runID),
		EnvelopePath: envelopePath,
		ReportPath:   reportPath,
	}
	var envelope bytes.Buffer
	if code := arbiterVerb(&envelope, deps, input, boardNoteFiler(location.HubPath, seedSlug(location.WorktreeName))); code != 0 {
		return failedRun("%s", bytes.TrimSpace(envelope.Bytes()))
	}
	return strandbroker.RunResult{Outcome: brokerOutcomeDone, Answer: bytes.TrimSpace(envelope.Bytes())}
}

// runBrokeredLoomDriver starts the target run's LLM driver session, as `lym loom start` does.
// It returns once the driver's startup passes.
// A driver strand that is already live is joined and started again by nothing.
func (c *loomCLI) runBrokeredLoomDriver(ctx context.Context, location *lymcwd.Location) strandbroker.RunResult {
	if refused, ok := c.armFor(location, "start"); !ok {
		return refused
	}
	var refusal bytes.Buffer
	if c.refuseRestart(ctx, &refusal, retryStart) {
		return failedRun("%s", bytes.TrimSpace(refusal.Bytes()))
	}
	bootstrapLock, err := c.acquireBootstrapLock()
	if err != nil {
		return failedRun("%v", err)
	}
	defer func() { _ = bootstrapLock.Release() }()

	strands, err := c.driverPaneProbe.Strands()
	if err != nil {
		return failedRun("%v; way forward: start the driver again", err)
	}
	action, guid := resolveDriverStrandAction(strands)
	if action == driverStrandRetiring {
		if err := c.driverPaneProbe.RemoveDriverStrand(guid); err != nil {
			return failedRun("%v; way forward: start the driver again", err)
		}
		action, guid = driverStrandNone, ""
	}
	if action == driverStrandLive {
		answer, _ := json.Marshal(map[string]any{"joined": true, "driver_guid": guid})
		return strandbroker.RunResult{Outcome: brokerOutcomeDone, Answer: answer}
	}
	handle, err := c.startLLMDriverArm(action, guid, shedrun.ResolveRunID(location, c.runID))
	if err != nil {
		return failedRun("%v", err)
	}
	return strandbroker.RunResult{Outcome: brokerOutcomeDone, ShuttleRunDir: handle.RunDir()}
}

// acquireBootstrapLock takes the run's bootstrap lock, creating the directory it lies in.
func (c *loomCLI) acquireBootstrapLock() (*lock.FileLock, error) {
	path := loomengine.LoomBootstrapLock(c.location)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return lock.AcquireWriteLock(path)
}

// runBrokeredLoomResume types loom's resume line into the live parked driver strand guid, as `lym loom resume` does.
// It runs that verb's checks first.
// Those are the restart rules, the driver strand live, the park marker present and no unfinished merge.
func (c *loomCLI) runBrokeredLoomResume(ctx context.Context, location *lymcwd.Location, guid string) strandbroker.RunResult {
	if refused, ok := c.armFor(location, "resume"); !ok {
		return refused
	}
	var refusal bytes.Buffer
	if c.refuseRestart(ctx, &refusal, retryResume) {
		return failedRun("%s", bytes.TrimSpace(refusal.Bytes()))
	}
	bootstrapLock, err := c.acquireBootstrapLock()
	if err != nil {
		return failedRun("%v", err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			_ = bootstrapLock.Release()
		}
	}
	defer release()

	driver, found, err := c.driverDirectory.DriverRow()
	if err != nil {
		return failedRun("%v", err)
	}
	if !found || !driver.Live || driver.Retiring || driver.GUID != guid {
		return failedRun("loom resume: strand %s is not the run's live driver; way forward: read the run with `lym loom status`, and start the driver through the broker if it has none", guid)
	}
	runID := shedrun.ResolveRunID(location, c.runID)
	if _, err := os.Stat(shedrun.ParkMarker(location, runID)); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return failedRun("%v", err)
		}
		state, err := c.runHaltedAtHandBack()
		if err != nil {
			return failedRun("%v", err)
		}
		return failedRun("%s", driverNotParkedMessage(state, retryResume))
	}
	producer, err := c.currentProducer()
	if err != nil {
		return failedRun("%v", err)
	}
	if !c.refuseOverUnfinishedMerge(ctx, &refusal, bootstrapLock, retryResume, producer) {
		released = true
		return failedRun("%s", bytes.TrimSpace(refusal.Bytes()))
	}
	reportPath, err := c.resumeParkedDriver(guid, retryResume)
	if err != nil {
		return failedRun("%v", err)
	}
	answer, _ := json.Marshal(map[string]any{"stop_report": reportPath})
	return strandbroker.RunResult{Outcome: brokerOutcomeDone, Answer: answer}
}

// requireTentedRelaunch arms the target's self run.
// It makes every launch, kill and revival of the runner and reed engine run inside tenter.
// Each pane is taken from the strand identity records.
// The target's recipe is not checked, since these runs launch a strand and drive no loom run.
func (c *loomCLI) requireTentedRelaunch(location *lymcwd.Location) (strandbroker.RunResult, bool) {
	if refused, ok := c.armForRecipe(location, "start", false); !ok {
		return refused, false
	}
	geometry, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return failedRun("%v", err), false
	}
	dirs := fabricengine.ConfigDirs(location)
	c.runner.RequireTenter()
	c.reed.TakePanesFromRecords()
	c.reed.SetRevival(shuttleengine.RevivalWrapRequiringTenter(dirs, geometry.WorktreeRoot, geometry.AnchorPath, orchengine.RevivalFilter(dirs), hubgeom.TentAccounts(location)))
	return strandbroker.RunResult{}, true
}

// relaunchFailure is the failed result of a relaunch whose target reed refused.
// A target reed does not know carries the way forward of ending it through the broker and starting it again.
func relaunchFailure(err error) strandbroker.RunResult {
	if errors.Is(err, reedengine.ErrUnknownStrand) {
		return failedRun("%v; way forward: end the strand through the broker's end, then start it again", err)
	}
	return failedRun("%v", err)
}

// runBrokeredReplay relaunches the held or unbound strand guid alone with its stored line.
func (c *loomCLI) runBrokeredReplay(location *lymcwd.Location, guid string) strandbroker.RunResult {
	if refused, ok := c.requireTentedRelaunch(location); !ok {
		return refused
	}
	if err := c.reed.ReplayStrand(guid); err != nil {
		return relaunchFailure(err)
	}
	return strandbroker.RunResult{Outcome: brokerOutcomeDone}
}

// runBrokeredAccount relaunches the held strand guid under the account the hub's mapping resolves now.
func (c *loomCLI) runBrokeredAccount(location *lymcwd.Location, guid string) strandbroker.RunResult {
	if refused, ok := c.requireTentedRelaunch(location); !ok {
		return refused
	}
	result, err := c.runner.RelaunchUnderAccount(guid)
	if err != nil {
		failure := relaunchFailure(err)
		failure.ShuttleRunDir = result.RunDir
		return failure
	}
	return strandbroker.RunResult{Outcome: string(result.Outcome), ShuttleRunDir: result.RunDir}
}

// runBrokeredUngatedStart starts the request's typed spec in the target worktree, or joins the live run that matches it.
// Only a spec with output files can match a live run.
// Once it holds the run it records the run's strand in the broker run directory dir,
// so a list names the strand before the run ends.
// A session nobody awaits is done once it is started, and one with no prompt is opened.
// A provider that never became ready records the outcome its teardown classified.
func (c *loomCLI) runBrokeredUngatedStart(location *lymcwd.Location, dir string, request strandbroker.RunRequest, prompt string) strandbroker.RunResult {
	if request.Spec == nil {
		return failedRun("the request names neither a gated kind, a relaunch nor a spec; way forward: start the run again with a spec or a kind")
	}
	if refused, ok := c.requireTentedRelaunch(location); !ok {
		return refused
	}
	spec := shuttleSpecOf(*request.Spec, prompt)
	if spec.Unawaited && spec.Prompt == "" {
		return c.runBrokeredOpen(dir, spec)
	}
	var handle *shuttleengine.Run
	attached := false
	if len(spec.OutputFiles) > 0 {
		var err error
		if handle, attached, err = c.runner.ProbeGated(spec, nil); err != nil {
			return failedRun("%v", err)
		}
	}
	if !attached {
		started, result, err := c.runner.StartWithResult(spec)
		if errors.Is(err, shuttleengine.ErrNotStarted) {
			recorded := brokeredResultOf(result)
			recorded.StartError = err.Error()
			recorded.SetupScreen = errors.Is(err, shuttleengine.ErrSetupScreen)
			return recorded
		}
		if err != nil {
			return failedRun("%v", err)
		}
		handle = started
	}
	strand := strandbroker.RunStrand{GUID: handle.StrandGUID(), Name: handle.StrandName(), RunDir: handle.RunDir()}
	recordErr := recordRunStrand(dir, strand)
	if spec.Unawaited {
		return unawaitedResult(strand, recordErr)
	}
	result, err := handle.Wait()
	if err != nil {
		failure := failedRun("%v", err)
		failure.ShuttleRunDir = result.RunDir
		return failure
	}
	return brokeredResultOf(result)
}

// runBrokeredOpen opens spec's session with no prompt and records its strand under dir.
func (c *loomCLI) runBrokeredOpen(dir string, spec shuttleengine.Spec) strandbroker.RunResult {
	opened, err := c.runner.Open(shuttleengine.OpenSpec{
		Role:           spec.Role,
		ModelChoice:    spec.ModelChoice,
		Segment:        spec.Segment,
		PermissionMode: spec.PermissionMode,
		Skills:         spec.Skills,
	})
	if err != nil {
		return failedRun("%v", err)
	}
	strand := strandbroker.RunStrand{GUID: opened.StrandGUID, Name: opened.StrandName}
	return unawaitedResult(strand, recordRunStrand(dir, strand))
}

// recordRunStrand records the strand of the run under dir, and logs a write that fails.
func recordRunStrand(dir string, strand strandbroker.RunStrand) error {
	err := strandbroker.WriteRunStrand(dir, strand)
	if err != nil {
		logger.Warn("loom: the brokered run's strand could not be recorded", "runDir", dir, "error", err)
	}
	return err
}

// unawaitedResult is the result of a started session nobody awaits, given the failure of recording its strand.
// The caller learns such a session's strand from that record alone, so a failed record fails the run.
func unawaitedResult(strand strandbroker.RunStrand, recordErr error) strandbroker.RunResult {
	if recordErr != nil {
		return failedRun("the session started as strand %s, but the strand could not be recorded: %v; way forward: end that strand, then start the session again", strand.Name, recordErr)
	}
	return strandbroker.RunResult{Outcome: brokerOutcomeDone, ShuttleRunDir: strand.RunDir}
}

// brokeredResultOf builds the recorded result of an ungated run from its shuttle result.
func brokeredResultOf(result shuttleengine.Result) strandbroker.RunResult {
	return strandbroker.RunResult{
		Outcome:              string(result.Outcome),
		ShuttleRunDir:        result.RunDir,
		SessionID:            result.SessionID,
		LastAssistantMessage: result.LastAssistantMessage,
		APIError:             result.APIError,
		DeathCause:           result.DeathCause,
	}
}

// shuttleSpecOf builds the shuttle spec of a request's typed spec.
// It carries the prompt text and sets no parent strand.
// A parent is the guid of a strand in the target's own reed state.
// A field the request may not set is never copied, so the spec carries none of them.
func shuttleSpecOf(spec strandbroker.Spec, prompt string) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:      prompt,
		OutputFiles: spec.OutputFiles,
		ModelChoice: shuttleengine.ModelChoice{
			Engine: spec.Engine, Model: spec.Model, Effort: spec.Effort, Version: spec.Version,
		},
		PromptEngine:      spec.PromptEngine,
		HandWrittenPrompt: spec.HandWrittenPrompt,
		ForkSubagents:     spec.ForkSubagents,
		DenyPublish:       spec.DenyPublish,
		ReadOnly:          spec.ReadOnly,
		Advisor:           spec.Advisor,
		ContextCap:        spec.ContextCap,
		PermissionMode:    spec.PermissionMode,
		Interactive:       spec.Interactive,
		QuietHold:         spec.QuietHold,
		APIErrorRetries:   spec.APIErrorRetries,
		Segment:           segmentcolor.Segment(spec.Segment),
		Role:              spec.Role,
		Round:             spec.Round,
		RowName:           spec.RowName,
		Display:           render.Display{Anchor: render.Anchor(spec.DisplayAnchor)},
		Timeout:           spec.Timeout,
		DeadlineNotice:    shuttleengine.DeadlineNotice{Lead: spec.DeadlineLead, LimitKey: spec.DeadlineLimitKey},
		KeepPane:          spec.KeepPane,
		ConfigRole:        agentconfig.Role(spec.ConfigRole),
		Skills:            spec.Skills,
		SkipSkillLoadTurn: spec.SkipSkillLoadTurn,
		TranscriptCopied:  spec.TranscriptCopied,
		SkillLoadTimeout:  spec.SkillLoadTimeout,
		Unawaited:         spec.Unawaited,
		EndsWithSession:   spec.EndsWithSession,
		NoCarryOver:       spec.NoCarryOver,
	}
}
