// Package promptrec holds recorded transcript entries of Claude Code, the ones that tell where a prompt came from.
//
// Each file of the testdata directory is one entry of a transcript, a user entry unless the list says otherwise.
// Claude Code wrote it of an interactive session on Linux.
// It was cut with jq on 2026-12-25, or on 2026-12-28 for the mail files, and no value is changed.
// The keys kept are type, promptId, promptSource, queueSkipSlashCommands, version and timestamp.
// An entry has only those Claude Code wrote.
// The files, with the date of the entry and the Claude Code version that wrote it:
//
//   - remote.jsonl: a message sent through Remote Control, 2026-12-24, 2.1.357.
//   - tool_result.jsonl: a tool result of the turn of that message, 2026-12-24, 2.1.357.
//   - queued.jsonl: a line queued at the machine, 2026-12-23, 2.1.357.
//   - typed.jsonl: a line typed at the machine, 2026-12-23, 2.1.357.
//   - provider.jsonl: a prompt Claude Code submitted by itself, 2026-12-16, 2.1.348.
//   - mail.jsonl: the prompt of a turn that arriving mail started, 2026-12-28, 2.1.357.
//   - mail_api_request.jsonl: the api-request entry of that turn's first request to the model, 2026-12-28, 2.1.357.
//     It carries no promptId, and the turn later took in a message sent through Remote Control.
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
	Type              string `json:"type"`
	PromptID          string `json:"promptId"`
	PromptSource      string `json:"promptSource"`
	SkipSlashCommands bool   `json:"queueSkipSlashCommands"`
}

// The recorded entries, one for each file of the recordings.
var (
	Remote         = readEntry("remote")
	ToolResult     = readEntry("tool_result")
	Queued         = readEntry("queued")
	Typed          = readEntry("typed")
	Provider       = readEntry("provider")
	Mail           = readEntry("mail")
	MailAPIRequest = readEntry("mail_api_request")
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
