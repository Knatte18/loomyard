// fixtures_test.go holds the in-memory fakes and fixture builders that the tests share.
// It carries no build tag, so the tests of both tiers compile it.

package main

import (
	"io/fs"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// fakeEngine is the name the fake engine is registered under in a read set.
const fakeEngine = "fake"

// fakeRates are the fake engine's USD per million tokens of every kind, by model.
var fakeRates = fakePricer{"model-a": 20, "model-b": 10}

// fakeTranscripts is an in-memory transcript reader.
// It keys located sessions by worktree and session reads by session Ref.
// A locateErr fails every locate,
// and a readErrs entry fails the read of its Ref.
type fakeTranscripts struct {
	located   map[string][]shuttleengine.LocatedSession
	reads     map[string]shuttleengine.SessionRead
	locateErr error
	readErrs  map[string]error
}

// newFakeTranscripts returns a fake transcript reader with no sessions.
func newFakeTranscripts() fakeTranscripts {
	return fakeTranscripts{
		located:  map[string][]shuttleengine.LocatedSession{},
		reads:    map[string]shuttleengine.SessionRead{},
		readErrs: map[string]error{},
	}
}

// add locates read under worktree with the given modification time.
// Its Ref is the worktree joined with the main read's ID.
func (f fakeTranscripts) add(worktree string, modified time.Time, read shuttleengine.SessionRead) {
	located := shuttleengine.LocatedSession{
		TranscriptRef: shuttleengine.TranscriptRef{ID: read.Main.ID, Ref: worktree + "/" + read.Main.ID},
		Modified:      modified,
	}
	for _, fork := range read.Forks {
		located.Forks = append(located.Forks, shuttleengine.TranscriptRef{ID: fork.ID, Ref: located.Ref + "/" + fork.ID})
	}
	f.located[worktree] = append(f.located[worktree], located)
	f.reads[located.Ref] = read
}

func (f fakeTranscripts) LocateSessions(worktree string) ([]shuttleengine.LocatedSession, error) {
	if f.locateErr != nil {
		return nil, f.locateErr
	}
	return slices.Clone(f.located[worktree]), nil
}

func (f fakeTranscripts) ReadSession(s shuttleengine.LocatedSession) (shuttleengine.SessionRead, error) {
	if err := f.readErrs[s.Ref]; err != nil {
		return shuttleengine.SessionRead{}, err
	}
	read, ok := f.reads[s.Ref]
	if !ok {
		return shuttleengine.SessionRead{}, fs.ErrNotExist
	}
	return read, nil
}

// fakePricer prices a message at its model's USD per million tokens of every kind, and has no price for another model.
type fakePricer map[string]float64

func (p fakePricer) PriceMessage(model string, u shuttleengine.MessageUsage) (float64, bool) {
	rate, ok := p[model]
	if !ok {
		return 0, false
	}
	return rate * float64(u.Input+u.CacheWrite+u.CacheRead+u.Output) / 1e6, true
}

// fakeReadSet returns a read set of one engine named "fake", reading through the given transcripts.
// The engine prices at the fake rates.
func fakeReadSet(fake fakeTranscripts) ReadSet {
	return ReadSet{fakeEngine: {Transcripts: fake, Pricer: fakeRates}}
}

// oneEngine returns a one-engine read set whose engine located every given session under worktree.
func oneEngine(worktree string, sessions ...shuttleengine.SessionRead) ReadSet {
	fake := newFakeTranscripts()
	for _, session := range sessions {
		fake.add(worktree, time.Time{}, session)
	}
	return fakeReadSet(fake)
}

// stampOf parses an RFC 3339 test timestamp.
func stampOf(ts string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		panic(err)
	}
	return at
}

// readOf returns a transcript read named name whose Started is the time of its first timestamped entry.
func readOf(id, name string, entries ...shuttleengine.TranscriptEntry) shuttleengine.TranscriptRead {
	read := shuttleengine.TranscriptRead{ID: id, Name: name, Entries: entries}
	for _, e := range entries {
		if !e.At.IsZero() {
			read.Started = e.At
			break
		}
	}
	return read
}

// sessionOf returns a session read of a main transcript and its forks.
func sessionOf(main shuttleengine.TranscriptRead, forks ...shuttleengine.TranscriptRead) shuttleengine.SessionRead {
	return shuttleengine.SessionRead{Main: main, Forks: forks}
}

// assistant returns an assistant entry of message id with one input token, out output tokens and read cache-read tokens.
func assistant(id, model string, out, read int) shuttleengine.TranscriptEntry {
	return shuttleengine.TranscriptEntry{
		Role: shuttleengine.EntryAssistant, MessageKey: id, Model: model,
		Usage: &shuttleengine.MessageUsage{Input: 1, Output: out, CacheRead: read},
	}
}

// toolResult returns a user entry at ts holding one tool result with the given text.
func toolResult(ts, text string) shuttleengine.TranscriptEntry {
	return toolResultFor("t", ts, text)
}

// toolResultFor returns a user entry at ts that answers the tool call with the given id.
// The entry holds one tool result with the given text.
func toolResultFor(useID, ts, text string) shuttleengine.TranscriptEntry {
	return shuttleengine.TranscriptEntry{
		At: stampOf(ts), Role: shuttleengine.EntryUser,
		ToolResults: []shuttleengine.ToolResult{{CallID: useID, Text: text}},
	}
}

// stamped returns an assistant entry at ts, ending its turn when endsTurn is set.
func stamped(ts string, endsTurn bool) shuttleengine.TranscriptEntry {
	return shuttleengine.TranscriptEntry{
		At: stampOf(ts), Role: shuttleengine.EntryAssistant, MessageKey: ts, EndsTurn: endsTurn,
		Usage: &shuttleengine.MessageUsage{Input: 1, Output: 1},
	}
}

// userAt returns a user entry at ts holding text, which starts a turn.
func userAt(ts, text string) shuttleengine.TranscriptEntry {
	return shuttleengine.TranscriptEntry{At: stampOf(ts), Role: shuttleengine.EntryUser, StartsTurn: true, UserTexts: []string{text}}
}
