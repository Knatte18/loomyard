// currentsession.go tells which provider sessions a run has had, which one it has now, and which one a resume continues.
// A provider may give a resumed or cleared session a new id, which a run's record and its strand's resume line lack.

package shuttleengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/reedengine"
)

// currentSessionID returns the id of the session the run of rs has now.
// It is the newest id the run's events name since its latest launch, else the id the record holds.
// A run whose launch named no session has none, whatever its events name.
func currentSessionID(engine Engine, rs RunState) string {
	return newestSessionID(rs, signalsSinceLaunch(engine, rs))
}

// sessionIDs returns the ids of the sessions the run of rs has had, each once.
// The ids a resuming relaunch kept come first, and the id the record holds follows them.
// Those the run's events name since its latest launch come after it, in their order.
// An id named again takes its latest place, so the last id is the session the run has now.
// A run whose launch named no session has none, whatever its events name.
func sessionIDs(engine Engine, rs RunState) []string {
	if rs.SessionID == "" {
		return nil
	}
	var ids []string
	for _, id := range append(slices.Clone(rs.EarlierSessionIDs), rs.SessionID) {
		ids = moveToEnd(ids, id)
	}
	for _, signal := range signalsSinceLaunch(engine, rs) {
		if signal.SessionID != "" {
			ids = moveToEnd(ids, signal.SessionID)
		}
	}
	return ids
}

// moveToEnd returns ids with id as its last element and nowhere else.
func moveToEnd(ids []string, id string) []string {
	return append(slices.DeleteFunc(ids, func(other string) bool { return other == id }), id)
}

// lastSessionID returns the last id of ids, the session a run has now, and "" when ids is empty.
func lastSessionID(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[len(ids)-1]
}

// earlierSessionIDs returns ids without its last one, the session a run has now, and nil when that leaves none.
func earlierSessionIDs(ids []string) []string {
	if len(ids) < 2 {
		return nil
	}
	return ids[:len(ids)-1]
}

// resumableSessionID returns the id of the session a resume of the run of rs continues.
// It is the newest id a turn end or a file edit names since the run's latest launch, else the id the record holds.
// A run whose launch named no session has none, whatever its events name.
func resumableSessionID(engine Engine, rs RunState) string {
	// The provider keeps no transcript for a session that never took a turn.
	// An id that a session start alone names therefore cannot be resumed.
	turnProofs := slices.DeleteFunc(signalsSinceLaunch(engine, rs), func(signal SessionSignal) bool {
		return signal.Kind != SessionSignalTurnEnd && signal.Kind != SessionSignalAPIErrorTurnEnd && signal.Kind != SessionSignalFileEdit
	})
	return newestSessionID(rs, turnProofs)
}

// signalsSinceLaunch returns the session signals of the run of rs since its latest launch.
// It returns none for a run whose launch named no session.
// It also returns none on an engine that reads no signals, and when the events cannot be read.
func signalsSinceLaunch(engine Engine, rs RunState) []SessionSignal {
	parser, parses := engine.(SessionSignalParser)
	if rs.SessionID == "" || !parses {
		return nil
	}
	// Lines before the launch offset name a session that a relaunch replaced.
	data, _, err := readEventsFrom(rs.EventsPath, rs.LaunchOffset)
	if err != nil {
		logger.Warn("shuttle: could not read which session a run has now; taking the recorded one", "strandGUID", rs.StrandGUID, "sessionID", rs.SessionID, "error", err)
		return nil
	}
	signals, _ := parser.ParseSessionSignals(data)
	return signals
}

// checkNewerSessionUnheld refuses a resume of resumed when a newer session of the run of rs is held or may be held.
// The refusal of a held one is a *SessionHeldError.
// It accepts every resume on an engine that names no holder.
func checkNewerSessionUnheld(engine Engine, rs RunState, resumed string) error {
	finder, finds := engine.(SessionHolderFinder)
	newest := currentSessionID(engine, rs)
	if !finds || newest == resumed {
		return nil
	}
	pid, held, err := finder.SessionHolder(newest)
	if err != nil {
		return fmt.Errorf("look for a process holding session %q: %w", newest, err)
	}
	if held {
		return &SessionHeldError{SessionID: newest, PID: pid, Err: fmt.Errorf("process %d holds session %q, the run's newest; exit that session first, then resume", pid, newest)}
	}
	return nil
}

// currentSessionID returns the id of the session the run has now, empty for a run whose launch named none.
func (run *Run) currentSessionID() string {
	return currentSessionID(run.engine, run.state)
}

// sessionIDs returns the ids of the sessions the run has had, the one it has now last.
// A run whose launch named no session has none.
func (run *Run) sessionIDs() []string {
	return sessionIDs(run.engine, run.state)
}

// sessionIDsWithout returns the ids of the sessions the run has had, leaving out id.
func (run *Run) sessionIDsWithout(id string) []string {
	return slices.DeleteFunc(run.sessionIDs(), func(other string) bool { return other == id })
}

// turnedSessionIDs returns the ids of the sessions the run has had, without the newest ones that show no turn.
// The ids the record holds always stay, and so does the only id left.
func (run *Run) turnedSessionIDs() []string {
	ids := run.sessionIDs()
	signals := signalsSinceLaunch(run.engine, run.state)
	// The provider keeps no transcript for a session that never took a turn.
	// An earlier id of the record may have taken its turns before the signals read here.
	recorded := append(slices.Clone(run.state.EarlierSessionIDs), run.state.SessionID)
	for len(ids) > 1 && !slices.Contains(recorded, lastSessionID(ids)) && !namedByATurn(signals, lastSessionID(ids)) {
		ids = ids[:len(ids)-1]
	}
	return ids
}

// namedByATurn reports whether signals name id in anything but a session start, a session end or an idle notice.
func namedByATurn(signals []SessionSignal, id string) bool {
	return slices.ContainsFunc(signals, func(signal SessionSignal) bool {
		return signal.SessionID == id && signal.Kind != SessionSignalSessionStart &&
			signal.Kind != SessionSignalSessionEnd && signal.Kind != SessionSignalIdleNotice
	})
}

// resumableSessionID returns the id of the session a resume of the run continues.
// A run whose launch named no session has none.
func (run *Run) resumableSessionID() string {
	return resumableSessionID(run.engine, run.state)
}

// CurrentSessionRevival returns a rewrite of a strand's stored line that names the session a resume of its run continues.
// The result then passes through next.
// load gives the shuttle config and the engines of the worktree anchored at anchorPath, and is called per rewrite.
// The line of a strand with no run keeps its session, and so does one whose run's session cannot be read.
func CurrentSessionRevival(load func() (Config, EngineSet, error), anchorPath string, next func(line string) string) func(strand reedengine.Strand, line string) string {
	return func(strand reedengine.Strand, line string) string {
		current, err := strandSessionID(load, anchorPath, strand)
		if err != nil {
			logger.Warn("shuttle: could not read which session a revived strand resumes; replaying its stored one", "strandGUID", strand.GUID, "sessionID", strand.SessionID, "error", err)
			return next(line)
		}
		if current != strand.SessionID {
			logger.Info("shuttle: a revived strand resumes a newer session of its run than its stored one", "strandGUID", strand.GUID, "stored", strand.SessionID, "sessionID", current)
			line = strings.ReplaceAll(line, strand.SessionID, current)
		}
		return next(line)
	}
}

// strandSessionID returns the id of the session a resume of strand's run continues.
// A strand with no run keeps its own.
// An id it returns in place of strand's own is safe in a shell line.
func strandSessionID(load func() (Config, EngineSet, error), anchorPath string, strand reedengine.Strand) (string, error) {
	if strand.SessionID == "" {
		return "", nil
	}
	cfg, engines, err := load()
	if err != nil {
		return "", err
	}
	rs, _, err := FindRun(cfg, anchorPath, strand.GUID)
	if errors.Is(err, ErrNoRunRecord) {
		return strand.SessionID, nil
	}
	if err != nil {
		return "", err
	}
	engine, err := engines.Lookup(rs.Engine)
	if err != nil {
		return "", err
	}
	current := resumableSessionID(engine, rs)
	if current == "" {
		return strand.SessionID, nil
	}
	if strings.ContainsFunc(current, unsafeInSessionID) {
		return "", fmt.Errorf("the run's events name session %q, which is no plain id", current)
	}
	return current, nil
}

// unsafeInSessionID reports whether r is anything but an ASCII letter, a digit, a hyphen or an underscore.
func unsafeInSessionID(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		return false
	}
	return true
}
