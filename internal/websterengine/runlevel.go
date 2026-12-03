// runlevel.go implements Run, the engine core of webster's `run` verb.
// It takes the run-level lease, runs the validation gates, reclaims leftover strands, and audits the run's exit.

package websterengine

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// runLockName is the exclusive-lease file name inside the webster scratch dir.
// Run holds the lease for its whole duration.
// Without it, two concurrent `lym webster run` calls would each cold-start from the same state.json and reports;
// and both would drive the Master spawn at once.
const runLockName = "run.lock"

// masterAwaitedShellPrefixes are the prefixes of Master's backgrounded, blocking verbs:
// the recovery verb, the verify gate's cold fixer verb and the plan-conflict rung's plan fixer verb.
// A prefix keeps its verb out of the background-shell wait marker, and it keeps the verb holding a gated turn end.
// A turn waiting only on non-awaited shells is held when an output file is missing,
// and it is not counted done inside shuttle.background_shell_wait_min.
var masterAwaitedShellPrefixes = []string{"lym webster recover-batch", fixVerifyCommand, fixPlanCommand}

// ErrRunBusy is returned by Run when another invocation already holds scratchDir's run.lock.
// The losing call touches nothing on disk, because the winner owns the state.
// So webstercli must not run its own exit-time fabric backstop for this error.
var ErrRunBusy = errors.New("webster: run is already in progress")

// ErrNilBatcher is returned by Run when RunDeps.Batcher was never populated.
// webstercli populates it in PersistentPreRunE, which resolves the profile webster.batch_profile names.
// A nil interface would panic inside Batch instead of surfacing a diagnosable error.
var ErrNilBatcher = errors.New("webster: RunDeps.Batcher not populated")

// RunActive reports whether a live `lym webster run` holds scratchDir's run.lock.
// It probes without blocking: when the lock can be acquired, no run holds it and RunActive reports false.
// Filesystem failures while probing are returned as errors for the caller to decide on.
func RunActive(scratchDir string) (bool, error) {
	fl, acquired, err := lock.TryAcquireWriteLock(filepath.Join(scratchDir, runLockName))
	if err != nil {
		return false, fmt.Errorf("webster: probe run.lock in %s: %w", scratchDir, err)
	}
	if acquired {
		// Release the probe lock at once, so a run that starts right after is never blocked by the probe.
		_ = fl.Release()
		return false, nil
	}
	return true, nil
}

// OutcomeFileName is outcome.yaml's fixed filename inside a webster dir.
// Its schema lives in outcome.go and belongs to webster alone.
const OutcomeFileName = "outcome.yaml"

// OutcomePath returns the path to outcome.yaml inside websterDir.
func OutcomePath(websterDir string) string {
	return filepath.Join(websterDir, OutcomeFileName)
}

// MasterHandle is a started Master spawn that Run blocks on.
// StrandGUID identifies the reed strand Master runs in.
// It is available once the start returns, which includes the provider's startup window.
// Run persists it to state.json before it blocks on Wait.
// The next run's entry-time reclaim reads that record.
// Wait blocks until the spawn reaches a terminal shuttle outcome.
// *shuttleengine.Run satisfies this interface structurally.
//
// The accepted residuals come from the spawn including the startup window under the state-mutation lease;
// and from state.json being written only after StartMaster returns.
// A process killed inside the startup window leaves a live Master pane with no recorded MasterStrand.
// reclaimEntryTimeStrands cannot find that pane.
// A start that gets no liveness answer from reed after maxStatusRetries tries is torn down by shuttle;
// if that teardown fails, the returned error says so.
type MasterHandle interface {
	StrandGUID() string
	Wait() (shuttleengine.Result, error)
}

// MasterStarter is the seam Run spawns Master through.
// Production code passes an adapter over *shuttleengine.Runner, webstercli's own starter; tests pass a local fake.
//
// A shuttleengine.GateSpec rides beside the Spec.
// It lists the mechanical validators that the Master run's Wait consults before it may finalize.
// An empty list means ungated.
// It is a parameter, not a second StartMaster form: StartMaster has one call site and two production implementors.
// A second form would give every fake a method that no caller uses.
type MasterStarter interface {
	StartMaster(shuttleengine.Spec, shuttleengine.GateSpec) (MasterHandle, error)
}

// RunDeps carries every seam Run needs, so tests can replace each one.
// Starter spawns Master, and Stopper stops a leftover strand during the entry-time reclaim.
// Engines reads each recorded session through its own engine, and ShuttleCfg supports session resolution and audit.
// Geom is the told Geometry that every path is read from.
// RefMatcher is the injected fabric-reference class matcher that CheckParent and CheckFork consult; it is never nil.
// Config and Roles carry the loaded configuration and the pre-resolved role-to-model-spec map.
// Batcher carries the batchifier of the profile webster.batch_profile names.
type RunDeps struct {
	Starter    MasterStarter
	Stopper    StrandStopper
	Engines    AuditEngines
	ShuttleCfg shuttleengine.Config
	Roles      map[Role]shuttleengine.ModelChoice
	Config     Config
	// Batcher is the batchifier of the profile Config.BatchProfile names, resolved by the CLI through batcher.Named.
	// webstercli's PersistentPreRunE populates it before Run is called.
	// Run returns ErrNilBatcher when it is nil.
	Batcher    batcher.Batcher
	Geom       Geometry
	RefMatcher RefMatcher
	// ReadOnly reports whether a fabric-referencing command is read-only, making its finding a warning; nil accepts none.
	ReadOnly func(cmd string) bool

	// Gate is the list of mechanical validators that Master's shuttle run is held to.
	// Run hands it to StartMaster beside the Spec, and Wait re-prompts the live Master on each failed verdict.
	// Re-prompts stop once the gate passes or the entry's re-prompt budget is spent; an empty list means ungated.
	Gate shuttleengine.GateSpec

	// FrictionDir is the told absolute friction directory (see internal/friction).
	// It is empty when Tier 2 is off.
	// It lives here rather than on Geometry, since this value needs no geometry derivation.
	// internal/hubgeom and internal/standalonegeom are the only constructors of the Geometry struct.
	FrictionDir string

	// ParentBranch names the branch the run merges its parent in from.
	// The fix commit check's clean-parent-merge rule reads it; nil in standalone mode accepts no merge commit.
	ParentBranch ParentBranchFunc

	// ReentryStep is the plain step that re-enters the run after accept-audit.
	// Empty means `lym webster run`; the shed adapter sets "re-step the <row> row", and the reset route uses it too.
	// It closes every pending-findings and run-exit way forward; the reset route archives the run record first.
	ReentryStep string

	// RowName is the name of the recipe row the run serves, which Master and the sessions it starts record as their kind.
	// Empty for a run no row drives.
	RowName string

	// LanguageSkills are the hub's language skills that Master loads after the webster role's agents.yaml skills.
	// Empty means none.
	LanguageSkills []string

	// InstructionFiles lists the names of the instruction files that Master's engine loads; nil means none.
	// Merriam's start base counts them; it is called at partition time and at auto-rebaseline pricing.
	InstructionFiles func() ([]string, error)
}

// instructionFiles returns the instruction file names the start base counts, or none when the field is nil.
func (d RunDeps) instructionFiles() ([]string, error) {
	if d.InstructionFiles == nil {
		return nil, nil
	}
	return d.InstructionFiles()
}

// reentryStep returns the step that re-enters the run, defaulting to `lym webster run`.
func (d RunDeps) reentryStep() string {
	return stepOrRun(d.ReentryStep)
}

// stepOrRun returns step, or `lym webster run` when step is empty.
func stepOrRun(step string) string {
	if step == "" {
		return stepRun
	}
	return step
}

// RunOptions carries one `run` invocation's caller-supplied choices.
// Fresh is the escape from an ErrFingerprintMismatch refusal.
// It archives the stale state.json and reports dir and clears the re-renderable prompts dir, then re-inits.
// It also discards pending audit findings whose suspect paths match the start commit, whether or not the plan changed.
// AutoRebaseline rebaselines a plan that changed since the run recorded it, on entry, instead of refusing.
// It accepts exactly what `lym webster rebaseline` accepts when it names every changed card.
// AutoRebaseline applies only without Fresh, and `lym webster run` never sets it.
type RunOptions struct {
	Fresh          bool
	AutoRebaseline bool
}

// RunResult is what one successful Run call returns.
// It holds the parsed outcome.yaml judgment (Outcome, StuckReason and BatchesDone) and the summary.md title.
type RunResult struct {
	// Outcome is outcomeDone or outcomeStuck, taken verbatim from outcome.yaml.
	// A done whose verify gate did not pass is demoted to outcomeStuck.
	Outcome string
	// StuckReason is the parsed outcome.yaml's stuck_reason, verbatim.
	// A done demoted by the verify gate gets a reason that names the failing identities and the attempts spent.
	StuckReason string
	// BatchesDone is the parsed outcome.yaml's batches_done, verbatim.
	BatchesDone int
	// SummaryTitle is the title heading of the parsed summary.md.
	// It is always set for Outcome == outcomeDone.
	// For done, a missing or malformed summary is a hard error, since summaryparser.Parse must succeed.
	// For stuck it is best-effort, and empty when summary.md is missing or malformed, which is not an error there.
	SummaryTitle string
	// Warnings carries every non-fatal observation accumulated this run; it never holds a failure.
	// It holds the verify gate's flaky notice and the audit warnings.
	Warnings []string
	// Gate is the shuttle's Gate unchanged, verify gate entry included; nil when the run was not gated.
	Gate *shuttleengine.GateOutcome
}

// hasBlockingFinding reports whether findings holds at least one planindex.SeverityBlocking entry.
// Severity, not the finding count, decides the verdict.
func hasBlockingFinding(findings []planindex.Finding) bool {
	for _, f := range findings {
		if f.Severity == planindex.SeverityBlocking {
			return true
		}
	}
	return false
}

// newRunGUID returns a random 128-bit identifier from crypto/rand, hex-encoded.
// It is minted once at first init and never regenerated across a resume.
func newRunGUID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("webster: mint run guid: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// runExitWayForward is the trailing way-forward clause of every run-exit refusal.
// state.json keeps every terminal batch, so a fresh Master resumes and re-drives each batch without a done record.
const runExitWayForward = "; way forward: re-run `lym webster run`; a fresh Master resumes from state.json and re-drives every batch without a done record"

// masterRerunWayForward is the trailing way-forward clause of the Master-ended-early errors.
const masterRerunWayForward = "; way forward: re-run `lym webster run` (re-step the Weave row); a fresh Master resumes from state.json"

// MasterDiedError marks a Master spawn whose shuttle outcome was OutcomeDied.
// The Master pane died, or never became ready, before it reached its outcome-file final action.
type MasterDiedError struct {
	SessionID string
	RunDir    string
}

func (e *MasterDiedError) Error() string {
	return fmt.Sprintf("webster: master pane died (session %s, kept run dir %s)%s", e.SessionID, e.RunDir, masterRerunWayForward)
}

// Unwrap lets a caller match this error via errors.Is(err, ErrMasterDied).
func (e *MasterDiedError) Unwrap() error { return ErrMasterDied }

// ErrMasterDied reports that a Master pane died before its run finished.
var ErrMasterDied = errors.New("webster: master died")

// MasterTimeoutError marks a Master spawn whose shuttle outcome was OutcomeTimeout.
// The run exceeded its wall-clock timeout, MasterTimeoutMin, before it reached its outcome-file final action.
type MasterTimeoutError struct {
	SessionID string
	RunDir    string
}

func (e *MasterTimeoutError) Error() string {
	return fmt.Sprintf("webster: master run timed out (session %s, kept run dir %s)%s", e.SessionID, e.RunDir, masterRerunWayForward)
}

// Unwrap lets a caller match this error via errors.Is(err, ErrMasterTimeout).
func (e *MasterTimeoutError) Unwrap() error { return ErrMasterTimeout }

// ErrMasterTimeout reports that a Master run exceeded its wall-clock timeout.
var ErrMasterTimeout = errors.New("webster: master timed out")

// clearRenderedPrompts removes every fork prompt file in promptsDir, as part of Run's --fresh escape.
// The files are derived and cheap to reproduce, so they are deleted rather than archived.
// BeginBatch rewrites each batch's prompt when the batch begins.
// An absent dir is a no-op.
func clearRenderedPrompts(promptsDir string) error {
	if err := os.RemoveAll(promptsDir); err != nil {
		return fmt.Errorf("webster: clear rendered prompts dir %s: %w", promptsDir, err)
	}
	return nil
}

// reclaimEntryTimeStrands stops the only strands a crashed or killed `run` process can leave live.
// It stops Master's recorded strand and every recorded, non-terminal recovery-batch strand.
// It also stops every non-terminal cold verify-gate fixer or plan fixer strand.
// Forks die with Master, in the same process, so there is never an orphaned fork implementer to reclaim.
// A nil st (no run has ever started) is a no-op.
// A stopped cold fixer or plan fixer record turns terminal, with status dead and reason died,
// so the next fix-verify or fix-plan spawns a fresh fixer rather than attaching to the stopped strand.
// stateChanged reports whether any record changed, so the caller saves st.
func reclaimEntryTimeStrands(stopper StrandStopper, st *State) (stateChanged bool, err error) {
	if st == nil {
		return false, nil
	}

	if st.MasterStrand != "" {
		if err := stopper.StopStrand(st.MasterStrand); err != nil {
			return false, fmt.Errorf("websterengine: stop leftover master strand %s before respawn: %w", st.MasterStrand, err)
		}
	}

	for _, bs := range st.Batches {
		if bs != nil && bs.Kind == "recovery" && !bs.Terminal && bs.StrandGUID != "" {
			if err := stopper.StopStrand(bs.StrandGUID); err != nil {
				return false, fmt.Errorf("websterengine: stop leftover recovery strand %s before respawn: %w", bs.StrandGUID, err)
			}
		}
	}

	for _, rec := range st.VerifyFixers {
		if rec.Status == "" {
			if err := stopper.StopStrand(rec.StrandGUID); err != nil {
				return stateChanged, fmt.Errorf("websterengine: stop leftover cold verify-gate fixer strand %s before respawn: %w", rec.StrandGUID, err)
			}
			rec.Status = DigestStatusDead
			rec.DeadReason = DeadReasonDied
			stateChanged = true
		}
	}

	for _, rec := range st.PlanFixers {
		if rec.Status == "" {
			if err := stopper.StopStrand(rec.StrandGUID); err != nil {
				return stateChanged, fmt.Errorf("websterengine: stop leftover plan fixer strand %s before respawn: %w", rec.StrandGUID, err)
			}
			rec.Status = DigestStatusDead
			rec.DeadReason = DeadReasonDied
			stateChanged = true
		}
	}

	return stateChanged, nil
}

// countBegunForkBatches counts the fork batches in st whose SessionID equals sessionID.
// It is the baseline of the run-exit audit cross-check.
// BeginBatch recorded each counted batch under this session, so its fork must show in the whole-session audit count.
// Scoping to the session matters: that audit covers only the current session's subagents directory.
// A resumed run's fresh Master never forked the batches a prior session completed.
// Counting them would fail every legitimate resume.
func countBegunForkBatches(st *State, sessionID string) int {
	if st == nil {
		return 0
	}
	count := 0
	for _, bs := range st.Batches {
		if bs != nil && bs.Kind == "fork" && bs.SessionID == sessionID {
			count++
		}
	}
	return count
}

// Run drives one `lym webster run` invocation to completion.
// It takes the run-level lease and runs the validation gate;
// it reclaims leftover strands, guards the plan fingerprint with its --fresh escape, and spawns Master to outcome.
// ErrRunBusy and ErrFingerprintMismatch are exported sentinels that Run may return.
// A non-done shuttle outcome returns a *MasterDiedError or *MasterTimeoutError.
// A done outcome passes the run-exit audit.
// Policy findings nobody dispositioned become run-level warnings on RunResult.Warnings.
// An undispositioned correctness finding demotes the outcome to stuck, as a done whose verify gate failed does.
// Run hands Merriam's spawn the plan-level verify as a must-pass gate entry named `verify` (NewVerifyGate).
// So a red tree re-prompts Merriam's live session, and a gate that never passes ends the run stuck.
// Every other entry of RunDeps.Gate is wrapped so that its failure writes the verify-gate report and re-prompts as the verify entry does.
// Every recorded audit warning is appended to summary.md's "Audit warnings" section when that file exists.
// When it exists, its "Batch gates red on unrelated failures" section lists each batch gate red on unrelated failures.
// A recorded batch at a dead end refuses the run with ErrBatchDeadEnd before Master is spawned, since Master would only end the run stuck on it.
// With RunOptions.AutoRebaseline, a changed plan is rebaselined and saved before anything else acts on the run, and the warning naming the accepted cards joins RunResult.Warnings, summary.md's "Plan rebaselined" section and a stuck outcome's reason;
// every error Run returns after the accepted rebaseline opens with that warning, and each plan refusal that follows it names re-stepping the row and wraps ErrAutoRebaseline.
func Run(deps RunDeps, opts RunOptions) (_ RunResult, err error) {
	var rebaselineWarning string
	defer func() {
		if err != nil && rebaselineWarning != "" {
			err = fmt.Errorf("%s: %w", rebaselineWarning, err)
		}
	}()

	if err := os.MkdirAll(deps.Geom.WebsterDir, 0o755); err != nil {
		return RunResult{}, fmt.Errorf("webster: create webster dir %s: %w", deps.Geom.WebsterDir, err)
	}
	if err := os.MkdirAll(deps.Geom.ScratchDir, 0o755); err != nil {
		return RunResult{}, fmt.Errorf("webster: create webster scratch dir %s: %w", deps.Geom.ScratchDir, err)
	}

	runLock, locked, err := lock.TryAcquireWriteLock(filepath.Join(deps.Geom.ScratchDir, runLockName))
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: acquire run lock in %s: %w", deps.Geom.ScratchDir, err)
	}
	if !locked {
		return RunResult{}, fmt.Errorf("%w: %q (run.lock held); way forward: wait for it to finish, or check `lym webster status`", ErrRunBusy, deps.Geom.ScratchDir)
	}
	defer runLock.Release()

	// A record is bounded to one Webster call.
	// The removal sits behind the lock, so a refused-busy Run never removes the live run's record.
	if err := RemoveConflictRecord(deps.Geom.ConflictDir()); err != nil {
		logger.Warn("websterengine: stale plan-conflict record not removed", "err", err)
	}

	// The overview frame is hashed from the bytes this parse accepts;
	// a file changing after the parse cannot make the frame unreadable.
	var overview []byte
	plan, err := planparser.ParsePlanFrom(deps.Geom.PlanDir, func(name string) ([]byte, error) {
		data, err := os.ReadFile(filepath.Join(deps.Geom.PlanDir, name))
		if name == runplan.PlanOverviewFile {
			overview = data
		}
		return data, err
	})
	if err != nil {
		return RunResult{}, err
	}

	// The approval gate fires here, at entry;
	// the full validation gate runs further down, once the state phase has settled:
	// its resolve-backed half must be scoped by the completed cards that only state.json knows about.
	if !plan.Approved {
		return RunResult{}, fmt.Errorf("webster: plan %s is not approved (frontmatter approved: is not true); webster never runs an unapproved plan; way forward: approve the plan through its review, then re-run `lym webster run`", deps.Geom.PlanDir)
	}

	if deps.Batcher == nil {
		return RunResult{}, ErrNilBatcher
	}
	// recover-batch spawns the recovery role, so this check is a pre-flight only;
	// a role without a resolved choice is left to the spawn that refuses it.
	for _, role := range []Role{RoleMaster, RoleRecovery} {
		if choice, ok := deps.Roles[role]; ok {
			if err := roleAuditEngine(deps.Engines, role, choice); err != nil {
				return RunResult{}, err
			}
		}
	}
	// Run adds the `verify` entry itself, so a caller's gate naming one would run beside it.
	for _, e := range deps.Gate {
		if e.Name == verifyGateName {
			return RunResult{}, fmt.Errorf("webster: RunDeps.Gate already names an entry %q; Run adds the plan-level verify gate itself; way forward: drop the %q entry from the Weave row's gates", verifyGateName, verifyGateName)
		}
	}
	fingerprint, err := runplan.Fingerprint(deps.Geom.PlanDir)
	if err != nil {
		return RunResult{}, err
	}
	fileHashes, err := runplan.PlanFileHashes(deps.Geom.PlanDir)
	if err != nil {
		return RunResult{}, err
	}
	frameHash, err := runplan.OverviewFrameHashOf(overview)
	if err != nil {
		panic(fmt.Sprintf("websterengine: the overview planparser.ParsePlanFrom accepted has no frame: %v", err))
	}

	// Serialize the whole state phase against every other verb's state read-modify-write through AcquireStateMutation:
	// load, entry-time reclaim, fresh archive and re-init, and the post-start strand record.
	// The lock is released right after the strand record lands, never held across Master's own wait.
	mutateLock, err := AcquireStateMutation(deps.Geom.ScratchDir)
	if err != nil {
		return RunResult{}, err
	}
	mutateHeld := true
	defer func() {
		if mutateHeld {
			_ = mutateLock.Release()
		}
	}()

	st, err := LoadState(deps.Geom.WebsterDir, deps.Geom.ScratchDir)
	if err != nil {
		return RunResult{}, err
	}

	// Entry-time reclaim runs before anything else acts on the loaded state;
	// that includes the --fresh archive, which would discard the only record of these strands.
	// A prior run whose process died mid-wait leaves a live Master pane (or a live recovery strand).
	// That pane or strand keeps driving on its own.
	reclaimedFixers, err := reclaimEntryTimeStrands(deps.Stopper, st)
	if err != nil {
		return RunResult{}, err
	}
	if reclaimedFixers {
		// Persisted before anything fallible follows,
		// so a run that fails before its Master spawn still leaves the reclaimed fixer records terminal.
		if err := SaveState(deps.Geom.WebsterDir, deps.Geom.ScratchDir, st); err != nil {
			return RunResult{}, err
		}
	}

	freshDrop, freshWarnings, err := freshPendingDrop(deps.Engines, deps.Geom, st, opts)
	if err != nil {
		return RunResult{}, err
	}

	// The state phase decides which partition the run uses:
	// a new state forms one with deps.Batcher and records it, and any other state reads its recorded one.
	sizes := batcher.DiskSizes(deps.Geom.WorktreeRoot)
	var batches []batcher.Batch
	// rebaselineStep is the step the plan refusals name once an auto-rebaseline was accepted, and empty otherwise.
	var rebaselineStep string
	newPartition := func() ([]batcher.Batch, error) {
		instructionFiles, err := deps.instructionFiles()
		if err != nil {
			return nil, err
		}
		base, err := MerriamBase(deps.Geom, instructionFiles)
		if err != nil {
			return nil, fmt.Errorf("%w; way forward: transient, %s", err, deps.reentryStep())
		}
		formed, err := formBatches(plan, deps.Batcher, sizes, 0, base)
		if err != nil {
			return nil, err
		}
		if len(formed) == 0 {
			return nil, zeroBatchesError(deps.Geom.PlanDir, "")
		}
		return formed, nil
	}
	recordedBatches := func() ([]batcher.Batch, error) {
		recorded, err := ExecutionBatches(plan, st, deps.Batcher, sizes, batcher.StartBase{})
		if err != nil {
			return nil, err
		}
		if len(recorded) == 0 {
			return nil, blockedByAutoRebaseline(zeroBatchesError(deps.Geom.PlanDir, rebaselineStep), rebaselineStep)
		}
		return recorded, nil
	}

	switch {
	case st == nil:
		batches, err = newPartition()
		if err != nil {
			return RunResult{}, err
		}
		guid, err := newRunGUID()
		if err != nil {
			return RunResult{}, err
		}
		st = &State{
			RunGUID: guid,
			State: runplan.State{
				PlanFingerprint:       fingerprint,
				PlanFileHashes:        fileHashes,
				PlanOverviewFrameHash: frameHash,
				Batches:               map[int]*BatchState{},
			},
		}
		RecordPartition(st, batches)
		if err := runplan.StorePlanBaseline(deps.Geom.WebsterDir, deps.Geom.PlanDir, fileHashes); err != nil {
			return RunResult{}, err
		}
		if err := SaveState(deps.Geom.WebsterDir, deps.Geom.ScratchDir, st); err != nil {
			return RunResult{}, err
		}

	case st.PlanFingerprint != fingerprint, freshDrop:
		if !opts.Fresh && opts.AutoRebaseline {
			rebaselineWarning, err = autoRebaseline(deps, plan, st, sizes)
			if err != nil {
				return RunResult{}, err
			}
			rebaselineStep = deps.reentryStep()
			batches, err = recordedBatches()
			if err != nil {
				return RunResult{}, err
			}
			break
		}
		if !opts.Fresh {
			return RunResult{}, fmt.Errorf("%w: on-disk plan fingerprint %s does not match this run's recorded fingerprint %s; the plan changed since state.json was created; %s", ErrFingerprintMismatch, fingerprint, st.PlanFingerprint, fingerprintMismatchWayForward(st, deps.Geom.PlanDir, deps.Geom.WebsterDir, deps.reentryStep()))
		}

		batches, err = newPartition()
		if err != nil {
			return RunResult{}, err
		}
		if err := archiveRunInPlace(deps.Geom, time.Now); err != nil {
			return RunResult{}, err
		}
		// The drop is committed once the run record is archived.
		// Only a done outcome carries RunResult.Warnings;
		// each drop is logged here too, where every later refusal, Master outcome and error still leaves it on record.
		for _, w := range freshWarnings {
			logger.Warn("websterengine: --fresh dropped a pending audit finding", "warning", w)
		}

		guid, err := newRunGUID()
		if err != nil {
			return RunResult{}, err
		}
		st = &State{
			RunGUID: guid,
			State: runplan.State{
				PlanFingerprint:       fingerprint,
				PlanFileHashes:        fileHashes,
				PlanOverviewFrameHash: frameHash,
				Batches:               map[int]*BatchState{},
			},
		}
		RecordPartition(st, batches)
		if err := runplan.StorePlanBaseline(deps.Geom.WebsterDir, deps.Geom.PlanDir, fileHashes); err != nil {
			return RunResult{}, err
		}
		if err := SaveState(deps.Geom.WebsterDir, deps.Geom.ScratchDir, st); err != nil {
			return RunResult{}, err
		}

	default:
		batches, err = recordedBatches()
		if err != nil {
			return RunResult{}, err
		}
	}

	if len(st.PendingAuditFindings) > 0 {
		return RunResult{}, pendingAuditFindingsError(deps.Engines, st, deps.Geom, deps.reentryStep())
	}
	if err := deadEndBatchError(deps.Geom, st, batches, deps.reentryStep()); err != nil {
		return RunResult{}, err
	}

	// Validation runs here, after the state phase settles,
	// and its resolve-backed half is scoped to the cards whose work has not landed yet.
	// A whole-plan check on a resume would flag every completed Create, Delete and Rename card as blocking.
	// It would also refuse the very resume the verb's help promises.
	// A fresh run has no completed cards, so it gets the whole-plan answer unchanged.
	// The plan-unapproved gate fired at entry, and the format-only set of ValidateDispatch leaves it out.
	// The scope comes from DispatchScope.
	// A batch begun but not recorded may already have landed its work, or not yet,
	// so its forthcoming Create targets stay out of the status check.
	begun, forthcoming := DispatchScope(batches, st)
	index, err := deps.Geom.index()
	if err != nil {
		return RunResult{}, err
	}
	findings, err := index.ValidateDispatch(plan, deps.Geom.WorktreeRoot, begun, forthcoming)
	// The resolve pass canonicalizes handles and rewrites the plan on disk before it reports either a finding or an error,
	// so the staleness re-baseline runs here, ahead of both refusals below, and is persisted immediately.
	// Restamping after the refusals would leave state.json describing the pre-rewrite bytes,
	// and the next run would refuse that state as a foreign edit.
	// A restamp or save failure never masks err.
	if rebaseErr := restampAndSaveFingerprint(deps.Geom, st); rebaseErr != nil {
		if err == nil {
			return RunResult{}, rebaseErr
		}
		// Both failed.
		// The re-baseline failure never masks err, since the validation verdict is what the operator asked for,
		// but it is not dropped either.
		// The resolve pass has already rewritten the plan on disk, so a state.json still holding the
		// pre-rewrite fingerprint makes the next run refuse this run's own edit as a foreign one,
		// with ErrFingerprintMismatch, and the advised --fresh restarts into the same refusal.
		// Both errors are reported.
		err = fmt.Errorf("%w; additionally, persisting the plan-fingerprint re-baseline this run had already earned failed: %v", err, rebaseErr)
	}
	if err != nil {
		if errors.Is(err, planindex.ErrQuarryUnavailable) {
			// The error names quarry, not the plan:
			// a gate that could not read the code has found no plan defect to refuse the run over.
			quarryStep := "re-run `lym webster run`"
			if rebaselineStep != "" {
				quarryStep = rebaselineStep
			}
			return RunResult{}, blockedByAutoRebaseline(fmt.Errorf("webster: quarry could not answer validating plan %s: %w; way forward: transient, %s once quarry answers", deps.Geom.PlanDir, err, quarryStep), rebaselineStep)
		}
		return RunResult{}, err
	}
	if hasBlockingFinding(findings) {
		msgs := make([]string, len(findings))
		for i, f := range findings {
			msgs[i] = f.Error()
		}
		wayForward := "fix the named cards in the plan, run `lym webster rebaseline --card NN` naming each card you edited when state.json already records this run, then re-run `lym webster run`"
		if rebaselineStep != "" {
			wayForward = "fix the named cards in the plan, then " + rebaselineStep
		}
		return RunResult{}, blockedByAutoRebaseline(fmt.Errorf("webster: plan validation refused this run (%d finding(s)): %s; way forward: %s", len(findings), strings.Join(msgs, "; "), wayForward), rebaselineStep)
	}
	// The re-baseline runs once, at the resolve pass, ahead of both refusals, and persists itself.

	// The fixer's gate call renders before the first archive,
	// so a hub whose `webster-fix` key the config lacks refuses with nothing changed.
	gateConfig, err := deps.Geom.GateConfig()
	if err != nil {
		return RunResult{}, err
	}
	verifyFixGate, err := gateConfig.AgentGateCall("webster-fix")
	if err != nil {
		return RunResult{}, err
	}

	if _, err := archiveStaleOutcome(deps.Geom.WebsterDir, time.Now); err != nil {
		return RunResult{}, err
	}
	if _, err := ArchiveStaleSummary(deps.Geom.WebsterDir, time.Now); err != nil {
		return RunResult{}, err
	}

	outcomePath, err := filepath.Abs(OutcomePath(deps.Geom.WebsterDir))
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: resolve outcome path: %w", err)
	}
	summaryPath, err := filepath.Abs(summaryparser.Path(deps.Geom.WebsterDir))
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: resolve summary path: %w", err)
	}

	// A verify-gate report left by an earlier run describes an earlier attempt and would be read as this run's.
	verifyGateReportPath, err := filepath.Abs(VerifyGateReportPath(deps.Geom.ReportsDir))
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: resolve verify-gate report path: %w", err)
	}
	if err := os.Remove(verifyGateReportPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return RunResult{}, fmt.Errorf("webster: remove stale verify-gate report: %w", err)
	}

	// The fixer fork's prompt is rendered and written by Go up front:
	// Master may write nothing but its two contract files and the friction notes the run's Master prompts named.
	verifyFixNotePath := friction.NotePath(deps.FrictionDir, "webster-verify-fix")
	choice, ok := deps.Roles[RoleMaster]
	if !ok {
		return RunResult{}, fmt.Errorf("webster: no resolved model-spec for role %q", RoleMaster)
	}
	engine := deps.Engines.EngineName(choice)
	verifyFixPrompt, err := RenderVerifyFixPrompt(verifyGateReportPath, deps.Geom.PaneCwd, deps.Geom.PlanDir, deps.Geom.StencilsDir, engine, outcomePath, summaryPath, verifyFixNotePath, verifyFixGate)
	if err != nil {
		return RunResult{}, err
	}
	if err := os.MkdirAll(deps.Geom.PromptsDir, 0o755); err != nil {
		return RunResult{}, fmt.Errorf("webster: create prompts dir %s: %w", deps.Geom.PromptsDir, err)
	}
	verifyFixPromptPath, err := filepath.Abs(filepath.Join(deps.Geom.PromptsDir, verifyFixPromptFileName))
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: resolve verify-fix prompt path: %w", err)
	}
	if err := os.WriteFile(verifyFixPromptPath, verifyFixPrompt, 0o644); err != nil {
		return RunResult{}, fmt.Errorf("webster: write verify-fix prompt %s: %w", verifyFixPromptPath, err)
	}

	parentDecisions, err := discussionparser.AddedDecisionTexts(deps.Geom.DecisionRecordPath)
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: read the parent decisions from %s: %w; way forward: transient, %s", deps.Geom.DecisionRecordPath, err, deps.reentryStep())
	}
	patternChanges, err := discussionparser.DeclaredPatternChanges(deps.Geom.DecisionRecordPath)
	if err != nil {
		return RunResult{}, fmt.Errorf("%w %s", err, deps.reentryStep())
	}
	masterNotePath := friction.NotePath(deps.FrictionDir, "webster-master")
	// Read before the spawn, so nothing Master writes can be in it.
	masterRecordsBase, err := recordsBaseline(deps.Geom)
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: read the records side's HEAD: %w; way forward: transient, %s", err, deps.reentryStep())
	}
	prompt, err := RenderMasterPrompt(batches, st, outcomePath, summaryPath, verifyFixPromptPath, deps.Geom.PlanDir, deps.Config.SelfFixCap, deps.Geom.PaneCwd, deps.Geom.WorktreeRoot, deps.Geom.StencilsDir, engine, patternChanges, parentDecisions, masterNotePath, deps.Geom.ParentName)
	if err != nil {
		return RunResult{}, err
	}

	spec := shuttleengine.Spec{
		Prompt:       string(prompt),
		PromptEngine: engine,
		// Both output files are required:
		// shuttle classifies this run done only once both land,
		// so a Master that writes outcome.yaml but never reaches its summary.md final action never falsely reads as finished.
		OutputFiles:   []string{outcomePath, summaryPath},
		ModelChoice:   choice,
		ConfigRole:    agentconfig.RoleWebster,
		Skills:        deps.LanguageSkills,
		ForkSubagents: true,
		// The Master stencil ends its turn after each backgrounded call and wakes on its completion.
		Requires: []shuttleengine.Requirement{shuttleengine.RequirementBackgroundWake},
		// The wait marker omits recover-batch, fix-verify and fix-plan; webster.recovery_timeout_min bounds each.
		AwaitedShellPrefixes: slices.Clone(masterAwaitedShellPrefixes),
		Role:                 MerriamStrandRole,
		RowName:              deps.RowName,
		Segment:              segmentcolor.Webster,
		Interactive:          false,
		Timeout:              time.Duration(deps.Config.MasterTimeoutMin) * time.Minute,
	}

	// The state-mutation lease acquired above is held across this call.
	// It spans the provider's startup window, bounded by shuttle.startup_timeout_s.
	// At run entry no batch forks exist yet, so the hold stalls nothing in practice.
	verifyGate, gateNotes := NewVerifyGate(deps.Geom, deps.Config.VerifyGateAttempts, batches, deps.ParentBranch, deps.FrictionDir, verifyFixPromptPath)
	gate := make(shuttleengine.GateSpec, 0, len(deps.Gate)+1)
	for _, entry := range deps.Gate {
		gate = append(gate, wrapRunLevelEntry(entry, verifyGateReportPath, verifyFixPromptPath, gateNotes))
	}
	gate = append(gate, shuttleengine.GateEntry{Name: verifyGateName, Gate: verifyGate, Attempts: deps.Config.VerifyGateAttempts, Reprompt: verifyGateReprompt(verifyFixPromptPath, gateNotes)})
	handle, err := deps.Starter.StartMaster(spec, gate)
	if err != nil {
		err = shuttleengine.ModelKey{Module: "webster", Key: "master"}.Wrap(err)
		if errors.Is(err, shuttleengine.ErrRequirementsUnmet) {
			return RunResult{}, fmt.Errorf("webster: start master: %w", err)
		}
		return RunResult{}, fmt.Errorf("webster: start master: %w; way forward: transient, re-run `lym webster run`", err)
	}

	// Record and persist Master's strand GUID as soon as it exists.
	// This comes before FindRun resolves the session ID, since FindRun can fail.
	// The entry-time reclaim is the only thing that can stop a still-live Master left behind by a dead run process,
	// and it keys off MasterStrand.
	// If FindRun failed after a live pane was spawned but before the strand was durable:
	// that pane would be invisible to every future reclaim.
	// Two saves, not one, keep the reclaimable record ahead of the fallible resolve.
	st.MasterStrand = handle.StrandGUID()
	if masterNotePath != "" && !slices.Contains(st.MasterNotePaths, masterNotePath) {
		st.MasterNotePaths = append(st.MasterNotePaths, masterNotePath)
	}
	st.MasterRecordsBase = masterRecordsBase
	st.MasterRow = deps.RowName
	if err := SaveState(deps.Geom.WebsterDir, deps.Geom.ScratchDir, st); err != nil {
		return RunResult{}, err
	}

	runState, _, err := shuttleengine.FindRun(deps.ShuttleCfg, deps.Geom.AnchorRoot, st.MasterStrand)
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: resolve spawned master run: %w", err)
	}
	st.MasterSessionID = runState.SessionID
	st.MasterEngine = runState.Engine

	// Second save: the session ID the verbs read.
	if err := SaveState(deps.Geom.WebsterDir, deps.Geom.ScratchDir, st); err != nil {
		return RunResult{}, err
	}

	// The state phase is over; release the mutation lease before blocking on Master.
	// Master's own begin-batch and record-batch calls need the lease free.
	_ = mutateLock.Release()
	mutateHeld = false

	result, err := handle.Wait()
	if err != nil {
		return RunResult{}, fmt.Errorf("webster: run master: %w", err)
	}

	// The note is best-effort and written at every return below, once the outcome is known,
	// so a hang's evidence outlives a non-done run.
	noteExpiredShells := func(outcome backgroundShellOutcome) {
		if err := writeBackgroundShellFrictionNote(deps.FrictionDir, result.EndedShells, outcome); err != nil {
			logger.Warn("websterengine: background shell friction note not written", "err", err)
		}
	}

	switch result.Outcome {
	case shuttleengine.OutcomeDone:
		runResult, doneErr := finishMasterDone(deps, batches, outcomePath, summaryPath, result, freshWarnings, rebaselineWarning, gateNotes)
		if doneErr != nil {
			noteExpiredShells(errorShellOutcome(doneErr, false))
			return RunResult{}, doneErr
		}
		noteExpiredShells(finishedShellOutcome(runResult))
		return runResult, nil

	case shuttleengine.OutcomeDied:
		err := &MasterDiedError{SessionID: result.SessionID, RunDir: result.RunDir}
		logger.Warn("websterengine: master run died", "outcome", result.Outcome, "sessionID", result.SessionID, "runDir", result.RunDir)
		noteExpiredShells(errorShellOutcome(err, true))
		return RunResult{}, err

	case shuttleengine.OutcomeTimeout:
		err := &MasterTimeoutError{SessionID: result.SessionID, RunDir: result.RunDir}
		logger.Warn("websterengine: master run timed out", "outcome", result.Outcome, "sessionID", result.SessionID, "runDir", result.RunDir)
		noteExpiredShells(errorShellOutcome(err, true))
		return RunResult{}, err

	default:
		err := fmt.Errorf("webster: master run returned unrecognized shuttle outcome %q", result.Outcome)
		logger.Warn("websterengine: master run returned unrecognized shuttle outcome", "outcome", result.Outcome, "sessionID", result.SessionID, "runDir", result.RunDir)
		noteExpiredShells(errorShellOutcome(err, true))
		return RunResult{}, err
	}
}

// finishMasterDone maps a shuttle-done Master run onto its RunResult.
// It maps the outcome file, applies the verify gate, and collects the run's warnings.
// A flaky pass of the verify gate becomes a warning, and a failed gate demotes a done outcome to stuck.
// Every outcome that returns a RunResult (done or stuck) carries one warning per expired shell.
// The summary's background-shell section is done-only.
// freshWarnings holds the run's entry-time observations, and gateNotes holds the verify gate's flaky-pass notes.
// rebaselineWarning is the warning of an auto-rebaseline accepted at entry, empty when none ran.
// It leads the warnings, opens a stuck outcome's reason after the verify-gate demotion,
// and a done outcome writes it into summary.md's "Plan rebaselined" section.
func finishMasterDone(deps RunDeps, batches []batcher.Batch, outcomePath, summaryPath string, result shuttleengine.Result, freshWarnings []string, rebaselineWarning string, gateNotes *VerifyGateNotes) (RunResult, error) {
	runResult, mapErr := mapMasterDone(deps, batches, outcomePath, summaryPath, result)
	if mapErr != nil {
		return RunResult{}, mapErr
	}
	runResult.Gate = result.Gate
	entryWarnings := freshWarnings
	if rebaselineWarning != "" {
		entryWarnings = append([]string{rebaselineWarning}, freshWarnings...)
	}
	runResult.Warnings = append(entryWarnings, runResult.Warnings...)
	// The plan-level verify ran as a gate on Master's own session, so a flaky pass reaches the run here, after the wait.
	flakyWarnings, err := gateNotes.Apply(deps.Geom.WebsterDir)
	if err != nil {
		return RunResult{}, err
	}
	runResult.Warnings = append(runResult.Warnings, flakyWarnings...)
	// The summary section is done-only and is decided before the verify-gate demotion;
	// mapMasterDone has already required its summary.md.
	masterDone := runResult.Outcome == outcomeDone
	// A done whose verify gate did not pass ends stuck;
	// Master's own stuck keeps its own reason.
	// outcome.yaml is never rewritten.
	if result.Gate != nil && !result.Gate.Passed && masterDone {
		runResult.Outcome = outcomeStuck
		runResult.StuckReason = verifyGateStuckReason(deps.Geom.ReportsDir, result.Gate, deps.reentryStep())
	}
	if rebaselineWarning != "" && runResult.Outcome == outcomeStuck {
		runResult.StuckReason = rebaselineWarning + ": " + runResult.StuckReason
	}
	// Each shell the run ended over is warned on every outcome that returns a RunResult.
	// The warning states the outcome after the demotion.
	shellOutcome := finishedShellOutcome(runResult)
	for _, shell := range result.EndedShells {
		runResult.Warnings = append(runResult.Warnings, expiredShellWarning(shell, shellOutcome))
	}
	if masterDone {
		if err := AppendBackgroundShells(deps.Geom.WebsterDir, result.EndedShells); err != nil {
			return RunResult{}, err
		}
		if err := appendRebaselineWarning(deps.Geom.WebsterDir, rebaselineWarning); err != nil {
			return RunResult{}, err
		}
	}
	// Every warning recorded this run, at record-batch or at run exit, reaches summary.md once, whatever the outcome.
	// So does every batch gate red on unrelated failures.
	// A missing summary on a non-done outcome skips the sections.
	if err := appendRecordedSections(deps, batches, summaryPath); err != nil {
		return RunResult{}, err
	}
	return runResult, nil
}

// mapMasterDone maps a shuttle-level OutcomeDone Master spawn onto RunResult:
// strict outcome.yaml parsing, summary.md validation (required for done,
// best-effort otherwise), and every-batch-terminal-done and run-exit audit
// cross-checks (done outcomes only).
// The run-exit audit's warnings ride RunResult.Warnings, and its stuck reason demotes a done outcome to outcomeStuck.
func mapMasterDone(deps RunDeps, batches []batcher.Batch, outcomePath, summaryPath string, result shuttleengine.Result) (RunResult, error) {
	outcome, err := parseOutcome(outcomePath)
	if err != nil {
		// Run archives a stale outcome.yaml at entry, so a re-run starts a fresh Master that writes a new one.
		return RunResult{}, fmt.Errorf("%w; way forward: re-run `lym webster run`; the stale file is archived and a fresh Master writes a new one", err)
	}

	var summaryTitle string
	var auditWarnings []string
	if outcome.Outcome == outcomeDone {
		// Required: a done run with a missing or malformed summary.md is a
		// hard error, never guessed — the artifact is the future
		// loom-finalize PR-text source.
		summary, err := summaryparser.Parse(summaryPath)
		if err != nil {
			return RunResult{}, fmt.Errorf("webster: run reached outcome: done but summary.md is missing or malformed: %w%s", err, runExitWayForward)
		}
		summaryTitle = summary.Title

		// outcome: done is a whole-plan claim: every batch must carry a persisted terminal done record.
		// This closes the begin-without-record leg of the two-layer bracket enforcement at run exit.
		// A Master that wrote done while a batch was begun but never recorded is caught here.
		// A fork that slipped past record-batch is one such case.
		if err := verifyEveryBatchDone(deps.Geom.WebsterDir, deps.Geom.ScratchDir, batches); err != nil {
			return RunResult{}, err
		}

		var auditStuck string
		auditWarnings, auditStuck, err = runExitAuditCrossCheck(deps, outcomePath, summaryPath, result)
		if err != nil {
			return RunResult{}, err
		}
		// An undispositioned correctness finding demotes Master's done to stuck;
		// outcome.yaml is never rewritten.
		if auditStuck != "" {
			outcome.Outcome = outcomeStuck
			outcome.StuckReason = auditStuck
		}
	} else if summary, err := summaryparser.Parse(summaryPath); err == nil {
		// summary.md is optional on stuck: it is read best-effort and is never a hard error.
		summaryTitle = summary.Title
	}

	return RunResult{
		Outcome:      outcome.Outcome,
		StuckReason:  outcome.StuckReason,
		BatchesDone:  outcome.BatchesDone,
		SummaryTitle: summaryTitle,
		Warnings:     auditWarnings,
	}, nil
}

// zeroBatchesError is the refusal for a plan whose cards form no batch: nothing to build is a malformed plan.
// A set step replaces the manual rebaseline and run verbs in the way forward, an empty one keeps them.
func zeroBatchesError(planDir, step string) error {
	wayForward := "fix the plan's cards, run `lym webster rebaseline --card NN` naming each card you edited when state.json already records this run, then re-run `lym webster run`"
	if step != "" {
		wayForward = "fix the plan's cards, then " + step
	}
	return fmt.Errorf("webster: plan %s produced zero execution batches; nothing to build is a malformed plan, never a vacuous outcome: done; way forward: %s", planDir, wayForward)
}

// verifyEveryBatchDone reloads the persisted state,
// and it confirms every batch in batches carries a terminal record whose status is done.
// That is the whole-plan invariant an outcome: done claims.
// A batch with no record, a non-terminal record, or a terminal non-done record (stuck or dead) is an offender.
// Each offender means Master wrote done while that batch was not built.
// Most importantly, a batch begun but never recorded is one the transcript-count cross-check alone cannot catch.
// Its fork transcript can exist with no record-batch consuming it.
// State is reloaded fresh, because any copy captured before Master spawned is stale by run exit:
// begin-batch and record-batch mutate the state repeatedly.
// scratchDir locates the state.json lock, which lives outside websterDir.
func verifyEveryBatchDone(websterDir, scratchDir string, batches []batcher.Batch) error {
	st, err := LoadState(websterDir, scratchDir)
	if err != nil {
		return err
	}
	if st == nil {
		return fmt.Errorf("webster: run reached outcome: done but no state.json exists — no batch was ever recorded%s", runExitWayForward)
	}

	var offenders []string
	for _, b := range batches {
		number, slug := runplan.BatchIdentity(b)
		bs, ok := st.Batches[number]
		switch {
		case !ok || bs == nil:
			offenders = append(offenders, fmt.Sprintf("%02d-%s (never recorded)", number, slug))
		case waitsOnParent(bs):
			offenders = append(offenders, fmt.Sprintf("%02d-%s (waits on its parent: %s)", number, slug, waitingNeed(bs)))
		case !bs.Terminal:
			offenders = append(offenders, fmt.Sprintf("%02d-%s (begun, not recorded terminal)", number, slug))
		case bs.Status != DigestStatusDone:
			offenders = append(offenders, fmt.Sprintf("%02d-%s (%s)", number, slug, bs.Status))
		}
	}
	if len(offenders) > 0 {
		return fmt.Errorf("webster: run reached outcome: done but %d batch(es) lack a terminal done record: %s — a batch was begun without being recorded done, or Master claimed done prematurely%s", len(offenders), strings.Join(offenders, ", "), runExitWayForward)
	}
	return nil
}

// runExitAuditCrossCheck is the run-exit backstop for a done outcome on a fork-authorized Master spawn.
// A nil result.ForkAudit is a hard error, since the whole-session audit did not complete and is never skipped.
// It runs CheckParent and CheckFork over the whole-session facts.
// The audited fork-transcript count must be at least the number of batches begun with Kind `fork` in this Master session.
// Batches begun by an earlier, crashed session are outside this audit.
// A shortfall means a batch was recorded without its fork surviving the audit, and is an error.
//
// Findings already held in the state's ledger are dropped.
// The whole-session audit repeats findings that earlier batch checks already warned on or failed a batch for.
// A policy finding nobody dispositioned becomes a run-level warning.
// The warning is saved to state.json before the lease is released, and its text is returned in warnings.
// A correctness finding nobody dispositioned yields stuckReason.
// It names each finding once, with the reason its path is uncheckable, and the numbered way forward.
// Each finding is recorded in State.PendingAuditFindings, not dispositioned,
// and it blocks run entry until AcceptPendingAudit clears it.
// The outcome file stays on disk for diagnosis; it is never removed.
func runExitAuditCrossCheck(deps RunDeps, outcomePath, summaryPath string, result shuttleengine.Result) (warnings []string, stuckReason string, err error) {
	if result.ForkAudit == nil {
		return nil, "", fmt.Errorf("webster: run reached outcome: done on a fork-authorized master spawn but its whole-session fork audit did not complete (nil ForkAudit) — this is fail-loud, never skipped%s", runExitWayForward)
	}

	mutateLock, err := AcquireStateMutation(deps.Geom.ScratchDir)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = mutateLock.Release() }()

	// Reload state fresh: begin-batch/record-batch mutated and persisted it
	// repeatedly across Master's whole run, so the in-memory copy captured
	// before Master ever spawned is stale by run-exit.
	st, err := LoadState(deps.Geom.WebsterDir, deps.Geom.ScratchDir)
	if err != nil {
		return nil, "", err
	}
	if st == nil {
		return nil, "", fmt.Errorf("webster: run-exit audit cross-check: no state.json to disposition findings against%s", runExitWayForward)
	}

	planDirs, err := planDirSpellings(deps.Geom)
	if err != nil {
		return nil, "", err
	}
	websterDirs, err := websterDirSpellings(deps.Geom)
	if err != nil {
		return nil, "", err
	}
	var candidates []AuditViolation
	candidates = append(candidates, CheckParent(*result.ForkAudit, outcomePath, summaryPath, st.MasterNotePaths, deps.Geom.PaneCwd, deps.RefMatcher)...)
	for _, f := range result.ForkAudit.Forks {
		candidates = append(candidates, CheckFork(f, outcomePath, summaryPath, deps.Geom.PaneCwd, planDirs, websterDirs, forkOwnReport(st, deps.Geom, f.TranscriptPath), deps.RefMatcher)...)
	}

	// Classification is the only fallible step and runs before any mutation.
	var policy, correctness []classifiedFinding
	for _, v := range candidates {
		id := findingIdentity(result.SessionID, v)
		if isDispositioned(st, id) {
			continue
		}
		severity, err := ClassifyViolation(v, deps.Geom, deps.ReadOnly)
		if err != nil {
			return nil, "", err
		}
		cf := classifiedFinding{ID: id, Violation: v}
		if severity == AuditSeverityCorrectness {
			correctness = append(correctness, cf)
		} else {
			policy = append(policy, cf)
		}
	}

	begun := countBegunForkBatches(st, result.SessionID)
	audited := len(result.ForkAudit.Forks)
	if audited < begun {
		return nil, "", fmt.Errorf("webster: run-exit audit cross-check: %d audited fork transcript(s) is fewer than %d begun fork batch(es) — a batch was recorded without its fork surviving audit%s", audited, begun, runExitWayForward)
	}

	for _, cf := range policy {
		if text, added := recordRunWarning(st, cf.ID, string(cf.Violation.Class), cf.Violation.Detail); added {
			warnings = append(warnings, text)
		}
	}
	if len(warnings) > 0 {
		if err := SaveState(deps.Geom.WebsterDir, deps.Geom.ScratchDir, st); err != nil {
			return nil, "", err
		}
	}

	if len(correctness) > 0 {
		items := make([]findingItem, len(correctness))
		for i, cf := range correctness {
			pending := PendingAuditFinding{ID: cf.ID, Class: string(cf.Violation.Class), Detail: cf.Violation.Detail}
			if p := cf.Violation.Path; p != "" {
				pending.Paths = []string{p}
			}
			items[i] = findingItem{Class: pending.Class, Detail: pending.Detail, Paths: pending.Paths}
			if !hasPendingFinding(st, cf.ID) {
				st.PendingAuditFindings = append(st.PendingAuditFindings, pending)
			}
		}
		if err := SaveState(deps.Geom.WebsterDir, deps.Geom.ScratchDir, st); err != nil {
			return nil, "", err
		}
		clause, wayForward, err := pendingFindingsText(deps.Engines, st, deps.Geom, items, deps.reentryStep())
		if err != nil {
			return nil, "", err
		}
		stuckReason = fmt.Sprintf("run-exit audit found %s; %s", clause, wayForward)
	}

	return warnings, stuckReason, nil
}

// forkOwnReport returns the report the fork behind transcript may write:
// the report of the batch whose ForkTranscripts holds it, or the verify-gate report when no batch does,
// since only the verify-gate fixer fork runs outside a batch bracket.
func forkOwnReport(st *State, geom Geometry, transcript string) string {
	for number, bs := range st.Batches {
		if bs != nil && slices.Contains(bs.ForkTranscripts, transcript) {
			return filepath.Join(geom.ReportsDir, ReportFileName(number, bs.Slug))
		}
	}
	return VerifyGateReportPath(geom.ReportsDir)
}

// hasPendingFinding reports whether st already carries a pending finding with identity id.
func hasPendingFinding(st *State, id string) bool {
	for _, f := range st.PendingAuditFindings {
		if f.ID == id {
			return true
		}
	}
	return false
}

// ErrBatchDeadEnd is the sentinel returned while a recorded batch is at a dead end:
// a state that Master's failure ladder could only end the run stuck on.
var ErrBatchDeadEnd = errors.New("webster: a batch of this run is at a dead end")

// deadEndBatchError returns ErrBatchDeadEnd wrapped with the first batch, in execution order, whose record is a dead end.
// It returns nil when no batch is one.
// A dead end is a terminal batch that is not done, whose recoveries are spent, and that holds no amendment a spawn has not rendered;
// or a dead recovery that earns no retry (`RecoveryRetry`) and holds no such amendment.
// The text depends only on the batch's record and the tree, so an unchanged run refuses with the same text on re-entry.
// A git read that fails while judging a dead recovery returns a plain error naming a re-run, never a dead end.
func deadEndBatchError(geom Geometry, st *State, batches []batcher.Batch, reentry string) error {
	for _, b := range batches {
		number, slug := runplan.BatchIdentity(b)
		bs := st.Batches[number]
		if bs == nil || !bs.Terminal || bs.Status == DigestStatusDone {
			continue
		}
		var why string
		switch {
		case bs.Recoveries >= maxRecoveries && !rendersNewAmendment(bs):
			why = fmt.Sprintf("is %s and has had its %d recoveries", bs.Status, bs.Recoveries)
		case bs.Status == DigestStatusDead && !rendersNewAmendment(bs):
			retry, _, err := recoveryRetryRead(geom, st, number)
			if err != nil {
				return fmt.Errorf("%w; way forward: re-run %s, and if the read keeps failing, %s", err, reentry, wayForwardSteps(resetVerb(ResetToBatchStart, number), reentry))
			}
			if !retry {
				why = "is dead and its recovery earns no retry"
			}
		}
		if why == "" {
			continue
		}
		if bs.Digest != nil && bs.Digest.LastMessage != "" {
			why += fmt.Sprintf(" (its last message: %s)", bs.Digest.LastMessage)
		}
		reset := wayForwardSteps(resetVerb(ResetToBatchStart, number), reentry)
		if recheckable(bs) {
			reset = fmt.Sprintf("way forward: `lym webster recover-batch %d` re-runs its done-checks without spending a recovery while the worktree is clean and HEAD is the commit it failed at, or above it by parent merges alone, and records it done once they pass, as when a parent decision drops a Create target that failed them; or %s",
				number, strings.TrimPrefix(reset, "way forward: "))
		}
		return fmt.Errorf("%w: batch %02d-%s %s, so a Master would only end the run stuck on it; %s; or %s",
			ErrBatchDeadEnd, number, slug, why, reset, freshRestartSteps(reentry))
	}
	return nil
}

// ErrPendingAuditFindings is the sentinel returned while run-exit correctness findings are pending.
var ErrPendingAuditFindings = errors.New("webster: correctness findings from an earlier run exit are pending")

// pendingAuditFindingsError wraps ErrPendingAuditFindings with the pending findings clause and the numbered way forward.
// The way forward is judged over the write history that the engines' audit of st's sessions yields,
// and it ends in reentry on the accept-audit route.
func pendingAuditFindingsError(engines AuditEngines, st *State, geom Geometry, reentry string) error {
	items := make([]findingItem, len(st.PendingAuditFindings))
	for i, f := range st.PendingAuditFindings {
		items[i] = findingItem{Class: f.Class, Detail: f.Detail, Paths: f.Paths}
	}
	clause, wayForward, err := pendingFindingsText(engines, st, geom, items, reentry)
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: %s; %s", ErrPendingAuditFindings, clause, wayForward)
}

// pendingFindingsText renders the findings clause and the way forward for items.
// The write history is loaded only when a path is a contract file.
// The error is a link-resolution, engine-resolution, audit or git probe failure.
func pendingFindingsText(engines AuditEngines, st *State, geom Geometry, items []findingItem, reentry string) (clause, wayForward string, err error) {
	var paths []string
	pathless := false
	for _, it := range items {
		pathless = pathless || len(it.Paths) == 0
		for _, p := range it.Paths {
			if !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
	}
	writes, err := contractWritesFor(engines, st, geom, paths)
	if err != nil {
		return "", "", err
	}
	steps, notes, err := pendingPathsWayForward(geom, st, writes, paths, pathless, reentry)
	if err != nil {
		return "", "", err
	}
	return findingsClause(items, notes), wayForwardSteps(steps...), nil
}

// pendingPathsWayForward returns the ordered steps that clear pending findings naming paths.
// It also returns each path's note for the findings clause.
// A finding with no path clears only through the reset route.
// So does a finding with a path that nothing the run recorded can check.
// A cleared contract file is exempt from that.
// So is a path on the run's records side while st.MasterRecordsBase names a commit its repository holds.
// The steps are then the reset to start, then reentry;
// accept-audit refuses every finding while any one of them cannot be checked.
// Otherwise the steps are the restores, then accept-audit, then reentry.
// The restores are: git checkout of the differing tracked paths to the last batch head;
// restore-plan for plan paths that differ;
// a restore to st.MasterRecordsBase for a records-side path changed since that commit;
// rm for a contract path that a fork, recovery or verify-fixer session wrote last.
// A changed records-side path that exists under geom.FrictionDir takes no restore: the note is kept as written.
// The error is a link-resolution or git probe failure.
func pendingPathsWayForward(geom Geometry, st *State, writes RunWrites, paths []string, pathless bool, reentry string) (steps []string, notes map[string]string, err error) {
	notes = map[string]string{}
	contracts, err := splitContractPaths(geom, writes, paths)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range contracts.Cleared {
		notes[p] = noteClearedContract
	}
	var unclearedPaths []string
	for _, u := range contracts.Uncleared {
		notes[u.Path] = noteWroteLast(u.Writer)
		unclearedPaths = append(unclearedPaths, u.Path)
	}
	plan, rest, err := runplan.SplitPlanPaths(geom.runPlan(), contracts.Rest)
	if err != nil {
		return nil, nil, err
	}
	var tracked, recordsChanged []string
	for _, p := range rest {
		onRecords, clean, err := recordsSideStatus(geom, st.MasterRecordsBase, p)
		if err != nil {
			return nil, nil, err
		}
		if !onRecords {
			tracked = append(tracked, p)
			continue
		}
		if clean {
			notes[p] = noteClearedRecords
			continue
		}
		keep, err := isKeptFrictionNote(geom, p)
		if err != nil {
			return nil, nil, err
		}
		if keep {
			notes[p] = noteKeptFriction
			continue
		}
		notes[p] = noteChangedRecords
		recordsChanged = append(recordsChanged, p)
	}
	rest = tracked
	unchecked := pathless
	for _, p := range slices.Concat(plan, rest) {
		reason, uncheckable, err := uncheckableReason(geom, st, p)
		if err != nil {
			return nil, nil, err
		}
		if uncheckable {
			notes[p] = "cannot be checked: " + reason
			unchecked = true
		}
	}
	bases, err := runplan.RunEvidenceBases(geom.runPlan(), &st.State)
	if err != nil {
		return nil, nil, err
	}
	if len(rest) > 0 && bases.Last == "" && !unchecked {
		for _, p := range rest {
			notes[p] = "cannot be checked: " + reasonNoBatchHead
		}
		unchecked = true
	}
	if unchecked {
		return []string{stepResetToStart, reentry}, notes, nil
	}
	if len(rest) > 0 {
		differing, _, err := runplan.CheckSuspectPaths(geom.runPlan(), &st.State, bases.Last, rest)
		if err != nil {
			return nil, nil, err
		}
		if len(differing) > 0 {
			steps = append(steps, restoreStep(bases.Last, differing))
		}
	}
	if len(plan) > 0 {
		steps = append(steps, stepRestorePlan)
	}
	if len(recordsChanged) > 0 {
		steps = append(steps, recordsRestoreStep(st.MasterRecordsBase, recordsChanged))
	}
	if len(unclearedPaths) > 0 {
		steps = append(steps, "rm "+strings.Join(unclearedPaths, " "))
	}
	return append(steps, stepAcceptAudit, reentry), notes, nil
}

// freshPendingDrop decides whether opts.Fresh discards st's pending audit findings.
// It returns one warning per dropped finding.
// It refuses with ErrPendingAuditFindings, before anything is archived, in three cases:
// a suspect path outside the plan directory still differs from the run's start commit;
// the worktree's HEAD is not the start commit, so an unaudited commit would become the new run's base;
// a plan path differs from the plan the run recorded and restore-plan can undo that:
// either because the store holds the recorded copy or because the file was never recorded.
// The start commit is picked by git ancestry,
// and a recorded commit missing from the repository refuses with the fetch way forward.
// The HEAD refusal comes before the path checks, which run against the start commit.
// When no batch recorded a start, the worktree's HEAD stands in for it.
// When starts are recorded but none is an ancestor of all the others:
// HEAD stands in only while it is an ancestor of every recorded start.
// Three kinds of finding are dropped with the archived state, since no verb could restore the last:
// an unverifiable path, a pathless finding, or a differing plan path whose recorded copy is missing from the store.
// Each such drop's warning says so.
// A batch record with Uncheckable entries counts as a pending finding: its SuspectPaths join the path check,
// and it adds its own drop warning.
func freshPendingDrop(engines AuditEngines, geom Geometry, st *State, opts RunOptions) (drop bool, warnings []string, err error) {
	if !opts.Fresh || st == nil || !hasPendingFindings(st) {
		return false, nil, nil
	}
	bases, err := runplan.RunEvidenceBases(geom.runPlan(), &st.State)
	if err != nil {
		return false, nil, err
	}
	if len(bases.Missing) > 0 {
		return false, nil, fmt.Errorf("%w: %s", ErrPendingAuditFindings, runplan.MissingCommitsClause(bases.Missing))
	}
	head, err := geom.git().HeadSHA(geom.WorktreeRoot)
	if err != nil {
		return false, nil, err
	}
	base := bases.Start
	if base == "" {
		if err := headBeforeEveryStart(geom.git(), geom.WorktreeRoot, head, bases.Starts); err != nil {
			return false, nil, err
		}
		base = head
	}
	if head != base {
		return false, nil, fmt.Errorf("%w: --fresh would drop pending audit findings while HEAD %s is not the run's start commit %s; %s", ErrPendingAuditFindings, head, base, resetToStartSteps(stepRun))
	}
	warnings, err = checkPendingFindings(engines, geom, st, base, freshPendingGuard())
	if err != nil {
		return false, nil, err
	}
	return true, warnings, nil
}

// headBeforeEveryStart refuses --fresh with ErrPendingAuditFindings unless head is an ancestor of, or equal to, every one of starts.
// It is the HEAD rule for recorded starts that share no single oldest commit, as after a branch rewritten mid-run:
// no recorded start can be named as the run's,
// but a HEAD that every one of them descends from carries no commit the run made.
// An empty starts passes, since nothing was recorded to compare with.
// The error is an IsAncestor failure or the refusal.
func headBeforeEveryStart(git Git, worktree, head string, starts []string) error {
	for _, start := range starts {
		ok, err := git.IsAncestor(worktree, head, start)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("%w: --fresh would drop pending audit findings while the batches' recorded start commits %s share no single oldest commit and HEAD %s is not an ancestor of every one of them; %s", ErrPendingAuditFindings, strings.Join(starts, ", "), head, resetToStartSteps(stepRun))
		}
	}
	return nil
}

// appendRecordedSections reloads state and appends the summary.md sections built from it:
// every recorded audit warning as the "Audit warnings" section,
// and every batch gate that failed on failures its batch judged unrelated.
// It is a no-op when the state records neither or summary.md does not exist.
func appendRecordedSections(deps RunDeps, batches []batcher.Batch, summaryPath string) error {
	st, err := LoadState(deps.Geom.WebsterDir, deps.Geom.ScratchDir)
	if err != nil {
		return err
	}
	if st == nil {
		return nil
	}
	if _, err := os.Stat(summaryPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("webster: stat summary %s: %w", summaryPath, err)
	}
	if err := AppendAuditWarnings(deps.Geom.WebsterDir, RecordedAuditWarnings(st, batches)); err != nil {
		return err
	}
	return AppendBatchGateFailures(deps.Geom.WebsterDir, batches, st)
}

// accumulatedCardSHAs walks batches in execution order and collects the CardSHAs of every terminal batch.
// Each SHA gets a matching "NN-slug" label.
// The two slices run in parallel: they let a failure name the cards that touched a failing package.
// A batch with no persisted record contributes nothing;
// the case should not arise once every batch is confirmed terminal-done, so it is handled rather than assumed.
func accumulatedCardSHAs(batches []batcher.Batch, st *State) (shas, labels []string) {
	for _, b := range batches {
		number, slug := runplan.BatchIdentity(b)
		bs, ok := st.Batches[number]
		if !ok || bs == nil {
			continue
		}
		for _, sha := range bs.CardSHAs {
			shas = append(shas, sha)
			labels = append(labels, fmt.Sprintf("%02d-%s", number, slug))
		}
	}
	return shas, labels
}
