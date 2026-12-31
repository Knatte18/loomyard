// resumeplan.go plans how a run's session is continued.
// It picks the session, refuses one another process may still run, and checks the launch that resumes it.

package shuttleengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// resumePlan is a launch spec that resumes a session, with what its resume check reported.
type resumePlan struct {
	spec Spec
	// warning is the resume check's warning, empty when the check confirmed the session.
	warning string
	// copied is whether the session's transcript was copied into the account the resume runs under.
	copied bool
	// checked is whether planning reached the resume check.
	checked bool
}

// planResume returns base as a checked resume of the session that a resume of the run of rs continues.
// runDir is that run's directory, whose record names the account the resume runs under.
// A run with no session is refused, and so is a resume while a newer session of the run is held or may be held.
// Beside an error, the plan's spec still names the session that was refused.
func (r *Runner) planResume(engine Engine, rs RunState, runDir string, base Spec) (resumePlan, error) {
	sessions := readRunSessions(engine, rs)
	plan := resumePlan{spec: base}
	plan.spec.ResumeSessionID, plan.spec.ResumeRunDir = sessions.resumable, runDir
	if sessions.resumable == "" {
		return plan, errors.New("the run records no session to resume")
	}
	if err := sessions.checkNewerUnheld(engine); err != nil {
		return plan, err
	}
	plan.checked = true
	var err error
	plan.warning, plan.copied, err = r.checkResume(plan.spec, engine)
	return plan, err
}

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
	if err := checkTentResume(spec, engine); err != nil {
		return "", false, fmt.Errorf("shuttle: resume check: %w", err)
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
