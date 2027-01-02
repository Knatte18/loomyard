// transcriptread.go declares the provider-neutral reading of finished session records:
// transcript entries, per-message usage, pricing and the RecordReads set an engine hands out.
// It also joins the reads of the sessions one run had.

package shuttleengine

import (
	"slices"
	"time"
)

// MessageUsage is the token use of one provider message.
// An engine whose provider reports no cache writes or no lifetime split leaves those fields zero.
type MessageUsage struct {
	// Input is the uncached input tokens.
	Input int
	// CacheWrite is the tokens written to the prompt cache, every lifetime included.
	CacheWrite int
	// CacheWriteOneHour is the part of the cache writes that has a one-hour lifetime.
	CacheWriteOneHour int
	// CacheRead is the tokens read from the prompt cache.
	CacheRead int
	// Output is the generated tokens.
	Output int
}

// EntryRole says whether a transcript entry is a user or an assistant record.
type EntryRole string

const (
	// EntryUser marks a record the user side wrote, tool results included.
	EntryUser EntryRole = "user"
	// EntryAssistant marks a record the model wrote.
	EntryAssistant EntryRole = "assistant"
)

// ToolKind classifies a tool call by what it does, whatever the provider names the tool.
type ToolKind string

const (
	// ToolShell is a call that runs a shell command.
	ToolShell ToolKind = "shell"
	// ToolFileRead is a call that reads a file.
	ToolFileRead ToolKind = "file-read"
	// ToolFileEdit is a call that writes or edits a file.
	ToolFileEdit ToolKind = "file-edit"
	// ToolSkill is a call that loads a skill.
	ToolSkill ToolKind = "skill"
	// ToolOther is any other call.
	ToolOther ToolKind = "other"
)

// ToolCall is one tool call an assistant entry made.
type ToolCall struct {
	// ID identifies the call, so a ToolResult can answer it.
	ID string
	// Kind classifies the call.
	Kind ToolKind
	// Command is a shell call's command, empty for any other kind.
	Command string
	// Path is a file read's path, empty for any other kind.
	Path string
	// Skill is the skill a skill call loads, empty for any other kind.
	Skill string
}

// ToolResult is the answer to one tool call.
type ToolResult struct {
	// CallID is the ID of the ToolCall this result answers.
	CallID string
	// Text is the result's text.
	Text string
}

// TranscriptEntry is one user or assistant record of a transcript, in recorded order.
type TranscriptEntry struct {
	// At is the record's time, zero when the record carries no parseable time.
	At time.Time
	// Role says which side wrote the record.
	Role EntryRole
	// StartsTurn is true when the record opens a turn.
	StartsTurn bool
	// FromEngine is true for a user record the engine wrote by itself, such as the notice that a background task ended.
	FromEngine bool
	// ContextCycle is true for a user record that clears or compacts the context, or reloads the plugins.
	ContextCycle bool
	// SkillLoad is true for a user record that asks the session to load skills.
	SkillLoad bool
	// EndsTurn is true when the record closes a turn.
	EndsTurn bool
	// MessageKey is the provider's message id, or a key the engine makes unique per message.
	MessageKey string
	// Model is the model that produced the message, empty on a user record.
	Model string
	// Effort is the reasoning effort the message ran at, empty when the record names none.
	Effort string
	// Usage is set only on a message's final record,
	// and never on a record the engine skipped as a fork's replay of its parent.
	Usage *MessageUsage
	// UserTexts is the text blocks a user record carries.
	UserTexts []string
	// ToolCalls is the tool calls an assistant record made.
	ToolCalls []ToolCall
	// ToolResults is the tool results a user record carries.
	ToolResults []ToolResult
	// PromptPath is set when the entry is the engine's own launch line, and holds the prompt file it points at.
	PromptPath string
}

// TranscriptRead is one transcript read through its engine.
type TranscriptRead struct {
	// ID is the transcript's stable name.
	ID string
	// Name is the latest strand name lym set on the session, empty when none.
	Name string
	// FreshSubagent is true for the transcript of a subagent started with a fresh context.
	// It is false for a fork's, which inherits its session's context, and for a session's own.
	FreshSubagent bool
	// Started is the time of the record's first timestamped line of any kind, zero when none.
	Started time.Time
	// StoredCostUSD is the provider's own figure for the whole cost of the session, its forks included.
	// It also covers requests that are no message of any transcript, such as the one that writes a compaction's summary.
	// It is nil when the transcript holds no such figure, as a fork's never does.
	StoredCostUSD *float64
	// Repeats counts the records collapsed away:
	// streamed records folded into their message's final record, plus, in a fork, every record of a replayed parent message.
	Repeats int
	// Entries is the user and assistant records in recorded order.
	Entries []TranscriptEntry
}

// TranscriptRef names one transcript an engine located.
type TranscriptRef struct {
	// ID is the transcript's stable name; for Claude its file name.
	ID string
	// Ref is an opaque handle only the locating engine reads.
	Ref string
}

// LocatedSession is one session an engine recorded under a worktree, with its fork transcripts.
type LocatedSession struct {
	TranscriptRef
	// Modified is the last-modified time of the session's own record, not of its forks.
	Modified time.Time
	// Forks is the session's fork transcripts.
	Forks []TranscriptRef
}

// SessionRead is a located session read through its engine.
type SessionRead struct {
	// Main is the session's own transcript.
	Main TranscriptRead
	// Forks holds the fork transcripts in the order the session located them.
	Forks []TranscriptRead
}

// JoinSessionReads returns the reads of the sessions one run had, oldest first, as the read of one session.
// It carries the newest session's ID, and its name when it has one.
// An entry whose message an older session holds is left out and counts as a repeat.
// A fork that several sessions hold is the newest one's.
// A fork's entry carries no usage when any of the sessions counts its message.
// The stored cost is the sum of the sessions' own, and nil when any of them has none.
// The reads themselves are left unchanged, and no reads give the zero read.
func JoinSessionReads(reads []SessionRead) SessionRead {
	if len(reads) == 0 {
		return SessionRead{}
	}
	joined := reads[0]
	if len(reads) == 1 {
		return joined
	}
	for _, newer := range reads[1:] {
		joined = SessionRead{Main: joinMain(joined.Main, newer.Main), Forks: joinForks(joined.Forks, newer.Forks)}
	}
	counted := map[string]bool{}
	for _, entry := range joined.Main.Entries {
		if entry.Usage != nil && entry.MessageKey != "" {
			counted[entry.MessageKey] = true
		}
	}
	for i := range joined.Forks {
		joined.Forks[i].Entries = WithoutUsageOf(joined.Forks[i].Entries, counted)
	}
	return joined
}

// joinMain returns the transcript of an older session followed by what only the newer one holds.
func joinMain(older, newer TranscriptRead) TranscriptRead {
	joined := newer
	if joined.Name == "" {
		joined.Name = older.Name
	}
	if !older.Started.IsZero() {
		joined.Started = older.Started
	}
	joined.StoredCostUSD = nil
	if older.StoredCostUSD != nil && newer.StoredCostUSD != nil {
		sum := *older.StoredCostUSD + *newer.StoredCostUSD
		joined.StoredCostUSD = &sum
	}
	joined.Repeats += older.Repeats
	joined.Entries = slices.Clone(older.Entries)
	held := map[string]bool{}
	for _, entry := range older.Entries {
		held[entry.MessageKey] = true
	}
	for _, entry := range newer.Entries {
		if entry.MessageKey != "" && held[entry.MessageKey] {
			joined.Repeats++
			continue
		}
		joined.Entries = append(joined.Entries, entry)
	}
	return joined
}

// joinForks returns the forks of an older session and of a newer one, the newer copy of a fork both hold.
func joinForks(older, newer []TranscriptRead) []TranscriptRead {
	joined := slices.Clone(older)
	for _, fork := range newer {
		at := slices.IndexFunc(joined, func(held TranscriptRead) bool { return held.ID == fork.ID })
		if at < 0 {
			joined = append(joined, fork)
			continue
		}
		joined[at] = fork
	}
	return joined
}

// WithoutUsageOf returns a copy of entries in which no message that counted names carries usage.
func WithoutUsageOf(entries []TranscriptEntry, counted map[string]bool) []TranscriptEntry {
	stripped := slices.Clone(entries)
	for i := range stripped {
		if counted[stripped[i].MessageKey] {
			stripped[i].Usage = nil
		}
	}
	return stripped
}

// TranscriptReader is an optional capability that locates and reads the provider's recorded transcripts.
// It works with no run and no shuttle config.
// An engine that does not implement it has no readable transcripts.
type TranscriptReader interface {
	// LocateSessions returns the sessions the engine recorded under the worktree path.
	// An absent provider root or no session is an empty list and no error.
	LocateSessions(worktree string) ([]LocatedSession, error)
	// ReadSession reads a session this engine located, its forks included.
	ReadSession(s LocatedSession) (SessionRead, error)
}

// MessagePricer is an optional capability: the provider's price for one message.
type MessagePricer interface {
	// PriceMessage returns the cost in USD of a message of the given model and usage.
	// priced is false when the model has no known price.
	PriceMessage(model string, usage MessageUsage) (usd float64, priced bool)
}

// ScratchLocator is an optional capability that finds the temporary directories the provider made for its sessions.
type ScratchLocator interface {
	// EndedScratchDirs returns the existing temporary directories of the ended sessions that ran in worktree.
	// Each is one the provider's own records tie to such a session and to no live one.
	EndedScratchDirs(worktree string) ([]string, error)
}

// RecordReads is one engine's offline read capabilities, each nil when the engine lacks it.
type RecordReads struct {
	// Transcripts locates and reads the engine's session transcripts.
	Transcripts TranscriptReader
	// Pricer prices a message of the engine's provider.
	Pricer MessagePricer
	// Instructions lists the file names the provider loads as project instructions.
	Instructions InstructionFileLister
	// Scratch finds the temporary directories of the engine's ended sessions.
	Scratch ScratchLocator
}
