// overviewweave.go gathers the agents of the implementer row for the runs overview:
// which session worked on which batch, how long it ran and the tokens it used.
// The times come from the implementer's state file, and the tokens and spans come from the session transcripts.
// A weaveSessions reads those at most once per refresh interval per task worktree.

package battencli

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

const (
	// weaveRefresh is how long the overview draws one read of a task worktree's transcripts before it reads them again.
	weaveRefresh = 30 * time.Second
	// weaveAttemptFormat labels a Weaver batch attempt; it takes the attempt number and its ladder rung.
	weaveAttemptFormat = "attempt %d, rung %d"
)

// weaveTokens is what one or more sessions used: fresh tokens, the input, cache writes and output, and cache reads.
// The zero value is unknown.
type weaveTokens struct {
	Known     bool
	Fresh     int64
	CacheRead int64
}

// plus returns the sum of t and other; an unknown side adds nothing.
func (t weaveTokens) plus(other weaveTokens) weaveTokens {
	if !other.Known {
		return t
	}
	return weaveTokens{Known: true, Fresh: t.Fresh + other.Fresh, CacheRead: t.CacheRead + other.CacheRead}
}

// transcriptFigures is what the overview takes from one transcript: its name, its span and its tokens.
type transcriptFigures struct {
	// Name is the strand name lym last set on the session, empty when none.
	Name string
	// Started and Last are the transcript's first and newest recorded times, zero when none reads.
	Started, Last time.Time
	Tokens        weaveTokens
}

// sessionFigures is one session's own transcript and its forks.
type sessionFigures struct {
	Main  transcriptFigures
	Forks []transcriptFigures
}

// all returns the tokens of the session and every fork.
func (s sessionFigures) all() weaveTokens {
	tokens := s.Main.Tokens
	for _, fork := range s.Forks {
		tokens = tokens.plus(fork.Tokens)
	}
	return tokens
}

// sessionFiguresOf reads the figures of a session read.
func sessionFiguresOf(read shuttleengine.SessionRead) sessionFigures {
	figures := sessionFigures{Main: transcriptFiguresOf(read.Main)}
	for _, fork := range read.Forks {
		figures.Forks = append(figures.Forks, transcriptFiguresOf(fork))
	}
	return figures
}

// transcriptFiguresOf sums the usage of every message of read, and spans it from its start to its newest entry.
// A transcript with no message carrying usage has unknown tokens.
func transcriptFiguresOf(read shuttleengine.TranscriptRead) transcriptFigures {
	figures := transcriptFigures{Name: read.Name, Started: read.Started, Last: read.Started}
	for _, entry := range read.Entries {
		if entry.At.After(figures.Last) {
			figures.Last = entry.At
		}
		if entry.Usage == nil {
			continue
		}
		usage := *entry.Usage
		figures.Tokens.Known = true
		figures.Tokens.Fresh += int64(usage.Input + usage.CacheWrite + usage.Output)
		figures.Tokens.CacheRead += int64(usage.CacheRead)
	}
	return figures
}

// weaveAgent is one agent session of the implementer row.
type weaveAgent struct {
	Label string
	// Outcome is how the agent ended, empty while it has not.
	Outcome string
	// Start is when it began, and Last its newest recorded activity; each is zero when unknown.
	Start, Last time.Time
	Tokens      weaveTokens
}

// childWeave is what the overview draws of a child at the implementer row.
type childWeave struct {
	// Batches is the progress of the implementer's batches, empty before it records any.
	Batches []runplan.BatchProgress
	// Agents holds each batch's agents by batch number, in the order they began.
	Agents map[int][]weaveAgent
}

// weaverAgents returns the agents of each batch of a Weaver run: one per attempt, in attempt order.
// A strand name is reused once no strand holds it.
// An attempt's session is therefore the one with its strand name that started in the attempt's own window.
// The window runs from the attempt's start up to the start of the next attempt.
// No session serves two attempts, and an attempt's tokens count its session's forks.
// An attempt with no session found keeps its start time alone.
func weaverAgents(attempts []*weaverengine.AttemptState, sessions []sessionFigures) map[int][]weaveAgent {
	used := make([]bool, len(sessions))
	agents := map[int][]weaveAgent{}
	for i, attempt := range attempts {
		agent := weaveAgent{
			Label:   fmt.Sprintf(weaveAttemptFormat, attempt.Number, attempt.Rung),
			Outcome: attempt.Outcome,
			Start:   parseOverviewStamp(attempt.BeganAt),
		}
		var until time.Time
		if i+1 < len(attempts) {
			until = parseOverviewStamp(attempts[i+1].BeganAt)
		}
		if found := attemptSession(sessions, used, attempt.StrandName, agent.Start, until); found >= 0 {
			used[found] = true
			session := sessions[found]
			agent.Last, agent.Tokens = session.Main.Last, session.all()
			if agent.Start.IsZero() {
				agent.Start = session.Main.Started
			}
		}
		agents[attempt.Batch] = append(agents[attempt.Batch], agent)
	}
	return agents
}

// attemptSession returns the index of the earliest-started unused session named name within a window.
// The window opens at from and, when until is not zero, closes before until.
// It returns -1 when none fits, and always for an empty name.
func attemptSession(sessions []sessionFigures, used []bool, name string, from, until time.Time) int {
	if name == "" {
		return -1
	}
	found := -1
	for i, session := range sessions {
		started := session.Main.Started
		if used[i] || session.Main.Name != name || started.Before(from) || (!until.IsZero() && !started.Before(until)) {
			continue
		}
		if found < 0 || started.Before(sessions[found].Main.Started) {
			found = i
		}
	}
	return found
}

// weaverLive returns the strand names of the attempts that have not ended, whose sessions may still be growing.
func weaverLive(attempts []*weaverengine.AttemptState) []string {
	var live []string
	for _, attempt := range attempts {
		if attempt.Outcome == "" && attempt.StrandName != "" {
			live = append(live, attempt.StrandName)
		}
	}
	return live
}

// parseOverviewStamp parses an RFC 3339 stamp, and returns the zero time for an empty or malformed one.
func parseOverviewStamp(stamp string) time.Time {
	parsed, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

// weaveSessions reads the session figures recorded under task worktrees, through each engine's transcript reader.
// It reads a worktree's sessions again only once weaveRefresh has passed.
// It then parses only new sessions, sessions whose transcript changed and sessions it is told are live.
// It is not safe for concurrent use.
type weaveSessions struct {
	// readers holds each engine's transcript reader by engine name.
	readers map[string]shuttleengine.TranscriptReader
	// worktrees holds the last read of each worktree by its directories joined.
	worktrees map[string]*weaveWorktreeRead
}

// weaveWorktreeRead is the last read of one worktree's sessions.
type weaveWorktreeRead struct {
	at       time.Time
	sessions []sessionFigures
	// parsed holds each session's figures by engine and transcript ref, with the modification time and fork count read.
	parsed map[string]parsedSession
}

// parsedSession is one session's figures with what its transcript looked like when they were read.
type parsedSession struct {
	modified time.Time
	forks    int
	figures  sessionFigures
	// live reports whether that read named the session live, so the next read parses it once more after it stops being live.
	live bool
}

// newWeaveSessions returns the reader of the engines' transcripts in reads.
// An engine without a transcript reader is left out.
func newWeaveSessions(reads map[string]shuttleengine.RecordReads) *weaveSessions {
	readers := map[string]shuttleengine.TranscriptReader{}
	for name, read := range reads {
		if read.Transcripts != nil {
			readers[name] = read.Transcripts
		}
	}
	return &weaveSessions{readers: readers, worktrees: map[string]*weaveWorktreeRead{}}
}

// read returns the figures of every session recorded under dirs, at now.
// A session whose strand name live holds is parsed again at every read.
// Its forks and subagents grow while its own transcript stays put.
// A locate or read that fails is logged and leaves that session, or that engine's sessions, out.
func (s *weaveSessions) read(dirs, live []string, now time.Time) []sessionFigures {
	key := strings.Join(dirs, "\x00")
	last := s.worktrees[key]
	if last != nil && now.Sub(last.at) < weaveRefresh {
		return last.sessions
	}
	next := &weaveWorktreeRead{at: now, parsed: map[string]parsedSession{}}
	for _, name := range slices.Sorted(maps.Keys(s.readers)) {
		reader := s.readers[name]
		for _, dir := range dirs {
			located, err := reader.LocateSessions(dir)
			if err != nil {
				logger.Debug("batten: locating the sessions for the overview failed", "engine", name, "dir", dir, "err", err)
				continue
			}
			for _, session := range located {
				cacheKey := name + "\x00" + session.Ref
				if _, done := next.parsed[cacheKey]; done {
					continue
				}
				parsed, ok := s.parse(reader, session, last, cacheKey, live)
				if !ok {
					continue
				}
				next.parsed[cacheKey] = parsed
				next.sessions = append(next.sessions, parsed.figures)
			}
		}
	}
	s.worktrees[key] = next
	return next.sessions
}

// parse returns the figures of session.
// It reuses the last read's when the session's transcript and forks are unchanged, live does not name it,
// and the last read did not name it either.
// A read that fails is logged and reports false.
func (s *weaveSessions) parse(reader shuttleengine.TranscriptReader, session shuttleengine.LocatedSession, last *weaveWorktreeRead, cacheKey string, live []string) (parsedSession, bool) {
	if last != nil {
		kept, ok := last.parsed[cacheKey]
		if ok && !kept.live && kept.modified.Equal(session.Modified) && kept.forks == len(session.Forks) && !isLive(live, kept.figures.Main) {
			return kept, true
		}
	}
	read, err := reader.ReadSession(session)
	if err != nil {
		logger.Debug("batten: reading a session for the overview failed", "session", session.ID, "err", err)
		return parsedSession{}, false
	}
	figures := sessionFiguresOf(read)
	return parsedSession{modified: session.Modified, forks: len(session.Forks), figures: figures, live: isLive(live, figures.Main)}, true
}

// isLive reports whether live holds the strand name of the session whose own transcript is main.
// A session with no strand name is never live.
func isLive(live []string, main transcriptFigures) bool {
	return main.Name != "" && slices.Contains(live, main.Name)
}
