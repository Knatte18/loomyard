// intake.go runs the prime's dobby's issue intake.
// Where the settlement table gives the autonomy module the intake, it lists the open issues on a timer.
// It then starts the intake agent.
// At every level it concludes the agent.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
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
	// Cells reads the beam.autonomy_cells overrides the prime's own chain resolves to; a nil Cells reads none.
	Cells func() AutonomyCells
	// List reads every open issue of the hub's repository that no board entry records, pull requests left out.
	// Each issue carries the trust verdict of this fresh read.
	List func() ([]intakeagent.ListedIssue, error)
	// EntriesCreated reads when each board entry was created, by slug.
	EntriesCreated func() (map[string]time.Time, error)
	// RecordedIssues reads the issue numbers the board's entries record, each mapped to the slugs of its entries.
	RecordedIssues func() (map[int][]string, error)
	// Post carries one line for the nearest live orch; level is the autonomy the line was drawn at.
	// The hub wiring hands the line to the dobby's autonomy module, which sends it on to that orch.
	Post func(ctx context.Context, line string, level AutonomyLevel) error
	// Shuttle is the shuttle the intake agent runs through.
	Shuttle *intakeagent.Shuttle
	// Model is the model the intake agent runs on.
	Model shuttleengine.ModelChoice
}

// IntakeState is the prime's dobby's memory of its listings of the hub's open issues.
type IntakeState struct {
	// ListedAt is when the dobby last listed the open issues, so a re-exec inside the interval lists nothing.
	ListedAt time.Time `json:"listed_at,omitzero"`
	// Failed holds the issues an intake agent reported failed.
	// The dobby's listing leaves them out until a listing no longer shows them open.
	Failed []int `json:"failed,omitempty"`
	// Waiting holds the issues a line has named as waiting for the operator's vetting, so each is named once.
	// An issue leaves it once a listing no longer shows it open and untrusted.
	Waiting []int `json:"waiting,omitempty"`
}

// intakeStep runs one tick of the prime's dobby's intake.
// It concludes an intake agent the record names at every level.
// It lists the open issues once per beam.intake_interval_min on a scheduling tick.
// It does so only where the intake row, under the prime's cell overrides, reads module.
// A conclusion, and a listing that started no agent, owes the triage a line.
// A read of the level or beam.yaml that fails returns an error.
// So does a failed write of the state record.
func (d *daemon) intakeStep(ctx context.Context, now time.Time, scheduling bool) error {
	level, levelErr := d.deps.Intake.Level()
	if levelErr != nil {
		level = AutonomyHalts
	}
	owesLine := d.concludeIntake(ctx, now, level)
	if levelErr != nil {
		return fmt.Errorf("read the prime's %s: %w", keyName(AutonomyKey), levelErr)
	}
	if scheduling && moduleActs(stopclass.ActionIntake, readCells(d.deps.Intake.Cells).Reading(level, true)) {
		cfg, err := d.deps.LoadConfig()
		if err != nil {
			return fmt.Errorf("load beam.yaml: %w", err)
		}
		listedWithoutStart := d.listIntake(ctx, now, time.Duration(cfg.IntakeIntervalMin)*time.Minute, level)
		owesLine = owesLine || listedWithoutStart
	}
	if !owesLine {
		return nil
	}
	return UpdateState(d.geom.StatePath, func(s *State) error { s.Triage.LineOwed = true; return nil })
}

// concludeIntake concludes the intake agent the record names, and reports whether it concluded one.
// It concludes once the agent's report ends with the completion line, its strand has ended or its deadline has passed.
// It posts the `[dobby intake]` line, stamped with the prime's level, and records the failed and the waiting issues.
// The waiting issues it names are those of the agent's listing that no board entry records by now.
// It does both before it clears the record and stops the strand.
// So a line that fails to post is posted again on the next tick.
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
	waiting := slices.DeleteFunc(record.Waiting(), func(number int) bool {
		_, isRecorded := recorded[number]
		return isRecorded
	})
	line := intakeLine(record, done, outcomes, waiting)
	if err := d.deps.Intake.Post(ctx, line, level); err != nil {
		failed("post the intake line", err)
		return false
	}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		for _, number := range outcomes.FailedIssues {
			s.Intake.Failed = appendNew(s.Intake.Failed, number)
		}
		for _, number := range waiting {
			s.Intake.Waiting = appendNew(s.Intake.Waiting, number)
		}
		return nil
	})
	if err != nil {
		failed("record the intake agent's failed and waiting issues", err)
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

// listIntake lists the open issues once beam.intake_interval_min has passed since the last listing.
// It does nothing while an intake agent's record stands.
// It starts the intake agent when the listing holds a trusted issue.
// The agent's listing then also holds each untrusted issue no line has named, which the agent reports as waiting.
// With no trusted issue it posts the line naming those itself, stamped with level, and starts no agent.
// When the agent fails to start, it posts that line for the new untrusted issues all the same.
// It reports whether a listing was read and started no agent, which owes the triage line.
// The listing's time is recorded whatever the listing gives, so an error is retried at the next interval.
// A failure is logged once per episode.
func (d *daemon) listIntake(ctx context.Context, now time.Time, interval time.Duration, level AutonomyLevel) (listedWithoutStart bool) {
	failed := func(what string, err error) { stepFailed(&d.listFailures, d.geom.WorktreeName, what, err) }
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		failed("read the state record", err)
		return false
	}
	if !current.Intake.ListedAt.IsZero() && now.Sub(current.Intake.ListedAt) < interval {
		return false
	}
	if _, inFlight, err := intakeagent.ReadRecord(d.geom.IntakeRecord); err != nil || inFlight {
		failed("read the intake record", err)
		return false
	}
	issues, listErr := d.deps.Intake.List()
	var listing []intakeagent.ListedIssue
	var waiting []int
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		s.Intake.ListedAt = now
		if listErr != nil {
			return nil
		}
		s.Intake.Failed = slices.DeleteFunc(s.Intake.Failed, func(number int) bool {
			return !slices.ContainsFunc(issues, func(issue intakeagent.ListedIssue) bool { return issue.Number == number })
		})
		s.Intake.Waiting = slices.DeleteFunc(s.Intake.Waiting, func(number int) bool {
			return !slices.Contains(issues, intakeagent.ListedIssue{Number: number, Untrusted: true})
		})
		for _, issue := range issues {
			switch {
			case issue.Untrusted && !slices.Contains(s.Intake.Waiting, issue.Number):
				waiting = append(waiting, issue.Number)
				listing = append(listing, issue)
			case !issue.Untrusted && !slices.Contains(s.Intake.Failed, issue.Number):
				listing = append(listing, issue)
			}
		}
		return nil
	})
	if err := errors.Join(listErr, err); err != nil {
		failed("list the open issues", err)
		return false
	}
	if len(listing) == len(waiting) {
		failed("post the line of the issues waiting for vetting", d.reportWaiting(ctx, now, waiting, level))
		return true
	}
	if err := d.startIntake(now, listing); err != nil {
		failed("start the intake agent", errors.Join(err, d.reportWaiting(ctx, now, waiting, level)))
		return true
	}
	failed("", nil)
	return false
}

// reportWaiting posts the `[dobby intake]` line naming waiting, the issues that wait for the operator's vetting.
// It then records them as named, so a line that fails to post goes with the next listing.
// With none waiting it posts nothing.
func (d *daemon) reportWaiting(ctx context.Context, now time.Time, waiting []int, level AutonomyLevel) error {
	if len(waiting) == 0 {
		return nil
	}
	line := intakeLinePrefix + waitingClause(waiting)
	if err := d.deps.Intake.Post(ctx, line, level); err != nil {
		return err
	}
	d.logLine(now, line)
	d.recordEvent(hubevents.KindIntakeConclusion, "", eventText(line))
	return UpdateState(d.geom.StatePath, func(s *State) error {
		for _, number := range waiting {
			s.Intake.Waiting = appendNew(s.Intake.Waiting, number)
		}
		return nil
	})
}

// startIntake starts the intake agent over issues, with the nearest live orch as its parent.
func (d *daemon) startIntake(now time.Time, issues []intakeagent.ListedIssue) error {
	orch, err := d.deps.NearestOrch()
	if err != nil {
		return fmt.Errorf("read the nearest live orch: %w", err)
	}
	record, err := intakeagent.Start(d.deps.Intake.Shuttle, intakeagent.StartRequest{
		RecordPath:  d.geom.IntakeRecord,
		ReportDir:   d.geom.IntakeReports,
		StencilsDir: d.deps.StencilsDir,
		Parent:      orch,
		Model:       d.deps.Intake.Model,
		Starter:     intakeagent.StarterDobby,
		Issues:      issues,
		Now:         now,
	})
	if err != nil {
		return err
	}
	logger.Info("dobbyengine: the intake agent started", "worktree", d.geom.WorktreeName, "strand", record.AgentName, "issues", record.Numbers())
	d.logLine(now, fmt.Sprintf("intake agent %s started over %s", record.AgentName, record.Numbers()))
	d.recordEvent(hubevents.KindIntakeStart, "", fmt.Sprintf("started the intake agent %s over %s", record.AgentName, record.Numbers()))
	return nil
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

// waitingClause names the issues numbered numbers as waiting for the operator's vetting.
func waitingClause(numbers []int) string {
	return "waiting for the operator's vetting, left open on GitHub and off the board: " + listOrNone(issueRefs(numbers))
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
