// activity.go declares the provider-neutral reading of what a worktree's running shuttle runs have been doing:
// when each last showed activity, and whether its newest turn end is an API error.
// A caller that judges a run quiet, or stalled on an API error, reads it through ReadAgentActivity, and when the newest ended run ended through ReadNewestRunEnd.
// Like ReadWaitMarker it reads files only, so any process may call it.

package shuttleengine

import (
	"cmp"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// SessionBeatFileName is the file in a run directory whose modification time is the run's session beat.
// The provider's session touches it on a timer for as long as it is open, also while one tool call runs.
// It shows that the session is up and never that it works, so it is no part of a run's last activity.
// An engine whose provider runs nothing on a timer leaves none.
const SessionBeatFileName = "session-beat"

// ActivityReader is an optional capability beside Engine: the provider's reading of the session a turn end names, its last activity with its forks included.
// An Engine without it yields activity readings with no transcript part.
type ActivityReader interface {
	// TurnEndActivity returns the session's last activity, its forks included, and the API-error reading of the transcript turnEnd names.
	// A fork's pending tool call reads active up to a provider-defined ceiling past its last write.
	// It degrades to the zero value on every failure and never errors.
	TurnEndActivity(turnEnd Event) TurnEndActivity
}

// TurnEndActivity is a provider-neutral reading of a session at a turn end: its last activity, its forks included, and the API-error part, which reads the session's own transcript only.
type TurnEndActivity struct {
	// TranscriptModTime is the session's last activity, its forks included; zero when the transcript cannot be read.
	TranscriptModTime time.Time
	// APIError is true when the transcript's newest main-chain turn end is an API error rather than the agent's own message.
	APIError bool
	// APIErrorText is the error's text; empty unless APIError is true.
	APIErrorText string
	// UsageLimit is the usage-limit reading of the same turn end.
	UsageLimit UsageLimit
}

// UsageLimit is the provider's reading of whether its usage limit refused a session's newest turn end, and when that limit resets.
// The zero value is no usage limit.
type UsageLimit struct {
	// Limited is true when the newest main-chain turn end is an API error the provider classifies as its usage limit.
	Limited bool
	// ResetsAt is when the limit resets, as the provider's limit message states it; zero when the message states no readable time.
	ResetsAt time.Time
}

// AgentActivity is the reading of one run whose record reads running, whether or not a process still waits on it.
type AgentActivity struct {
	// StrandName is the run's strand name, the strand guid for a record that predates the name.
	StrandName string
	// LastActivity is the newest of the session's last activity, its forks included, the time of the events file's newest Stop or ask line, and the modification time of the run's activity stamp.
	// A Stop or ask line with no time, an engine without a SessionSignalParser and a file yielding no signals count the events file's last write instead.
	// It is the run's creation time when none of these can be read.
	LastActivity time.Time
	// APIError is true when the run's newest turn end is an API error.
	APIError bool
	// APIErrorText is the error's text; empty unless APIError is true.
	APIErrorText string
	// UsageLimit is the usage-limit reading of the run's newest turn end.
	UsageLimit UsageLimit
	// WaiterGone is true when the run's record reads running but no process is known to wait on it: the recorded waiting process is gone, or the record names none.
	// Such a reading carries its last activity only, and does not show the agent live: a caller that acts on a live run skips it.
	WaiterGone bool
	// Relaunching is true when the run's record carries a relaunching mark within its bound.
	// Such a reading carries its last activity only, with no API error or usage limit and WaiterGone unset.
	Relaunching bool
}

// unreadableFiles keeps one failure episode per file the files-only readers skip, keyed by the path their log line names.
// It is package-level because the readers are free functions that loops in several processes poll: a file that stays unreadable warns once, and readers that skip the same path share its episode.
var unreadableFiles logger.EpisodeSet

// ReadAgentActivity returns one reading per running run under the run-directory root of anchorPath, a run whose record reads running.
// A directory that is not a run directory, a run with no record, an undecodable record and a run whose record reads anything else are skipped,
// and an undecodable record is logged once per episode so one torn file cannot hide another run.
// A running record whose recorded waiting process is gone is read too, so an agent that lost its waiter still reads as working;
// it is logged once per episode, and its reading carries its last activity only, with no API error or usage limit and WaiterGone set, since no process waits on its turn ends.
// Each run is read through the engine its record names, the set's default for a record naming none:
// its events past its prompt offset are parsed through that engine, and the newest turn end among them is handed to the engine's ActivityReader;
// a run with no turn end past the offset hands over the newest one before it, a skill-load turn end of the same session, for its last activity only, so a first turn spent in a fork still reads active.
// An engine that parses session signals also reads an API-error turn end, which yields no event.
// So an API error that ends the run's first turn is the run's own.
// A run with no turn end at all, or an engine without the capability, is judged by its events file alone.
// A run whose record names an engine the set does not hold is skipped and logged once per episode.
// A run whose record carries a relaunching mark within its bound is read as live.
// Its reading has Relaunching set and no turn-end facts, since its newest turn end belongs to the session being replaced.
// An absent root returns no readings and no error.
func ReadAgentActivity(cfg Config, anchorPath string, engines EngineSet) ([]AgentActivity, error) {
	root := runDirRoot(cfg, anchorPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var readings []AgentActivity
	now, bound := time.Now(), relaunchBound(cfg)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		runDir := filepath.Join(root, entry.Name())
		rs, found, err := loadRunState(runDir)
		if err != nil {
			unreadableFiles.Fail(runDir, "shuttle: skipping an unreadable run record", "runDir", runDir, "cause", err)
			continue
		}
		unreadableFiles.Recover(runDir, "shuttle: run record readable again", "runDir", runDir)
		if !found {
			waiterlessRuns.Recover(runDir, waiterlessRecovered, "runDir", runDir)
			continue
		}
		noteWaiterlessRun(runDir, rs, now, bound)
		if rs.Outcome != runOutcomeRunning {
			continue
		}
		engine, ok := engines.engineOfRun(runDir, rs)
		if !ok {
			continue
		}
		reader, _ := engine.(ActivityReader)
		reading := readRunActivity(runDir, rs, engine, reader)
		if within, _ := rs.relaunching(now, bound); within {
			reading.APIError, reading.APIErrorText, reading.UsageLimit = false, "", UsageLimit{}
			reading.Relaunching = true
		} else if !runIsLive(rs, now, bound) {
			reading.APIError, reading.APIErrorText, reading.UsageLimit = false, "", UsageLimit{}
			reading.WaiterGone = true
		}
		readings = append(readings, reading)
	}
	return readings, nil
}

// ReadNewestRunEnd returns when the newest ended run under the run-directory root of anchorPath ended:
// the later of the root's run-end stamp, which every finalize sets before a done run's cleanup removes its directory, and the latest modification time of a run record whose outcome reads anything but running.
// It lets a caller that finds no running run tell a session that has just ended, before its caller records the end, from a worktree whose agents have long been idle.
// A directory that is not a run directory and a run with no record are skipped, and an undecodable record is skipped and logged once per episode.
// It returns the zero time when no ended run is found, and no error for an absent root.
func ReadNewestRunEnd(cfg Config, anchorPath string) (time.Time, error) {
	root := runDirRoot(cfg, anchorPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	var newest time.Time
	if info, err := os.Stat(filepath.Join(root, runEndStampFileName)); err == nil {
		newest = info.ModTime()
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		runDir := filepath.Join(root, entry.Name())
		rs, found, err := loadRunState(runDir)
		if err != nil {
			unreadableFiles.Fail(runDir, "shuttle: skipping an unreadable run record", "runDir", runDir, "cause", err)
			continue
		}
		unreadableFiles.Recover(runDir, "shuttle: run record readable again", "runDir", runDir)
		if !found || rs.Outcome == runOutcomeRunning {
			continue
		}
		// A run directory the orphan sweep removes between the read and the stat has no end to count.
		info, err := os.Stat(filepath.Join(runDir, runStateFileName))
		if err != nil {
			continue
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
	}
	return newest, nil
}

// ReadStrandSessionWrites returns the newest time the session of a strand whose name accepts takes wrote its run's files.
// It reads the runs under the run-directory root of anchorPath.
// It is the newest modification time over each such run's events file, activity stamp and session beat.
// A run counts whatever its outcome.
// The session writes the first two at its start, at each prompt and turn end, and after each tool call,
// and the beat on a timer while it is open.
// So the reading shows a session that is up, whether or not it works and whether or not a process waits on it.
// A session that leaves no beat shows nothing while one tool call runs.
// found is false when no such run has any of the files, and a file that does not stat counts nothing.
// A directory that is not a run directory and a run with no record are skipped.
// An undecodable record is skipped and logged once per episode, and an absent root reads found false with no error.
func ReadStrandSessionWrites(cfg Config, anchorPath string, accepts func(strandName string) bool) (at time.Time, found bool, err error) {
	root := runDirRoot(cfg, anchorPath)
	entries, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		runDir := filepath.Join(root, entry.Name())
		rs, recorded, err := loadRunState(runDir)
		if err != nil {
			unreadableFiles.Fail(runDir, "shuttle: skipping an unreadable run record", "runDir", runDir, "cause", err)
			continue
		}
		unreadableFiles.Recover(runDir, "shuttle: run record readable again", "runDir", runDir)
		if !recorded || !accepts(rs.StrandName) {
			continue
		}
		for _, path := range []string{rs.EventsPath, filepath.Join(runDir, ActivityStampFileName), filepath.Join(runDir, SessionBeatFileName)} {
			info, err := os.Stat(path)
			if err != nil {
				continue
			}
			if !found || info.ModTime().After(at) {
				at, found = info.ModTime(), true
			}
		}
	}
	return at, found, nil
}

// runIsLive reports whether rs names a run still waited on, or being relaunched.
// The run reads running, and either its recorded pid is alive or its relaunching mark is within bound of now.
func runIsLive(rs RunState, now time.Time, bound time.Duration) bool {
	if rs.Outcome != runOutcomeRunning {
		return false
	}
	if within, _ := rs.relaunching(now, bound); within {
		return true
	}
	return rs.PID > 0 && isAlive(rs.PID)
}

// waiterlessRuns keeps one episode per run directory whose record reads running while the process recorded as waiting on it is gone.
// Its key space is its own because the unreadable-record episode of the same run directory recovers on every readable read.
var waiterlessRuns logger.EpisodeSet

// waiterlessRecovered is the recovery line of a waiterless-run episode.
const waiterlessRecovered = "shuttle: run no longer has a gone waiting process"

// noteWaiterlessRun logs the run at runDir once per episode when its record rs reads running with a recorded waiter that is gone.
// Such a run's agent may still be working with no process acting on its turn ends.
// It ends the episode when rs reads anything else, or carries a relaunching mark within bound of now.
// A record with no pid predates the field and is not counted.
func noteWaiterlessRun(runDir string, rs RunState, now time.Time, bound time.Duration) {
	within, _ := rs.relaunching(now, bound)
	if rs.Outcome == runOutcomeRunning && !within && rs.PID > 0 && !isAlive(rs.PID) {
		waiterlessRuns.Fail(runDir, "shuttle: a run reads running but its waiting process is gone", "runDir", runDir, "strand", rs.StrandName, "pid", rs.PID)
		return
	}
	waiterlessRuns.Recover(runDir, waiterlessRecovered, "runDir", runDir)
}

// readRunActivity builds the reading of the running run rs in runDir; reader is nil when the engine has no ActivityReader.
func readRunActivity(runDir string, rs RunState, engine Engine, reader ActivityReader) AgentActivity {
	reading := AgentActivity{StrandName: rs.StrandName}
	if reading.StrandName == "" {
		reading.StrandName = rs.StrandGUID
	}

	var eventsActivity time.Time
	var turnEnd *Event
	var ownTurnEnd bool
	var apiError *SessionSignal
	if info, err := os.Stat(rs.EventsPath); err == nil {
		eventsActivity = eventsFileActivity(rs, engine, info.ModTime())
		turnEnd, ownTurnEnd, apiError = newestTurnEnd(rs, engine)
	}

	var activity TurnEndActivity
	if reader != nil && turnEnd != nil {
		activity = reader.TurnEndActivity(*turnEnd)
	}
	// A turn end before the prompt offset stands in only for the session's last activity: its API error is not the run's own.
	if ownTurnEnd {
		reading.APIError, reading.APIErrorText, reading.UsageLimit = activity.APIError, activity.APIErrorText, activity.UsageLimit
	}
	// The hook line names the error even when the transcript cannot be read or does not hold it yet.
	if apiError != nil {
		reading.APIError = true
		reading.APIErrorText = cmp.Or(reading.APIErrorText, apiError.ErrorText)
	}

	reading.LastActivity = activity.TranscriptModTime
	if eventsActivity.After(reading.LastActivity) {
		reading.LastActivity = eventsActivity
	}
	if info, err := os.Stat(filepath.Join(runDir, ActivityStampFileName)); err == nil && info.ModTime().After(reading.LastActivity) {
		reading.LastActivity = info.ModTime()
	}
	if reading.LastActivity.IsZero() {
		if createdAt, err := time.Parse(time.RFC3339, rs.CreatedAt); err == nil {
			reading.LastActivity = createdAt
		}
	}
	return reading
}

// eventsFileActivity returns the events file's part of a run's last activity.
// An engine with a SessionSignalParser reads the time of the newest Stop or ask line, so an idle notice, a prompt submission or a stamp line never moves it;
// the line's own time stands in as mtime only when the line carries none.
// The lines past the prompt offset are read first, and the whole file when none of them is a Stop or ask line.
// A file whose lines yield signals but no Stop or ask line reads as no activity.
// An engine without the parser, or a file that yields no signals at all, reads modTime.
func eventsFileActivity(rs RunState, engine Engine, modTime time.Time) time.Time {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return modTime
	}
	data, err := os.ReadFile(rs.EventsPath)
	if err != nil {
		return modTime
	}
	anySignal := false
	for _, from := range []int64{max(0, min(rs.PromptOffset, int64(len(data)))), 0} {
		signals, _ := parser.ParseSessionSignals(data[from:])
		anySignal = anySignal || len(signals) > 0
		for i := len(signals) - 1; i >= 0; i-- {
			if !signals[i].Event {
				continue
			}
			if signals[i].At.IsZero() {
				return modTime
			}
			return signals[i].At
		}
	}
	if anySignal {
		return time.Time{}
	}
	return modTime
}

// newestTurnEnd returns the newest turn end in the run's events file past its prompt offset, with own true.
// The event parser yields no event from an API-error turn end, so the session signals are read first.
// A newest turn end past the offset that is an API-error one is returned as an event built from its line.
// apiError is then its signal.
// When none follows the offset it returns the newest turn end before it, with own false: that one names the same session, so its transcript and forks can be read before the run's first own turn ends.
// It returns nil when the file holds no turn end or cannot be parsed.
func newestTurnEnd(rs RunState, engine Engine) (turnEnd *Event, own bool, apiError *SessionSignal) {
	data, err := os.ReadFile(rs.EventsPath)
	if err != nil {
		return nil, false, nil
	}
	offset := min(max(rs.PromptOffset, 0), int64(len(data)))
	if signal, found := newestAPIErrorTurnEnd(data[offset:], engine); found {
		return &Event{Kind: EventStop, Raw: signal.Raw}, true, &signal
	}
	for _, part := range []struct {
		data []byte
		own  bool
	}{{data[offset:], true}, {data[:offset], false}} {
		events, err := engine.ParseEvents(part.data)
		if err != nil {
			unreadableFiles.Fail(rs.EventsPath, "shuttle: could not parse a run's events for its activity", "eventsPath", rs.EventsPath, "cause", err)
			return nil, false, nil
		}
		for i := len(events) - 1; i >= 0; i-- {
			if events[i].Kind == EventStop || events[i].Kind == EventWaiting {
				// Recovery is logged only when the parts read so far have all parsed,
				// so a part that fails cannot end and restart the episode on each poll.
				unreadableFiles.Recover(rs.EventsPath, "shuttle: run events parse again", "eventsPath", rs.EventsPath)
				return &events[i], part.own, nil
			}
		}
	}
	unreadableFiles.Recover(rs.EventsPath, "shuttle: run events parse again", "eventsPath", rs.EventsPath)
	return nil, false, nil
}

// newestAPIErrorTurnEnd returns the newest turn-end signal in data, and true, when it is an API-error turn end.
// It returns false when a turn end that is no API error is newer or data holds no turn end.
// It also returns false for an engine that parses no session signals.
func newestAPIErrorTurnEnd(data []byte, engine Engine) (SessionSignal, bool) {
	parser, ok := engine.(SessionSignalParser)
	if !ok {
		return SessionSignal{}, false
	}
	signals, _ := parser.ParseSessionSignals(data)
	for i := len(signals) - 1; i >= 0; i-- {
		switch signals[i].Kind {
		case SessionSignalAPIErrorTurnEnd:
			return signals[i], true
		case SessionSignalTurnEnd:
			return SessionSignal{}, false
		}
	}
	return SessionSignal{}, false
}
