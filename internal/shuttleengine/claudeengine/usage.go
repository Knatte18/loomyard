// usage.go reads a Claude session's token readings from its transcript.
// It provides the context reading, the compaction boundary, and the session's usage totals.
// The transcript format is a Claude Code internal.
package claudeengine

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lazyregexp"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ContextTokens returns the context reading of the transcript that turnEnd's transcript_path names.
// The reading follows the session through a /clear.
// It returns an unknown reading for a transcript with no usable entry.
func (c *Claude) ContextTokens(turnEnd shuttleengine.Event) shuttleengine.ContextReading {
	transcript, info, ok := openTranscript(c.transcriptNamedBy(turnEnd.Raw))
	if !ok {
		return shuttleengine.ContextReading{}
	}
	defer transcript.Close()
	return readContext(transcript, info.Size(), initialReadChunk)
}

// readContext returns the reading of the latest qualifying entry in the size bytes of the JSONL transcript r.
// A main-chain assistant entry qualifies when its input, cache-creation and cache-read tokens sum above zero.
// A main-chain compact_boundary system entry qualifies when it has a positive postTokens and an RFC 3339 timestamp.
// A zero-sum entry, such as a synthetic one for an API error or an interrupt, says nothing about the context.
// Sidechain entries and malformed lines are skipped.
func readContext(r io.ReaderAt, size int64, chunk int) shuttleengine.ContextReading {
	var reading shuttleengine.ContextReading
	readBackward(r, size, chunk, func(data []byte) bool {
		var found bool
		reading, found = latestReading(data, false)
		return found
	})
	return reading
}

// CompactedSince returns the newest main-chain compaction boundary after since in the transcript turnEnd names.
// The boundary counts the main-chain turn ends that follow it.
// It reports a match when the newest of them has final text equal to the Stop payload's last_assistant_message.
// Surrounding whitespace is ignored on both sides.
// Without a message or a turn end after the boundary, there is no match.
func (c *Claude) CompactedSince(turnEnd shuttleengine.Event, since time.Time) (shuttleengine.CompactionBoundary, bool) {
	var payload struct {
		LastAssistantMessage string `json:"last_assistant_message"`
	}
	if json.Unmarshal(turnEnd.Raw, &payload) != nil {
		return shuttleengine.CompactionBoundary{}, false
	}
	transcript, info, ok := openTranscript(c.transcriptNamedBy(turnEnd.Raw))
	if !ok {
		return shuttleengine.CompactionBoundary{}, false
	}
	defer transcript.Close()
	// Claude writes a turn's assistant entry before its Stop hook fires.
	// So the turn end being read is already in the transcript.
	return compactedSince(transcript, info.Size(), initialReadChunk, since, payload.LastAssistantMessage)
}

// compactedSince returns the newest main-chain compaction boundary after since in the size bytes of the transcript r.
// It looks no further back than the newest entry whose timestamp is not after since.
// readMessage is the Stop payload's last_assistant_message.
func compactedSince(r io.ReaderAt, size int64, chunk int, since time.Time, readMessage string) (shuttleengine.CompactionBoundary, bool) {
	var boundary shuttleengine.CompactionBoundary
	var found bool
	readBackward(r, size, chunk, func(data []byte) bool {
		var reachedSince bool
		boundary, found, reachedSince = boundarySince(data, since, readMessage)
		return found || reachedSince
	})
	return boundary, found
}

// transcriptEntry is the part of a transcript line that bears on compaction boundaries and turn ends.
type transcriptEntry struct {
	Type            string `json:"type"`
	Subtype         string `json:"subtype"`
	IsSidechain     bool   `json:"isSidechain"`
	Timestamp       string `json:"timestamp"`
	CompactMetadata struct {
		PostTokens int `json:"postTokens"`
	} `json:"compactMetadata"`
	Message struct {
		StopReason string          `json:"stop_reason"`
		Content    json.RawMessage `json:"content"`
	} `json:"message"`
}

// isTurnEnd reports whether e is a main-chain assistant entry that ends a turn.
// Its stop reason is set and is not tool_use.
func (e transcriptEntry) isTurnEnd() bool {
	return !e.IsSidechain && e.Type == "assistant" && e.Message.StopReason != "" && e.Message.StopReason != "tool_use"
}

// finalText returns the text of the last text block of the entry's message content, or "" when it has none.
// A bare string content counts as one text block.
func (e transcriptEntry) finalText() string {
	var bare string
	if json.Unmarshal(e.Message.Content, &bare) == nil {
		return bare
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(e.Message.Content, &blocks) != nil {
		return ""
	}
	for i := len(blocks) - 1; i >= 0; i-- {
		if blocks[i].Type == "text" {
			return blocks[i].Text
		}
	}
	return ""
}

// boundarySince returns the newest main-chain compaction boundary after since in the JSONL lines of data.
// The boundary counts the main-chain turn ends that follow it.
// reachedSince reports whether an entry timestamped at or before since rules out a boundary here and in any earlier data.
func boundarySince(data []byte, since time.Time, readMessage string) (boundary shuttleengine.CompactionBoundary, found, reachedSince bool) {
	turnEnds := 0
	newestText := ""
	for e := range linesBackward[transcriptEntry](data) {
		at, timeErr := time.Parse(time.RFC3339, e.Timestamp)
		if timeErr == nil && !at.After(since) {
			return shuttleengine.CompactionBoundary{}, false, true
		}
		switch {
		case timeErr == nil && !e.IsSidechain && e.Type == "system" && e.Subtype == "compact_boundary" && e.CompactMetadata.PostTokens > 0:
			wanted := strings.TrimSpace(readMessage)
			return shuttleengine.CompactionBoundary{
				At:               at,
				TurnEndsAfter:    turnEnds,
				ReadTurnEndAfter: turnEnds > 0 && wanted != "" && strings.TrimSpace(newestText) == wanted,
			}, true, false
		case e.isTurnEnd():
			if turnEnds == 0 {
				newestText = e.finalText()
			}
			turnEnds++
		}
	}
	return shuttleengine.CompactionBoundary{}, false, false
}

// latestReading returns the reading of the latest qualifying entry in data.
// When sidechain is true it reads the sidechain entries of a subagent's transcript; otherwise the main-chain entries.
func latestReading(data []byte, sidechain bool) (shuttleengine.ContextReading, bool) {
	type usage struct {
		Input         int `json:"input_tokens"`
		CacheCreation int `json:"cache_creation_input_tokens"`
		CacheRead     int `json:"cache_read_input_tokens"`
	}
	type entry struct {
		Type            string `json:"type"`
		Subtype         string `json:"subtype"`
		IsSidechain     bool   `json:"isSidechain"`
		Timestamp       string `json:"timestamp"`
		CompactMetadata struct {
			PostTokens int `json:"postTokens"`
		} `json:"compactMetadata"`
		Message struct {
			Usage *usage `json:"usage"`
		} `json:"message"`
	}

	for e := range linesBackward[entry](data) {
		if e.IsSidechain != sidechain {
			continue
		}
		switch {
		case e.Type == "assistant" && e.Message.Usage != nil:
			sum := e.Message.Usage.Input + e.Message.Usage.CacheCreation + e.Message.Usage.CacheRead
			if sum == 0 {
				continue
			}
			return shuttleengine.ContextReading{Tokens: sum, Known: true}, true
		case e.Type == "system" && e.Subtype == "compact_boundary" && e.CompactMetadata.PostTokens > 0:
			at, err := time.Parse(time.RFC3339, e.Timestamp)
			if err != nil {
				continue
			}
			return shuttleengine.ContextReading{Tokens: e.CompactMetadata.PostTokens, Known: true, Compacted: true, BoundaryAt: at}, true
		}
	}
	return shuttleengine.ContextReading{}, false
}

var _ shuttleengine.UsageReader = (*Claude)(nil)

// SessionUsage reads the tokens of the sessions that sessionIDs names, oldest first.
// Their transcripts lie in the project directory of workdir.
// A parent transcript is <project dir>/<session id>.jsonl,
// and its forks are the .jsonl files under <project dir>/<session id>/subagents/.
// A message that several sessions hold counts once, and a fork that several hold is read from the newest one.
// The totals include the forks, which are also reported separately as their count and their own sums.
// A missing subagents directory is zero forks.
// A session with no transcript adds nothing, and the reading is unknown when none has one.
// The version is the one the newest session with a transcript last ran on.
// It is empty when that session's own transcript cannot be read.
// When the transcripts of any session cannot be read, the reading is unknown and holds the version alone.
func (c *Claude) SessionUsage(sessionIDs []string, workdir string) shuttleengine.SessionUsage {
	var reads []shuttleengine.SessionRead
	var newest versionStretch
	failed := false
	for _, sessionID := range sessionIDs {
		read, found, err := c.readForUsage(sessionID, workdir)
		if err != nil {
			failed = true
			newest = read.version
			continue
		}
		if found {
			reads = append(reads, read.session)
			newest = read.version
		}
	}
	if failed {
		return shuttleengine.SessionUsage{Version: newest.version, VersionSince: newest.since}
	}
	if len(reads) == 0 {
		return shuttleengine.SessionUsage{}
	}

	run := shuttleengine.JoinSessionReads(reads)
	reading := shuttleengine.SessionUsage{Known: true, SplitKnown: true, Version: newest.version, VersionSince: newest.since}
	addUsage(&reading, run.Main.Entries)
	parentFresh, parentCacheRead := reading.Fresh, reading.CacheRead
	for _, fork := range run.Forks {
		addUsage(&reading, fork.Entries)
	}
	reading.Forks = len(run.Forks)
	reading.ForkFresh = reading.Fresh - parentFresh
	reading.ForkCacheRead = reading.CacheRead - parentCacheRead
	return reading
}

// usageRead is a session's transcripts read for its usage, with the version its own transcript last names.
type usageRead struct {
	session shuttleengine.SessionRead
	version versionStretch
}

// readForUsage reads the entries of session sessionID and of its forks from the project directory of workdir.
// The session's own sidechain lines are left out.
// It reports false for a session with no transcript.
// With an error the read holds at most the version, which it has when the session's own transcript was read.
func (c *Claude) readForUsage(sessionID, workdir string) (usageRead, bool, error) {
	projectDir, err := c.sessionProjectDir(sessionID, workdir)
	if err != nil {
		return usageRead{}, false, err
	}
	parentPath := transcriptPathIn(projectDir, sessionID)
	parent, err := parseTranscript(parentPath, sessionID, false, nil)
	if errors.Is(err, fs.ErrNotExist) {
		return usageRead{}, false, nil
	}
	if err != nil {
		return usageRead{}, false, err
	}
	files, err := subagentTranscripts(subagentsDirOf(parentPath))
	if err != nil {
		return usageRead{version: parent.version}, false, err
	}
	read := shuttleengine.SessionRead{Main: shuttleengine.TranscriptRead{ID: sessionID, Entries: parent.entries}}
	for _, file := range files {
		fork, err := parseTranscript(file.path, sessionID+"/"+file.Name(), true, parent.countedIDs)
		if err != nil {
			return usageRead{version: parent.version}, false, err
		}
		read.Forks = append(read.Forks, shuttleengine.TranscriptRead{ID: file.Name(), Entries: fork.entries})
	}
	return usageRead{session: read, version: parent.version}, true, nil
}

// addUsage adds the usage that entries carry to the totals of reading, and leaves its fork figures as they are.
func addUsage(reading *shuttleengine.SessionUsage, entries []shuttleengine.TranscriptEntry) {
	for _, entry := range entries {
		if entry.Usage == nil {
			continue
		}
		reading.Input += int64(entry.Usage.Input)
		reading.CacheWrite += int64(entry.Usage.CacheWrite)
		reading.CacheRead += int64(entry.Usage.CacheRead)
		reading.Output += int64(entry.Usage.Output)
		reading.Fresh += int64(entry.Usage.Input + entry.Usage.CacheWrite + entry.Usage.Output)
	}
}

// launchLine matches the launch line typed into a session, capturing the prompt file's path.
var launchLine = lazyregexp.New(`(?m)^Read (.+) in full first; it is your complete, authoritative instructions\.\s*$`)

// claudeUsage is the usage record of a Claude transcript message.
type claudeUsage struct {
	Input         int `json:"input_tokens"`
	CacheCreation int `json:"cache_creation_input_tokens"`
	CacheRead     int `json:"cache_read_input_tokens"`
	Output        int `json:"output_tokens"`
	// CacheCreationSplit holds the part of the cache write that has a one-hour lifetime.
	CacheCreationSplit struct {
		OneHour int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

// claudeMessage is the message a user or assistant transcript line carries.
type claudeMessage struct {
	ID         string          `json:"id"`
	Model      string          `json:"model"`
	StopReason string          `json:"stop_reason"`
	Content    json.RawMessage `json:"content"`
	Usage      *claudeUsage    `json:"usage"`
}

// claudeRecord is the part of a transcript line that is decoded from its JSON.
type claudeRecord struct {
	Type      string `json:"type"`
	UUID      string `json:"uuid"`
	Timestamp string `json:"timestamp"`
	// Version is the Claude Code version that wrote the line, empty on the line types that name none.
	Version string `json:"version"`
	// IsSidechain marks a line written by a sub-agent rather than the main chain.
	IsSidechain bool `json:"isSidechain"`
	// IsCompactSummary marks the user line that holds a compaction's summary.
	IsCompactSummary bool           `json:"isCompactSummary"`
	CustomTitle      string         `json:"customTitle"`
	Effort           string         `json:"effort"`
	Message          *claudeMessage `json:"message"`
	// TotalCostUSD is the cost of every request of the session so far, set on a cost-state line alone.
	TotalCostUSD *float64 `json:"totalCostUSD"`
	// HasUnknownModelCost marks a cost-state line whose total leaves out a model with no known price.
	HasUnknownModelCost bool `json:"hasUnknownModelCost"`
}

// costStateType is the type of the line that holds a session's whole cost, its forks' requests included.
// Claude Code writes it as the session's process exits, and a resumed session's next line carries the total on.
const costStateType = "cost-state"

// storedCost returns the whole cost that a cost-state record holds, and nil when the cost of some model is unknown.
func (r claudeRecord) storedCost() *float64 {
	if r.HasUnknownModelCost {
		return nil
	}
	return r.TotalCostUSD
}

// endsTurn reports whether the record ends its session's turn:
// an assistant line whose stop reason is set and is not tool_use;
// or a user line that interrupts the turn or holds a local command's output.
func (r claudeRecord) endsTurn() bool {
	if r.Message == nil {
		return false
	}
	switch r.Type {
	case "assistant":
		return r.Message.StopReason != "" && r.Message.StopReason != "tool_use"
	case "user":
		for _, text := range recordUserTexts(r.Message.Content) {
			if strings.HasPrefix(text, "[Request interrupted by user") || strings.HasPrefix(text, "<local-command-stdout>") {
				return true
			}
		}
	}
	return false
}

// commandCaveatPrefix opens the user line Claude Code writes right before the line of a slash command.
const commandCaveatPrefix = "<local-command-caveat>"

// startsContextCycle reports whether a user line of texts clears or compacts the context or reloads plugins.
func startsContextCycle(texts []string) bool {
	for _, text := range texts {
		if !strings.HasPrefix(text, "<command-") {
			continue
		}
		for _, command := range []string{commandClear, commandCompact, commandReloadPlugins} {
			if strings.Contains(text, "<command-name>"+command+"</command-name>") {
				return true
			}
		}
	}
	return false
}

// startsTurn reports whether the record starts a turn:
// a user line that holds text and no tool result.
// A turn-ending line, a compaction summary and the caveat before a slash command start none.
func (r claudeRecord) startsTurn() bool {
	if r.Type != "user" || r.Message == nil || r.IsCompactSummary || r.endsTurn() {
		return false
	}
	var text string
	if json.Unmarshal(r.Message.Content, &text) == nil {
		return !strings.HasPrefix(text, commandCaveatPrefix)
	}
	var items []struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(r.Message.Content, &items) != nil {
		return false
	}
	hasText := false
	for _, item := range items {
		switch item.Type {
		case "tool_result":
			return false
		case "text":
			hasText = true
		}
	}
	return hasText
}

// recordUserTexts returns the texts of a user message's content, which is a string or a list of items;
// only the text items of a list count.
func recordUserTexts(content json.RawMessage) []string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return []string{text}
	}
	var items []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &items) != nil {
		return nil
	}
	var texts []string
	for _, item := range items {
		if item.Type == "text" {
			texts = append(texts, item.Text)
		}
	}
	return texts
}

// recordToolCalls returns every tool call in an assistant message's content, classed by what it does.
func recordToolCalls(content json.RawMessage) []shuttleengine.ToolCall {
	var items []struct {
		Type  string `json:"type"`
		ID    string `json:"id"`
		Name  string `json:"name"`
		Input struct {
			Command  string `json:"command"`
			FilePath string `json:"file_path"`
			Skill    string `json:"skill"`
		} `json:"input"`
	}
	if json.Unmarshal(content, &items) != nil {
		return nil
	}
	var calls []shuttleengine.ToolCall
	for _, item := range items {
		if item.Type != "tool_use" {
			continue
		}
		call := shuttleengine.ToolCall{ID: item.ID, Kind: shuttleengine.ToolOther}
		switch item.Name {
		case "Bash":
			call.Kind, call.Command = shuttleengine.ToolShell, item.Input.Command
		case "Read":
			call.Kind, call.Path = shuttleengine.ToolFileRead, item.Input.FilePath
		case "Edit", "Write":
			call.Kind = shuttleengine.ToolFileEdit
		case "Skill":
			call.Kind, call.Skill = shuttleengine.ToolSkill, item.Input.Skill
		}
		calls = append(calls, call)
	}
	return calls
}

// recordToolResults returns every tool result in a user message's content, which is a string or a list of items;
// a tool result's own content is likewise a string or a list of text items, joined by newlines.
func recordToolResults(content json.RawMessage) []shuttleengine.ToolResult {
	var items []struct {
		Type      string          `json:"type"`
		ToolUseID string          `json:"tool_use_id"`
		Content   json.RawMessage `json:"content"`
	}
	if json.Unmarshal(content, &items) != nil {
		return nil
	}
	var results []shuttleengine.ToolResult
	for _, item := range items {
		if item.Type != "tool_result" {
			continue
		}
		var text string
		if json.Unmarshal(item.Content, &text) == nil {
			results = append(results, shuttleengine.ToolResult{CallID: item.ToolUseID, Text: text})
			continue
		}
		var parts []struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(item.Content, &parts) != nil {
			continue
		}
		joined := make([]string, 0, len(parts))
		for _, part := range parts {
			joined = append(joined, part.Text)
		}
		results = append(results, shuttleengine.ToolResult{CallID: item.ToolUseID, Text: strings.Join(joined, "\n")})
	}
	return results
}

// versionStretch is the last unbroken stretch of transcript lines that one Claude Code version wrote.
// since is the UTC time of its first line, zero when that line carries none.
// The zero value is a transcript that names no version.
type versionStretch struct {
	version string
	since   time.Time
}

// extend takes in the next line, written at at by version.
// A line that names no version changes nothing.
func (s *versionStretch) extend(version string, at time.Time) {
	if version == "" || version == s.version {
		return
	}
	*s = versionStretch{version: version, since: at.UTC()}
}

// parsedTranscript is the result of reading one Claude transcript.
type parsedTranscript struct {
	entries []shuttleengine.TranscriptEntry
	// version is the version the transcript last names, whatever the type of the lines that name it.
	version versionStretch
	// name is the latest non-empty customTitle of a custom-title line.
	name string
	// started is the time of the first line whose timestamp parses, whatever the line's type.
	started time.Time
	// storedCostUSD is the cost the last cost-state line holds, nil when there is no such line or it lacks a model's cost.
	storedCostUSD *float64
	// repeats counts the assistant lines folded into their message's last line, plus every line of a skipped message.
	repeats int
	// countedIDs holds the ids of the messages that carry usage; a fork transcript's copy of one is not counted again.
	countedIDs map[string]struct{}
}

// parseTranscript reads the transcript at path into entries for every user and assistant line.
// Sidechain lines get an entry only when includeSidechain is set, as a fork transcript needs.
// transcriptKey names the transcript in the keys of lines with neither a message id nor a uuid;
// it keeps those keys unique across transcripts.
// An assistant line whose message id is in skipIDs carries no usage:
// a fork transcript replays the parent's spawning message as its first entry.
// A message streamed over several lines carries usage on its last line only;
// the earlier lines hold a partial output count.
// Malformed lines, a half-written last line included, are skipped.
func parseTranscript(path, transcriptKey string, includeSidechain bool, skipIDs map[string]struct{}) (parsedTranscript, error) {
	f, err := os.Open(path)
	if err != nil {
		return parsedTranscript{}, err
	}
	defer f.Close()

	parsed := parsedTranscript{countedIDs: map[string]struct{}{}}
	lastUsageEntry := map[string]int{}

	reader := bufio.NewReader(f)
	for lineNumber := 1; ; lineNumber++ {
		line, readErr := reader.ReadBytes('\n')
		if readErr != nil && readErr != io.EOF {
			return parsedTranscript{}, readErr
		}
		var record claudeRecord
		if json.Unmarshal(bytes.TrimSpace(line), &record) == nil {
			at, timeErr := time.Parse(time.RFC3339Nano, record.Timestamp)
			if parsed.started.IsZero() && timeErr == nil {
				parsed.started = at
			}
			parsed.version.extend(record.Version, at)
			if record.Type == "custom-title" && record.CustomTitle != "" {
				parsed.name = record.CustomTitle
			}
			if record.Type == costStateType {
				parsed.storedCostUSD = record.storedCost()
			}
			if (record.Type == "user" || record.Type == "assistant") && (includeSidechain || !record.IsSidechain) {
				entry := newTranscriptEntry(record, transcriptKey, lineNumber)
				if timeErr == nil {
					entry.At = at
				}
				parsed.addEntry(entry, record, skipIDs, lastUsageEntry)
			}
		}
		if readErr == io.EOF {
			break
		}
	}
	return parsed, nil
}

// newTranscriptEntry builds the entry of a user or assistant record, with no time and no usage.
func newTranscriptEntry(record claudeRecord, transcriptKey string, lineNumber int) shuttleengine.TranscriptEntry {
	var message claudeMessage
	if record.Message != nil {
		message = *record.Message
	}
	entry := shuttleengine.TranscriptEntry{
		Role:       shuttleengine.EntryRole(record.Type),
		StartsTurn: record.startsTurn(),
		EndsTurn:   record.endsTurn(),
		Model:      message.Model,
		Effort:     record.Effort,
	}
	switch {
	case message.ID != "":
		entry.MessageKey = message.ID
	case record.UUID != "":
		entry.MessageKey = record.UUID
	default:
		entry.MessageKey = fmt.Sprintf("line:%s:%d", transcriptKey, lineNumber)
	}
	if record.Type == "assistant" {
		entry.ToolCalls = recordToolCalls(message.Content)
		return entry
	}
	entry.UserTexts = recordUserTexts(message.Content)
	entry.ToolResults = recordToolResults(message.Content)
	entry.ContextCycle = startsContextCycle(entry.UserTexts)
	entry.SkillLoad = slices.ContainsFunc(entry.UserTexts, func(text string) bool { return strings.HasPrefix(text, skillLoadLead) })
	entry.FromEngine = len(entry.UserTexts) > 0 && strings.HasPrefix(strings.TrimSpace(entry.UserTexts[0]), taskNotificationPrefix)
	for _, text := range entry.UserTexts {
		if match := launchLine().FindStringSubmatch(text); match != nil {
			entry.PromptPath = match[1]
			break
		}
	}
	return entry
}

// addEntry appends entry and settles its usage: a skipped message's line adds a repeat and carries none,
// and a line of a message already seen takes the usage over from the earlier line, which adds a repeat and loses it.
// lastUsageEntry maps a message key to the index of the entry carrying that message's usage.
func (p *parsedTranscript) addEntry(entry shuttleengine.TranscriptEntry, record claudeRecord, skipIDs map[string]struct{}, lastUsageEntry map[string]int) {
	if record.Type == "assistant" && record.Message != nil {
		message := record.Message
		if _, skipped := skipIDs[message.ID]; skipped {
			p.repeats++
		} else if message.Usage != nil {
			if previous, seen := lastUsageEntry[entry.MessageKey]; seen {
				p.entries[previous].Usage = nil
				p.repeats++
			}
			lastUsageEntry[entry.MessageKey] = len(p.entries)
			entry.Usage = &shuttleengine.MessageUsage{
				Input:             message.Usage.Input,
				CacheWrite:        message.Usage.CacheCreation,
				CacheWriteOneHour: message.Usage.CacheCreationSplit.OneHour,
				CacheRead:         message.Usage.CacheRead,
				Output:            message.Usage.Output,
			}
			if message.ID != "" {
				p.countedIDs[message.ID] = struct{}{}
			}
		}
	}
	p.entries = append(p.entries, entry)
}
