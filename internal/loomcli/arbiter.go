// arbiter.go implements the body of `lym loom arbiter`, which settles a stop the run's driver cannot.
// It hands the stop to the shed-layer arbiter call and prints the validated verdict.
// Its seams are injected, so every branch is testable with a fake shuttle and clock; arbiterDepsFor wires the real ones.

package loomcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedarbiter"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shedworktree"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// arbiterVerb runs `lym loom arbiter` over deps and prints its envelope to out, returning the exit code.
// Before it prints a resume, it records the resume's rulings in the run's decision record.
// It then files the resume's deferred-findings note and each ruling's follow-up note through fileNote.
// It spawns at most `Settings.MaxSpawns` agents per run.
// The count comes from the attempt records on disk, so no restart resets it.
// It moves no run itself.
// A re-run for the stop an attempt already arbitrated spawns nothing:
// it returns that attempt's verdict, or waits on its live arbiter.
func arbiterVerb(out io.Writer, deps shedarbiter.Deps, in shedarbiter.Input, fileNote func(sheddriver.ArbiterNote) error) int {
	call, err := shedarbiter.NewCall(deps, in)
	if err != nil {
		return output.Err(out, err.Error())
	}
	envelope, err := call.Settle()
	if err != nil {
		return output.Err(out, err.Error())
	}
	if envelope.Verdict == loomengine.ArbiterVerdictResume {
		deferred, err := call.DeferredNote()
		if err != nil {
			return output.Err(out, fmt.Sprintf("loom: arbiter: read what the deferred-findings note holds: %v; %s", err, arbiterHandBackWayForward))
		}
		notes, err := call.SettleRulings(envelope.Rulings)
		if err != nil {
			return output.Err(out, fmt.Sprintf("loom: arbiter: %v; %s", err, arbiterHandBackWayForward))
		}
		if deferred != nil {
			notes = append([]sheddriver.ArbiterNote{*deferred}, notes...)
		}
		for _, note := range notes {
			if err := fileNote(note); err != nil {
				return output.Err(out, "loom: arbiter: "+strings.Join(note.FilingFailure(err), "\n"))
			}
		}
	}
	return output.Ok(out, arbiterEnvelopeFields(envelope))
}

// arbiterEnvelopeFields renders envelope as the verb's output keys; relaunch appears for a resume only.
// verbs and commits render as empty lists when the envelope has none.
func arbiterEnvelopeFields(e loomengine.ArbiterEnvelope) map[string]any {
	verbs := e.Verbs
	if verbs == nil {
		verbs = []string{}
	}
	commits := e.Commits
	if commits == nil {
		commits = []string{}
	}
	fields := map[string]any{
		"verdict":      e.Verdict,
		"reason":       e.Reason,
		"question":     e.Question,
		"goto":         e.Goto,
		"verbs":        verbs,
		"cause":        e.Cause,
		"attempt":      e.Attempt,
		"attempt_dir":  e.AttemptDir,
		"verdict_path": e.VerdictPath,
		"commits":      commits,
	}
	if e.Verdict == loomengine.ArbiterVerdictResume {
		fields["relaunch"] = e.Relaunch
	}
	return fields
}

func (c *loomCLI) arbiterCmd() *cobra.Command {
	var envelopePath, reportPath string
	cmd := &cobra.Command{
		Use:         "arbiter <run-id>",
		Short:       "settle a stop the run's driver cannot, through a cold arbiter agent",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `arbiter is run only by the run's driver, at a stop it cannot settle. It spawns
a cold arbiter agent, waits for its verdict file and prints the validated verdict:
verdict (resume or hand-on), reason, question, goto, verbs, cause (empty for the
agent's own verdict), attempt, attempt_dir, verdict_path, commits and, on a
resume only, the relaunch line the driver runs next.

The arbiter may make one fix of its own, committed on the task branch; commits
lists those commits. A resume after them needs a goto, so the run's own rows
check the fix.

A resume that accepts a round past its spent budget with BLOCKING findings open,
at a row where the task's scope is closed, files them as a board note first.
A resume that carries rulings records each in the decision record's "## Rulings"
section, and files each ruling's follow-up as a board note in the task's project.

A re-run for a stop an arbiter already judged spawns nothing: it returns that
verdict, or waits on the arbiter still running. Each refusal names its way
forward, the hand-back to the run's parent.

Example:
  lym loom arbiter <run-id> --envelope <stop-envelope> --report <stop-report>`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			out := cmd.OutOrStdout()
			deps, err := c.arbiterDepsFor()
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			in := shedarbiter.Input{RunID: args[0], EnvelopePath: envelopePath, ReportPath: reportPath}
			clihelp.SetExit(cmd.Context(), arbiterVerb(out, deps, in, boardNoteFiler(c.location.HubPath, seedSlug(c.location.WorktreeName))))
			return nil
		},
	}
	cmd.Flags().StringVar(&envelopePath, "envelope", "", "the stop envelope the driver saved")
	cmd.Flags().StringVar(&reportPath, "report", "", "the driver's stop or fork report, when there is one")
	_ = cmd.MarkFlagRequired("envelope")
	return cmd
}

// arbiterDepsFor assembles the verb's seams for the run that `resolvePersistentPreRun` armed.
// The arbiter's settings come from shed.yaml and its layers, and they apply to every recipe.
// Every closure reads on demand and opens nothing at build time.
func (c *loomCLI) arbiterDepsFor() (shedarbiter.Deps, error) {
	dirs := fabricengine.ConfigDirs(c.location)
	shedConfig, err := sheddriver.LoadConfig(dirs)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	settings, err := sheddriver.ResolveArbiter(shedConfig, sheddriver.Override{}, c.registry)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	recipeTarget, err := loomrecipe.AmendmentTarget(c.recipe)
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	location := c.location
	runID := shedrun.ResolveRunID(location, c.runID)
	record := runRecordOf(location, c.recipe)
	implementer, _, fallbackReason := weaverengine.ActiveOrSetting(anchorImplementerSeam(location))
	if fallbackReason != "" {
		logger.Warn("loomcli: arbiter: active implementer unreadable, naming the setting's implementer", "reason", fallbackReason)
	}
	planApproved := planApprovedReader(location.AnchorPath())
	reviewsDir := loomengine.LoomReviewsDir(location)
	bouncerRunDir := func(producer string) (string, bool, error) {
		subdir, isBouncer, err := c.bouncerSubdir(producer)
		if err != nil || !isBouncer {
			return "", false, err
		}
		return filepath.Join(reviewsDir, subdir), true, nil
	}
	brokered, err := c.brokeredArbiter()
	if err != nil {
		return shedarbiter.Deps{}, err
	}
	return shedarbiter.Deps{
		Brokered:    brokered,
		ReadStatus:  circlingStatusReader(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath),
		Settings:    settings,
		ArbiterDir:  shedrun.ArbiterDir(location, c.runID),
		AttemptDir:  func(number int) string { return shedrun.ArbiterAttemptDir(location, c.runID, number) },
		MarkerPath:  shedrun.ArbiterMarker(location, c.runID),
		Producers:   c.routing.Producers,
		GotoGuard:   c.settledGuard(),
		StencilsDir: c.runDeps.Geom.StencilsDir,
		Stop:        arbiterstop.NewReaders(location),
		PendingCirclingDecision: func(producer string) (bool, error) {
			runDir, isBouncer, err := bouncerRunDir(producer)
			if err != nil || !isBouncer {
				return false, err
			}
			return shedadapters.PendingCirclingDecision(runDir)
		},
		WithdrawCirclingDecision: func(producer string) error {
			runDir, isBouncer, err := bouncerRunDir(producer)
			if err != nil || !isBouncer {
				return err
			}
			return shedadapters.WithdrawCirclingDecision(runDir, time.Now)
		},
		ScopeClosed: func(producer string) (bool, error) {
			return scopeClosedAt(location, c.recipe, producer)
		},
		RecordRulings: arbiterRulingRecorder(location, record),
		Prompt: shedarbiter.PromptInput{
			Recipe:             arbiterRecipeDescription(c.recipe, weaverengine.ArbiterNote(implementer, location.AnchorPath())),
			ParentName:         c.parentName,
			Slug:               seedSlug(location.WorktreeName),
			Worktree:           location.WorktreePath(),
			DecisionRecordPath: record.path,
			SupportLogPath:     record.supportLog,
		},
		AmendmentTarget:    func() string { return arbiterAmendmentTarget(recipeTarget, planApproved) },
		Worktree:           shedworktree.ArbiterSeam(location),
		Shuttle:            sheddriver.RunnerShuttle{Runner: c.runner},
		Now:                time.Now,
		RelaunchRunID:      runID,
		HandBackWayForward: arbiterHandBackWayForward,
	}, nil
}

// brokeredArbiter returns the call that settles the run's stop through the broker, or nil outside a tent.
// The host runner settles the stop whose files the input names, and the closure decodes the envelope it recorded.
// The host runner reads those files from another directory, so each is sent as an absolute path.
func (c *loomCLI) brokeredArbiter() (func(shedarbiter.Input) (loomengine.ArbiterEnvelope, error), error) {
	if !tenting.Inside() {
		return nil, nil
	}
	runner, err := pairShuttleRunner(c.location)
	if err != nil {
		return nil, err
	}
	worktreeName := c.location.WorktreeName
	return func(in shedarbiter.Input) (loomengine.ArbiterEnvelope, error) {
		envelopePath, err := filepath.Abs(in.EnvelopePath)
		if err != nil {
			return loomengine.ArbiterEnvelope{}, err
		}
		reportPath := in.ReportPath
		if reportPath != "" {
			if reportPath, err = filepath.Abs(reportPath); err != nil {
				return loomengine.ArbiterEnvelope{}, err
			}
		}
		result, err := runner.RunArbiter(worktreeName, envelopePath, reportPath)
		if err != nil {
			return loomengine.ArbiterEnvelope{}, err
		}
		if result.Error != "" {
			return loomengine.ArbiterEnvelope{}, errors.New(result.Error)
		}
		var envelope loomengine.ArbiterEnvelope
		if err := json.Unmarshal(result.Answer, &envelope); err != nil {
			return loomengine.ArbiterEnvelope{}, fmt.Errorf("arbiter: read the host runner's envelope: %w", err)
		}
		return envelope, nil
	}, nil
}

// arbiterAmendmentTarget returns recipeTarget when it is non-empty and approved reports true.
// Otherwise it returns the literal "none".
// An error from approved also yields "none", since a target the arbiter cannot rely on is no target.
func arbiterAmendmentTarget(recipeTarget string, approved func() (bool, error)) string {
	if recipeTarget == "" {
		return arbiterAbsentPath
	}
	ok, err := approved()
	if err != nil || !ok {
		return arbiterAbsentPath
	}
	return recipeTarget
}
