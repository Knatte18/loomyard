// attach.go implements `Runner.Attach` and its variants, the crash recovery that finds an earlier run
// for a set of output files before a second agent is started over it.
// Only a live, tracked strand is attached, and the attach starts a fresh deadline.

package shuttleengine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
)

// Attach waits on the still-live, never-terminated run matching spec's output files,
// instead of starting a second agent, and reports false when there is none.
// It starts no run itself:
// false with a nil error comes with a zero Result and means "nothing to attach to, start one".
// True means a run was waited on, and that run's own error, if any, is returned alongside.
// Before a not-found answer it removes the superseded strands of earlier runs of the same output-file set.
func (r *Runner) Attach(spec Spec) (Result, bool, error) {
	return r.attachAndWait(spec, GateSpec{}, true)
}

// AttachGated waits on the run matching spec's output files and reports false when there is none.
// The run it waits on carries gate exactly as a freshly started one would, so a resumed fix round is gated too.
// On the not-found answer, and only there,
// it first removes the strand of each earlier run that is respawn-eligible and still tracked and live,
// logging each removal at Warn:
// re-running a producer is the operator's decision to supersede the halted session.
// It removes only strands of runs whose record declares the exact output-file set of spec.
func (r *Runner) AttachGated(spec Spec, gate GateSpec) (Result, bool, error) {
	return r.attachAndWait(spec, gate, true)
}

// ProbeGated returns the run matching spec's output files without waiting on it, with a fresh deadline and gate set.
// The caller waits on the returned handle, and can hold two such handles and wait on both concurrently.
// When there is no such run it returns a nil handle, false and a nil error,
// after removing the superseded strands of earlier runs of the same output-file set.
// A handle never waited on leaves its run's record reading running,
// and a later Wait or attach over the same record classifies it as it would have before.
func (r *Runner) ProbeGated(spec Spec, gate GateSpec) (*Run, bool, error) {
	return r.attach(spec, gate, true)
}

// AttachIfLive waits on a live run matching spec's output files and reports false when none is live.
// It removes nothing on any path.
func (r *Runner) AttachIfLive(spec Spec) (Result, bool, error) {
	return r.attachAndWait(spec, GateSpec{}, false)
}

// AttachIfLiveGated waits on a live run matching spec's output files and reports false when none is live.
// The run it waits on carries gate exactly as a freshly started one would.
// It removes nothing on any path.
func (r *Runner) AttachIfLiveGated(spec Spec, gate GateSpec) (Result, bool, error) {
	return r.attachAndWait(spec, gate, false)
}

// attachAndWait waits on the run matching spec's output files and reports false when there is none.
// removeSuperseded selects whether a not-found answer first removes the superseded strands.
func (r *Runner) attachAndWait(spec Spec, gate GateSpec, removeSuperseded bool) (Result, bool, error) {
	run, found, err := r.attach(spec, gate, removeSuperseded)
	if err != nil || !found {
		return Result{}, found, err
	}
	result, err := run.Wait()
	return result, true, err
}

// attach returns the run matching spec's output files without waiting on it, and reports false when there is none.
// removeSuperseded selects whether a not-found answer first removes the superseded strands.
func (r *Runner) attach(spec Spec, gate GateSpec, removeSuperseded bool) (*Run, bool, error) {
	if r.toldErr != nil {
		return nil, false, r.toldErr
	}

	normalized, err := normalizeAttachSpec(spec, r.worktreeRoot, r.cfg)
	if err != nil {
		return nil, false, err
	}

	// Told-Geometry / Lymdirs Single-Declarer Invariants: never build the scan root's path here.
	root := runDirRoot(r.cfg, r.anchorPath)
	candidates, err := collectAttachCandidates(root, normalized.OutputFiles)
	if err != nil {
		return nil, false, err
	}

	// Never read reed state before this zero-candidate return:
	// an absent reed.json is an error below,
	// and a worktree that has not yet had a reed session would hard-error on its very first
	// Discussion-Write or Plan-Write call, with nothing to attach to and nothing wrong.
	if len(candidates) == 0 {
		return nil, false, nil
	}

	// Never answer whether reed has a state table through ReedOps.Status():
	// it succeeds with zero strands for an absent state file,
	// indistinguishable from a healthy table that does not list this guid.
	//
	// An unreadable, absent, or unanswerable strand table says "reed's own bookkeeping has gone wrong",
	// never "did this run finish", and the file contract answers the second question without needing reed,
	// so none of the reed gates below may refuse before consulting it.
	dotLymDir := filepath.Join(r.anchorPath, lymdirs.DotLymDirName)
	st, err := reedengine.LoadState(dotLymDir)
	if err != nil {
		if finished, ok := soleFinishedCandidate(candidates, normalized); ok {
			logger.Warn("shuttle: attach: harvesting a finished run despite an unreadable reed state file", "runDir", finished.runDir, "strandGUID", finished.state.StrandGUID, "error", err, "seeAlso", "lym reed status")
			run, err := r.reconstruct(finished, normalized, gate)
			if err != nil {
				return nil, false, err
			}
			return run, true, nil
		}
		warnAttachCandidates(candidates, "shuttle: attach: load reed state failed", err)
		return nil, false, fmt.Errorf("shuttle: attach: load reed state at %s: %w — an absent or unreadable strand table is not evidence any run is dead; check \"lym reed status\"", dotLymDir, err)
	}
	if st == nil {
		if finished, ok := soleFinishedCandidate(candidates, normalized); ok {
			logger.Warn("shuttle: attach: harvesting a finished run despite an absent reed state file", "runDir", finished.runDir, "strandGUID", finished.state.StrandGUID, "seeAlso", "lym reed status")
			run, err := r.reconstruct(finished, normalized, gate)
			if err != nil {
				return nil, false, err
			}
			return run, true, nil
		}
		warnAttachCandidates(candidates, "shuttle: attach: no reed state file", nil)
		return nil, false, fmt.Errorf("shuttle: attach: no reed state file at %s — an absent strand table is not evidence any of the %d matching run dir(s) are dead; check \"lym reed status\"", dotLymDir, len(candidates))
	}

	status, err := r.reed.Status()
	if err != nil {
		if finished, ok := soleFinishedCandidate(candidates, normalized); ok {
			logger.Warn("shuttle: attach: harvesting a finished run despite a failing reed status", "runDir", finished.runDir, "strandGUID", finished.state.StrandGUID, "error", err, "seeAlso", "lym reed status")
			run, err := r.reconstruct(finished, normalized, gate)
			if err != nil {
				return nil, false, err
			}
			return run, true, nil
		}
		warnAttachCandidates(candidates, "shuttle: attach: reed status failed", err)
		return nil, false, fmt.Errorf("shuttle: attach: reed status: %w — check \"lym reed status\"", err)
	}

	minAge := 2 * time.Duration(r.cfg.StartupTimeoutS) * time.Second
	now := r.clock.Now()

	var attachable, errored, respawnEligible []attachCandidate
	for _, c := range candidates {
		switch dispositionCandidate(c, status.Strands, normalized, minAge, now, relaunchBound(r.cfg)) {
		case verdictAttachable:
			attachable = append(attachable, c)
		case verdictError:
			errored = append(errored, c)
		case verdictRespawnEligible:
			respawnEligible = append(respawnEligible, c)
		}
	}

	// The multiplicity rule applies only to the surviving attachable set, never to raw matches.
	if len(errored) > 0 {
		return nil, false, fmt.Errorf("shuttle: attach: %d candidate run dir(s) under %s cannot be confirmed dead or alive (untracked or with a cleared pane binding, younger than %s): %s — check \"lym reed status\" and either wait or clear the stale directory by hand", len(errored), root, minAge, joinRunDirs(errored))
	}
	if len(attachable) > 1 {
		return nil, false, fmt.Errorf("shuttle: attach: %d live runs match the same output files, refusing to pick one: %s", len(attachable), joinRunDirs(attachable))
	}
	if len(attachable) == 0 {
		if removeSuperseded {
			if err := r.removeSupersededStrands(respawnEligible, status.Strands); err != nil {
				return nil, false, err
			}
		}
		return nil, false, nil
	}

	chosen := attachable[0]
	if chosen.state.StrandName == "" {
		if strand, tracked := strandStatusByGUID(status.Strands, chosen.state.StrandGUID); tracked {
			chosen.state.StrandName = strand.Name
		}
	}
	// A finished run is harvested without the requirements check: its harvest drives no further turn.
	if !allOutputFilesExist(chosen.state.OutputFiles) {
		if err := r.checkRequirementsAtAttach(normalized, chosen, minAge); err != nil {
			return nil, false, err
		}
	}
	run, err := r.reconstruct(chosen, normalized, gate)
	if err != nil {
		return nil, false, err
	}
	return run, true, nil
}

// removeSupersededStrands removes the strand of each candidate that strands lists as live or as an own-window strand with a dead pane,
// so a fresh run does not run beside the session it supersedes.
// A candidate whose strand is untracked or a dead window 0 strand has nothing to remove.
// A candidate still reading running is respawn-eligible only once its agent is gone,
// so its stop is recorded as interrupted and the start that follows resumes its session.
func (r *Runner) removeSupersededStrands(candidates []attachCandidate, strands []reedengine.StrandStatus) error {
	for _, c := range candidates {
		strand, tracked := strandStatusByGUID(strands, c.state.StrandGUID)
		if !tracked || !strandRemovable(strand) {
			continue
		}
		logger.Warn("shuttle: attach: removing the strand of a superseded run before a fresh run", "runDir", c.runDir, "strandGUID", c.state.StrandGUID)
		if err := r.stopRecorded(c.runDir, c.state.StrandGUID, c.state.Outcome == runOutcomeRunning, "a fresh run of the same output files supersedes its run"); err != nil {
			return fmt.Errorf("shuttle: attach: could not remove the superseded strand %s of run %s: %w; way forward: run \"lym reed remove %s\", then re-step the row", c.state.StrandGUID, c.runDir, err, c.state.StrandGUID)
		}
	}
	return nil
}

// soleFinishedCandidate returns the one candidate whose record still reads runOutcomeRunning
// while every output file of spec exists, and reports whether exactly one such candidate exists.
// Every candidate's output files must set-match spec's.
// It answers without the strand table, since the agent's output files settle whether a run finished.
// Only a running record counts, which keeps the files a review bounce leaves behind from passing as a finished run.
// Several such candidates give false, since nothing here can tell them apart.
func soleFinishedCandidate(candidates []attachCandidate, spec Spec) (attachCandidate, bool) {
	if !allOutputFilesExist(spec.OutputFiles) {
		return attachCandidate{}, false
	}
	var finished attachCandidate
	count := 0
	for _, c := range candidates {
		if c.state.Outcome == runOutcomeRunning {
			finished = c
			count++
		}
	}
	if count != 1 {
		return attachCandidate{}, false
	}
	return finished, true
}

// reconstruct returns a *Run over candidate's persisted state, without waiting on it,
// with a fresh deadline, and records this process's pid in the run's record.
// The handle carries the gate passed in, never one read from the record,
// so a resumed run is gated exactly as a freshly started one is.
// The run is driven through the engine the candidate's record names.
// When normalized names an engine that resolves to a different name,
// the record's engine wins because the live session belongs to it, and a Warn names both.
func (r *Runner) reconstruct(candidate attachCandidate, normalized Spec, gate GateSpec) (*Run, error) {
	engine, engineName, err := r.engineFor(candidate.state)
	if err != nil {
		return nil, err
	}
	if _, specEngineName, specErr := r.engineFor(RunState{Engine: normalized.Engine}); specErr == nil && specEngineName != engineName {
		logger.Warn("shuttle: attach: the spec names a different engine than the run's record, driving the run through the record's", "runDir", candidate.runDir, "specEngine", specEngineName, "recordEngine", engineName)
	}

	// The attaching process now waits on the run, so liveness readers must see it.
	// Another process may have changed the record since the scan, so write only the waiter and the start mark over it.
	state := candidate.state
	state.recordWaiter()
	state.StartPending = false
	err = updateRunState(candidate.runDir, func(rs RunState, found bool) (RunState, error) {
		if !found {
			rs = candidate.state
		}
		rs.PID, rs.PIDStartTime, rs.StartPending = state.PID, state.PIDStartTime, false
		return rs, nil
	})
	if err != nil {
		logger.Warn("shuttle: attach: could not record the attaching pid", "runDir", candidate.runDir, "cause", err)
	}

	createdAt := r.clock.Now()
	run := &Run{
		runner: r,
		// spec is the caller's own normalized spec, since the caller decides how this handle waits.
		// A relaunch of the session starts from launchSpec instead.
		spec: normalized,
		// Wait needs the run's persisted EventsPath, StrandGUID, and SessionID.
		runDir:     candidate.runDir,
		state:      state,
		engine:     engine,
		engineName: engineName,
		// Never seed offset at EOF: a terminal Stop that landed while the driver was down would never be observed,
		// converting a completed step into an OutcomeTimeout failure.
		// Every event of the run's own turns is replayed,
		// and a replayed backlog ending in an ask is read as a held turn end.
		offset: state.PromptOffset,
		clock:  r.clock,
		// Never set deadline to CreatedAt+Timeout:
		// a run that hit OutcomeTimeout leaves both its strand and its run dir behind,
		// and inheriting CreatedAt would re-attach and re-time-it-out on every resume forever.
		deadline:  createdAt.Add(normalized.Timeout),
		createdAt: createdAt,
		gate:      gate,
		attached:  true,
	}

	// Live-Substrate Spawn Observability invariant: a re-attach to a live agent is as instrumented as
	// a spawn.
	logger.Info("shuttle: run attached", "runDir", candidate.runDir, "strandGUID", candidate.state.StrandGUID, "sessionID", candidate.state.SessionID, "engine", engineName)

	return run, nil
}

// normalizeAttachSpec returns a copy of spec with relative output files resolved against worktreeRoot
// and an unset Timeout and Display.Anchor defaulted.
// spec.Timeout must not be negative.
// Never replace it with the full Spec.validate: that refuses a spec whose agent has written one of its output files,
// a normal mid-interview state.
func normalizeAttachSpec(spec Spec, worktreeRoot string, cfg Config) (Spec, error) {
	// A negative Timeout can only be a caller mistake (0 is the documented "defer to config" value).
	// Check it before any scan or reed read: an attached run's deadline would already be in the past,
	// reporting a LIVE interview as timed out on its very first tick.
	if spec.Timeout < 0 {
		return Spec{}, fmt.Errorf("shuttle: spec.Timeout must not be negative (got %s); use 0 for the config default %s", spec.Timeout, keyName(runTimeoutMinKey))
	}

	// Relative OutputFiles entries must resolve by the same rule as in Spec.validate:
	// a run.json record is always absolute, so an unresolved relative entry never set-matches it.
	resolved := make([]string, len(spec.OutputFiles))
	for i, f := range spec.OutputFiles {
		if filepath.IsAbs(f) {
			resolved[i] = f
			continue
		}
		resolved[i] = filepath.Clean(filepath.Join(worktreeRoot, f))
	}
	spec.OutputFiles = resolved

	// A zero Timeout left as is would make the attached run's deadline now+0,
	// classifying OutcomeTimeout on its very first tick.
	if spec.Timeout == 0 {
		spec.Timeout = time.Duration(cfg.RunTimeoutMin) * time.Minute
	}

	// An empty Anchor makes every binding-cleared strand take checkLivenessTick's hidden-strand
	// carve-out and classify OutcomeDied instead of surfacing errStrandPaneBindingCleared. This
	// normalization matters to the attached RUN's own liveness checks, not to matching — see
	// attach-reconstructs-the-run-explicitly.
	// It defaults to own-window as Spec.validate does, so run and attach agree.
	// Attach never relaunches or moves a strand.
	// Own-window is non-hidden, so a strand whose binding is cleared classifies as it would for any non-hidden anchor.
	if spec.Display.Anchor == "" {
		spec.Display.Anchor = render.AnchorOwnWindow
	}

	return spec, nil
}

// attachCandidate is one run.json whose OutputFiles set-matched the normalized spec's.
type attachCandidate struct {
	runDir   string
	dirMtime time.Time
	state    RunState
}

// collectAttachCandidates returns the <root>/*/run.json records whose OutputFiles set-match outputFiles.
// An unreadable or absent run.json is left out,
// and a root that does not exist gives zero candidates.
func collectAttachCandidates(root string, outputFiles []string) ([]attachCandidate, error) {
	runDirs, err := RunDirs(root)
	if err != nil {
		return nil, fmt.Errorf("shuttle: attach: read run dir root: %w", err)
	}

	var candidates []attachCandidate
	for _, runDir := range runDirs {
		// Never stat the directory after loadRunState:
		// that takes a read lock, which creates (or touches) a lock file inside runDir —
		// an entry-table mutation that bumps the DIRECTORY's own mtime to "now" on every scan
		// and silently erases the age signal the leftover-then-age rule depends on.
		info, err := os.Lstat(runDir)
		if err != nil {
			continue
		}
		rs, found, err := loadRunState(runDir)
		if err != nil || !found {
			// An unreadable or truncated run.json mid-scan must not abort the scan for every other candidate.
			continue
		}
		if !recordsOutputFiles(rs, outputFiles) {
			continue
		}
		candidates = append(candidates, attachCandidate{runDir: runDir, dirMtime: info.ModTime(), state: rs})
	}
	return candidates, nil
}

// recordsOutputFiles reports whether the run rs records was started for the set of files outputFiles.
// A run that an earlier build started records the places it kept those files in, and matches all the same.
func recordsOutputFiles(rs RunState, outputFiles []string) bool {
	recorded := make([]string, len(rs.OutputFiles))
	for i, file := range rs.OutputFiles {
		recorded[i] = agentdirs.Place(file)
	}
	return outputFilesSetEqual(recorded, outputFiles)
}

// outputFilesSetEqual reports whether a and b name the same set of files, order-insensitive and
// duplicate-insensitive.
func outputFilesSetEqual(a, b []string) bool {
	setA := make(map[string]bool, len(a))
	for _, f := range a {
		setA[f] = true
	}
	setB := make(map[string]bool, len(b))
	for _, f := range b {
		setB[f] = true
	}
	if len(setA) != len(setB) {
		return false
	}
	for f := range setA {
		if !setB[f] {
			return false
		}
	}
	return true
}

// attachVerdict is one candidate's disposition, computed independently of every other candidate.
type attachVerdict int

const (
	// verdictRespawnEligible means the candidate is not a live run: an archive-and-respawn is safe
	// for it.
	verdictRespawnEligible attachVerdict = iota
	// verdictAttachable means the candidate is confirmed live and never terminated.
	verdictAttachable
	// verdictError means a live agent behind this candidate cannot be ruled out.
	// Never treat it as verdictRespawnEligible: that risks a duplicate agent.
	verdictError
)

// dispositionCandidate returns the verdict on c, given the strand table in strands.
//
// A record running with a relaunching mark reads attachable over a tracked strand.
// Its pane state does not matter.
// The relaunch holds its strand down on purpose, and a respawn beside it would start a second agent.
// A mark past its bound is attachable too, so that the attached run's wait settles it.
func dispositionCandidate(c attachCandidate, strands []reedengine.StrandStatus, spec Spec, minAge time.Duration, now time.Time, bound time.Duration) attachVerdict {
	// A satisfied file contract wins over every negative liveness answer:
	// a record still reading runOutcomeRunning whose every declared output file is on disk
	// is a run that finished, whatever reed now thinks of its pane.
	// The agent's output files are its return value,
	// so a driver that crashed before classifying the run left a done step, not one to respawn.
	// Attaching lets the run's Wait harvest it as OutcomeDone and clean it up;
	// respawning would archive the finished files and re-run the whole expensive LLM step.
	//
	// This never fires on a review-segment bounce,
	// so it does not reopen the crash-versus-bounce trap that bars a producer-level file-existence check:
	// a bounce re-enters its producer only after the prior run reached OutcomeDone,
	// which removed that run's directory.
	// Spec.validate refuses a spec whose output file already exists on the Start path,
	// so a running run.json is proof the files appeared after the run began.
	// The runOutcomeRunning condition is what keeps the two cases apart.
	//
	// An empty OutputFiles exists only on an unawaited run, which is never attached:
	// an attach spec names its output files.
	if c.state.Outcome == runOutcomeRunning && allOutputFilesExist(spec.OutputFiles) {
		return verdictAttachable
	}

	strand, tracked := strandStatusByGUID(strands, c.state.StrandGUID)

	if within, past := c.state.relaunching(now, bound); (within || past) && tracked && c.state.Outcome == runOutcomeRunning {
		return verdictAttachable
	}

	if tracked && strand.Live {
		if c.state.Outcome == runOutcomeRunning {
			return verdictAttachable
		}
		// A terminal value, the empty string, or an unrecognized one all mean the
		// record carries a run that already ended, whatever reed still thinks of its pane.
		return verdictRespawnEligible
	}

	if tracked && !strand.Live {
		// Reed reports not-live both for a pane that died and for a strand it holds no pane id for,
		// and only the second can be the errStrandPaneBindingCleared case, which needs the leftover-then-age rule.
		// A dead pane (PaneID != "") is unambiguous evidence the agent is gone,
		// so it needs neither the age rule nor the output-files tie-breaker.
		bindingCleared := strand.PaneID == "" && spec.Display.Anchor != render.AnchorHidden
		if !bindingCleared {
			return verdictRespawnEligible
		}
		return leftoverThenAgeVerdict(c, spec, minAge, now)
	}

	// Not tracked at all (the errStrandNotTracked case).
	// The age escape exists here, and deliberately not for the absent-state-file answer above,
	// because erroring unconditionally deadlocks resume permanently:
	// the only thing that ever removes such a directory is sweepOrphansOpportunistic,
	// which runs inside Start, which this error path never reaches.
	//
	// An absent reed.json is recreated by "lym reed up", "lym loom start" or "lym loom step".
	// An unreadable one is not, "lym reed up" included:
	// it takes "lym reed down", or deleting the file by hand.
	// That is why soleFinishedCandidate, not this age escape,
	// is what keeps a finished run harvestable when reed's state cannot be read.
	return leftoverThenAgeVerdict(c, spec, minAge, now)
}

// leftoverThenAgeVerdict returns the verdict on a candidate that is neither confirmed live nor confirmed dead:
// untracked, or tracked with a cleared pane binding.
// It is respawn-eligible at any directory age when its output files all exist,
// as the leftover of a run that already finished, or when its record reads a terminal outcome.
// An untracked timeout record may still have a live pane behind it, since only a done run is cleaned up;
// respawning beside it adds no hazard that a live strand with a terminal outcome does not already carry.
// Otherwise it is respawn-eligible once its directory is at least minAge old,
// which rules out a concurrently starting run,
// and a younger one gets verdictError, since a live agent cannot yet be ruled out.
func leftoverThenAgeVerdict(c attachCandidate, spec Spec, minAge time.Duration, now time.Time) attachVerdict {
	if allOutputFilesExist(spec.OutputFiles) {
		return verdictRespawnEligible
	}
	if isTerminalOutcome(c.state.Outcome) {
		return verdictRespawnEligible
	}
	if now.Sub(c.dirMtime) >= minAge {
		return verdictRespawnEligible
	}
	return verdictError
}

// isTerminalOutcome reports whether outcome is a terminal value a run record holds:
// done, died, timeout, api-error or stopped.
// It is false for the empty string, which a run.json not yet finalized holds.
// It is also false for runOutcomeRunning and for any value this package does not recognize.
func isTerminalOutcome(outcome string) bool {
	switch outcome {
	case string(OutcomeDone), string(OutcomeDied), string(OutcomeTimeout), string(OutcomeAPIError), runOutcomeStopped:
		return true
	default:
		return false
	}
}

// warnAttachCandidates logs msg as a warning once per candidate, naming its run directory and strand guid,
// and err when it is non-nil.
// Each warning points the operator to "lym reed status".
func warnAttachCandidates(candidates []attachCandidate, msg string, err error) {
	for _, c := range candidates {
		if err != nil {
			logger.Warn(msg, "runDir", c.runDir, "strandGUID", c.state.StrandGUID, "error", err, "seeAlso", "lym reed status")
		} else {
			logger.Warn(msg, "runDir", c.runDir, "strandGUID", c.state.StrandGUID, "seeAlso", "lym reed status")
		}
	}
}

// joinRunDirs returns candidates' run directories as a comma-separated list.
func joinRunDirs(candidates []attachCandidate) string {
	dirs := make([]string, len(candidates))
	for i, c := range candidates {
		dirs[i] = c.runDir
	}
	return strings.Join(dirs, ", ")
}
