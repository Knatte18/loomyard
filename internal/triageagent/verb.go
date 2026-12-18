// verb.go holds the payload and the output of the verb that starts the triage agent.
// The verb and the callers that run it as a child share them.

package triageagent

import "github.com/Knatte18/loomyard/internal/stopclass"

// The refusals the start verb names in its output's refusal field, where its caller acts on the kind.
const (
	// RefusalAgentLive refuses a start while a triage record stands whose strand is live.
	RefusalAgentLive = "agent-live"
	// RefusalAgentEnded refuses a start while a triage record stands whose strand has ended, such as one owing its hand-on.
	RefusalAgentEnded = "agent-ended"
	// RefusalNoNote refuses a start whose every listed note the verb left out.
	RefusalNoNote = "no-note"
	// RefusalWorktreeLevel refuses a start in a worktree whose own level gives the autonomy module no note-to-task step.
	RefusalWorktreeLevel = "worktree-level"
)

// StartPayload is the payload of the start verb: one triage line's notes, whether it is a sweep line, and its level.
type StartPayload struct {
	Notes []PayloadNote   `json:"notes"`
	Sweep bool            `json:"sweep,omitempty"`
	Level stopclass.Level `json:"level"`
}

// PayloadNote is one note of the start verb's payload, with the marks its line gives it.
type PayloadNote struct {
	Slug string `json:"slug"`
	New  bool   `json:"new,omitempty"`
	Due  bool   `json:"due,omitempty"`
}

// LeftOut is one listed note the start verb left out, with why.
type LeftOut struct {
	Slug string `json:"slug"`
	Why  string `json:"why"`
}

// StartOutput is the start verb's output envelope, a start and a refusal alike.
type StartOutput struct {
	// OK reports that the verb started the agent; Error is its refusal otherwise.
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Refusal names the kind of a refusal its caller acts on, empty for any other.
	Refusal string `json:"refusal,omitempty"`
	// Strand is the started agent's full agent name, and Report the one file it writes.
	Strand string `json:"strand,omitempty"`
	Report string `json:"report,omitempty"`
	// Listing holds the notes the agent works.
	Listing []string `json:"listing,omitempty"`
	// LeftOut holds the listed notes the verb left out.
	LeftOut []LeftOut `json:"left_out,omitempty"`
}
