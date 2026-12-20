// triageagent.go holds the dobby's side of the triage agent, a cold agent that takes a `[dobby triage]` line.
// The autonomy module starts it by running `lym board triage start`, over notes the note-to-task row gives the module.
// The dobby builds the line the module is handed, and concludes the agent from the triage record that verb writes.
// A settled report records a lym-settle event.
// An escalate, a report that does not read or the deadline owe the orch the line, mailed once.
// An agent whose line never reached its idle session is restarted.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/triageagent"
)

// triageAgentLinePrefix opens the line the orch gets for a triage line an agent settled while lym settles wake it.
const triageAgentLinePrefix = "[dobby triage-agent] "

// The verdicts a triage agent writes, and the outcomes its report gives a listed note.
const (
	// triageAgentSettled is a line the agent settled.
	triageAgentSettled = "settled"
	// triageAgentEscalate is a line the agent hands on to the orch with a question.
	triageAgentEscalate = "escalate"
	// triageOutcomeTask opens the outcome of a note made into a task or folded into one; the task's slug follows it.
	triageOutcomeTask = "task "
	// triageOutcomeSkipped is a note the agent set triage_skip on.
	triageOutcomeSkipped = "skipped"
	// triageOutcomeWaits is a note the agent left for a later line.
	triageOutcomeWaits = "waits"
	// triageOutcomeGone is a note that no longer loads as a note.
	triageOutcomeGone = "gone"
)

// The bounds on restarting a triage agent whose line never reached its session.
const (
	// triageLineGrace is how long an agent reads idle with its line never started before the dobby restarts it.
	// The start returns once the provider read the line as submitted, so the line's turn starts within seconds.
	triageLineGrace = 2 * time.Minute
	// triageLineRestarts caps such restarts since a line was last read as taken.
	// Past it the agent stands, and its deadline hands its line on to the orch.
	triageLineRestarts = 2
)

// TriageLineReading is what one reading of a triage agent's line finds.
type TriageLineReading struct {
	// Taken reports whether the line has started a turn.
	Taken bool
	// Idle reports whether the agent's session reads idle, or held with a draft in its input box.
	// It is meaningful only while Taken is false.
	Idle bool
}

// TriageAgentDeps are the seams the dobby concludes the triage agent through, which the hub wiring gives to every dobby.
// A nil Shuttle concludes no triage agent, and the autonomy module is then handed no triage line.
type TriageAgentDeps struct {
	// Shuttle stops a triage agent's strand and reads its waits at a usage limit.
	Shuttle AgentShuttle
	// LineUndelivered reads whether the line of strand guid has started a turn.
	// It also reads whether the session reads idle or holds a draft.
	// A nil LineUndelivered restarts no agent.
	LineUndelivered func(guid string) (TriageLineReading, error)
}

// TriageAgentReport is what a triage agent writes to its report file.
type TriageAgentReport struct {
	// Verdict is settled or escalate.
	Verdict string `yaml:"verdict"`
	// Why is the reason for the verdict, which the event record keeps.
	Why string `yaml:"why"`
	// Notes maps each listed note's slug to its outcome: `task <slug>`, skipped, waits or gone.
	Notes map[string]string `yaml:"notes"`
	// Question is what an escalate asks the orch.
	Question string `yaml:"question"`
}

// triageAgentWired reports whether the autonomy module takes triage lines in place of the orch:
// it runs, and the seams the dobby concludes its triage agent through are wired.
func (d *daemon) triageAgentWired() bool {
	return d.deps.Triage.Agent.Shuttle != nil && d.moduleRuns()
}

// triageAgentStands reports whether a triage record stands, so no line starts another agent.
func (d *daemon) triageAgentStands() (bool, error) {
	_, found, err := triageagent.ReadRecord(d.geom.TriageRecord)
	if errors.Is(err, state.ErrDecode) {
		return true, nil
	}
	return found, err
}

// moduleLine returns the triage or sweep line of kind worded text over listed, for the autonomy module.
// fresh and due are the line's new and due marks.
// Its reading is the first note's, since every note of one line shares one level and one note-to-task verdict.
func moduleLine(kind autonomyengine.LineKind, text string, listed []NoteView, fresh, due []string) autonomyengine.Line {
	line := autonomyengine.Line{Kind: kind, Text: text, Reading: listed[0].Cells.Reading(listed[0].Level, true)}
	for _, note := range listed {
		line.Notes = append(line.Notes, autonomyengine.LineNote{
			Slug: note.Slug, New: slices.Contains(fresh, note.Slug), Due: slices.Contains(due, note.Slug),
		})
	}
	return line
}

// keptOf returns the slugs of left that slugs holds.
func keptOf(left, slugs []string) []string {
	var out []string
	for _, slug := range left {
		if slices.Contains(slugs, slug) {
			out = append(out, slug)
		}
	}
	return out
}

// postTriageConclusion sends a triage agent's conclusion line drawn at level:
// to the autonomy module while it runs, and else to the orch through Triage.Post.
func (d *daemon) postTriageConclusion(ctx context.Context, line string, level AutonomyLevel) error {
	return d.handOrPost(ctx, autonomyengine.Line{Kind: autonomyengine.LineTriageConclusion, Text: line},
		func(ctx context.Context) error { return d.deps.Triage.Post(ctx, line, level) })
}

// standingTriageAgent reads the triage agent the dobby concludes, reporting false when none stands.
// An agent an older build kept in the state record is carried onto the triage record first.
// It replaces the bare record that build left there.
// A record that does not decode, or names no deadline or attempt directory, is removed with no mail:
// a crash of an older build can leave one, and its notes, never marked, stay fresh.
func (d *daemon) standingTriageAgent() (triageagent.Record, bool, error) {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return triageagent.Record{}, false, err
	}
	if kept := current.TriageAgent; kept != nil {
		if err := triageagent.Write(d.geom.TriageRecord, *kept); err != nil {
			return triageagent.Record{}, false, err
		}
		err := UpdateState(d.geom.StatePath, func(s *State) error {
			s.TriageAgent = nil
			return nil
		})
		return *kept, err == nil, err
	}
	record, found, err := triageagent.ReadRecord(d.geom.TriageRecord)
	if errors.Is(err, state.ErrDecode) || (err == nil && found && !record.Complete()) {
		logger.Warn("dobbyengine: a triage record that names no agent to conclude is removed with no mail",
			"worktree", d.geom.WorktreeName, "path", d.geom.TriageRecord, "error", err)
		return triageagent.Record{}, false, triageagent.Remove(d.geom.TriageRecord)
	}
	return record, found, err
}

// concludeTriageAgent concludes the triage agent the triage record holds.
// It concludes the agent on the tick its report reads, or once its deadline has passed.
// The agent's waits at a usage limit move the deadline out.
// Before the deadline, an agent with no report whose line never reached its session may be restarted.
// A report caught mid-write may not read, so one that does not read concludes the agent only at the deadline.
// An agent that owes the orch its line tries the hand-on again.
// A failure is logged once per episode, and the next tick tries again.
func (d *daemon) concludeTriageAgent(ctx context.Context, now time.Time) {
	if d.deps.Triage.Agent.Shuttle == nil || d.deps.Triage.Notes == nil {
		return
	}
	agent, found, err := d.standingTriageAgent()
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "read the triage record", err)
		return
	}
	if !found {
		return
	}
	if agent.HandOn != "" {
		d.postTriageHandOn(ctx, now, agent)
		return
	}
	report, written, err := readTriageAgentReport(agent.ReportPath(), agent.Listing)
	unreadable := err != nil
	var deadline time.Time
	if !written || unreadable {
		deadline = d.agentDeadline(d.deps.Triage.Agent.Shuttle, agent.StrandGUID, agent.Deadline, now)
	}
	switch judgeTriageAgent(report, written, unreadable, now, deadline) {
	case triageVerdictSettle:
		if d.endTriageAgent(agent) {
			d.settleTriageAgent(ctx, now, agent, report)
		}
	case triageVerdictEscalate:
		if d.endTriageAgent(agent) {
			d.oweTriageHandOn(ctx, now, agent, "the triage agent escalated: "+report.Question)
		}
	case triageVerdictWait:
	case triageVerdictRestart:
		d.restartUndeliveredTriageAgent(now, agent)
	case triageVerdictUnreadable:
		if d.endTriageAgent(agent) {
			d.oweTriageHandOn(ctx, now, agent, "the triage agent's report does not read: "+err.Error())
		}
	case triageVerdictNoReport:
		if d.endTriageAgent(agent) {
			d.oweTriageHandOn(ctx, now, agent, "the triage agent wrote no report by its deadline")
		}
	}
}

// restartUndeliveredTriageAgent restarts agent when its line never reached its session.
// Nothing waits on the agent once its start has sent the line, so a line the provider dropped is never typed again.
// The line is undelivered while the session reads idle, or held with a draft in its input box, and no turn of it started.
// The agent is restarted once every reading has said so for a grace of a few minutes since the first.
// A reading that finds the line untaken but the session held with no draft starts the grace again.
// The restarts stay counted then.
// The restart ends the agent and removes the triage record with its notes unmarked.
// A restart whose record write failed after the strand stopped is finished on the next tick, before any reading.
// Past a capped number of restarts with no line taken between them, the agent stands until its deadline.
// A reading that fails is logged once per episode and changes nothing.
func (d *daemon) restartUndeliveredTriageAgent(now time.Time, agent triageagent.Record) {
	read := d.deps.Triage.Agent.LineUndelivered
	if read == nil {
		return
	}
	// No other path leaves a record ended with no report before its deadline, and the stopped strand reads no more.
	if agent.Ended {
		d.finishUndeliveredRestart(now, agent)
		return
	}
	reading, err := read(agent.StrandGUID)
	stepFailed(&d.triageLineReads, d.geom.WorktreeName, "read whether the triage agent took its line", err)
	switch {
	case err != nil:
		return
	case reading.Taken:
		d.triageUndeliveredStrand, d.triageLineRestarts = "", 0
		return
	case !reading.Idle:
		d.triageUndeliveredStrand = ""
		return
	case d.triageUndeliveredStrand != agent.StrandGUID:
		d.triageUndeliveredStrand, d.triageUndeliveredSince = agent.StrandGUID, now
		if d.triageLineRestarts >= triageLineRestarts && d.triageCapLoggedStrand != agent.StrandGUID {
			d.triageCapLoggedStrand = agent.StrandGUID
			d.logLine(now, fmt.Sprintf("triage agent %s sits idle with its line never started after %d restarts, so it stands until its deadline",
				agent.Strand, triageLineRestarts))
		}
		return
	case now.Sub(d.triageUndeliveredSince) < triageLineGrace || d.triageLineRestarts >= triageLineRestarts:
		return
	}
	if d.endTriageAgent(agent) {
		d.finishUndeliveredRestart(now, agent)
	}
}

// finishUndeliveredRestart removes the record of agent, whose strand is stopped, and owes the line of a triage agent.
// A failed write is logged once per episode, and the next tick tries again.
func (d *daemon) finishUndeliveredRestart(now time.Time, agent triageagent.Record) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.Triage.LineOwed = s.Triage.LineOwed || !agent.Sweep
		return nil
	})
	if err == nil {
		err = triageagent.Remove(d.geom.TriageRecord)
	}
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "remove the record of a triage agent its line never reached", err)
		return
	}
	stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "", nil)
	d.triageUndeliveredStrand = ""
	d.triageLineRestarts++
	d.logLine(now, fmt.Sprintf("triage agent %s restarted: its session sat idle and its line never started a turn", agent.Strand))
}

// readTriageAgentReport reads the report at path and reports whether it is written.
// It refuses a verdict other than settled or escalate, a report with no why, and an escalate with no question.
// It refuses a note listing does not hold, and an outcome other than `task <slug>`, skipped, waits or gone.
func readTriageAgentReport(path string, listing []string) (TriageAgentReport, bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return TriageAgentReport{}, false, nil
	}
	if err != nil {
		return TriageAgentReport{}, true, err
	}
	var report TriageAgentReport
	if err := yaml.Unmarshal(raw, &report); err != nil {
		return TriageAgentReport{}, true, err
	}
	switch report.Verdict {
	case triageAgentSettled:
	case triageAgentEscalate:
		if strings.TrimSpace(report.Question) == "" {
			return report, true, errors.New("an escalate names no question for the orch")
		}
	default:
		return report, true, fmt.Errorf("the verdict %q is neither %s nor %s", report.Verdict, triageAgentSettled, triageAgentEscalate)
	}
	if strings.TrimSpace(report.Why) == "" {
		return report, true, errors.New("the report names no why")
	}
	for slug, outcome := range report.Notes {
		if !slices.Contains(listing, slug) {
			return report, true, fmt.Errorf("the report names the note %q, which its line did not list", slug)
		}
		outcome = strings.TrimSpace(outcome)
		task := strings.HasPrefix(outcome, triageOutcomeTask) && strings.TrimSpace(strings.TrimPrefix(outcome, triageOutcomeTask)) != ""
		if !task && !slices.Contains([]string{triageOutcomeSkipped, triageOutcomeWaits, triageOutcomeGone}, outcome) {
			return report, true, fmt.Errorf("the note %q has the outcome %q, which is none of `task <slug>`, %s, %s or %s",
				slug, outcome, triageOutcomeSkipped, triageOutcomeWaits, triageOutcomeGone)
		}
	}
	return report, true, nil
}

// settleTriageAgent ends a settled agent: the line's notes enter the triage memory and the triage record goes.
// Its call is then recorded as one lym-settle event with the agent's strand as actor.
// The event goes to the batched report while the dobby's beam.orch_wake_batched lists lym-settle.
// Otherwise, or when the batched append fails, a `[dobby triage-agent]` line names the call to the orch at once.
// The event then records a wake when that line was sent, and stays batched when it was not.
// Where the agent releases the tasks it makes, the call also names the tasks the board reads as released.
// It asks the orch nothing.
func (d *daemon) settleTriageAgent(ctx context.Context, now time.Time, agent triageagent.Record, report TriageAgentReport) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		markTriageListed(&s.Triage, agent)
		return nil
	})
	if err == nil {
		err = triageagent.Remove(d.geom.TriageRecord)
	}
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "record the triage agent's settle", err)
		return
	}
	stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "", nil)
	what := triageSettleText(agent.Listing, report.Notes)
	if agent.Releases {
		if released, read := d.triageTasksReleased(agent.Listing, report.Notes); read {
			what += "; tasks released: " + listOrNone(codeSpans(released))
		} else {
			what += "; tasks released: the board did not read"
		}
	}
	d.logLine(now, what)
	draft := hubevents.Draft{
		Actor: agent.Strand, Kind: hubevents.KindSettle, What: what, Why: report.Why,
		Class: hubevents.ClassLymSettle, Beam: d.geom.WorktreeName,
	}
	line := triageAgentLinePrefix + what + ": " + oneLine(report.Why)
	if d.deps.RecordEvents != nil && d.deliversBatched(hubevents.ClassLymSettle) {
		batched := draft
		batched.Delivery = hubevents.DeliveryBatched
		if d.deps.RecordEvents(batched) == nil {
			return
		}
	}
	draft.Delivery = hubevents.DeliveryWake
	if err := d.postTriageConclusion(ctx, line, agent.Level); err != nil {
		logger.Warn("dobbyengine: the line of a triage line an agent settled did not reach the orch", "worktree", d.geom.WorktreeName, "error", err)
		draft.Delivery = hubevents.DeliveryBatched
	}
	if d.deps.RecordEvents != nil {
		_ = d.deps.RecordEvents(draft)
	}
}

// triageSettleText words the outcomes a settled report gives the notes of listing:
// each task made with its notes, each note skipped, each note waiting and each note gone.
// A listed note the report gives no outcome counts as waiting.
func triageSettleText(listing []string, outcomes map[string]string) string {
	order, made := triageTasksMade(listing, outcomes)
	var skipped, waiting, gone []string
	for _, slug := range listing {
		outcome := strings.TrimSpace(outcomes[slug])
		switch {
		case strings.HasPrefix(outcome, triageOutcomeTask):
		case outcome == triageOutcomeSkipped:
			skipped = append(skipped, slug)
		case outcome == triageOutcomeGone:
			gone = append(gone, slug)
		default:
			waiting = append(waiting, slug)
		}
	}
	tasks := make([]string, len(order))
	for i, task := range order {
		tasks[i] = fmt.Sprintf("`%s` (%s)", task, strings.Join(codeSpans(made[task]), ", "))
	}
	return fmt.Sprintf("the triage agent settled its line: tasks made: %s; notes skipped: %s; notes waiting: %s; notes gone: %s",
		listOrNone(tasks), listOrNone(codeSpans(skipped)), listOrNone(codeSpans(waiting)), listOrNone(codeSpans(gone)))
}

// triageTasksReleased returns the tasks outcomes puts the notes of listing in that the board reads as released.
// A task reads as released once its status is no longer draft.
// read reports whether the board read, which it does not with a nil Deps.Tasks or on a failed read.
// A failed read is logged.
func (d *daemon) triageTasksReleased(listing []string, outcomes map[string]string) (released []string, read bool) {
	if d.deps.Tasks == nil {
		return nil, false
	}
	entries, err := d.deps.Tasks()
	if err != nil {
		logger.Warn("dobbyengine: the board did not read for the tasks a triage agent released", "worktree", d.geom.WorktreeName, "error", err)
		return nil, false
	}
	tasks, _ := triageTasksMade(listing, outcomes)
	for _, task := range tasks {
		at := slices.IndexFunc(entries, func(entry TaskView) bool { return entry.Slug == task })
		if at >= 0 && entries[at].Kind == boardengine.KindTask && !readsDraft(entries[at]) {
			released = append(released, task)
		}
	}
	return released, true
}

// readsDraft reports whether the board reads entry as a draft.
func readsDraft(entry TaskView) bool {
	return entry.Status != nil && *entry.Status == boardengine.StatusDraft
}

// triageTasksMade groups the notes of listing by the task outcomes puts each in.
// It orders the tasks as their first notes are listed.
func triageTasksMade(listing []string, outcomes map[string]string) (order []string, made map[string][]string) {
	made = map[string][]string{}
	for _, slug := range listing {
		task, ok := strings.CutPrefix(strings.TrimSpace(outcomes[slug]), triageOutcomeTask)
		if !ok {
			continue
		}
		task = strings.TrimSpace(task)
		if _, named := made[task]; !named {
			order = append(order, task)
		}
		made[task] = append(made[task], slug)
	}
	return order, made
}

// oweTriageHandOn records on the triage record that the line of agent goes on to the orch with reason.
// It then tries the hand-on at once.
// The reason is stored before the mail, so a mail that fails is tried again on every later tick.
func (d *daemon) oweTriageHandOn(ctx context.Context, now time.Time, agent triageagent.Record, reason string) {
	agent.HandOn = oneLine(reason)
	err := triageagent.Update(d.geom.TriageRecord, agent.StrandGUID, func(record *triageagent.Record) { record.HandOn = agent.HandOn })
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "record the triage agent's hand-on", err)
		return
	}
	d.logLine(now, "triage agent ended without settling its line: "+agent.HandOn)
	d.postTriageHandOn(ctx, now, agent)
}

// postTriageHandOn mails the line agent owes the orch, rendered over the board as it reads now.
// While the autonomy module runs, the module is handed the line and mails it.
// It records the mail as a triage event.
// Once mailed, the triage record marks it so, so no retry or restart mails it twice.
// The line's notes then enter the triage memory and the triage record goes, so the next line starts an agent.
// A write that fails after the mail is tried again on the next tick without mailing the line twice.
func (d *daemon) postTriageHandOn(ctx context.Context, now time.Time, agent triageagent.Record) {
	if !agent.Mailed && d.triageHandOnPostedStrand != agent.StrandGUID {
		line, err := d.triageHandOnLine(agent, now)
		if err != nil {
			stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "read the board for the triage agent's hand-on", err)
			return
		}
		if err := d.postTriageConclusion(ctx, line, agent.Level); err != nil {
			stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "post the triage agent's hand-on", err)
			return
		}
		d.triageHandOnPostedStrand = agent.StrandGUID
		d.recordEvent(hubevents.KindTriage, "", eventText(line))
		err = triageagent.Update(d.geom.TriageRecord, agent.StrandGUID, func(record *triageagent.Record) { record.Mailed = true })
		if err != nil {
			stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "mark the triage agent's hand-on mailed", err)
			return
		}
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		markTriageListed(&s.Triage, agent)
		return nil
	})
	if err == nil {
		err = triageagent.Remove(d.geom.TriageRecord)
	}
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "record the triage agent's hand-on", err)
		return
	}
	d.triageHandOnPostedStrand = ""
	stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "", nil)
	d.logLine(now, fmt.Sprintf("triage agent's line handed on at %s: %s", agent.Level, agent.HandOn))
}

// triageHandOnLine renders the line agent hands on.
// It is the `[dobby triage]` line of the notes the module takes, over the listed notes still covered.
// Each keeps its new and due marks.
// The line of an agent that took a sweep line is that sweep line over the listed notes still notes.
// It ends with the tasks the agent made and the notes it removed, read from the board against the listing.
// Where the agent held the release write, it asks for the release of each task the agent left a draft.
// It then also names the waits of each listed note still covered.
// While a task is left a draft, it names those of each removed note too, which a bundle may have folded in.
// The agent's question or reason closes it.
func (d *daemon) triageHandOnLine(agent triageagent.Record, now time.Time) (string, error) {
	board, err := d.deps.Triage.Notes()
	if err != nil {
		return "", err
	}
	var listed []NoteView
	for _, note := range board {
		if note.ParentBeam == d.geom.Slug && slices.Contains(agent.Listing, note.Slug) && (agent.Sweep || note.covered()) {
			listed = append(listed, note)
		}
	}
	made, drafts, removed, err := d.triageAgentBoardWrites(agent.Listing)
	if err != nil {
		return "", err
	}
	line := triageLine(true, listed, agent.New, agent.Due, now)
	if agent.Sweep {
		line = sweepLine(listed, now)
	}
	release := ""
	if agent.Releases && len(made) > 0 {
		// With no note left, the line's own ask to release none would contradict the ask below.
		if len(listed) == 0 {
			line = triageLinePrefix + "no listed note is left to bundle"
		}
		var items []string
		for _, slug := range drafts {
			items = append(items, "`"+slug+"`"+agent.Waits[slug])
		}
		// The line's own items no longer word a wait on a task the agent made, so a note still listed repeats its stored waits.
		for _, note := range listed {
			if waits := agent.Waits[note.Slug]; waits != "" && !slices.Contains(made, note.Slug) {
				items = append(items, "the note `"+note.Slug+"`"+waits)
			}
		}
		for _, slug := range removed {
			if waits := agent.Waits[slug]; waits != "" && len(drafts) > 0 {
				items = append(items, "the removed note `"+slug+"`"+waits)
			}
		}
		if len(items) > 0 {
			release = releaseClause(items)
		}
	}
	return fmt.Sprintf("%s; the triage agent made the tasks %s and removed the notes %s%s; %s",
		line, listOrNone(codeSpans(made)), listOrNone(codeSpans(removed)), release, agent.HandOn), nil
}

// triageAgentBoardWrites reads from the board which notes of listing are now tasks and which the board no longer holds.
// drafts holds the tasks of made that are still drafts.
// A nil Deps.Tasks reads none of them.
func (d *daemon) triageAgentBoardWrites(listing []string) (made, drafts, removed []string, err error) {
	if d.deps.Tasks == nil {
		return nil, nil, nil, nil
	}
	entries, err := d.deps.Tasks()
	if err != nil {
		return nil, nil, nil, err
	}
	for _, slug := range listing {
		at := slices.IndexFunc(entries, func(entry TaskView) bool { return entry.Slug == slug })
		switch {
		case at < 0:
			removed = append(removed, slug)
		case entries[at].Kind == boardengine.KindTask:
			made = append(made, slug)
			if readsDraft(entries[at]) {
				drafts = append(drafts, slug)
			}
		}
	}
	return made, drafts, removed, nil
}

// markTriageListed records the notes the line of agent marked new as seen and no longer held,
// and the notes it marked due as listed due.
// The notes of a sweep line are recorded as swept at the agent's start instead.
func markTriageListed(memory *TriageState, agent triageagent.Record) {
	if agent.Sweep {
		markSwept(memory, agent.Listing, agent.Started)
		return
	}
	markListed(memory, agent.New, agent.Due)
}

// markListed records the notes of fresh as seen and no longer held, and the notes of due as listed due.
func markListed(memory *TriageState, fresh, due []string) {
	for _, slug := range fresh {
		if !slices.Contains(memory.Seen, slug) {
			memory.Seen = append(memory.Seen, slug)
		}
	}
	memory.Held = slices.DeleteFunc(memory.Held, func(slug string) bool { return slices.Contains(fresh, slug) })
	for _, slug := range due {
		if !slices.Contains(memory.DueListed, slug) {
			memory.DueListed = append(memory.DueListed, slug)
		}
	}
}

// markSwept records the notes of slugs as swept at at.
func markSwept(memory *TriageState, slugs []string, at time.Time) {
	if memory.SweptAt == nil {
		memory.SweptAt = map[string]time.Time{}
	}
	for _, slug := range slugs {
		memory.SweptAt[slug] = at
	}
}

// endTriageAgent marks the triage record of agent ended, so the board refuses any later write of the strand.
// It then stops the strand.
// It reports whether the record was marked; a failure is logged once per episode and the next tick tries again.
// A strand that does not stop is logged, since it ends on its own at its timeout.
func (d *daemon) endTriageAgent(agent triageagent.Record) bool {
	err := triageagent.Update(d.geom.TriageRecord, agent.StrandGUID, func(record *triageagent.Record) { record.Ended = true })
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "mark the triage agent ended", err)
		return false
	}
	if err := d.deps.Triage.Agent.Shuttle.StopStrand(agent.StrandGUID); err != nil {
		logger.Warn("dobbyengine: a triage agent's strand did not stop", "worktree", d.geom.WorktreeName, "strand", agent.StrandGUID, "error", err)
	}
	return true
}

// TriageNote returns note as the item of a triage line words it.
func (note NoteView) TriageNote() triageagent.Note {
	return triageagent.Note{
		Slug: note.Slug, Handle: note.Handle, Created: note.Created, Labels: note.Labels, TriageTypes: note.Triage.Types,
		ModuleLabels: note.ModuleLabels, Touches: note.Touches, ModuleWaits: note.ModuleWaits,
	}
}

// StartLeavesOut returns why a triage agent's start for the dobby of beam leaves note out.
// It returns empty when the start takes the note.
// The empty beam is the prime.
// It leaves out a note under another beam and a note whose chain did not read.
// It leaves out one the note-to-task row does not give the autonomy module, at the note's own level and cell overrides.
// It also leaves out a Sketch, a parked note and a note with outsider text or a triage_skip.
// So it does a feature note the operator keeps and a note titled `Decision for <slug>:`.
func (note NoteView) StartLeavesOut(beam string) string {
	switch {
	case note.ParentBeam != beam:
		return "it is under another beam"
	case note.ChainUnread:
		return "its board chain's settings do not read"
	case !moduleActs(stopclass.ActionNoteToTask, note.Cells.Reading(note.Level, true)):
		return "the note-to-task row gives the autonomy module no step at its level"
	case note.Sketch:
		return "it is a Sketch"
	case note.Parked:
		return "it is parked"
	case note.OutsiderText:
		return "it carries outsider text"
	case note.TriageSkip != "":
		return "it carries a triage_skip"
	case note.operatorKeepsFeature():
		return "it is a feature note the operator keeps"
	case strings.HasPrefix(note.Title, decisionNoteTitlePrefix):
		return "it records a decision for a task"
	}
	return ""
}
