// liveness.go holds one liveness check of a run:
// its strand, its session and, until the provider is ready, its startup screen.
// It also holds the errors for a strand reed lost track of, and the reads that prove a session started.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/reedengine/render"
)

// maxStatusRetries bounds consecutive liveness-check failures:
// a status call that could not be run;
// a status call that ran but no longer lists this run's strand;
// and a status call that lists it with no pane bound.
const maxStatusRetries = 2

// errStrandNotTracked reports that the liveness check succeeded, but no strand is listed under this run's guid.
//
// That answer does not prove the agent dead: it keeps working after a lost or rebuilt reed.json.
// Classifying the run as dead would make an unattended caller respawn it.
// That leaves two agents on one worktree, the first unreachable.
var errStrandNotTracked = errors.New("reed's strand table no longer holds this run's strand")

// errStrandPaneBindingCleared reports that this run's strand is still listed, but with no pane id.
//
// The strand is not dead.
// A persisted pane generation that is not the session incarnation now running clears the binding:
// a restored backup, a copied .lym, or a reed.json older than the session.
// The agent may still work in a pane reed can no longer address.
// Classifying that as dead would make an unattended caller start a second agent on the worktree.
var errStrandPaneBindingCleared = errors.New(
	"reed still tracks this run's strand but holds no pane id for it — its pane binding was cleared " +
		"as stale (reed does that when the persisted pane generation is not the session incarnation now " +
		"running: a restored backup, a copied .lym, or a reed.json older than the session), " +
		`which says nothing about the agent: its process may still be working in a pane reed can no longer address. Check "lym reed status"`)

// strandStatusByGUID returns the strand reed reports for guid, and whether reed reported one at all.
// The second result separates a strand reed tracks with no live pane from one it does not track at all.
func strandStatusByGUID(strands []reedengine.StrandStatus, guid string) (reedengine.StrandStatus, bool) {
	for _, s := range strands {
		if s.GUID == guid {
			return s, true
		}
	}
	return reedengine.StrandStatus{}, false
}

// checkLivenessTick checks strand liveness and probes the pane during startup.
// Two status answers do not prove the agent dead:
// a status that no longer lists this run's strand, and one that lists it with no pane bound.
// Both are failures of the mechanism, not classifications of the agent.
// A satisfied file contract wins over every negative answer.
// The agent's output files are its return value.
// Their existence classifies OutcomeDone whether the pane died or reed stopped tracking or addressing it.
// For a stopped handle, a status that no longer lists the strand answers OutcomeDied rather than an error.
// The stop removed the strand, so its going is the stop, not reed's bookkeeping.
// The run is recorded as stopped.
//
// A startup gate gets at most one step of its dismissal per call, read from that call's own capture.
// The startup deadline and the tick cap still end a gate that never clears.
//
// A session gone behind a live pane, during startup or after it, answers as a dead pane does:
// OutcomeDone when every output file exists and OutcomeDied otherwise.
// A setup screen ends the start at once as died, since no key a run sends answers it.
//
// For a record with `RecordsSessionStarts`, a ready pane alone does not mark the run started:
// the events file must also hold a session-start line.
// Until then the tick stays not started, records the reason for the teardown, and answers as a still-booting pane does.
// Gate detection and dismissal run as for any run.
// A session-start line an earlier launch of the same run left satisfies the line half; the pane half still gates it.
// A resumed strand's startup is the exception: it reads the events file only past run.startupEventsOffset.
//
// With eventsProof set, a record with `RecordsSessionStarts` also starts on the events file alone:
// it must hold a session start followed by a turn start.
// Without that proof the pane capture still decides, so a recognized gate is still dismissed.
// Set eventsProof only for a strand's own startup wait: any other probe may read an earlier incarnation's lines.
// The proof reads the events file from run.startupEventsOffset, so only the hooks of this launch or resume satisfy it.
func (run *Run) checkLivenessTick(started *bool, startupDeadline time.Time, eventsProof bool) (Outcome, error) {
	status, err := run.runner.reed.Status()
	if err != nil {
		return "", fmt.Errorf("reed status: %w", err)
	}

	strand, tracked := strandStatusByGUID(status.Strands, run.record().StrandGUID)
	if !tracked {
		if allOutputFilesExist(run.spec.OutputFiles) {
			return OutcomeDone, nil
		}
		if run.markedStopped() {
			return OutcomeDied, nil
		}
		return "", fmt.Errorf("%w: %s", errStrandNotTracked, run.runner.reed.StrandLossCause(run.record().StrandGUID))
	}
	if !strand.Live {
		if allOutputFilesExist(run.spec.OutputFiles) {
			return OutcomeDone, nil
		}
		// A relaunch holds its strand down and paneless while it brings the session up, which is no failure inside its bound.
		if strand.Held && strand.PaneID == "" && run.relaunchWithinBound() {
			return "", nil
		}
		// A strand with no pane id reads as not live, as a strand whose pane died does.
		// Those are different facts, and only the second is a dead run.
		// An anchor:hidden strand is the one case where an empty pane id is normal.
		// It keeps the not-live classification.
		// Every other anchor gets a pane, so an empty pane id there is a cleared binding.
		if strand.PaneID == "" && run.spec.Display.Anchor != render.AnchorHidden {
			return "", errStrandPaneBindingCleared
		}
		return OutcomeDied, nil
	}

	if run.sessionGone() {
		if allOutputFilesExist(run.spec.OutputFiles) {
			return OutcomeDone, nil
		}
		return OutcomeDied, nil
	}

	if *started {
		return "", nil
	}

	if eventsProof && run.record().RecordsSessionStarts && turnStartedAfterSessionStart(run.engine, run.record().EventsPath, run.startupEventsOffset) {
		*started = true
		run.markStarted()
		return "", nil
	}

	capture, err := run.runner.reed.CapturePane(run.record().StrandGUID)
	if err != nil {
		run.failures.Fail("startup capture", "shuttle: capture pane during startup probe (non-fatal, retrying)", "strandGUID", run.record().StrandGUID, "error", err)
		// A pane that cannot be captured tells us nothing about whether the provider came up,
		// so it stays inside the startup window and expires with it.
		return run.classifyStartupWindow(startupDeadline), nil
	}
	run.failures.Recover("startup capture", "shuttle: startup probe capture works again", "strandGUID", run.record().StrandGUID)
	// Recorded on every successful capture, not just a ready one:
	// abandonStartup's not-ready teardown saves whatever the last capture showed as a diagnosis artifact.
	// So a still-pending or still-gated pane's last screen is on disk exactly as a ready one's would be.
	run.lastStartupCapture = capture

	switch run.engine.Startup(capture) {
	case StartupReady:
		if run.record().RecordsSessionStarts {
			recorded, readErr := sessionStartRecorded(run.engine, run.record().EventsPath, run.startupEventsOffset)
			switch {
			case readErr != nil:
				run.startupHookReason = fmt.Sprintf("the events file %s could not be read for a session-start line: %v", run.record().EventsPath, readErr)
			case !recorded:
				run.startupHookReason = fmt.Sprintf("no session-start line in the events file %s", run.record().EventsPath)
			default:
				run.startupHookReason = ""
			}
			if run.startupHookReason != "" {
				break
			}
		}
		*started = true
		run.markStarted()
		return "", nil
	case StartupSetup:
		run.startupSetupShown = true
		return run.classifyDeadlineExpiry(OutcomeDied), nil
	case StartupTrustPrompt:
		run.dismissStartupGate(capture)
	}
	// A pending pane and an uncleared trust prompt share the one deadline of the whole startup window.
	return run.classifyStartupWindow(startupDeadline), nil
}

// markStarted persists that the provider is past its startup gates.
// It persists at once, since this is the one fact a killed driver must not lose:
// it tells a booted, mid-turn pane from one whose launch already failed.
// A failed save is only logged: it costs a later attach one extra startup probe, never this run's correctness.
func (run *Run) markStarted() {
	run.recordMu.Lock()
	err := run.updateState(func(rs *RunState) { rs.Started = true })
	// The provider is past its gates whether or not the record took it.
	run.state.Started = true
	run.recordMu.Unlock()
	if err != nil {
		logger.Warn("shuttle: persist run started failed (non-fatal)", "runDir", run.runDir, "strandGUID", run.record().StrandGUID, "error", err)
	}
}

// sessionLivenessState is the state a wait's liveness ticks carry from one tick to the next.
type sessionLivenessState struct {
	// sizeTaken reports that firstTickSize holds the events file's size at the wait's first liveness tick.
	sizeTaken     bool
	firstTickSize int64
	// readAlive holds the session ids a liveness tick of this wait read alive.
	readAlive map[string]bool
}

// sessionStartRecorded reports whether the events file holds a session-start signal of any source.
// It reads the file from byte offset onward.
// An absent file reports false with no error.
// An engine that does not parse session signals reports false.
func sessionStartRecorded(engine Engine, eventsPath string, offset int64) (bool, error) {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return false, nil
	}
	data, err := os.ReadFile(eventsPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	signals, _ := parser.ParseSessionSignals(eventsFrom(data, offset))
	for _, signal := range signals {
		if signal.Kind == SessionSignalSessionStart {
			return true, nil
		}
	}
	return false, nil
}

// turnStartedAfterSessionStart reports whether the events file holds a turn-start signal after a session-start signal.
// Signals are taken in file order, from byte offset onward.
// An absent or unreadable file, and an engine that does not parse session signals, report false.
func turnStartedAfterSessionStart(engine Engine, eventsPath string, offset int64) bool {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return false
	}
	data, err := os.ReadFile(eventsPath)
	if err != nil {
		return false
	}
	signals, _ := parser.ParseSessionSignals(eventsFrom(data, offset))
	sessionStarted := false
	for _, signal := range signals {
		switch signal.Kind {
		case SessionSignalSessionStart:
			sessionStarted = true
		case SessionSignalTurnStart:
			if sessionStarted {
				return true
			}
		}
	}
	return false
}

// eventsFrom returns data from byte offset onward, and nothing when offset is at or past its end.
func eventsFrom(data []byte, offset int64) []byte {
	if offset >= int64(len(data)) {
		return nil
	}
	return data[offset:]
}

// classifyStartupWindow reports the outcome once startupDeadline has passed.
// On a run whose provider has not reached StartupReady, it returns "" while the window is still open.
//
// The window covers every not-started exit of the liveness check, not only the still-booting one:
// otherwise a trust prompt that never clears, or a pane that fails every capture, runs until the run deadline.
// It is then reported as timed out rather than died.
//
// Once the window has expired, the answer is OutcomeDone if the file contract is already satisfied.
// Otherwise it is OutcomeDied.
func (run *Run) classifyStartupWindow(startupDeadline time.Time) Outcome {
	if run.clock.Now().After(startupDeadline) {
		return run.classifyDeadlineExpiry(OutcomeDied)
	}
	return ""
}
