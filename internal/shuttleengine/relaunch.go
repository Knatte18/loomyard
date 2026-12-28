// relaunch.go resumes a gated run's session in a fresh strand.
// It applies when the strand a re-prompt was meant for can take no keys.

package shuttleengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// relaunchForReprompt resumes the run's session in a fresh strand, with text as the resumed session's first turn.
// The run must be gated, and its strand must be one that can take no keys:
// the strand is lost, holds no pane, or its pane died.
// A session that a live process holds, or may hold, is never resumed,
// so a writer still working in a lost pane is never run twice.
// The run keeps its run directory, its events file and its gate state, and only its strand changes.
// The run directory's prompt.md is replaced with text.
// The run's record takes the new strand, whether the resume copied the session's transcript,
// and the events file's size at the resume.
// The first session's lines in the events file never mark the resumed session started,
// and its turn ends and API errors count for nothing in the resumed one.
// finished reports that the run is over, and result and err then say how it ended.
// That is so when the new provider never becomes ready,
// and when a stop had already made the record terminal:
// that record is left as it is, and the new strand and a removable old one are removed.
func (run *Run) relaunchForReprompt(text string) (result Result, finished bool, err error) {
	sessionID := run.currentSessionID()
	if sessionID == "" {
		return Result{}, false, errors.New("the run records no session to resume")
	}
	finder, ok := run.engine.(SessionHolderFinder)
	if !ok {
		return Result{}, false, fmt.Errorf("engine %q cannot name the process holding a session, so a resume could run the session twice", run.engineName)
	}
	holder, held, err := finder.SessionHolder(sessionID)
	if err != nil {
		return Result{}, false, fmt.Errorf("look for a process holding session %q: %w", sessionID, err)
	}
	if held {
		return Result{}, false, fmt.Errorf("process %d still holds session %q in a pane reed cannot address", holder, sessionID)
	}

	runner := run.runner
	spec := run.launchSpec()
	spec.ResumeSessionID = run.resumableSessionID()
	spec.ResumeRunDir = run.runDir
	spec.Prompt = text
	// The resumed session keeps the skills it loaded, so its first turn is the re-prompt itself.
	// The skills still shape the settings and passages the resumed session runs under.
	spec.SkipSkillLoadTurn = true
	warning, transcriptCopied, err := runner.checkResume(spec, run.engine)
	if err != nil {
		return Result{}, false, err
	}
	if warning != "" {
		return Result{}, false, fmt.Errorf("a live process holding session %q could not be ruled out: %s", spec.ResumeSessionID, warning)
	}
	startupEventsOffset := eventsSize(run.state.EventsPath)
	launch, err := run.engine.Prepare(run.runDir, spec, runner.cfg)
	if err != nil {
		return Result{}, false, fmt.Errorf("prepare the resumed session: %w", err)
	}
	// A gated run's outputs existing does not mean the gate passed, so the strand carries no done-when list.
	strand, err := runner.reed.AddStrand(strandAddSpec(spec, run.engineName, launch, nil))
	if err != nil {
		return Result{}, false, fmt.Errorf("add the resumed session's strand: %w", err)
	}
	goneStrandGUID := run.state.StrandGUID
	logger.Warn("shuttle: gate: the re-prompt's strand was gone; resumed the session in a fresh strand", "runDir", run.runDir, "oldStrandGUID", goneStrandGUID, "strandGUID", strand.GUID, "sessionID", launch.SessionID)

	// Read before the record moves past the events that name these ids.
	earlier := run.sessionIDsWithout(launch.SessionID)
	stopped, saveErr := run.updateRelaunchRecord(func(rs *RunState) {
		rs.StrandGUID, rs.StrandName = strand.GUID, strand.Name
		rs.SessionID, rs.EarlierSessionIDs = launch.SessionID, earlier
		rs.Started = false
		rs.PromptLine = ""
		rs.RecordsSessionStarts = launch.RecordsSessionStarts
		rs.TranscriptCopied = transcriptCopied
		rs.LaunchOffset = startupEventsOffset
	})
	if saveErr != nil {
		// No record names the new strand, so nothing could find or stop it later.
		if _, rerr := runner.reed.RemoveStrand(strand.GUID, false); rerr != nil {
			logger.Warn("shuttle: gate: remove the resumed session's strand after a failed record save (non-fatal)", "strandGUID", strand.GUID, "error", rerr)
		}
		return Result{}, false, fmt.Errorf("record the resumed session's strand in %s: %w", run.runDir, saveErr)
	}
	if stopped {
		// The record still names the old strand, so ending the stopped relaunch would not reach the new one.
		if _, rerr := runner.reed.RemoveStrand(strand.GUID, false); rerr != nil {
			logger.Warn("shuttle: gate: remove the resumed session's strand after a stop (non-fatal)", "strandGUID", strand.GUID, "error", rerr)
		}
		return run.endStoppedRelaunch(false)
	}

	// The run directory's record stands when the copy cannot be kept, so a failure here never fails the resume.
	if err := copyManifest(runDirRoot(runner.cfg, runner.anchorPath), run.state.RunID, run.runDir); err != nil {
		logger.Warn("shuttle: gate: keep the resumed launch's manifest copy failed (non-fatal)", "runDir", run.runDir, "error", err)
	}
	// The record names the new strand now, so removing the old one leaves no running record naming a removed strand.
	// A failed removal leaves a strand to be reconciled later, and never fails the resume.
	if err := removeStrandIfPresent(runner.reed, goneStrandGUID); err != nil {
		logger.Warn("shuttle: gate: remove the replaced strand after the resume (non-fatal)", "strandGUID", goneStrandGUID, "error", err)
	}

	run.startupEventsOffset = startupEventsOffset
	run.apiErrors = apiErrorWatch{cursor: startupEventsOffset, handledOffset: run.apiErrors.handledOffset}
	if result, err := run.awaitStartup(true); err != nil {
		return result, true, err
	}
	return Result{}, false, nil
}
