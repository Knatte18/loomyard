// start.go starts a run: it prepares the run directory, launches the strand and waits out the provider's startup.
// It also holds the forms that start a run and wait for it in one call.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// Start prepares one run described by spec, registers it with reed, and returns a handle.
// It returns only once the run's provider is past its startup gates.
// A provider that never becomes ready is torn down:
// its strand is removed, and its run directory and last pane capture are kept.
// The error wraps ErrNotStarted.
// A start whose role's newest earlier run ended unfinished appends that run's operator instructions to the prompt;
// it also records them in the new run's record and tells the notifier.
// The start resumes that run's session instead when the run declares the same output files and was interrupted.
// The resumed session already holds the instructions, so the prompt carries none and the notifier is told nothing.
// Once a start of those output files is up, the earlier run is set aside and no later start resumes it.
func (r *Runner) Start(spec Spec) (*Run, error) {
	return r.StartGated(spec, GateSpec{})
}

// StartGated is Start with a gate: the returned handle carries gate,
// so the Wait the caller performs later validates the run through the gate's entries, if any.
// It is the seam for a caller that must act between the start and the block.
// An example is persisting the strand guid to state.json, which the blocking form of the gate does not allow.
func (r *Runner) StartGated(spec Spec, gate GateSpec) (*Run, error) {
	run, _, err := r.start(spec, gate)
	if err != nil {
		return nil, err
	}
	return run, nil
}

// StartSession starts one unawaited session in the caller's worktree, carrying spec.Prompt.
// It returns once its provider is past startup.
// The session gets a run directory and a run record reading running.
// It also gets settings, shell guards, its skills, and its startup gates.
// The caller owns stopping it, through StopStrand, which records the stop.
// A spec that sets EndsWithSession needs no such stop: its strand removes itself when the provider exits.
// A spec with ResumeSessionID set resumes that session, or the newer one its run continues.
// There is no timeout classification, since nothing waits on the session.
func (r *Runner) StartSession(spec Spec) (OpenResult, error) {
	if !spec.Unawaited {
		return OpenResult{}, errors.New("shuttle: StartSession needs Spec.Unawaited; use Start for a session whose output files are its result")
	}
	run, _, err := r.start(spec, GateSpec{})
	if err != nil {
		return OpenResult{}, err
	}
	return OpenResult{StrandGUID: run.record().StrandGUID, StrandName: run.record().StrandName, SessionID: run.record().SessionID, Engine: run.engineName, RunDir: run.runDir}, nil
}

// start prepares one run, registers it with reed and persists run.json.
// It returns the run's handle once the provider is confirmed past its startup gates.
// Every fresh attempt first waits until its engine, when it keeps launch room, admits it.
// An attempt whose provider died before its first input is launched again, if the teardown removed its strand.
// Each new launch comes after a delay, in a fresh run directory, up to Config.StartRetries extra times.
// Each failed attempt keeps its own run directory and capture.
// The handle is nil beside a non-nil error.
// The result is zero on success and on a failure before a run exists, and otherwise reports how the startup ended.
// errors.Is(err, ErrNotStarted) holds for a genuine not-ready teardown.
func (r *Runner) start(spec Spec, gate GateSpec) (*Run, Result, error) {
	if r.toldErr != nil {
		return nil, Result{}, r.toldErr
	}
	if err := spec.validate(r.worktreeRoot, r.cfg); err != nil {
		return nil, Result{}, err
	}
	engine, engineName, err := r.engineFor(RunState{Engine: spec.Engine})
	if err != nil {
		return nil, Result{}, err
	}
	if err := r.checkRequirementsAtStart(spec, engine, engineName); err != nil {
		return nil, Result{}, err
	}
	if spec.Skills, err = r.launchSkills(spec, engine); err != nil {
		return nil, Result{}, err
	}

	spec, resumeWarning, transcriptCopied, err := r.placeStart(spec, engine, engineName)
	if err != nil {
		return nil, Result{}, err
	}
	if err := r.waitWhileCovered(r.pause.Slug); err != nil {
		return nil, Result{}, fmt.Errorf("shuttle: wait for the pause to lift: %w", err)
	}

	// Read before the sweep, which may remove the predecessor's directory once its strand is gone.
	pred, predFound := r.newestPredecessor(roleKey(spec))
	carried := r.carriedInstructions(pred, predFound)
	resume, resuming := r.resumeInterrupted(spec, engine, pred, predFound)
	freshSpec, freshWarning, freshCopied := spec, resumeWarning, transcriptCopied
	// A resumed session already holds the instructions typed into it, so only a fresh session's prompt carries them.
	if len(carried) > 0 && spec.ResumeSessionID == "" {
		freshSpec.Prompt += carryOverBlock(carried)
	}
	if resuming {
		spec, resumeWarning, transcriptCopied = resume.spec, resume.warning, resume.copied
	} else {
		spec = freshSpec
	}
	// A start of the predecessor's output files takes its place, so once the start is up no later start resumes it.
	takesPlace := predFound && !spec.Unawaited && recordsOutputFiles(pred.state, spec.OutputFiles)

	r.sweepOrphansOpportunistic(spec.ResumeRunDir)

	attempts := 1 + r.cfg.StartRetries
	for attempt := 1; ; attempt++ {
		// Every attempt waits with its own spec, so the fresh fallback after a resume and each retry ask for room too.
		// The wait comes before the attempt's run directory exists, so no sweep takes it for an orphan.
		if err := r.waitForLaunchClearance(engine, spec); err != nil {
			return nil, Result{}, err
		}
		run, result, err := r.launch(spec, gate, engine, engineName, resumeWarning, carried, transcriptCopied)
		if err == nil {
			if takesPlace {
				setAside(pred.runDir)
			}
			// The resumed session runs on in the new run, so the run it resumed no longer offers it to a later start.
			if spec.ResumeRunDir != "" {
				setAside(spec.ResumeRunDir)
			}
			if len(carried) > 0 && spec.ResumeSessionID == "" {
				r.noticeCarriedInstructions(run.record().StrandName, roleKey(spec), carried)
			}
			return run, Result{}, nil
		}
		if resuming && run != nil {
			// The resumed session never came up, so the next start runs a fresh session instead of trying it again.
			setAside(run.runDir)
			setAside(pred.runDir)
			spec, resumeWarning, transcriptCopied, resuming = freshSpec, freshWarning, freshCopied, false
		}
		if run == nil || !run.startRetryable(result) || attempt >= attempts {
			return nil, result, err
		}
		logger.Warn("shuttle: start failed before the provider took its first input; launching again", "attempt", attempt, "attempts", attempts, "runDir", run.runDir, "delay", startRetryDelay, "error", err)
		r.clock.Sleep(startRetryDelay)
	}
}

// startRetryDelay is the wait before a start attempt that gave up is launched again.
// It gives a transient host condition a moment to clear.
const startRetryDelay = 5 * time.Second

// launch makes one attempt to start a run, in its own run directory and reed strand.
// carried holds the operator instructions the run carries over from a predecessor; run.json records them.
// transcriptCopied is whether the resume check copied the resumed session's transcript; run.json records it.
// It returns (run, Result{}, nil) once the provider is past its startup gates and any deferred prompt is delivered.
// A failure before the strand registered returns (nil, Result{}, err).
// A failure after it returns the torn-down run beside the result and the error.
func (r *Runner) launch(spec Spec, gate GateSpec, engine Engine, engineName, resumeWarning string, carried []string, transcriptCopied bool) (*Run, Result, error) {
	root := runDirRoot(r.cfg, r.anchorPath)
	runID, runDir, err := createRunDir(root)
	if err != nil {
		return nil, Result{}, fmt.Errorf("shuttle: start run: %w", err)
	}

	// A policy set when the agent starts holds only for folders that exist then.
	for _, file := range spec.OutputFiles {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			_ = removeRunDir(runDir)
			return nil, Result{}, fmt.Errorf("shuttle: make the folder of output file %s: %w", file, err)
		}
	}

	launch, err := r.prepareStart(engine, runDir, spec)
	if err != nil {
		_ = removeRunDir(runDir)
		return nil, Result{}, err
	}

	if err := recordEngineRun(root, engineName); err != nil {
		_ = removeRunDir(runDir)
		return nil, Result{}, fmt.Errorf("shuttle: record engine run: %w", err)
	}

	// An ungated run's output files are its finished signal, so a resume of the strand table drops a finished strand;
	// a gated run's outputs existing does not mean the gate passed,
	// so it carries no list and is relaunched.
	// A session that ends its own strand has no output files: its exit marker says it finished.
	var doneWhen []string
	if len(gate) == 0 {
		doneWhen = spec.OutputFiles
	}
	if spec.EndsWithSession {
		doneWhen = []string{sessionExitMarkerPath(runDir)}
	}

	starting, err := holdStart(runDir)
	if err != nil {
		_ = removeRunDir(runDir)
		return nil, Result{}, err
	}
	defer starting.Release()

	strand, err := r.reed.AddStrand(strandAddSpec(spec, engineName, launch, doneWhen))
	if err != nil {
		// Nothing to resume: the strand never registered.
		// So the run directory this attempt created is cleaned up rather than left as an unclaimable orphan.
		_ = removeRunDir(runDir)
		return nil, Result{}, fmt.Errorf("shuttle: add strand: %w", err)
	}

	// AddStrand just above is the point of no return: the pane is live, but run.json is not yet persisted.
	// A process killed before saveRunState completes leaves a live pane that no run.json names.
	// So neither Attach nor the orphan sweep finds it,
	// and the next start for the same step launches a duplicate agent beside it.
	// Reordering the two writes only moves the window between reed's persisted state and run.json:
	// it is a two-phase-commit problem, not a bug in either store on its own.
	// A strand guid persisted only after Start returns has a wider crash window, as wide as the startup probe.
	state := RunState{
		RunID:                runID,
		StrandGUID:           strand.GUID,
		StrandName:           strand.Name,
		SessionID:            launch.SessionID,
		Interactive:          spec.Interactive,
		OutputFiles:          spec.OutputFiles,
		PromptPath:           filepath.Join(runDir, promptFileName),
		EventsPath:           EventsPath(runDir),
		CreatedAt:            time.Now().UTC().Format(time.RFC3339),
		SessionStartedAt:     resumedSessionStart(engine, spec),
		Outcome:              runOutcomeRunning,
		StartPending:         true,
		RecordsSessionStarts: launch.RecordsSessionStarts,
		PromptLine:           launch.PromptLine,
		Step:                 r.step,
		Engine:               engineName,
		RoleKey:              roleKey(spec),
		Role:                 spec.Role,
		Model:                spec.Model,
		CarriedInstructions:  carried,
		TranscriptCopied:     transcriptCopied,
		ForkSubagents:        spec.ForkSubagents, ForkTargetDir: spec.ForkTargetDir, InTent: spec.InTent, TentKind: spec.tentKind(), Workdir: r.paneCwd,
	}
	state.recordWaiter()
	if err := saveRunState(runDir, state); err != nil {
		// The strand is registered and its pane is already launching.
		// Without a persisted run.json, nothing can find, wait on, or clean up this run:
		// findRunByStrand cannot resolve its guid, no process enters Wait, and sweepOrphans reaches it only much later.
		// Tear the strand and directory down so the failure is reported rather than leaking a live, untracked agent pane.
		logger.Warn("shuttle: save run state failed", "runDir", runDir, "strandGUID", strand.GUID, "error", err)
		if _, rerr := r.reed.RemoveStrand(strand.GUID, false, "the record of its run could not be saved"); rerr != nil {
			logger.Warn("shuttle: start run: remove strand after save-state failure (non-fatal)", "strandGUID", strand.GUID, "error", rerr)
		}
		_ = removeRunDir(runDir)
		return nil, Result{}, fmt.Errorf("shuttle: save run state: %w", err)
	}

	// The run directory's record stands when the copy cannot be kept, so a failure here never fails the launch.
	if err := copyManifest(root, runID, runDir); err != nil {
		logger.Warn("shuttle: keep the launch manifest copy failed (non-fatal)", "runDir", runDir, "error", err)
	}

	logger.Info("shuttle: run started", "runDir", runDir, "strandGUID", strand.GUID, "sessionID", launch.SessionID, "role", spec.Role, "round", spec.Round, "forkSubagents", spec.ForkSubagents, "engine", engineName)
	if spec.OnStrand != nil {
		spec.OnStrand(state, runDir)
	}

	clk := r.clock
	createdAt := clk.Now()
	run := &Run{
		runner:     r,
		spec:       spec,
		runDir:     runDir,
		state:      state,
		engine:     engine,
		engineName: engineName,
		clock:      clk,
		deadline:   createdAt.Add(spec.Timeout),
		gate:       gate,

		createdAt:     createdAt,
		resumeWarning: resumeWarning,
	}

	result, err := run.awaitStartup(true)
	if err != nil {
		return run, result, err
	}
	if checker, ok := engine.(StartupChecker); ok {
		checker.CheckAfterStartup()
	}
	if launch.PromptLine != "" {
		if result, err := run.loadSkillsThenPrompt(launch.PromptLine); err != nil {
			return run, result, err
		}
	}
	if result, err := run.recordStartFinished(); err != nil {
		return run, result, err
	}
	return run, Result{}, nil
}

// Run starts spec and blocks until the run reaches a terminal outcome.
// It is the start-and-wait form for a caller that never acts on the run in between.
// A not-ready start (the provider never passed its startup gates) is a terminal Result with a nil error, not a failure.
// Its Outcome is OutcomeDied or OutcomeTimeout, as a died or timed-out Wait reports.
func (r *Runner) Run(spec Spec) (Result, error) {
	return r.RunGated(spec, GateSpec{})
}

// RunGated starts spec and blocks until it reaches a terminal outcome, validating the run against gate's entries.
// A failed verdict re-prompts the agent, up to the failing entry's own Attempts times, before the run gives up.
//
// A not-ready start is returned as a result, not an error: errors.Is(err, ErrNotStarted) yields (result, nil).
// The result carries the died or timed-out Outcome that the startup teardown classified.
// It also carries the run's identity fields and a zero Gate.
// StartError holds the start error's text, so the cause is not lost.
// So Result.Outcome has the same shape whether the run died at startup or later in Wait.
func (r *Runner) RunGated(spec Spec, gate GateSpec) (Result, error) {
	run, result, err := r.start(spec, gate)
	if errors.Is(err, ErrNotStarted) {
		result.NotStarted = true
		result.SetupScreen = errors.Is(err, ErrSetupScreen)
		result.StartError = err.Error()
		return result, nil
	}
	if err != nil {
		return result, err
	}
	return run.Wait()
}

// sweepOrphansOpportunistic removes old manifest copies and run directories whose strand reed state no longer tracks.
// It keeps resumeRunDir, whose record names the account a resumed session ran under and is read after the sweep.
// A failure is only logged.
//
// Never sweep without a reed.json that was read.
// An unreadable file, such as a truncated or partial one, is no evidence that any run is an orphan:
// sweeping over it would delete kept diagnosis directories for an unrelated I/O problem.
// An absent file would make every run directory past the age guard look orphaned.
// `git clean -xdf`, a sanctioned operator action, leaves it absent.
// Sweeping then would destroy events.jsonl, which the provider's Stop hook still appends to.
// It would also destroy run.json, the only map from a strand guid back to its run.
// Without it, `lym creel post` and `lym creel interrupt` report that a live agent is not a shuttle strand.
// Skipping the absent case costs no cleanup, since a live reed session has already written reed.json.
// After the next `lym reed up` the file is present again, and ordinary sweeping resumes.
func (r *Runner) sweepOrphansOpportunistic(resumeRunDir string) {
	st, err := reedengine.LoadState(filepath.Join(r.anchorPath, lymdirs.DotLymDirName))
	if err != nil {
		logger.Warn("shuttle: orphan sweep: load reed state failed, skipping this sweep (non-fatal, new run proceeds)", "anchorPath", r.anchorPath, "error", err)
		return
	}
	if st == nil {
		logger.Warn("shuttle: orphan sweep: no reed state file, skipping this sweep (non-fatal, new run proceeds) — an absent strand table is not evidence that any run is an orphan, and its panes may still be live", "anchorPath", r.anchorPath)
		return
	}

	startupTimeout := time.Duration(r.cfg.StartupTimeoutS) * time.Second
	minAge := 2 * startupTimeout
	root := runDirRoot(r.cfg, r.anchorPath)
	// r.clock, not time.Now: the clock seam makes every age-based decision drivable from a test.
	if _, err := sweepOrphans(root, st.Strands, minAge, r.clock.Now(), relaunchBound(r.cfg), resumeRunDir); err != nil {
		logger.Warn("shuttle: orphan sweep failed (non-fatal, new run proceeds)", "runDirRoot", root, "error", err)
	}
}
