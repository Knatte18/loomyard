// reads.go locates and reads a worktree's sessions through the shuttle engines' read capabilities.

package main

import (
	"fmt"
	"sort"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ReadSet maps each shuttle engine's name to its offline read capabilities.
type ReadSet map[string]shuttleengine.RecordReads

// engines returns the sorted names of the engines that can locate and read transcripts, then of those that cannot.
func (reads ReadSet) engines() (readable, unreadable []string) {
	for name, capabilities := range reads {
		if capabilities.Transcripts != nil {
			readable = append(readable, name)
		} else {
			unreadable = append(unreadable, name)
		}
	}
	sort.Strings(readable)
	sort.Strings(unreadable)
	return readable, unreadable
}

// locatedSession is a session and the name of the engine that located it.
type locatedSession struct {
	engine  string
	session shuttleengine.LocatedSession
}

// locateSessions returns the sessions every readable engine recorded under worktree,
// ordered by engine name and then by session ID.
func locateSessions(reads ReadSet, worktree string) ([]locatedSession, error) {
	readable, _ := reads.engines()
	var located []locatedSession
	for _, name := range readable {
		sessions, err := reads[name].Transcripts.LocateSessions(worktree)
		if err != nil {
			return nil, fmt.Errorf("locating sessions of %s through engine %s: %w", worktree, name, err)
		}
		sort.Slice(sessions, func(i, j int) bool { return sessions[i].ID < sessions[j].ID })
		for _, session := range sessions {
			located = append(located, locatedSession{engine: name, session: session})
		}
	}
	return located, nil
}

// readLocated reads a located session through the engine that located it.
func readLocated(reads ReadSet, s locatedSession) (shuttleengine.SessionRead, error) {
	read, err := reads[s.engine].Transcripts.ReadSession(s.session)
	if err != nil {
		return shuttleengine.SessionRead{}, fmt.Errorf("reading session %s of engine %s: %w", s.session.ID, s.engine, err)
	}
	return read, nil
}

// usageOf converts one message's neutral usage into a tally.
func usageOf(u shuttleengine.MessageUsage) Usage {
	return Usage{Input: u.Input, Output: u.Output, CacheCreate: u.CacheWrite, CacheRead: u.CacheRead, CacheCreation: CacheCreation{OneHour: u.CacheWriteOneHour}}
}
