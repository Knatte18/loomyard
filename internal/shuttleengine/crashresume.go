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
func (r *Runner) resumeInterrupted(spec Spec, engine Engine, pred predecessor, found bool) (resumePlan, bool) {
	if !found || spec.Unawaited || spec.ResumeSessionID != "" || !outputFilesSetEqual(pred.state.OutputFiles, spec.OutputFiles) {
		return resumePlan{}, false
	}
	if !resumableAfterInterruption(pred.state, r.clock.Now(), relaunchBound(r.cfg)) {
		return resumePlan{}, false
	}
	if _, ok := engine.(SessionResumer); !ok {
		return resumePlan{}, false
	}
	resumed := spec
	resumed.SkipSkillLoadTurn = true
	if loaded := recordedSkills(pred.runDir); len(loaded) > 0 {
		resumed.Skills = loaded
	}
	resumed.Prompt = interruptedResumePreamble + spec.Prompt
	plan, err := r.planResume(engine, pred.state, pred.runDir, resumed)
	if err != nil {
		logger.Warn("shuttle: the interrupted session cannot be resumed, so the start runs a fresh one", "runDir", pred.runDir, "sessionID", plan.spec.ResumeSessionID, "role", pred.state.RoleKey, "error", err)
		return resumePlan{}, false
	}
	logger.Info("shuttle: resuming an interrupted session", "runDir", pred.runDir, "sessionID", plan.spec.ResumeSessionID, "role", pred.state.RoleKey)
	return plan, true
}

// checkStartResume prepares and checks the resume a start's spec names.
// It returns the spec to start from, the check's warning and whether the check copied the session's transcript.
// A spec that names the session its run's record holds resumes the one a resume of that run continues.
// It refuses a resume while a newer session of the run is held or may be held.
func (r *Runner) checkStartResume(spec Spec, engine Engine) (Spec, string, bool, error) {
	if rs, holds := recordOfResumedSession(spec); holds {
		plan, err := r.planResume(engine, rs, spec.ResumeRunDir, spec)
		if err != nil && !plan.checked {
			err = fmt.Errorf("shuttle: resume check: %w", err)
		}
		return plan.spec, plan.warning, plan.copied, err
	}
	warning, copied, err := r.checkResume(spec, engine)
	return spec, warning, copied, err
}

// recordOfResumedSession returns the record in spec.ResumeRunDir, and whether it holds the session spec resumes.
// It holds none for a spec that resumes no session or names no run directory.
// So it does when the record is absent or cannot be read; a failed read is logged.
func recordOfResumedSession(spec Spec) (RunState, bool) {
	if spec.ResumeSessionID == "" || spec.ResumeRunDir == "" {
		return RunState{}, false
	}
	rs, found, err := loadRunState(spec.ResumeRunDir)
	if err != nil {
		logger.Warn("shuttle: could not read which session the resumed run has now; resuming the named one", "runDir", spec.ResumeRunDir, "sessionID", spec.ResumeSessionID, "error", err)
		return RunState{}, false
	}
	return rs, found && rs.SessionID == spec.ResumeSessionID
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
	sessions := readRunSessions(engine, rs)
	if !slices.Contains([]string{rs.SessionID, sessions.current(), sessions.resumable}, spec.ResumeSessionID) {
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
