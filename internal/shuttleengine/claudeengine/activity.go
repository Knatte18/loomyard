// activity.go reads a Claude session's last activity, forks included, and its turn end's API error and usage limit.
// The marker Claude Code writes on a synthetic API-error assistant entry stays in this file, per the Shuttle Provider-Seam Invariant.
// A failed read only gives the zero reading, since the transcript format is a Claude Code internal.

package claudeengine

import (
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

var (
	_ shuttleengine.ActivityReader   = (*Claude)(nil)
	_ shuttleengine.UsageLimitReader = (*Claude)(nil)
)

// usageLimitError is the classification in the error field of the synthetic API-error entry
// for a request the account's usage limit refused.
const usageLimitError = "rate_limit"

// apiErrorEntry is a transcript entry with the marker set on the synthetic assistant entry written for an API error,
// and that entry's error classification.
type apiErrorEntry struct {
	transcriptEntry
	IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
	Error             string `json:"error"`
}

// isUsageLimit reports whether e is a synthetic API-error entry the usage limit caused.
func (e apiErrorEntry) isUsageLimit() bool {
	return e.Type == "assistant" && e.IsAPIErrorMessage && e.Error == usageLimitError
}

// TurnEndActivity returns what the transcript turnEnd's transcript_path names says about the session.
// Its TranscriptModTime is the session's last activity, its forks included:
// the later of the transcript's modification time and the activity of the session's fork transcripts.
// The newest main-chain assistant entry that ends a turn or carries the API-error marker
// decides whether the session stands on an API error, with that entry's final text.
func (c *Claude) TurnEndActivity(turnEnd shuttleengine.Event) shuttleengine.TurnEndActivity {
	transcriptPath := c.transcriptNamedBy(turnEnd.Raw)
	var activity shuttleengine.TurnEndActivity
	modified, ok := scanTranscript(transcriptPath, func(data []byte) bool {
		var found bool
		activity.APIError, activity.APIErrorText, activity.UsageLimit, found = newestTurnEndError(data)
		return found
	})
	if !ok {
		return shuttleengine.TurnEndActivity{}
	}
	activity.TranscriptModTime = modified
	if forks := forkActivity(transcriptPath, c.now()); forks.After(modified) {
		activity.TranscriptModTime = forks
	}
	return activity
}

// forkActivity returns the newest activity across the fork transcripts
// under the subagents directory beside transcriptPath, or the zero time when there is none.
// A fork last written no more than the maximum Bash timeout before now that holds a pending tool call reads now,
// since a held foreground call writes nothing;
// any other fork reads its last write time.
func forkActivity(transcriptPath string, now time.Time) time.Time {
	var newest time.Time
	for _, fork := range regularSubagentTranscripts(subagentsDirOf(transcriptPath)) {
		info, err := fork.Info()
		if err != nil {
			continue
		}
		reading := info.ModTime()
		if !now.After(reading.Add(bashMaxTimeout)) && holdsPendingToolCall(fork.path) {
			reading = now
		}
		if reading.After(newest) {
			newest = reading
		}
	}
	return newest
}

// answeredSince reports whether the model answered the session of the transcript at transcriptPath after since.
// An answer to one of the session's subagents counts.
// A transcript that is not there or does not read holds no answer, and neither does an empty path.
func answeredSince(transcriptPath string, since time.Time) bool {
	if transcriptPath == "" {
		return false
	}
	paths := []string{transcriptPath}
	for _, subagent := range regularSubagentTranscripts(subagentsDirOf(transcriptPath)) {
		paths = append(paths, subagent.path)
	}
	return slices.ContainsFunc(paths, func(path string) bool {
		return modTime(path).After(since) && newestAnswerAt(path).After(since)
	})
}

// newestAnswerAt returns the time of the model's newest answer in the transcript at path, the zero time when it has none.
// An assistant entry that used no input tokens is no answer:
// Claude Code writes such an entry itself, for example for an API error.
func newestAnswerAt(path string) time.Time {
	var newest time.Time
	scanTranscript(path, func(data []byte) bool {
		for record := range linesBackward[claudeRecord](data) {
			if record.Type != "assistant" || record.Message == nil || record.Message.Usage == nil {
				continue
			}
			usage := record.Message.Usage
			if usage.Input+usage.CacheCreation+usage.CacheRead == 0 {
				continue
			}
			if at, err := time.Parse(time.RFC3339, record.Timestamp); err == nil {
				newest = at
				return true
			}
		}
		return false
	})
	return newest
}

// holdsPendingToolCall reports whether the newest assistant message of the transcript at path that holds tool_use blocks
// has a tool_use no later tool_result names.
// A transcript with no tool use reports false.
func holdsPendingToolCall(path string) bool {
	var pending bool
	scanTranscript(path, func(data []byte) bool {
		var settled bool
		pending, settled = newestToolCallingMessagePending(data)
		return settled
	})
	return pending
}

// newestToolCallingMessagePending reports whether, in the complete lines of data,
// the newest assistant message holding tool_use blocks has one that no tool_result in data names.
// A message is every assistant entry sharing one message id, since Claude writes each parallel call as its own entry.
// settled is true when data holds an older assistant entry of another message, so every entry of that message is in data;
// false when data ends inside the message or holds no tool use, so a wider window may change the answer.
func newestToolCallingMessagePending(data []byte) (pending, settled bool) {
	called := map[string]bool{}
	answered := map[string]bool{}
	messageID := ""
	inMessage := false
	for line := range linesBackward[transcriptLine](data) {
		if inMessage && line.Type == "assistant" && line.Message.ID != messageID {
			settled = true
			break
		}
		for _, block := range line.Message.Content {
			switch {
			case block.Type == "tool_result":
				answered[block.ToolUseID] = true
			case block.Type == "tool_use" && line.Type == "assistant":
				if !inMessage {
					inMessage, messageID = true, line.Message.ID
				}
				called[block.ID] = true
			}
		}
	}
	for id := range called {
		if !answered[id] {
			return true, settled
		}
	}
	return false, settled
}

// newestTurnEndError reports whether the newest main-chain assistant entry in the complete lines of data
// that ends a turn or carries the API-error marker is an API error, with its final text and its usage-limit reading.
// found is false when data holds no such entry.
func newestTurnEndError(data []byte) (apiError bool, text string, limit shuttleengine.UsageLimit, found bool) {
	for e := range linesBackward[apiErrorEntry](data) {
		if e.IsSidechain || e.Type != "assistant" || !(e.isTurnEnd() || e.IsAPIErrorMessage) {
			continue
		}
		if !e.IsAPIErrorMessage {
			return false, "", shuttleengine.UsageLimit{}, true
		}
		text = e.finalText()
		if e.isUsageLimit() {
			limit = shuttleengine.UsageLimit{Limited: true, ResetsAt: usageLimitResetsAt(text, e.Timestamp)}
		}
		return true, text, limit, true
	}
	return false, "", shuttleengine.UsageLimit{}, false
}

// TurnEndUsageLimited reports whether the usage limit stopped the turn end, or a fork during its turn,
// in the transcript turnEnd's transcript_path names.
// The usage limit stopped the turn end when the newest main-chain assistant entry
// that ends a turn or carries the API-error marker is a usage-limit entry.
// It stopped a fork during the turn when a fork transcript beside it,
// last written after the main chain's previous turn end, has a usage-limit entry as its newest assistant entry.
// A transcript with no previous turn end counts every fork.
func (c *Claude) TurnEndUsageLimited(turnEnd shuttleengine.Event) bool {
	transcriptPath := c.transcriptNamedBy(turnEnd.Raw)
	var reading turnLimitReading
	_, ok := scanTranscript(transcriptPath, func(data []byte) bool {
		var settled bool
		reading, settled = readTurnLimit(data)
		return settled
	})
	return ok && (reading.limited || forkStoppedOnUsageLimit(transcriptPath, reading.previousTurnEndAt))
}

// turnLimitReading is what the main transcript's tail says about the usage limit at its newest turn end.
type turnLimitReading struct {
	// limited is true when the newest main-chain turn end is a usage-limit entry.
	limited bool
	// previousTurnEndAt is the time of the main-chain turn end before the newest one; zero when there is none or its time does not parse.
	previousTurnEndAt time.Time
}

// readTurnLimit returns what the complete lines of data say about the usage limit at the newest turn end.
// A turn end is a main-chain assistant entry that ends a turn or carries the API-error marker.
// settled is true once the reading cannot change: the newest is a usage-limit entry, or the one before it turned up.
func readTurnLimit(data []byte) (reading turnLimitReading, settled bool) {
	foundNewest := false
	for e := range linesBackward[apiErrorEntry](data) {
		if e.IsSidechain || e.Type != "assistant" || !(e.isTurnEnd() || e.IsAPIErrorMessage) {
			continue
		}
		if !foundNewest {
			if e.isUsageLimit() {
				return turnLimitReading{limited: true}, true
			}
			foundNewest = true
			continue
		}
		reading.previousTurnEndAt, _ = time.Parse(time.RFC3339, e.Timestamp)
		return reading, true
	}
	return reading, false
}

// forkStoppedOnUsageLimit reports whether a fork transcript under the subagents directory beside transcriptPath,
// last written after since, has a usage-limit entry as its newest assistant entry.
func forkStoppedOnUsageLimit(transcriptPath string, since time.Time) bool {
	for _, fork := range regularSubagentTranscripts(subagentsDirOf(transcriptPath)) {
		info, err := fork.Info()
		if err != nil || !info.ModTime().After(since) {
			continue
		}
		if newestAssistantIsUsageLimit(fork.path) {
			return true
		}
	}
	return false
}

// newestAssistantIsUsageLimit reports whether the newest assistant entry of the transcript at path is a usage limit's.
// A transcript with no assistant entry reports false.
func newestAssistantIsUsageLimit(path string) bool {
	limited := false
	scanTranscript(path, func(data []byte) bool {
		for e := range linesBackward[apiErrorEntry](data) {
			if e.Type != "assistant" {
				continue
			}
			limited = e.isUsageLimit()
			return true
		}
		return false
	})
	return limited
}
