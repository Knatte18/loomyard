// overviewweave.go gathers the agents of the implementer row for the runs overview:
// which session worked on which batch, how long it ran and the tokens it used.
// The times come from the implementer's state file, and the tokens and spans come from the session transcripts.
// A weaveSessions reads those at most once per refresh interval per task worktree.

package battencli

import (
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

const (
	// weaveRefresh is how long the overview draws one read of a task worktree's transcripts before it reads them again.
	weaveRefresh = 30 * time.Second
	// weaveMasterLabel names webster's long-lived master session on its own line.
	weaveMasterLabel = "master"
	// weaveAttemptFormat labels a Weaver batch attempt; it takes the attempt number and its ladder rung.
	weaveAttemptFormat = "attempt %d, rung %d"
	// weaveForkFormat labels a fork of webster's master session that built a batch; it takes the fork's number in the batch.
	weaveForkFormat = "fork %d"
	// weaveRecoveryFormat labels a cold recovery session of a webster batch; it takes the recovery's number in the batch.
	weaveRecoveryFormat = "recovery %d"
	// websterRecoveryKind is the batch record kind of a batch whose latest attempt is a cold recovery strand.
	websterRecoveryKind = "recovery"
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
	// ID is the transcript's stable name: the session id for a session's own transcript, the file name for a fork's.
	ID string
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

// sessionFiguresOf reads the figures of a session read: the session id is its transcript's name without the extension.
func sessionFiguresOf(read shuttleengine.SessionRead) sessionFigures {
	figures := sessionFigures{Main: transcriptFiguresOf(read.Main)}
	figures.Main.ID = strings.TrimSuffix(read.Main.ID, path.Ext(read.Main.ID))
	for _, fork := range read.Forks {
		figures.Forks = append(figures.Forks, transcriptFiguresOf(fork))
	}
	return figures
}

// transcriptFiguresOf sums the usage of every message of read, and spans it from its start to its newest entry.
// A transcript with no message carrying usage has unknown tokens.
func transcriptFiguresOf(read shuttleengine.TranscriptRead) transcriptFigures {
	figures := transcriptFigures{ID: read.ID, Name: read.Name, Started: read.Started, Last: read.Started}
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
	// Batches is the progress of the active implementer's batches, empty before it records any.
	Batches []runplan.BatchProgress
	// Agents holds each batch's agents by batch number, in the order they began.
	Agents map[int][]weaveAgent
	// Master is webster's master session, nil under Weaver and before the session's transcript is found.
	Master *weaveAgent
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

// websterAgents returns the agents of each batch of a webster run and its master session.
// A batch's forks are the master forks its record attributes to it.
// A fork no batch holds yet belongs to the current batch.
// A batch's recoveries are the sessions its record lists.
// The master's tokens are its own and those of each earlier master of the run.
// Its forks are left out, since each fork counts under its batch.
// The master is nil when its session's transcript is not found.
func websterAgents(st *websterengine.State, sessions []sessionFigures) (map[int][]weaveAgent, *weaveAgent) {
	byID := map[string]sessionFigures{}
	for _, session := range sessions {
		byID[session.Main.ID] = session
	}
	agents := map[int][]weaveAgent{}
	for _, number := range slices.Sorted(maps.Keys(st.Batches)) {
		batch := st.Batches[number]
		if batch == nil {
			continue
		}
		if batchAgents := agentsOfBatch(batch, sessions, byID); len(batchAgents) > 0 {
			agents[number] = batchAgents
		}
	}

	master, ok := byID[st.MasterSessionID]
	if !ok || st.MasterSessionID == "" {
		return agents, nil
	}
	if current := st.Batches[st.CurrentBatch]; current != nil && !current.Terminal {
		seen := map[string]bool{}
		for _, transcript := range st.SeenForkTranscripts {
			seen[filepath.Base(transcript)] = true
		}
		number := len(current.ForkTranscripts)
		for _, fork := range master.Forks {
			if seen[fork.ID] {
				continue
			}
			number++
			agents[st.CurrentBatch] = append(agents[st.CurrentBatch], weaveAgent{
				Label: fmt.Sprintf(weaveForkFormat, number), Start: fork.Started, Last: fork.Last, Tokens: fork.Tokens,
			})
		}
	}
	return agents, masterAgent(st, master, byID)
}

// websterLive returns the ids of the sessions that may still be growing: the master and each running recovery.
func websterLive(st *websterengine.State) []string {
	live := []string{st.MasterSessionID}
	for _, batch := range st.Batches {
		if batch != nil && batch.Kind == websterRecoveryKind && !batch.Terminal && len(batch.RecoverySessions) > 0 {
			live = append(live, batch.RecoverySessions[len(batch.RecoverySessions)-1])
		}
	}
	return live
}

// agentsOfBatch returns the agents of batch in the order they began.
// They are its fork transcripts, each found by file name among the forks of every session, and its recovery sessions.
// When any agent's start is unknown the batch keeps record order, its forks before its recoveries.
// The agent that began last carries the batch's terminal status, and runs on while a recovery batch is not terminal.
// Every other agent has ended.
func agentsOfBatch(batch *runplan.BatchState, sessions []sessionFigures, byID map[string]sessionFigures) []weaveAgent {
	var agents []weaveAgent
	for i, transcript := range batch.ForkTranscripts {
		agent := weaveAgent{Label: fmt.Sprintf(weaveForkFormat, i+1)}
		for _, session := range sessions {
			if fork, ok := forkNamed(session.Forks, filepath.Base(transcript)); ok {
				agent.Start, agent.Last, agent.Tokens = fork.Started, fork.Last, fork.Tokens
				break
			}
		}
		agents = append(agents, agent)
	}
	for i, id := range batch.RecoverySessions {
		agent := weaveAgent{Label: fmt.Sprintf(weaveRecoveryFormat, i+1)}
		if session, ok := byID[id]; ok {
			agent.Start, agent.Last, agent.Tokens = session.Main.Started, session.Main.Last, session.all()
		}
		agents = append(agents, agent)
	}
	if len(agents) == 0 {
		return nil
	}
	if !slices.ContainsFunc(agents, func(agent weaveAgent) bool { return agent.Start.IsZero() }) {
		slices.SortStableFunc(agents, func(a, b weaveAgent) int { return a.Start.Compare(b.Start) })
	}
	for i := range agents {
		agents[i].Outcome = weaveAgentEnded
	}
	last := &agents[len(agents)-1]
	switch {
	case batch.Terminal:
		last.Outcome = batch.Status
	case batch.Kind == websterRecoveryKind:
		last.Outcome = ""
	}
	return agents
}

// masterAgent returns the master session's line: master's figures plus each earlier master of the run.
// An earlier master is a session some batch record names as the one that opened it, other than master and a recovery.
// Each counts its own tokens, and the line starts at the earliest start among them.
func masterAgent(st *websterengine.State, master sessionFigures, byID map[string]sessionFigures) *weaveAgent {
	recovery := map[string]bool{}
	for _, batch := range st.Batches {
		if batch != nil {
			for _, id := range batch.RecoverySessions {
				recovery[id] = true
			}
		}
	}
	agent := &weaveAgent{Label: weaveMasterLabel, Start: master.Main.Started, Last: master.Main.Last, Tokens: master.Main.Tokens}
	counted := map[string]bool{}
	for _, batch := range st.Batches {
		if batch == nil || batch.SessionID == "" || batch.SessionID == st.MasterSessionID || recovery[batch.SessionID] || counted[batch.SessionID] {
			continue
		}
		earlier, ok := byID[batch.SessionID]
		if !ok {
			continue
		}
		counted[batch.SessionID] = true
		agent.Tokens = agent.Tokens.plus(earlier.Main.Tokens)
		if started := earlier.Main.Started; !started.IsZero() && (agent.Start.IsZero() || started.Before(agent.Start)) {
			agent.Start = started
		}
	}
	return agent
}

// forkNamed returns the fork whose file name is name.
func forkNamed(forks []transcriptFigures, name string) (transcriptFigures, bool) {
	for _, fork := range forks {
		if fork.ID == name {
			return fork, true
		}
	}
	return transcriptFigures{}, false
}

// weaveAgentEnded is the outcome of an agent that ended with no outcome of its own recorded.
const weaveAgentEnded = "ended"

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
// A session live names, by its id or by its strand name, is parsed again at every read.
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

// isLive reports whether live names the session whose own transcript is main, by its id or its strand name.
// An empty entry names nothing.
func isLive(live []string, main transcriptFigures) bool {
	return slices.ContainsFunc(live, func(name string) bool {
		return name != "" && (name == main.ID || name == main.Name)
	})
}
