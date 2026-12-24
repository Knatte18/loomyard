// Package promptrec holds recorded transcript entries of Claude Code, the ones that tell where a prompt came from.
//
// Each file of the testdata directory is one user entry of a transcript.
// Claude Code wrote it of an interactive session on Linux.
// It was cut with jq on 2026-12-25, and no value is changed.
// The keys kept are type, promptId, promptSource, queueSkipSlashCommands, version and timestamp.
// The files, with the date of the entry and the Claude Code version that wrote it:
//
//   - remote.jsonl: a message sent through Remote Control, 2026-12-24, 2.1.357.
//   - tool_result.jsonl: a tool result of the turn of that message, 2026-12-24, 2.1.357.
//   - queued.jsonl: a line queued at the machine, 2026-12-23, 2.1.357.
//   - typed.jsonl: a line typed at the machine, 2026-12-23, 2.1.357.
//   - provider.jsonl: a prompt Claude Code submitted by itself, 2026-12-16, 2.1.348.
package promptrec

import (
	"embed"
	"encoding/json"
)

//go:embed testdata
var recordings embed.FS

// Entry is one recorded transcript entry.
type Entry struct {
	// Line is the entry as a transcript holds it, its newline included.
	Line              string `json:"-"`
	PromptID          string `json:"promptId"`
	PromptSource      string `json:"promptSource"`
	SkipSlashCommands bool   `json:"queueSkipSlashCommands"`
}

// The recorded entries, one for each file of the recordings.
var (
	Remote     = readEntry("remote")
	ToolResult = readEntry("tool_result")
	Queued     = readEntry("queued")
	Typed      = readEntry("typed")
	Provider   = readEntry("provider")
)

// readEntry returns the entry the recording name holds.
func readEntry(name string) Entry {
	data, err := recordings.ReadFile("testdata/" + name + ".jsonl")
	if err != nil {
		panic(err)
	}
	entry := Entry{Line: string(data)}
	if err := json.Unmarshal(data, &entry); err != nil {
		panic(err)
	}
	return entry
}
