// run.go declares Run, the handle to one run, with its state, its accessors and the file names of its run directory.

package shuttleengine

import (
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// Run is the handle to one in-progress or completed shuttle run.
// A Run is returned once the provider is past startup.
// Wait blocks until the run reaches a terminal outcome.
// Interrupt and Send drive the live pane while Wait is blocked.
// Another process can drive it too, through the CLI.
type Run struct {
	runner *Runner
	spec   Spec
	runDir string
	state  RunState
	// engine is the engine the run is driven through, and engineName its resolved name.
	engine     Engine
	engineName string
	// recordMu guards stopMarked and state, so Stop, Send and Wait never read a record another of them is writing.
	recordMu sync.Mutex
	// stopMarked reports a recorded stop on this handle, so the stop outcome is stored over the classified one.
	stopMarked bool
	// sendMu orders in-process sends on this run; a send holds it through the idle wait and the delivery check.
	sendMu sync.Mutex
	// promptDelivered reports the deferred prompt typed through this handle.
	// No later DeliverPendingPrompt call retypes it.
	// sendMu guards it.
	promptDelivered bool
	// attachPromptTried reports Wait judged the attach prompt, so no later tick does; only Wait's goroutine touches it.
	attachPromptTried bool
	// attached reports that Attach rebuilt this handle over a persisted record, so Wait first sends an unsent prompt.
	attached bool
	// promptSentAt is the run clock's time the deferred prompt line was last typed through this handle, zero when it was not;
	// sendMu guards it.
	promptSentAt time.Time
	// promptSendOffset is the events file's size just before the prompt line was last typed through this handle;
	// a turn start past it is the line's, and one before it never is; sendMu guards it.
	promptSendOffset int64
	// lostPromptRetyped reports that Wait typed the prompt line again after it started no turn, so no later tick does;
	// sendMu guards it.
	lostPromptRetyped bool

	// offset is the byte offset already consumed from state.EventsPath.
	offset int64
	// deadline is the wall-clock time after which a run is classified OutcomeTimeout.
	// Wait moves it later by the sleeps, pauses, usage-limit waits and waits on gate calls since createdAt,
	// and a skill-load hold by its waits on an API error or a usage limit.
	deadline time.Time
	// createdAt is the run clock's time when the run was built, the start of the span whose sleeps and pauses move deadline.
	createdAt time.Time
	// deadlineExcluded is the excluded time that deadline already includes.
	deadlineExcluded time.Duration
	// sleeps is the machine sleeps Wait has seen, fed from an AwakeClock.
	sleeps pauserecord.SleepWatch
	// covered reports that the latest Wait tick read a pause covering the run's own session.
	covered bool
	// sessionSlug is the slug of the run's strand name as reed's status first reported it, when the record held no name.
	// sessionSlugKnown reports that it is set; a strand's name is fixed for life, so one lookup serves every tick.
	sessionSlug      string
	sessionSlugKnown bool
	// boundaryHeld marks a gated Done arrival while covered; its evaluation waits for the first uncovered tick.
	boundaryHeld bool
	// turnSince is the run clock's time when Wait last read a turn start, or began.
	turnSince time.Time
	// pauseReadError is the text of the pause record error last warned about, so a persistent error warns once.
	pauseReadError string
	// clock is the time seam for tests.
	clock Clock
	// lastStartupCapture is the last successful pane capture taken at startup, empty until the first one.
	// A prompt delivery that fails after the skills replaces it with the pane at the failure.
	// A not-ready teardown saves it to startupCaptureFileName in the run directory, for a later operator or attach to read.
	lastStartupCapture string
	// startupSetupShown is true once a startup probe classified the pane as the provider's setup screen.
	startupSetupShown bool
	// startupStrandRemoved is true once abandonStartup removed the strand of a start that start may launch again.
	startupStrandRemoved bool
	// sessionLiveness is the per-wait state of sessionGone, reset at the entry of Wait and awaitStartup.
	sessionLiveness sessionLivenessState
	// startupEventsOffset is the events file's size when a resume started this run's current strand, zero for a first launch.
	// The startup wait reads the file only past it, so the lines of an earlier session prove nothing about the new one.
	startupEventsOffset int64
	// startupHookReason is why the latest startup probe held a ready pane back for want of a session-start line, empty when it held nothing back.
	startupHookReason string
	// dismissed reports a confirmed startup gate with no caret move since; dismissedAt is when, on the run's clock.
	dismissed   bool
	dismissedAt time.Time

	// waitingTasks is the latest EventWaiting's outstanding list, cleared by a later non-waiting event or expiredTurnEnd.
	waitingTasks []BackgroundTask
	// waitingTurnEnd is the held turn end of the latest EventWaiting, which an ungated wait expires at the bound.
	waitingTurnEnd *heldTurnEnd
	// countedTasks is the outstanding list of the turn end expiredTurnEnd counted, kept until a newer turn end is read.
	countedTasks []BackgroundTask
	// shellFirstSeen records when each shell id was first seen outstanding.
	shellFirstSeen map[string]time.Time
	// payloadShellLogged holds shell ids, from either signal, logged past shuttle.background_shell_wait_min, once each.
	payloadShellLogged map[string]bool
	// shellNudge is the queued line that tells the agent to read the shells left running, empty when none is queued.
	shellNudge string
	// shellNudgeIDs holds the shell ids the queued shell nudge names, empty when none is queued.
	shellNudgeIDs []string
	// nudgedShells holds the shell ids a sent shell nudge named, so each shell is named once.
	nudgedShells map[string]bool
	// wait is the wait marker and pane mark this run has on show, display only.
	wait waitState
	// eventsRead is true when the latest pollEventsTick parsed at least one event, which ends a held wait.
	eventsRead bool
	// turnStartRead is true when the latest pollEventsTick read a turn start past the latest turn end the loop holds.
	// It also ends a held wait; that turn end is the held one the tick returns, else the one on show.
	turnStartRead bool
	// turnStartSeen is true when the latest pollEventsTick read any turn start.
	turnStartSeen bool
	// replyHold is the turn end held while the run's strand awaits a reply, nil when none is held; it lives for one Wait.
	replyHold *replyHold
	// pendingHold is the held turn end whose parent notice a Spec.HoldDeferral run has not sent yet; nil when none.
	// pendingHoldAt is the run clock's time when it was read.
	// Both live in memory for one Wait.
	pendingHold   *heldTurnEnd
	pendingHoldAt time.Time
	// holdGuard is true while a turn end read is a load turn's, with the prompt's turn start not yet read.
	// promptTurnStarted is true once a turn start at or past the prompt offset has been read.
	// Both live in memory for one Wait.
	holdGuard         bool
	promptTurnStarted bool
	// shadow is the session-state history Wait keeps and logs, for reports only.
	shadow sessionShadow
	// apiErrors is the API-error re-send watch of one Wait, in memory.
	apiErrors apiErrorWatch
	// loadTurnEnds counts the turn ends the skill-load holds of the run's latest launch read, in memory.
	// A relaunch resets it.
	loadTurnEnds int
	// dialog is the pending-dialog latch of one Wait, in memory.
	dialog dialogLatch
	// deadlineNotice is the deadline-notice watch of one Wait, in memory.
	deadlineNotice deadlineWatch
	// usageWait is the wait at a usage limit the run holds, nil when it holds none.
	// Wait reads an unended one from the record at its entry.
	usageWait *UsageLimitWait
	// unrecordedUsageWaits holds each ended wait whose end the record never took, so no reload of state can drop it.
	// The next successful write through this handle carries and empties it; a stop or relaunch step skips a terminal record.
	// recordMu guards it.
	unrecordedUsageWaits []UsageLimitWait

	// gate is the GateSpec this run was told; the zero value makes the run ungated.
	gate GateSpec
	// gateVerdict is the current arrival's gate memo: nil until evaluateGate has run on it, non-nil after.
	// The memo is per arrival, not per run; Wait clears it to nil before each re-prompt, so the next arrival re-validates.
	gateVerdict *GateOutcome
	// gateFailedAt is the index into gate of the entry that failed at the memoised arrival, or -1 when none did.
	// Meaningful only while gateVerdict is non-nil.
	gateFailedAt int
	// gateTerminal reports that the failing entry returned GateResult.Terminal, so the run finalizes at once.
	// Meaningful only while gateVerdict is non-nil.
	gateTerminal bool
	// gateFindingsPath is the findings file the memoised arrival's failing entry wrote, empty when gateFailedAt is -1.
	// It is kept apart from GateOutcome.FindingsPath, which is empty on a pass; a failing PassOnCap entry still needs it.
	gateFindingsPath string
	// gateReprompted is the Reprompted field of the failing result at the memoised arrival, nil when none.
	// Every real evaluation resets it.
	gateReprompted RepromptRecorder
	// gateFails and gateSent are index-aligned with gate and sized from len(gate) on first use:
	// the consecutive failures of each entry, and the re-prompts successfully delivered (Send returned no error) for it.
	// Both live in memory for this run only.
	gateFails []int
	gateSent  []int
	// gateSpans holds the closed spans of each entry, index-aligned with gate and sized with gateFails.
	// gateReworkSince is the start of each entry's open rework span, zero when none.
	// gateHeldAt is the entry whose held span is open, -1 when none, and gateHeldSince is when it opened.
	// All live in memory for this run only, so an attached run starts them afresh.
	gateSpans       [][]GateSpan
	gateReworkSince []time.Time
	gateHeldAt      int
	gateHeldSince   time.Time
	// gatePending reports that the last real evaluation stopped at a pending entry, whose index is gatePendingAt;
	// gatePendingSend, gatePendingWayForward and gatePendingDelivered carry that result's fields of the same names.
	// Every real evaluation resets all five; Wait's helper clears the memo, so poll ticks re-evaluate on fresh state.
	gatePending           bool
	gatePendingAt         int
	gatePendingSend       string
	gatePendingWayForward string
	gatePendingDelivered  *bool
	// gateAtBoundary is the turn-boundary state: the writer's last arrival was Done and the loop has sent it nothing since.
	// It is false for a fresh run and for one AttachGated reconstructs, and becomes true at the first gated Done arrival;
	// every gate send and every pending re-evaluation happens only while it is true.
	gateAtBoundary bool
	// startCleared reports a turn start after the boundary, which cleared gateAtBoundary; startHold times its release.
	startCleared bool
	startHold    turnStartHold
	// unsentReprompt marks a re-prompt send that failed busy or unlanded; the loop re-sends it on a later tick.
	// It is cleared by a successful re-prompt, a new arrival and a writer turn that starts meanwhile.
	unsentReprompt bool
	// noBoxReprompts counts consecutive re-prompts held by a pane with no input box; any other held send clears it.
	noBoxReprompts int
	// gateEndCause is why the loop finalized while the failing entry still had re-prompts left, empty when it did not.
	// A finalize that no boundary step gave a cause reads as the session's end or the run's deadline.
	gateEndCause string
	// lastGateEvalAt is the run clock's time of the last boundary gate evaluation, zero before the first.
	lastGateEvalAt time.Time

	// resumeWarning is the non-empty warning SessionResumer.CheckResume returned when it could not confirm the session was resumable, empty otherwise.
	resumeWarning string

	// failures keeps one failure episode per polled probe of the run's wait, keyed by the probe, so a probe failing on every tick warns once.
	failures logger.EpisodeSet
}

// The run directory's fixed artifact file names.
// Every Engine.Prepare implementation must write to these same names.
const (
	promptFileName = "prompt.md"
	// eventsFileName lies in the run directory's hook folder.
	eventsFileName = "events.jsonl"
	// sentTextsFileName is where every verified send appends the text it types, one JSON string per line,
	// so the run's turn starts can be told apart from instructions an operator typed.
	sentTextsFileName = "sent-texts.jsonl"
	// startupCaptureFileName is where a not-ready teardown saves the last successful pane capture.
	// It shows an operator what the provider's pane last showed.
	// A re-run of the recipe in docs/reference/claude-trust-dialog-repro.md shows it too.
	startupCaptureFileName = "startup-capture.txt"
)

// ActivityStampFileName is the file in a run's hook folder whose modification time is the run's activity stamp.
// An engine's hooks touch it whenever the session works.
// So the session reads as active even when its waiter or its events file does not show it.
const ActivityStampFileName = "activity-stamp"

// ResumeWarning returns the warning the engine's resume check reported for a resumed session it could not confirm.
// It is empty when the check confirmed the session, or when the run resumes nothing.
func (run *Run) ResumeWarning() string {
	return run.resumeWarning
}

// SessionHolder returns the pid of the live provider process holding the run's session, and whether one was found.
// It finds none for a run whose launch named no session or whose engine cannot name a holder.
func (run *Run) SessionHolder() (pid int, found bool, err error) {
	finder, ok := run.engine.(SessionHolderFinder)
	if !ok || run.record().SessionID == "" {
		return 0, false, nil
	}
	return finder.SessionHolder(run.sessions().current())
}

// CarriedInstructions returns the operator instructions the run carried over from an unfinished predecessor.
func (run *Run) CarriedInstructions() []string {
	return run.record().CarriedInstructions
}

// RunDir returns the directory holding this run's artifacts (prompt.md, settings.json, the events file).
func (run *Run) RunDir() string {
	return run.runDir
}

// StrandGUID returns the reed strand guid bound to this run.
// It is available as soon as Start returns, before Wait completes.
// It is the same guid the Result carries once Wait finishes.
func (run *Run) StrandGUID() string {
	return run.record().StrandGUID
}

// SessionID returns the provider session id the run's launch named.
// It is the minted id for a fresh launch and the resumed id for a resume.
// It is available as soon as Start returns.
func (run *Run) SessionID() string {
	return run.record().SessionID
}

// StrandName returns the name reed formed for the run's strand.
func (run *Run) StrandName() string {
	return run.record().StrandName
}
