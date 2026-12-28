// handover.go holds the lines the dobby hands the module in place of its post to the orch, and the outcome of each.
// A triage or sweep line whose row gives the module the step starts the triage agent through `lym board triage start`.

package autonomyengine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

// LineKind names one kind of line the dobby hands the module.
type LineKind string

// The kinds of line.
const (
	// LineTriage is a `[dobby triage]` line over covered notes that share one level and one note-to-task verdict.
	LineTriage LineKind = "triage"
	// LineSweep is a sweep line over notes triage did not take.
	LineSweep LineKind = "sweep"
	// LineTriageConclusion is a triage agent's conclusion: the line of its settle, or the hand-on of a line it left.
	LineTriageConclusion LineKind = "triage-conclusion"
	// LineTidy is a board-tidy agent's end: its report, or the line of a tidy that gave none.
	LineTidy LineKind = "tidy"
	// LineIntakeConclusion is the line of a concluded intake agent.
	LineIntakeConclusion LineKind = "intake-conclusion"
)

// LineNote is one note of a triage or sweep line, with the marks the line gives it.
type LineNote struct {
	Slug string `json:"slug"`
	New  bool   `json:"new,omitempty"`
	Due  bool   `json:"due,omitempty"`
}

// Line is one line the dobby hands the module in place of its post to the orch.
type Line struct {
	Kind LineKind
	// Text is the line as the orch reads it where the module mails it.
	Text string
	// OperatorText is the line worded for the operator, empty where Text serves.
	// A triage line put to the operator for a refusal quotes it in place of Text.
	OperatorText string
	// Reading is what a triage or sweep line's notes are decided at: their level under their cell overrides.
	Reading stopclass.Reading
	// Notes are the notes of a triage or sweep line.
	Notes []LineNote
	// ReportPath is a board-tidy agent's report, empty for a tidy that gave none.
	ReportPath string
	// NoteReadings maps the slug of each open note to its reading, which a tidy report's removals are decided at.
	NoteReadings map[string]stopclass.Reading
	// FailedIssues and WaitingIssues are the issues an intake agent reported failed and those that wait for vetting.
	FailedIssues  []int
	WaitingIssues []int
}

// OutcomeKind names how the module settled a line.
type OutcomeKind string

// The outcomes of a line.
const (
	// OutcomeStarted is a line whose triage agent started over its notes, less those Outcome.LeftOut names.
	OutcomeStarted OutcomeKind = "started"
	// OutcomeMailed is a line mailed to the orch.
	OutcomeMailed OutcomeKind = "mailed"
	// OutcomeNothingAsked is a board-tidy report with nothing in it for the orch or the operator, so it is mailed to no one.
	OutcomeNothingAsked OutcomeKind = "nothing-asked"
	// OutcomeDroppedAgentLive is a line dropped because a triage agent lives.
	OutcomeDroppedAgentLive OutcomeKind = "dropped-agent-live"
	// OutcomeDroppedNoNote is a line dropped because the triage agent's start left out every note.
	OutcomeDroppedNoNote OutcomeKind = "dropped-no-note"
	// OutcomeNotSent is a line that reached no one, so it is due again:
	// its mail failed, a verb it ran gave no output, or the module does not run.
	OutcomeNotSent OutcomeKind = "not-sent"
)

// Outcome is how the module settled one line.
type Outcome struct {
	Kind OutcomeKind
	// LeftOut holds the notes the triage agent's start left out.
	LeftOut []string
	// Err is why a line was not sent.
	Err error
}

// The refusals `lym board triage start` names in its output, which the module acts on.
const (
	refusalAgentLive     = "agent-live"
	refusalNoNote        = "no-note"
	refusalWorktreeLevel = "worktree-level"
)

// The kinds of item the module mails for a line.
const (
	triageKind = "triage"
	intakeKind = "intake"
	tidyKind   = "tidy"
)

var (
	// errNotRunning is the error of a line handed while the dobby's worktree reads a level the module does not run at.
	errNotRunning = errors.New("the autonomy module does not run at the worktree's level")
	// errNoOrch is the error of a mail with no orch to take it: none is recorded, or the one it goes to is not live.
	errNoOrch = errors.New("no orch strand is recorded, or its orch is not live")
)

// Hand settles one line, and returns the outcome to set the dobby's memory by.
// While the dobby's worktree reads a level the module does not run at, it sends nothing.
// A triage or sweep line starts the triage agent where the note-to-task row at the line's reading
// gives the module the step, and otherwise is mailed to the orch.
// A tidy report has its removals taken, and an intake conclusion its issues remembered.
// A triage agent's conclusion is mailed to the orch.
// It is safe for concurrent use.
func (m *Module) Hand(ctx context.Context, line Line) Outcome {
	m.mu.Lock()
	defer m.mu.Unlock()

	reading := m.deps.Level()
	if !stopclass.RunsModule(reading) {
		return Outcome{Kind: OutcomeNotSent, Err: errNotRunning}
	}
	switch line.Kind {
	case LineTriage, LineSweep:
		return m.handTriage(ctx, line)
	case LineTidy:
		return m.handTidy(ctx, line, reading)
	case LineIntakeConclusion:
		return m.handIntakeConclusion(line, reading)
	}
	return m.mailOutcome(item{kind: triageKind, line: line.Text}, stopclass.VerdictOrch)
}

// handTriage settles a triage or sweep line by the verdict the note-to-task row gives at the line's reading.
// A module verdict runs `lym board triage start` over the line's notes.
// A start refused because a triage agent lives drops the line, as does one that left out every note.
// Any other refusal mails the orch the line with the refusal quoted,
// and a refusal over the worktree's own level puts the line to the operator.
// That line is worded as the line's OperatorText where it has one.
// An operator verdict mails the orch the line with the instruction to put it to the operator.
// Each instruction that puts a line to the operator names the channel of the line's level.
func (m *Module) handTriage(ctx context.Context, line Line) Outcome {
	it := item{kind: triageKind, line: line.Text, reach: stopclass.OperatorReach(line.Reading)}
	verdict := stopclass.Decide(stopclass.ActionNoteToTask, line.Reading)
	if verdict != stopclass.VerdictModule {
		return m.mailOutcome(it, verdict)
	}
	started, err := m.startTriage(ctx, line)
	if err != nil {
		return Outcome{Kind: OutcomeNotSent, Err: err}
	}
	leftOut := make([]string, len(started.LeftOut))
	for i, note := range started.LeftOut {
		leftOut[i] = note.Slug
	}
	switch {
	case started.OK:
		m.record("", fmt.Sprintf("started the triage agent %s over %s", started.Strand, strings.Join(started.Listing, ", ")),
			"the note-to-task row gives the module the line's notes")
		return Outcome{Kind: OutcomeStarted, LeftOut: leftOut}
	case started.Refusal == refusalAgentLive:
		return Outcome{Kind: OutcomeDroppedAgentLive}
	case started.Refusal == refusalNoNote:
		return Outcome{Kind: OutcomeDroppedNoNote, LeftOut: leftOut}
	}
	verdict = stopclass.VerdictOrch
	if started.Refusal == refusalWorktreeLevel {
		verdict = stopclass.VerdictOperator
		if line.OperatorText != "" {
			it.line = line.OperatorText
		}
	}
	it.line += "; the triage agent did not start: " + started.Error
	return m.mailOutcome(it, verdict)
}

// triageStart is the output of `lym board triage start`, a start and a refusal alike.
type triageStart struct {
	OK      bool     `json:"ok"`
	Error   string   `json:"error"`
	Refusal string   `json:"refusal"`
	Strand  string   `json:"strand"`
	Listing []string `json:"listing"`
	LeftOut []struct {
		Slug string `json:"slug"`
	} `json:"left_out"`
}

// startTriage runs `lym board triage start` over the notes of line and returns what it printed.
func (m *Module) startTriage(ctx context.Context, line Line) (triageStart, error) {
	payload, err := json.Marshal(struct {
		Notes []LineNote      `json:"notes"`
		Sweep bool            `json:"sweep,omitempty"`
		Level stopclass.Level `json:"level"`
	}{Notes: line.Notes, Sweep: line.Kind == LineSweep, Level: line.Reading.Level})
	if err != nil {
		return triageStart{}, fmt.Errorf("write the triage start's payload: %w", err)
	}
	var started triageStart
	if err := m.deps.Verb(ctx, &started, "board", "triage", "start", string(payload)); err != nil {
		return triageStart{}, fmt.Errorf("start the triage agent: %w", err)
	}
	return started, nil
}

// mailOutcome mails the orch it under the instruction of verdict, and answers the outcome of the line it carries.
// A triage item goes to the orch of the dobby's own worktree alone, never to one further up the beam chain.
func (m *Module) mailOutcome(it item, verdict stopclass.Verdict) Outcome {
	resolveOrch := m.deps.Orch
	if it.kind == triageKind {
		resolveOrch = m.deps.LineOrch
	}
	orch, recorded := resolveOrch()
	if !recorded {
		return Outcome{Kind: OutcomeNotSent, Err: fmt.Errorf("mail the orch the %s line: %w", it.kind, errNoOrch)}
	}
	if err := m.mail(it, orch, verdict); err != nil {
		return Outcome{Kind: OutcomeNotSent, Err: err}
	}
	return Outcome{Kind: OutcomeMailed}
}
