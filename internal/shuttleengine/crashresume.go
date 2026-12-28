// crashresume.go resumes the session of a run that a crash, a reboot or a killed pane interrupted,
// when a later start of its role re-runs the same work.
// A deliberate restart sets such a run aside, so the start runs a fresh session.

package shuttleengine

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// checkResume prepares and checks a spec that resumes an existing session, against the runner's pane cwd.
// An engine that carries transcripts first brings the session's transcript into its account.
// It returns the check's warning, empty for a spec with no ResumeSessionID.
// It also returns whether the transcript was copied.
// Spec.TranscriptCopied reports a copy an earlier check made.
// A *SessionHeldError refusal carries the copy fact.
func (r *Runner) checkResume(spec Spec, engine Engine) (string, bool, error) {
	if spec.ResumeSessionID == "" {
		return "", false, nil
	}
	resumer, ok := engine.(SessionResumer)
	if !ok {
		return "", false, fmt.Errorf("shuttle: resume check: the engine does not implement the SessionResumer capability (CheckResume), so it cannot resume a session")
	}
	copied := spec.TranscriptCopied
	if carrier, ok := engine.(TranscriptCarrier); ok {
		carriedNow, err := carrier.CarryTranscript(spec.ResumeSessionID, r.paneCwd, spec.ResumeRunDir)
		if err != nil {
			return "", false, fmt.Errorf("shuttle: resume check: %w", err)
		}
		copied = copied || carriedNow
	}
	warning, err := resumer.CheckResume(spec.ResumeSessionID, r.paneCwd, spec.ResumeRunDir)
	if err != nil {
		var held *SessionHeldError
		if errors.As(err, &held) {
			held.TranscriptCopied = copied
		}
		return "", false, fmt.Errorf("shuttle: resume check: %w", err)
	}
	if warning != "" {
		logger.Warn("shuttle: resume check could not confirm the session", "sessionID", spec.ResumeSessionID, "warning", warning)
	}
	return warning, copied, nil
}

// interruptedResumePreamble opens the prompt of a start that resumes an interrupted session,
// one that already holds its first prompt and its own progress.
const interruptedResumePreamble = "lym resumed this session after it ended before its task was done, by a crash, a reboot or a killed pane.\n" +
	"The files it wrote are still in the worktree, and its work so far is in this session.\n" +
	"Below is its task as lym renders it now. Read it again, check the state on disk, and continue from where the session stopped instead of starting over.\n\n"

// resumableAfterInterruption reports whether rs is a run whose session a later start of its role may resume at now.
// Its session ended before its work did:
// the run died, lym stopped it as interrupted, or it reads running while its waiter is gone and no relaunch holds it.
// A run set aside or with no session is not.
func resumableAfterInterruption(rs RunState, now time.Time, bound time.Duration) bool {
	if rs.NoResume || rs.SessionID == "" {
		return false
	}
	switch rs.Outcome {
	case string(OutcomeDied):
		return true
	case runOutcomeStopped:
		return rs.Interrupted
	case runOutcomeRunning:
		return !runIsLive(rs, now, bound)
	}
	return false
}

// interruptedResume is a start's spec turned into a resume of an interrupted session.
// It carries what the resume check reported.
type interruptedResume struct {
	spec Spec
	// warning is the resume check's warning, empty when the check confirmed the session.
	warning string
	// copied is whether the check copied the session's transcript into the account the resume runs under.
	copied bool
}

// resumeInterrupted returns spec as a resume of pred's session, and whether the start resumes it.
// pred is the newest run of spec's role, and found is false when there is none.
// It resumes a spec that names its output files and no session of its own, on an engine that can resume a session.
// It does so when pred declares the same output files and is resumable after its interruption.
// The resumed spec's prompt opens with a preamble for an interrupted session.
// The resume names pred's run directory, so the session resumes under the account pred's record names.
// It takes no skill-load turn, since the session already holds the skills its first launch loaded.
// It names the skills pred's run was launched with, when its directory records any, in place of spec's.
// A resume check can refuse, as for a session with no transcript on this machine or one a live process holds.
// The refusal is logged, and the start runs a fresh session.
func (r *Runner) resumeInterrupted(spec Spec, engine Engine, pred predecessor, found bool) (interruptedResume, bool) {
	if !found || spec.Unawaited || spec.ResumeSessionID != "" || !outputFilesSetEqual(pred.state.OutputFiles, spec.OutputFiles) {
		return interruptedResume{}, false
	}
	if !resumableAfterInterruption(pred.state, r.clock.Now(), relaunchBound(r.cfg)) {
		return interruptedResume{}, false
	}
	if _, ok := engine.(SessionResumer); !ok {
		return interruptedResume{}, false
	}
	resumed := spec
	resumed.ResumeSessionID = resumableSessionID(engine, pred.state)
	resumed.ResumeRunDir = pred.runDir
	resumed.SkipSkillLoadTurn = true
	if loaded := recordedSkills(pred.runDir); len(loaded) > 0 {
		resumed.Skills = loaded
	}
	resumed.Prompt = interruptedResumePreamble + spec.Prompt
	var warning string
	var copied bool
	err := checkNewerSessionUnheld(engine, pred.state, resumed.ResumeSessionID)
	if err == nil {
		warning, copied, err = r.checkResume(resumed, engine)
	}
	if err != nil {
		logger.Warn("shuttle: the interrupted session cannot be resumed, so the start runs a fresh one", "runDir", pred.runDir, "sessionID", resumed.ResumeSessionID, "role", pred.state.RoleKey, "error", err)
		return interruptedResume{}, false
	}
	logger.Info("shuttle: resuming an interrupted session", "runDir", pred.runDir, "sessionID", resumed.ResumeSessionID, "role", pred.state.RoleKey)
	return interruptedResume{spec: resumed, warning: warning, copied: copied}, true
}

// checkStartResume prepares and checks the resume a start's spec names.
// It returns the spec to start from, the check's warning and whether the check copied the session's transcript.
// A spec that names the session its run's record holds resumes the one a resume of that run continues.
// It refuses a resume while a newer session of the run is held or may be held.
func (r *Runner) checkStartResume(spec Spec, engine Engine) (Spec, string, bool, error) {
	spec, err := resolveResumedSession(engine, spec)
	if err != nil {
		return Spec{}, "", false, err
	}
	warning, copied, err := r.checkResume(spec, engine)
	return spec, warning, copied, err
}

// resolveResumedSession returns spec with the session it resumes replaced by the one a resume of its run continues.
// It replaces only the session that the record in spec.ResumeRunDir holds.
// Any other spec is returned as it is, and so is one whose record is absent or cannot be read; a failed read is logged.
// It refuses a resume while a newer session of the run is held or may be held.
func resolveResumedSession(engine Engine, spec Spec) (Spec, error) {
	if spec.ResumeSessionID == "" || spec.ResumeRunDir == "" {
		return spec, nil
	}
	rs, found, err := loadRunState(spec.ResumeRunDir)
	if err != nil {
		logger.Warn("shuttle: could not read which session the resumed run has now; resuming the named one", "runDir", spec.ResumeRunDir, "sessionID", spec.ResumeSessionID, "error", err)
		return spec, nil
	}
	if !found || rs.SessionID != spec.ResumeSessionID {
		return spec, nil
	}
	spec.ResumeSessionID = resumableSessionID(engine, rs)
	if err := checkNewerSessionUnheld(engine, rs, spec.ResumeSessionID); err != nil {
		return Spec{}, fmt.Errorf("shuttle: resume check: %w", err)
	}
	return spec, nil
}

// resumedSessionStart returns the RFC 3339 time the session spec resumes on engine first started.
// It takes the time from the record in spec.ResumeRunDir.
// It is empty for a spec that resumes no session or names no run directory.
// It is also empty when the record is absent or cannot be read; a failed read is logged.
// So it is when the session is none of these: the record's, the run's newest and the one a resume of the run continues.
func resumedSessionStart(engine Engine, spec Spec) string {
	if spec.ResumeSessionID == "" || spec.ResumeRunDir == "" {
		return ""
	}
	rs, _, err := loadRunState(spec.ResumeRunDir)
	if err != nil {
		logger.Warn("shuttle: could not read when the resumed session started, so its span starts at the resume", "runDir", spec.ResumeRunDir, "sessionID", spec.ResumeSessionID, "error", err)
		return ""
	}
	if !slices.Contains([]string{rs.SessionID, currentSessionID(engine, rs), resumableSessionID(engine, rs)}, spec.ResumeSessionID) {
		return ""
	}
	return cmp.Or(rs.SessionStartedAt, rs.CreatedAt)
}

// setAside marks the run in runDir so that no later start resumes its session.
// A run directory that is gone has nothing to mark.
// A failed write is logged, since it can only let a later start resume the session.
func setAside(runDir string) {
	if _, err := os.Stat(runDir); errors.Is(err, os.ErrNotExist) {
		return
	}
	if err := updateRunState(runDir, markNoResume); err != nil {
		logger.Warn("shuttle: could not set the run aside, so a later start may resume its session", "runDir", runDir, "error", err)
	}
}

// markNoResume changes a run's record to set the run aside.
// It leaves a record that is absent or already set aside as it is.
func markNoResume(rs RunState, found bool) (RunState, error) {
	if !found || rs.NoResume {
		return rs, errLeaveRunRecord
	}
	rs.NoResume = true
	return rs, nil
}

// RetireInterruptedRuns sets aside every run under the runner's run-directory root.
// It takes the runs whose session a later start of their role would resume.
// It is for a deliberate restart of the work, such as a goto, so the starts that re-run that work run fresh sessions.
// It returns how many runs it set aside.
// A record that does not decode is skipped.
func (r *Runner) RetireInterruptedRuns() (int, error) {
	if r.toldErr != nil {
		return 0, r.toldErr
	}
	runDirs, err := RunDirs(runDirRoot(r.cfg, r.anchorPath))
	if err != nil {
		return 0, fmt.Errorf("shuttle: retire interrupted runs: read run dir root: %w", err)
	}
	now, bound := r.clock.Now(), relaunchBound(r.cfg)
	retired := 0
	var errs []error
	for _, runDir := range runDirs {
		rs, found, err := loadRunState(runDir)
		if err != nil || !found || !resumableAfterInterruption(rs, now, bound) {
			continue
		}
		if err := updateRunState(runDir, markNoResume); err != nil {
			errs = append(errs, fmt.Errorf("shuttle: retire interrupted run %s: %w", runDir, err))
			continue
		}
		retired++
	}
	return retired, errors.Join(errs...)
}
