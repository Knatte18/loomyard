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

// runSessions is the provider sessions of one run, as its record and its events named them when they were read.
// The events count since the run's latest launch alone.
// A run whose launch named no session has none, whatever its events name, and the zero value stands for it.
type runSessions struct {
	// ids is every id the run has had, each once, and the last one is the session the run has now.
	// The ids a resuming relaunch kept come first, then the one the record holds, then those the events name.
	// An id named again takes its latest place.
	ids []string
	// turned is ids without the newest ones that show no turn.
	// The ids the record holds always stay.
	turned []string
	// resumable is the session a resume continues:
	// the newest id a turn end or a file edit names, else the one the record holds.
	resumable string
}

// readRunSessions returns the sessions of the run of rs, whose events engine reads.
func readRunSessions(engine Engine, rs RunState) runSessions {
	if rs.SessionID == "" {
		return runSessions{}
	}
	signals := signalsSinceLaunch(engine, rs)
	recorded := append(slices.Clone(rs.EarlierSessionIDs), rs.SessionID)
	var ids []string
	for _, id := range recorded {
		ids = moveToEnd(ids, id)
	}
	for _, signal := range signals {
		if signal.SessionID != "" {
			ids = moveToEnd(ids, signal.SessionID)
		}
	}
	// The provider keeps no transcript for a session that never took a turn.
	// An earlier id of the record may have taken its turns before the signals read here.
	turned := ids
	for newest := len(turned) - 1; !slices.Contains(recorded, turned[newest]) && !namedByATurn(signals, turned[newest]); newest-- {
		turned = turned[:newest]
	}
	// An id that a session start alone names cannot be resumed, for the same lack of a transcript.
	turnProofs := slices.DeleteFunc(signals, func(signal SessionSignal) bool {
		return signal.Kind != SessionSignalTurnEnd && signal.Kind != SessionSignalAPIErrorTurnEnd && signal.Kind != SessionSignalFileEdit
	})
	return runSessions{ids: ids, turned: turned, resumable: newestSessionID(rs, turnProofs)}
}

// current returns the id of the session the run has now, and "" for a run with none.
func (s runSessions) current() string {
	if len(s.ids) == 0 {
		return ""
	}
	return s.ids[len(s.ids)-1]
}

// earlier returns the ids the run had before the one it has now, oldest first, and nil when there are none.
func (s runSessions) earlier() []string {
	if len(s.ids) < 2 {
		return nil
	}
	return s.ids[:len(s.ids)-1]
}

// without returns every id the run has had but id, oldest first.
func (s runSessions) without(id string) []string {
	return slices.DeleteFunc(slices.Clone(s.ids), func(other string) bool { return other == id })
}

// checkNewerUnheld refuses a resume while a newer session than the resumable one is held or may be held.
// The refusal of a held one is a *SessionHeldError.
// It accepts every resume on an engine that names no holder.
func (s runSessions) checkNewerUnheld(engine Engine) error {
	finder, finds := engine.(SessionHolderFinder)
	newest := s.current()
	if !finds || newest == s.resumable {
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

// moveToEnd returns ids with id as its last element and nowhere else.
func moveToEnd(ids []string, id string) []string {
	return append(slices.DeleteFunc(ids, func(other string) bool { return other == id }), id)
}

// signalsSinceLaunch returns the session signals of the run of rs since its latest launch.
// It returns none for a run whose launch named no session.
// It also returns none on an engine that reads no signals, and when the events cannot be read.
// The signals of a run in a tent that name another run's session are left out.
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
	return ownSignals(rs, signals)
}

// sessions returns the sessions the run has had, read anew at each call.
func (run *Run) sessions() runSessions {
	return readRunSessions(run.engine, run.record())
}

// namedByATurn reports whether signals name id in anything but a session start, a session end or an idle notice.
func namedByATurn(signals []SessionSignal, id string) bool {
	return slices.ContainsFunc(signals, func(signal SessionSignal) bool {
		return signal.SessionID == id && signal.Kind != SessionSignalSessionStart &&
			signal.Kind != SessionSignalSessionEnd && signal.Kind != SessionSignalIdleNotice
	})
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
	current := readRunSessions(engine, rs).resumable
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
