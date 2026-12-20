// intake.go concludes the prime's dobby's intake agent at every level.
// The agent is started by `lym board intake start`.
// The autonomy module's timer runs it where the intake row gives the module the step.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/logger"
)

// The prefixes of the prime's dobby's intake and triage lines to the nearest live orch.
const (
	intakeLinePrefix = "[dobby intake] "
	triageLinePrefix = "[dobby triage] "
)

// intakeStartVerb is the verb a line names for starting the intake agent again by hand.
const intakeStartVerb = "lym board intake start"

// IntakeDeps are the seams of the intake, which the hub wiring gives to the prime's dobby alone.
// A nil Level runs no intake.
type IntakeDeps struct {
	// Level reads the beam.autonomy the prime's own chain resolves to; a failed read is an error, never a level.
	Level func() (AutonomyLevel, error)
	// EntriesCreated reads when each board entry was created, by slug.
	EntriesCreated func() (map[string]time.Time, error)
	// RecordedIssues reads the issue numbers the board's entries record, each mapped to the slugs of its entries.
	RecordedIssues func() (map[int][]string, error)
	// Post carries one line for the nearest live orch; level is the autonomy the line was drawn at.
	// The hub wiring hands the line to the dobby's run relay, which sends it on to that orch.
	// While the autonomy module runs, the dobby hands it the line in place of this post.
	Post func(ctx context.Context, line string, level AutonomyLevel) error
	// Shuttle is the shuttle the intake agent runs through.
	Shuttle *intakeagent.Shuttle
}

// intakeStep runs one tick of the prime's dobby's intake: it concludes an intake agent the record names, at every level.
// A conclusion owes the triage a line.
// A read of the level that fails returns an error, and so does a failed write of the state record.
func (d *daemon) intakeStep(ctx context.Context, now time.Time) error {
	level, levelErr := d.deps.Intake.Level()
	if levelErr != nil {
		level = AutonomyHalts
	}
	owesLine := d.concludeIntake(ctx, now, level)
	if levelErr != nil {
		return fmt.Errorf("read the prime's %s: %w", keyName(AutonomyKey), levelErr)
	}
	if !owesLine {
		return nil
	}
	return UpdateState(d.geom.StatePath, func(s *State) error { s.Triage.LineOwed = true; return nil })
}

// concludeIntake concludes the intake agent the record names, and reports whether it concluded one.
// It concludes once the agent's report ends with the completion line, its strand has ended or its deadline has passed.
// It sends the `[dobby intake]` line, stamped with the prime's level, naming the failed and the waiting issues.
// While the autonomy module runs, the module is handed the line with those issues, and remembers them.
// The waiting issues it names are those of the agent's listing that no board entry records by now.
// It sends the line before it clears the record and stops the strand, so a line not sent goes again on the next tick.
// An agent still running keeps the loop out of its idle backoff.
// A failure is logged once per episode.
func (d *daemon) concludeIntake(ctx context.Context, now time.Time, level AutonomyLevel) bool {
	failed := func(what string, err error) { stepFailed(&d.concludeFailures, d.geom.WorktreeName, what, err) }
	record, found, err := intakeagent.ReadRecord(d.geom.IntakeRecord)
	if err != nil || !found {
		failed("read the intake record", err)
		return false
	}
	report, done, err := intakeagent.ReadReport(record.ReportPath)
	if err != nil {
		failed("read the intake report", err)
		return false
	}
	if !done {
		running, err := d.intakeRunning(record, now)
		if err != nil || running {
			d.busy = d.busy || running
			failed("read whether the intake agent runs", err)
			return false
		}
	}
	var outcomes intakeOutcomes
	if done {
		created, err := d.deps.Intake.EntriesCreated()
		if err != nil {
			failed("read the board's entries for the intake line", err)
			return false
		}
		outcomes = readIntakeOutcomes(report, record.StartedAt, created)
	}
	recorded, err := d.deps.Intake.RecordedIssues()
	if err != nil {
		failed("read the board's recorded issues for the intake line", err)
		return false
	}
	conclusion := concludeIntakeAt(record.Waiting(), slices.Collect(maps.Keys(recorded)), level, d.moduleRuns())
	line := intakeLine(record, done, outcomes, conclusion.waiting)
	if conclusion.toModule {
		err = d.handToModule(ctx, autonomyengine.Line{Kind: autonomyengine.LineIntakeConclusion, Text: line,
			FailedIssues: outcomes.FailedIssues, WaitingIssues: conclusion.waiting})
	} else {
		err = d.deps.Intake.Post(ctx, line, conclusion.level)
	}
	if err != nil {
		failed("post the intake line", err)
		return false
	}
	if _, _, err := intakeagent.Conclude(d.deps.Intake.Shuttle, d.geom.IntakeRecord); err != nil {
		failed("conclude the intake agent", err)
		return false
	}
	failed("", nil)
	d.logLine(now, fmt.Sprintf("intake agent %s concluded, report done: %t", record.AgentName, done))
	d.recordEvent(hubevents.KindIntakeConclusion, "", eventText(line))
	return true
}

// intakeRunning reports whether the intake agent of record still runs: its strand is live and its deadline is ahead.
func (d *daemon) intakeRunning(record intakeagent.Record, now time.Time) (bool, error) {
	live, err := d.deps.Intake.Shuttle.StrandLive(record.AgentName)
	if err != nil || !live {
		return false, err
	}
	deadline, err := intakeagent.Deadline(d.deps.Intake.Shuttle, record, now)
	if err != nil {
		return false, err
	}
	return now.Before(deadline), nil
}

// markIntakeFiled marks each of notes that the intake agent of the standing record filed as filed by an agent in flight.
// Such a note names an issue of the agent's listing and was created at or after the agent started.
// With no record standing it marks none.
func (d *daemon) markIntakeFiled(notes []NoteView) error {
	record, found, err := intakeagent.ReadRecord(d.geom.IntakeRecord)
	if err != nil || !found {
		return err
	}
	started := record.StartedAt.Truncate(time.Second)
	for i := range notes {
		if !notes[i].Created.Before(started) && slices.ContainsFunc(notes[i].Issues, record.Listed) {
			notes[i].FilerInFlight = true
		}
	}
	return nil
}

// stepFailed logs a failed step of the dobby of worktree once per episode, naming what failed.
// A nil err ends the episode.
func stepFailed(episode *logger.Episode, worktree, what string, err error) {
	if err == nil {
		episode.Recover("dobbyengine: a dobby step succeeds again", "worktree", worktree)
		return
	}
	episode.Fail("dobbyengine: a dobby step failed; a later tick tries again", "worktree", worktree, "step", what, "error", err)
}

// intakeOutcomes is what a finished intake report says the agent did.
type intakeOutcomes struct {
	// Filed holds the notes created since the agent started, and Folded the older entries an issue was folded into.
	Filed, Folded []string
	// Closed holds the issues closed.
	Closed []int
	// Failed holds each failed line as the report wrote it, and FailedIssues their issue numbers.
	Failed       []string
	FailedIssues []int
}

// intakeWordCutset is what a report word is trimmed of before it is read as an outcome or a slug.
const intakeWordCutset = "`'\".:()"

// readIntakeOutcomes reads a finished report's lines, one per issue: the number, then the outcome and its details.
// An outcome of `closed` or `failed` says so.
// An outcome of `waiting` is passed over, since the intake record's verdicts name the issues that wait for vetting.
// Any word after the number that is the slug of an entry created at or after startedAt names a note filed.
// The outcome word alone, when it is the slug of an older entry, names an entry folded into.
// created maps each board entry's slug to when it was created.
// A line that opens with no issue number is passed over.
func readIntakeOutcomes(report string, startedAt time.Time, created map[string]time.Time) intakeOutcomes {
	var outcomes intakeOutcomes
	for line := range strings.Lines(report) {
		line = strings.TrimSpace(strings.TrimLeft(line, "-* \t"))
		words := strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || r == ',' || r == ';' })
		if len(words) < 2 {
			continue
		}
		number, err := strconv.Atoi(strings.Trim(words[0], "#:."))
		if err != nil {
			continue
		}
		switch strings.Trim(words[1], intakeWordCutset) {
		case "closed":
			outcomes.Closed = append(outcomes.Closed, number)
			continue
		case "failed":
			outcomes.Failed = append(outcomes.Failed, line)
			outcomes.FailedIssues = append(outcomes.FailedIssues, number)
			continue
		case "waiting":
			continue
		}
		for i, word := range words[1:] {
			slug := strings.Trim(word, intakeWordCutset)
			at, isEntry := created[slug]
			switch {
			case !isEntry:
			case !at.Before(startedAt.Truncate(time.Second)):
				outcomes.Filed = appendNew(outcomes.Filed, slug)
			case i == 0:
				outcomes.Folded = appendNew(outcomes.Folded, slug)
			}
		}
	}
	return outcomes
}

// appendNew appends value to values unless values holds it.
func appendNew[T comparable](values []T, value T) []T {
	if slices.Contains(values, value) {
		return values
	}
	return append(values, value)
}

// intakeLine is the `[dobby intake]` line of a concluded agent.
// A finished report's line names the notes filed, the entries folded into, the issues closed and each failed line.
// Without one, the line names the agent's start time and the verb that starts an agent again.
// Either line names the issues numbered waiting as waiting for the operator's vetting, when there are any.
func intakeLine(record intakeagent.Record, done bool, outcomes intakeOutcomes, waiting []int) string {
	waitingText := ""
	if len(waiting) > 0 {
		waitingText = "; " + waitingClause(waiting)
	}
	if !done {
		return fmt.Sprintf("%sthe intake agent %s, started at %s over %s, ended with no finished report; "+
			"way forward: take its issues in again with `%s`",
			intakeLinePrefix, record.AgentName, record.StartedAt.UTC().Format(time.RFC3339), record.Numbers(), intakeStartVerb) + waitingText
	}
	line := fmt.Sprintf("%sthe intake agent %s worked %s: notes filed: %s; folded into: %s; issues closed: %s",
		intakeLinePrefix, record.AgentName, record.Numbers(), listOrNone(codeSpans(outcomes.Filed)), listOrNone(codeSpans(outcomes.Folded)),
		listOrNone(issueRefs(outcomes.Closed))) + waitingText
	for _, failed := range outcomes.Failed {
		line += "; failed: " + failed
	}
	return line
}

// waitingClause names the issues numbered numbers as waiting for the operator's vetting, by count and first numbers.
func waitingClause(numbers []int) string {
	return "waiting for the operator's vetting, left open on GitHub and off the board: " + intakeagent.WaitingSummary(numbers)
}

// issueRefs renders each of numbers as a GitHub issue reference, such as "#7".
func issueRefs(numbers []int) []string {
	refs := make([]string, len(numbers))
	for i, number := range numbers {
		refs[i] = "#" + strconv.Itoa(number)
	}
	return refs
}

// codeSpans renders each of values in backticks.
func codeSpans(values []string) []string {
	spans := make([]string, len(values))
	for i, value := range values {
		spans[i] = "`" + value + "`"
	}
	return spans
}

// listOrNone joins values with commas, or says none.
func listOrNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}
