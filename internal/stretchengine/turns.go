// turns.go cuts an orch's transcript into turns and names what started each.

package stretchengine

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The starters of a turn that no sender names.
const (
	// StarterSession is the prompt file a session is launched on, or the skill load before it.
	StarterSession = "session start"
	// StarterBackground is a background task of the orch's own that ended.
	StarterBackground = "background task"
	// StarterLym is a line lym typed under no sender, such as the one after a usage limit.
	StarterLym = "line lym typed"
	// StarterCycle is a clear or a compaction of the context, or the reload of plugins and skills after it.
	StarterCycle = "context cycle"
	// StarterTyped is any other line: the operator's, or a command typed as theirs.
	StarterTyped = "typed line"
	// starterMail opens the starter of mail.
	starterMail = "mail"
)

// Turn is one turn of an orch, from the line that started it to its end.
type Turn struct {
	Worktree  string    `json:"worktree"`
	Session   string    `json:"session"`
	Starter   string    `json:"starter"`
	Start     time.Time `json:"start"`
	Seconds   int64     `json:"seconds"`
	ToolCalls int       `json:"tool_calls"`
}

// Starter is the tally of the turns one starter began.
type Starter struct {
	Starter string `json:"starter"`
	Turns   int    `json:"turns"`
	Seconds int64  `json:"seconds"`
}

// turnsIn returns the turns of orchs that began in span, the longest first.
func turnsIn(orchs []OrchSession, span reportengine.Interval) []Turn {
	turns := []Turn{}
	for _, orch := range orchs {
		for _, turn := range sessionTurns(orch) {
			if contains(span, turn.Start) {
				turns = append(turns, turn)
			}
		}
	}
	slices.SortStableFunc(turns, func(a, b Turn) int { return cmp.Compare(b.Seconds, a.Seconds) })
	return turns
}

// orchRecordStart returns when the earliest of orchs began, and the zero time when there is none.
func orchRecordStart(orchs []OrchSession) time.Time {
	var first time.Time
	for _, orch := range orchs {
		first = earliest(first, orch.Read.Started)
	}
	return first
}

// sessionTurns returns the turns of orch in order.
// A line that comes while a turn still goes belongs to that turn.
// A line that can only come to a session at rest starts a new one, as after a turn that was cut off.
// A context cycle's unanswered command takes no later line either, save another command of a cycle or its skill load.
// Until the model answers it, only the command's end adds to that turn's time.
func sessionTurns(orch OrchSession) []Turn {
	var turns []Turn
	going, cycled, unanswered := false, false, false
	for _, entry := range orch.Read.Entries {
		if entry.StartsTurn && !entry.At.IsZero() && (!going || unanswered && !entry.ContextCycle && !entry.SkillLoad || comesAtRest(entry)) {
			turns = append(turns, Turn{Worktree: orch.Worktree, Session: orch.Read.ID, Starter: starterOf(entry, cycled), Start: entry.At})
			going, unanswered = true, entry.ContextCycle
			cycled = cycled || entry.ContextCycle
			continue
		}
		cycled = cycled || entry.ContextCycle
		if len(turns) == 0 {
			continue
		}
		turn := &turns[len(turns)-1]
		turn.ToolCalls += len(entry.ToolCalls)
		unanswered = unanswered && entry.Role != shuttleengine.EntryAssistant
		if !entry.At.IsZero() && (entry.EndsTurn || going && !unanswered) {
			turn.Seconds = wholeSeconds(entry.At.Sub(turn.Start))
		}
		if entry.EndsTurn {
			going, unanswered = false, false
		}
	}
	return turns
}

// comesAtRest reports whether entry is a prompt file or a line lym typed under no sender.
func comesAtRest(entry shuttleengine.TranscriptEntry) bool {
	return entry.PromptPath != "" || strings.HasPrefix(userText(entry), shuttleengine.LymLinePrefix)
}

// userText returns what the user turn of entry says.
func userText(entry shuttleengine.TranscriptEntry) string {
	return strings.TrimSpace(strings.Join(entry.UserTexts, "\n"))
}

// starterOf returns the starter of the turn that entry began.
// cycled says whether the session's context was cycled before entry.
func starterOf(entry shuttleengine.TranscriptEntry, cycled bool) string {
	text := userText(entry)
	if entry.PromptPath != "" {
		return StarterSession
	}
	if entry.ContextCycle || entry.SkillLoad && cycled {
		return StarterCycle
	}
	if entry.SkillLoad {
		return StarterSession
	}
	if entry.FromEngine || strings.HasPrefix(text, creelengine.LinePrefix) {
		if line, found := creelengine.FindSentLine(text); found {
			return mailStarter(line)
		}
	}
	switch {
	case entry.FromEngine:
		return StarterBackground
	case strings.HasPrefix(text, creelengine.LinePrefix):
		return starterMail
	case strings.HasPrefix(text, shuttleengine.LymLinePrefix):
		return StarterLym
	}
	return StarterTyped
}

// mailSubject matches the tag a program opens its mail with, and the one word before a colon that may follow it.
var mailSubject = regexp.MustCompile(`^\[([a-z -]+)\](?: ([a-z-]+):)?`)

// mailStarter returns the starter of a turn that line began.
// A program's mail is told apart by the tag and subject lym itself wrote.
// Mail that can carry a person's text gives its program alone.
// An agent's mail gives only the agent's role, since its text is its own.
func mailStarter(line creelengine.SentLine) string {
	if _, program, err := agentname.ParseProgram(line.From); err == nil {
		starter := starterMail + " from " + program
		personal := program == agentname.External || program == creelengine.BridgeProgram
		if subject := mailSubject.FindStringSubmatch(line.Body); subject != nil && !personal {
			starter += ": " + strings.TrimSpace(subject[1]+" "+subject[2])
		}
		return starter
	}
	if name, err := agentname.Parse(line.From); err == nil {
		return starterMail + " from an agent, role " + name.Role
	}
	return starterMail
}

// starters returns the tally of turns per starter, the one with most seconds first.
func starters(turns []Turn) []Starter {
	index := map[string]int{}
	tally := []Starter{}
	for _, turn := range turns {
		at, known := index[turn.Starter]
		if !known {
			at = len(tally)
			index[turn.Starter] = at
			tally = append(tally, Starter{Starter: turn.Starter})
		}
		tally[at].Turns++
		tally[at].Seconds += turn.Seconds
	}
	slices.SortStableFunc(tally, func(a, b Starter) int {
		return cmp.Or(cmp.Compare(b.Seconds, a.Seconds), cmp.Compare(a.Starter, b.Starter))
	})
	return tally
}
