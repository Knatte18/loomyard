// recoverbatch.go implements the `recover-batch` webster verb.
// The verb is the blocking escalation call that Master's prompt makes in the background.
// It runs when a fork reports stuck or never reports.
// The verb drives three lease-scoped phases of websterengine with a wall-clock Clock.
// `RecoverSpawnOrAttach` runs under the state-mutation lease.
// It includes the provider's startup window, which shuttle.startup_timeout_s bounds.
// When the call performs the spawn, it saves the state and commits it to fabric as "... spawn".
// `RecoverAwait` blocks for up to webster.recovery_timeout_min with the lease released.
// Holding the lease across that wait would stall every concurrent verb and run entry.
// On a terminal digest, `PersistRecoveryTerminal` runs on a freshly reloaded state under a re-acquired lease,
// and the verb then commits it to fabric as "... <status>".
// A *BatchFailedError from the persist step saves the reloaded state and commits it as "... failed".
// Only then does the verb emit the batch_failed error envelope.
package webstercli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/webstercore"
	"github.com/Knatte18/loomyard/internal/websterengine"
	"github.com/spf13/cobra"
)

// recoverRealClock is webstercli's production websterengine.Clock using time.Now/time.Sleep.
type recoverRealClock struct{}

func (recoverRealClock) Now() time.Time        { return time.Now() }
func (recoverRealClock) Sleep(d time.Duration) { time.Sleep(d) }

var _ websterengine.Clock = recoverRealClock{}

// batchSlugFor returns the slug of the batch whose first card has number batchNumber.
// It returns the empty string when no batch does.
func batchSlugFor(batches []batcher.Batch, batchNumber int) string {
	for _, b := range batches {
		if len(b.Cards) > 0 && b.Cards[0].Number == batchNumber {
			return b.Cards[0].Slug
		}
	}
	return ""
}

// recoveryNotDoneMessage is the error for a recover-batch call whose terminal digest is neither done nor waiting.
// The recovery in session did not recover the batch.
// The way forward is one more recovery when the batch has one left, else ending the run stuck.
// Naming the session tells two consecutive refusals over different strands apart.
// A non-empty lastMessage, the strand's final message, is quoted after the status.
func recoveryNotDoneMessage(batchName string, batchNumber int, status, session, lastMessage string, retry bool) string {
	ended := status + lastMessageClause(lastMessage)
	if retry {
		return fmt.Sprintf("webster: batch %s recovery (session %s) ended %s; way forward: run `lym webster recover-batch %d` once more", batchName, session, ended, batchNumber)
	}
	return fmt.Sprintf("webster: batch %s recovery (session %s) ended %s and the batch has no recovery left; way forward: end the run stuck, naming batch %s", batchName, session, ended, batchName)
}

// batchFailedMessage returns the refusal of a recovery the post-batch checks failed.
// A non-empty lastMessage is quoted ahead of errText, so it never reads as part of the way forward errText ends in.
func batchFailedMessage(errText, lastMessage string) string {
	if lastMessage == "" {
		return errText
	}
	return fmt.Sprintf("webster: the recovery's last message was %q; %s", lastMessage, errText)
}

// lastMessageClause renders a recovery strand's final message as a clause of a refusal, empty when it has none.
func lastMessageClause(lastMessage string) string {
	if lastMessage == "" {
		return ""
	}
	return fmt.Sprintf(" (its last message: %s)", lastMessage)
}

// lastRecoverySession returns the session of the newest recovery strand st records for batch number, empty when it records none.
func lastRecoverySession(st *websterengine.State, number int) string {
	bs := st.Batches[number]
	if bs == nil || len(bs.RecoverySessions) == 0 {
		return ""
	}
	return bs.RecoverySessions[len(bs.RecoverySessions)-1]
}

// recoverDeps builds the websterengine.RecoverDeps for this CLI's current wiring over the loaded plan, execution batches and run state.
// It refuses, before the caller mutates anything, a gate config whose `card` or `batch` list the prompt cannot render.
func (c *websterCLI) recoverDeps(plan *planparser.Plan, batches []batcher.Batch, st *websterengine.State) (websterengine.RecoverDeps, error) {
	gate, err := c.loadGateConfig()
	if err != nil {
		return websterengine.RecoverDeps{}, err
	}
	return websterengine.RecoverDeps{
		Starter:        c.starter,
		Plan:           plan,
		Batches:        batches,
		State:          st,
		Roles:          c.roles,
		Config:         c.cfg,
		Engines:        c.engines,
		Reed:           c.reed,
		Stopper:        c.runner,
		ShuttleCfg:     c.shuttleCfg,
		Geom:           c.geom,
		ReadOnly:       fabricengine.IsReadOnlyCommand,
		FrictionDir:    c.frictionDir,
		ParentBranch:   c.parentBranch,
		LanguageSkills: c.languageSkills,
		GateTiers:      c.gateTiers,
		Rename:         c.rename,
		Gate:           gate,
		CardFixer:      cardFixerOn(gate, c.pairSlug()),
	}, nil
}

// recoverBatchCmd builds the `recover-batch <nn>` subcommand.
func (c *websterCLI) recoverBatchCmd() *cobra.Command {
	var wait time.Duration
	var answer string

	cmd := &cobra.Command{
		Use:         "recover-batch <nn>",
		Short:       "escalate one batch to a cold recovery strand and long-poll it for a terminal digest",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `recover-batch <nn> spawns a cold recovery strand for a batch a fork
reported stuck or never reported -- or, re-entrant, attaches to the strand
a prior call spawned -- and blocks for up to --wait watching it for a
terminal classification. A terminal call fabric-commits the report and
state.json and returns record-batch's terminal envelope plus "recoveries",
the batch's counted recovery spawns, and "recovery_retry", true when the
recovery is dead and earns another: none counted yet, or it committed
work of its own. A stuck or dead digest exits non-zero with the same fields
and "recovery_session", the strand's session, its message naming the way
forward: "lym webster recover-batch NN" once more when recovery_retry is
true, else ending the run stuck. A NEEDS_PARENT report leaves the batch
waiting, exiting 0 with its "need"; the next call, which needs the
parent's reply in --answer, resumes it uncounted.

A batch failed on its done-checks alone is first re-checked at HEAD,
spending no recovery: a pass records it done and exits 0 with the done
digest and "rechecked": true; a fail re-fails it and the call goes on.

A call that would spawn a third counted recovery refuses with
{"recovery_exhausted": true}, naming the reasons the batch last failed on.
A recovery the post-batch checks reject takes the batch terminal failed and
exits non-zero with {"batch_failed": true, "batch": "NN-<slug>",
"warnings": [...]}; "card_amended": true marks a card amended after the
recovery spawned. If --wait elapses first it returns {"batch": "NN-<slug>",
"status": "running", "elapsed_s": N}, and Master re-calls recover-batch.

Under a pause that covers the pair it refuses first, claiming Master into it.

Example:
  lym webster recover-batch 3
  lym webster recover-batch 3 --wait 8m`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}

			if refusal := c.refuseCoveredBatch("recover-batch", args[0]); refusal != "" {
				clihelp.SetExit(cmd.Context(), output.Err(out, refusal))
				return nil
			}

			batchNumber, err := strconv.Atoi(args[0])
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("webster: %q is not a valid batch number: %v", args[0], err)))
				return nil
			}

			plan, err := planparser.ParsePlan(c.geom.PlanDir)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			mutateLock, err := websterengine.AcquireStateMutation(c.geom.ScratchDir)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			mutateHeld := true
			defer func() {
				if mutateHeld {
					_ = mutateLock.Release()
				}
			}()

			st, err := websterengine.LoadState(c.geom.WebsterDir, c.geom.ScratchDir)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			if st == nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, `webster: no run in progress; run "lym webster run" first`))
				return nil
			}

			batches, err := c.executionBatches(plan, st)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			batchName := fmt.Sprintf("%02d-%s", batchNumber, batchSlugFor(batches, batchNumber))

			waitBudget := wait
			if waitBudget == 0 {
				waitBudget = websterengine.RecoveryWaitBudget(c.cfg)
			}

			// Standalone mode boots its own reed session here, idempotently, because nothing else can.
			// `lym reed up` is hub-only.
			// The advice that reed's own "no reed session" error gives therefore cannot reach standalone geometry.
			// recover-batch is not read-only.
			// It spawns a cold recovery strand through reed.AddStrand, which self-heals a cold worktree.
			// This boot is an early, explicit step: once a run ends, its session is gone.
			// It keeps `lym webster recover-batch N` failing with its own envelope-reportable error.
			// Without the boot, that failure would be whatever the AddStrand self-heal surfaces.
			// Nil in hub mode, where the session is the operator's or loom's own to manage.
			//
			// It runs here, not at the top of this RunE.
			// A call that refuses on a bad batch number, an unparseable plan, or an absent run boots no substrate.
			// The self-heal does not give that ordering on its own.
			// AddStrand's boot happens wherever AddStrand is called, not at one controlled chokepoint like this one.
			// The state-mutation lease is already held across the spawn that RecoverSpawnOrAttach performs.
			// Booting the session under it therefore adds no new hold.
			if c.reedUp != nil {
				if err := c.reedUp(); err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("webster: bring up the standalone reed session: %v; way forward: transient, re-run `lym webster recover-batch %02d` with the same flags", err, batchNumber)))
					return nil
				}
			}

			deps, err := c.recoverDeps(plan, batches, st)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			deps.Answer = answer

			// A batch failed on its done-checks alone is re-checked at HEAD first.
			// A parent decision made since the failure then clears it without counting a recovery.
			fingerprintBefore := st.PlanFingerprint
			rechecked, recheckWarnings, recheckErr := websterengine.RecheckFailedBatch(deps, batchNumber)
			refailed := errors.Is(recheckErr, websterengine.ErrBatchFailed)
			if recheckErr != nil && !refailed {
				// The post-batch pass can rewrite the plan and then fail, so the re-baseline of that rewrite is kept.
				msg := recheckErr.Error()
				if saveErr := persistPlanFingerprintRebaseline(c.geom, st, fingerprintBefore); saveErr != nil {
					msg = fmt.Sprintf("%s; additionally, persisting the plan-fingerprint re-baseline this call had already earned failed: %v", msg, saveErr)
				}
				clihelp.SetExit(cmd.Context(), output.Err(out, msg))
				return nil
			}
			// refuse reports what stops the call after the re-check.
			// A batch the re-check failed again has its new reasons reported beside it.
			// They go ahead of the error, so they never read as part of the way forward the error ends in.
			// An exhausted refusal already names those reasons.
			// The re-check's warnings, such as why a dirty worktree was not re-checked, ride every refusal.
			refuse := func(err error, fields map[string]any) {
				var failure *websterengine.BatchFailedError
				if refailed && errors.As(recheckErr, &failure) && !errors.Is(err, websterengine.ErrRecoveryExhausted) {
					err = fmt.Errorf("webster: the re-check at HEAD failed the batch again first (%s); %w", strings.Join(failure.Reasons, "; "), err)
				}
				if refailed || len(recheckWarnings) > 0 {
					if fields == nil {
						fields = map[string]any{}
					}
					fields["warnings"] = ownerlessRunWarnings(c.geom.ScratchDir, recheckWarnings)
				}
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, err.Error(), fields))
			}
			if rechecked != nil || refailed {
				if err := websterengine.SaveState(c.geom.WebsterDir, c.geom.ScratchDir, st); err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
			}
			if webstercore.AnswerRecover(webstercore.RecoverAnswerFacts{Rechecked: rechecked != nil}) == webstercore.RecoverRechecked {
				_ = mutateLock.Release()
				mutateHeld = false
				if _, syncErr := fabricSync(c.openFabric, c.anchorRel, c.syncOptions, fmt.Sprintf("recover-batch %s rechecked %s", batchName, rechecked.Status)); syncErr != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("webster: batch %s re-checked %s but the fabric sync failed: %v; %s", batchName, rechecked.Status, syncErr, fabricSyncWayForward)))
					return nil
				}
				fields := digestFields(*rechecked)
				retry, recoveries := websterengine.RecoveryRetry(c.geom, st, batchNumber)
				fields["recovery_retry"], fields["recoveries"] = retry, recoveries
				fields["rechecked"] = true
				fields["warnings"] = ownerlessRunWarnings(c.geom.ScratchDir, recheckWarnings)
				clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
				return nil
			}

			bs, spawned, err := websterengine.RecoverSpawnOrAttach(deps, batchNumber, recoverRealClock{})
			if err != nil {
				_ = mutateLock.Release()
				mutateHeld = false
				// The re-check re-failed the batch and nothing spawned, so its saved record is committed here.
				if refailed {
					if _, syncErr := fabricSync(c.openFabric, c.anchorRel, c.syncOptions, fmt.Sprintf("recover-batch %s rechecked failed", batchName)); syncErr != nil {
						err = fmt.Errorf("%w; additionally, the fabric sync of the re-checked batch failed: %v; %s", err, syncErr, fabricSyncWayForward)
					}
				}
				var fields map[string]any
				switch {
				case errors.Is(err, websterengine.ErrRecoveryNeedsFresh):
					fields = map[string]any{"needs_fresh": true}
				case errors.Is(err, websterengine.ErrAuditNotAcceptable):
					fields = map[string]any{"audit_not_acceptable": true}
				case errors.Is(err, websterengine.ErrRecoveryExhausted):
					fields = map[string]any{"recovery_exhausted": true}
				case errors.Is(err, websterengine.ErrRenameToolMissing):
					fields = map[string]any{"rename_tool_missing": true}
				case errors.Is(err, websterengine.ErrRecoveryDeleteReferenced):
					fields = map[string]any{"batch_failed": true}
				}
				refuse(err, fields)
				return nil
			}

			// A spawn mutated the state; persist the fresh strand record
			// before anything else so a crash mid-wait leaves it reclaimable.
			// A pure attach mutated nothing and needs no save.
			if spawned {
				if err := websterengine.SaveState(c.geom.WebsterDir, c.geom.ScratchDir, st); err != nil {
					// The strand is live but unrecorded, so nothing later could stop it.
					err = errors.Join(err, deps.Stopper.StopStrand(bs.StrandGUID))
					_ = mutateLock.Release()
					mutateHeld = false
					refuse(err, nil)
					return nil
				}
			}

			_ = mutateLock.Release()
			mutateHeld = false

			if spawned {
				if _, syncErr := fabricSync(c.openFabric, c.anchorRel, c.syncOptions, fmt.Sprintf("recover-batch %s spawn", batchName)); syncErr != nil {
					refuse(fmt.Errorf("webster: batch %s recovery spawned but the fabric sync failed: %v; %s", batchName, syncErr, fabricSyncWayForward), nil)
					return nil
				}
			}

			result, err := websterengine.RecoverAwait(deps, batchNumber, bs, waitBudget, recoverRealClock{})
			if err != nil {
				refuse(err, nil)
				return nil
			}
			result.Warnings = append(append(c.renameCheckWarnings(plan, batches, batchNumber), recheckWarnings...), result.Warnings...)

			var facts webstercore.RecoverAnswerFacts
			var fresh *websterengine.State
			var terminalErr error
			if result.Digest != nil {
				terminalLock, err := websterengine.AcquireStateMutation(c.geom.ScratchDir)
				if err != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
					return nil
				}
				// Guarded by defer, so that a return added between here and the explicit release below cannot hold mutate.lock.
				// Such a hold would last the process lifetime and block every later bracket verb.
				terminalHeld := true
				defer func() {
					if terminalHeld {
						_ = terminalLock.Release()
					}
				}()
				fresh, err = websterengine.LoadState(c.geom.WebsterDir, c.geom.ScratchDir)
				if err == nil && fresh == nil {
					err = fmt.Errorf("webster: state.json disappeared during the recovery wait for batch %s; way forward: re-run `lym webster recover-batch %02d`", batchName, batchNumber)
				}
				var fingerprintBefore string
				var postWarnings []string
				if err == nil {
					fingerprintBefore = fresh.PlanFingerprint
					postWarnings, err = websterengine.PersistRecoveryTerminal(deps, fresh, batchNumber, result.Digest)
					result.Warnings = append(result.Warnings, postWarnings...)
				}
				batchFailed := errors.Is(err, websterengine.ErrBatchFailed)
				if err == nil {
					err = websterengine.SaveState(c.geom.WebsterDir, c.geom.ScratchDir, fresh)
				} else if batchFailed {
					// The batch went terminal failed: the whole reloaded state is the point,
					// so it is saved rather than only the fingerprint re-baseline.
					if saveErr := websterengine.SaveState(c.geom.WebsterDir, c.geom.ScratchDir, fresh); saveErr != nil {
						err = fmt.Errorf("%w; additionally, persisting the failed batch failed: %v", err, saveErr)
						batchFailed = false
					}
				} else if fresh != nil {
					// The post-batch pass re-baselines the fingerprint when a handle binding or exact-tier drift repair rewrites the plan,
					// and it can then block on a finding computed from the same delta.
					// Persist that re-baseline, since the plan on disk already carries the rewrite.
					if saveErr := persistPlanFingerprintRebaseline(c.geom, fresh, fingerprintBefore); saveErr != nil {
						err = fmt.Errorf("%w; additionally, persisting the plan-fingerprint re-baseline this call had already earned failed: %v", err, saveErr)
					}
				}
				_ = terminalLock.Release()
				terminalHeld = false
				terminalErr = err
				facts = webstercore.RecoverAnswerFacts{
					BatchFailed: batchFailed,
					PlanDrifted: errors.Is(err, websterengine.ErrFingerprintMismatch),
					Failed:      err != nil,
					HasDigest:   true,
					Status:      result.Digest.Status,
				}
			}

			answerKind := webstercore.AnswerRecover(facts)
			switch answerKind {
			case webstercore.RecoverBatchFailed:
				// The failed record's digest replaces the strand's, so the message is quoted here.
				msg := batchFailedMessage(terminalErr.Error(), result.Digest.LastMessage)
				if _, syncErr := fabricSync(c.openFabric, c.anchorRel, c.syncOptions, fmt.Sprintf("recover-batch %s failed", batchName)); syncErr != nil {
					msg = fmt.Sprintf("%s; additionally, the fabric sync failed: %v; %s", msg, syncErr, fabricSyncWayForward)
				}
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, msg, c.batchFailedFields(batchName, result.Warnings, terminalErr)))
			case webstercore.RecoverPlanDrifted:
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, terminalErr.Error(), map[string]any{"plan_drifted": true}))
			case webstercore.RecoverError:
				clihelp.SetExit(cmd.Context(), output.Err(out, terminalErr.Error()))
			case webstercore.RecoverRunning:
				clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{
					"batch":     batchName,
					"status":    "running",
					"elapsed_s": result.ElapsedS,
					"warnings":  ownerlessRunWarnings(c.geom.ScratchDir, result.Warnings),
				}))
			case webstercore.RecoverDoneOrWaiting, webstercore.RecoverNotDone:
				if _, syncErr := fabricSync(c.openFabric, c.anchorRel, c.syncOptions, fmt.Sprintf("recover-batch %s %s", batchName, result.Digest.Status)); syncErr != nil {
					clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("webster: batch %s recovery classified %s but the fabric sync failed: %v; %s", batchName, result.Digest.Status, syncErr, fabricSyncWayForward)))
					return nil
				}

				fields := digestFields(*result.Digest)
				retry, recoveries := websterengine.RecoveryRetry(c.geom, fresh, batchNumber)
				fields["recovery_retry"], fields["recoveries"] = retry, recoveries
				fields["warnings"] = ownerlessRunWarnings(c.geom.ScratchDir, result.Warnings)
				if answerKind == webstercore.RecoverNotDone {
					session := lastRecoverySession(fresh, batchNumber)
					fields["recovery_session"] = session
					clihelp.SetExit(cmd.Context(), output.ErrFields(out, recoveryNotDoneMessage(batchName, batchNumber, result.Digest.Status, session, result.Digest.LastMessage, retry), fields))
					return nil
				}
				clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
			}
			return nil
		},
	}

	cmd.Flags().DurationVar(&wait, "wait", 0, "operator override of the wait budget; a shorter wait can return a running snapshot; 0 blocks until a terminal digest or "+recoveryTimeoutName())

	cmd.Flags().StringVar(&answer, "answer", "", "the parent's reply to a waiting batch's need, rendered into the resumed recovery's prompt")

	return cmd
}
