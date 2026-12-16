// triageagent.go implements the dobby's triage agent, a cold agent that takes a `[dobby triage]` line at full autonomy.
// It also concludes the agent: a settled report records a lym-settle event with the agent as actor.
// An escalate, a report that does not read or the deadline owes the orch the line, posted until it posts.

package dobbyengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	// TriageAgentRole is the agent-name role of a triage agent's strand.
	TriageAgentRole = agentname.RoleTriage
	// triageAgentStencilName is the registered name of the triage agent's opening stencil.
	triageAgentStencilName = "beam-template-triage-agent"
	// triageAgentReportFile is the file in a triage agent's attempt directory that the agent writes its report to.
	triageAgentReportFile = "report.yaml"
	// triageAgentLinePrefix opens the line the orch gets for a triage line an agent settled while lym settles wake it.
	triageAgentLinePrefix = "[dobby triage-agent] "
	// triageAgentDirLayout names an attempt directory by its start's UTC time.
	triageAgentDirLayout = "20060102T150405Z"
)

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

// triageAgentWrite is one board write a triage agent may make:
// the settlement-table row that opens it and how the prompt words it.
type triageAgentWrite struct {
	action stopclass.Action
	how    string
}

// triageAgentWrites are the triage agent's board writes, in the order the prompt lists them.
var triageAgentWrites = []triageAgentWrite{
	{stopclass.ActionTriageAgentDarn, "A create write turns one group into a draft darn task: " +
		"kind `task` with recipe `darn`, profile `light` for a group of one note or `solid` for a bundle, " +
		"priority `normal`, a body, labels and the project, and naming no status, so the board drafts the task. " +
		"A group of one note takes `lym board upsert` of that note with these fields, and keeps its title and its `depends_on`. " +
		"A bundle takes `lym board merge`, which keeps one note and folds the group's other notes into it, " +
		"its `upsert` giving the kept note these fields, a `title` that covers every note in the group, " +
		"and a `depends_on` holding every entry the group's notes' `depends_on` name. " +
		"Run `lym board merge --help` for its payload."},
	{stopclass.ActionMotifFromNote, "A note whose work needs a Discussion before any code becomes a draft motif task of its own: " +
		"a create write of that note alone, with recipe `motif` in place of `darn` and the other fields as for a darn task."},
	{stopclass.ActionTriageAgentSkip, "A skip write sets `triage_skip` on a listed note that carries none, and changes nothing else: " +
		"`lym board upsert '{\"slug\":\"<slug>\",\"triage_skip\":\"<reason>\",\"why\":\"<why>\"}'`, the reason opening as What you do says."},
}

// triageAgentReleaseWrite is how the prompt words the release write, open where the agent releases the tasks it makes.
const triageAgentReleaseWrite = "A release write releases a task you made, once it is made, " +
	"unless it carries the `feature` label or its body records an operator hold. " +
	"First set the task's `depends_on` with `lym board set-deps '{\"slug\":\"<slug>\",\"depends_on\":[...],\"why\":\"<why>\"}'`: " +
	"every entry its notes' `depends_on` name and every wait its notes' items above name, " +
	"less a task it bundles itself and a wait on the task made from a note that became no task, " +
	"a wait on a note folded into a bundle naming the bundle's task, " +
	"and the chain each notice of your board writes asks for, less a wait that would close a cycle. " +
	"Then release it with `lym board set-status '{\"slug\":\"<slug>\",\"status\":null,\"why\":\"<why>\"}'`."

// TriageAgentDeps are the seams of the triage agent, which the hub wiring gives to every dobby.
// A nil Shuttle or Resolve starts no triage agent, and every `[dobby triage]` line goes to the orch as before.
type TriageAgentDeps struct {
	// Shuttle starts and stops the triage agents.
	Shuttle TriageAgentShuttle
	// Resolve resolves beam.triage_agent's model-spec to the model choice a triage agent launches with.
	Resolve func(spec string) (shuttleengine.ModelChoice, error)
}

// TriageAgentShuttle starts and stops the triage agents, naming the strand each start launches.
// The triage record carries that name, which the board compares with a writing session's name.
type TriageAgentShuttle interface {
	AgentShuttle
	// StartNamed launches spec in a fresh window and returns the new strand's GUID and full agent name once the agent runs.
	StartNamed(spec shuttleengine.Spec) (guid, name string, err error)
}

// TriageAgentState is the triage agent in flight, or one whose line still owes the orch its hand-on.
// The state record keeps it, so a restarted dobby concludes it.
type TriageAgentState struct {
	// StrandGUID is the agent's strand, and Strand its full agent name.
	StrandGUID string `json:"strand_guid"`
	Strand     string `json:"strand"`
	// Level is the autonomy level of the line the agent took, at which its settle is delivered and its hand-on posted.
	Level AutonomyLevel `json:"level"`
	// Listing holds the slugs of the notes the line listed, New those it marked new and Due those it marked due.
	Listing []string `json:"listing"`
	New     []string `json:"new,omitempty"`
	Due     []string `json:"due,omitempty"`
	// Dir is the agent's attempt directory, which holds its report.
	Dir string `json:"dir"`
	// Started is when the agent started.
	Started time.Time `json:"started,omitzero"`
	// Deadline is when the agent is due to have written its report, before its waits at a usage limit move it.
	Deadline time.Time `json:"deadline"`
	// HandOn is why the line goes on to the orch once the agent ended without settling it; empty while none is owed.
	HandOn string `json:"hand_on,omitempty"`
	// Sweep reports that the agent took a sweep line, whose notes triage did not take, rather than a triage line.
	Sweep bool `json:"sweep,omitempty"`
	// Releases reports that the agent releases the tasks it makes, through the release write, in the step that makes them.
	Releases bool `json:"releases,omitempty"`
	// Waits words, for each listed note's slug, what its task waits on before that release, as read at the agent's start;
	// a hand-on names them to the orch.
	// The notes the agent makes into tasks are no longer read as notes once it ends.
	Waits map[string]string `json:"waits,omitempty"`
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

// TriageAgentPromptInput carries what the triage agent stencil's markers are filled from.
type TriageAgentPromptInput struct {
	// Notes is the line's listing, one markdown list item per note with its handle, slug, labels, age and marks.
	Notes string
	// Writes are the board writes the settlement table opened, one markdown list item each.
	Writes string
	// Date is the start's date, which opens the reason of a skip.
	Date string
	// ReportPath is the one file the agent writes.
	ReportPath string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
}

// TriageAgentPrompt composes a triage agent's launch prompt for the engine named engine.
// It reads the triage agent stencil from stencilsDir at call time and fills its markers from in.
// The hand-back parent directive names in.Parent, since the report file is the agent's channel to the orch.
// A stencil read or fill error is returned wrapped with the stencil's name.
func TriageAgentPrompt(stencilsDir, engine string, in TriageAgentPromptInput) (string, error) {
	directive, err := parentdirective.HandBack(stencilsDir, in.Parent)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.Read(stencilsDir, triageAgentStencilName)
	if err != nil {
		return "", fmt.Errorf("dobby: triage agent prompt: read stencil %q: %w", triageAgentStencilName, err)
	}
	filled, err := stencil.Fill(template, map[string]string{
		"notes":                    in.Notes,
		"writes":                   in.Writes,
		"date":                     in.Date,
		"report_path":              in.ReportPath,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("dobby: triage agent prompt: fill stencil %q: %w", triageAgentStencilName, err)
	}
	return string(filled), nil
}

// TriageAgentSpec composes the shuttle spec a triage agent launches from.
// PromptEngine is engine, the engine the prompt was rendered for, which must be the one model resolves to.
// OutputFiles holds reportPath alone, and ConfigRole is the triage role, whose skills come from agents.yaml.
// Segment is the coordinator, since the agent acts for the orch; the session is autonomous and its context is not capped.
func TriageAgentSpec(prompt, reportPath, engine string, model shuttleengine.ModelChoice, timeout time.Duration) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RoleTriage,
		OutputFiles:  []string{reportPath},
		ModelChoice:  model,
		Timeout:      timeout,
		Role:         TriageAgentRole,
		Segment:      segmentcolor.Coordinator,
	}
}

// triageAgentTakes reports whether a line at level goes to a triage agent in place of the orch:
// the agent's seams are wired and the settlement table's triage-agent-start row answers lym at level.
func (d *daemon) triageAgentTakes(level AutonomyLevel) bool {
	seams := d.deps.Triage.Agent
	return seams.Shuttle != nil && seams.Resolve != nil && lymActs(stopclass.ActionTriageAgentStart, level)
}

// startTriageAgent launches a triage agent on the line of level over listed, fresh and due being its new and due marks.
// sweep marks a sweep line, whose notes triage did not take.
// It reads beam.triage_agent and beam.triage_agent_timeout_min from the dobby's own beam.yaml at each start.
// The release write opens where the agent makes tasks and triageReleases answers true for listed.
// The prompt then opens it and words each note's waits, and the triage record opens it to the board.
// It writes the triage record naming the agent's strand under the record's lock, held from before the launch,
// so a board write of the agent waits until its record stands.
// A failure leaves no agent running and no record standing, and the caller posts the line to the orch.
func (d *daemon) startTriageAgent(now time.Time, level AutonomyLevel, listed []NoteView, fresh, due []string, sweep bool) error {
	seams := d.deps.Triage.Agent
	var writes []string
	for _, write := range triageAgentWrites {
		if lymActs(write.action, level) {
			writes = append(writes, "- "+write.how)
		}
	}
	if len(writes) == 0 {
		return fmt.Errorf("the settlement table opens no board write to a triage agent at %s", level)
	}
	releases := lymActs(stopclass.ActionTriageAgentDarn, level) && triageReleases(listed)
	if releases {
		writes = append(writes, "- "+triageAgentReleaseWrite)
	}
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		return fmt.Errorf("load beam.yaml for the triage agent's model: %w", err)
	}
	choice, err := seams.Resolve(cfg.TriageAgent)
	if err != nil {
		return fmt.Errorf("resolve the triage agent's model %q: %w", cfg.TriageAgent, err)
	}
	engine, err := seams.Shuttle.EngineName(choice)
	if err != nil {
		return fmt.Errorf("resolve the triage agent's engine: %w", err)
	}
	orch := ""
	if d.deps.NearestOrch != nil {
		if orch, err = d.deps.NearestOrch(); err != nil {
			return fmt.Errorf("read the nearest live orch: %w", err)
		}
	}
	dir := filepath.Join(d.geom.TriageAgentDir, now.UTC().Format(triageAgentDirLayout))
	// A directory left by an agent started in the same second holds its report, which this agent must not be read as.
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	reportPath := filepath.Join(dir, triageAgentReportFile)
	prompt, err := TriageAgentPrompt(d.deps.StencilsDir, engine, TriageAgentPromptInput{
		Notes: "- " + strings.Join(triageItems(listed, fresh, due, now, releases), "\n- "), Writes: strings.Join(writes, "\n"),
		Date: now.UTC().Format(time.DateOnly), ReportPath: reportPath, Parent: orch,
	})
	if err != nil {
		return err
	}
	timeout := time.Duration(cfg.TriageAgentTimeoutMin) * time.Minute
	agent := TriageAgentState{Level: level, New: slices.Clone(fresh), Due: slices.Clone(due), Dir: dir, Started: now, Deadline: now.Add(timeout), Sweep: sweep}
	for _, note := range listed {
		agent.Listing = append(agent.Listing, note.Slug)
	}
	if releases {
		agent.Releases, agent.Waits = true, noteWaits(listed)
	}
	// The state record holds no agent, so a record that stands is a crashed or reverted dobby's, or one that does not decode.
	if err := boardengine.RemoveTriageRecord(d.geom.TriageRecord); err != nil {
		return err
	}
	err = boardengine.StartTriageRecord(d.geom.TriageRecord, func() (boardengine.TriageRecord, error) {
		guid, name, err := seams.Shuttle.StartNamed(TriageAgentSpec(prompt, reportPath, engine, choice, timeout))
		if err != nil {
			return boardengine.TriageRecord{}, fmt.Errorf("start the triage agent: %w", err)
		}
		agent.StrandGUID, agent.Strand = guid, name
		return boardengine.TriageRecord{Strand: name, Listing: agent.Listing, Releases: agent.Releases}, nil
	})
	if err == nil {
		err = UpdateState(d.geom.StatePath, func(s *State) error {
			s.TriageAgent = &agent
			return nil
		})
	}
	if err != nil {
		if agent.StrandGUID != "" {
			d.endTriageAgent(agent)
		}
		return err
	}
	logger.Info("dobbyengine: a triage agent started", "worktree", d.geom.WorktreeName, "strand", agent.Strand, "notes", agent.Listing)
	return nil
}

// concludeTriageAgent concludes the triage agent the state record holds.
// It concludes the agent on the tick its report reads, or once its deadline has passed.
// The agent's waits at a usage limit move the deadline out.
// A report caught mid-write may not read, so one that does not read concludes the agent only at the deadline.
// An agent that owes the orch its line tries the hand-on again.
// A failure is logged once per episode, and the next tick tries again.
func (d *daemon) concludeTriageAgent(ctx context.Context, now time.Time) {
	if d.deps.Triage.Agent.Shuttle == nil || d.deps.Triage.Notes == nil {
		return
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "read the state record for the triage agent", err)
		return
	}
	agent := current.TriageAgent
	if agent == nil {
		return
	}
	if agent.HandOn != "" {
		d.postTriageHandOn(ctx, now, *agent)
		return
	}
	report, written, err := readTriageAgentReport(filepath.Join(agent.Dir, triageAgentReportFile), agent.Listing)
	switch {
	case written && err == nil && report.Verdict == triageAgentSettled:
		d.endTriageAgent(*agent)
		d.settleTriageAgent(ctx, now, *agent, report)
	case written && err == nil:
		d.endTriageAgent(*agent)
		d.oweTriageHandOn(ctx, now, *agent, "the triage agent escalated: "+report.Question)
	case now.Before(d.agentDeadline(d.deps.Triage.Agent.Shuttle, agent.StrandGUID, agent.Deadline, now)):
	case written:
		d.endTriageAgent(*agent)
		d.oweTriageHandOn(ctx, now, *agent, "the triage agent's report does not read: "+err.Error())
	default:
		d.endTriageAgent(*agent)
		d.oweTriageHandOn(ctx, now, *agent, "the triage agent wrote no report by its deadline")
	}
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

// settleTriageAgent ends a settled agent: the line's notes enter the triage memory and the agent leaves the state record.
// Its call is then recorded as one lym-settle event with the agent's strand as actor, delivered at the line's level:
// to the batched report while the dobby's beam.orch_wake_batched lists lym-settle there.
// Otherwise, or when the batched append fails, a `[dobby triage-agent]` line names the call to the orch at once.
// The event then records a wake when that line was sent, and stays batched when it was not.
// Where the agent releases the tasks it makes, the call also names the tasks the board reads as released.
// It asks the orch nothing.
func (d *daemon) settleTriageAgent(ctx context.Context, now time.Time, agent TriageAgentState, report TriageAgentReport) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		markTriageListed(&s.Triage, agent)
		s.TriageAgent = nil
		return nil
	})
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
	lineLevel := func() (AutonomyLevel, error) { return agent.Level, nil }
	line := triageAgentLinePrefix + what + ": " + oneLine(report.Why)
	if d.deps.RecordEvents != nil && d.deliversBatchedAt(hubevents.ClassLymSettle, lineLevel) {
		batched := draft
		batched.Delivery = hubevents.DeliveryBatched
		if d.deps.RecordEvents(batched) == nil {
			return
		}
	}
	draft.Delivery = hubevents.DeliveryWake
	if err := d.deps.Triage.Post(ctx, line, agent.Level); err != nil {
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

// oweTriageHandOn records that the line of agent goes on to the orch with reason, then tries the hand-on at once.
// The reason is stored before the post, so a post that fails is tried again on every later tick.
func (d *daemon) oweTriageHandOn(ctx context.Context, now time.Time, agent TriageAgentState, reason string) {
	agent.HandOn = oneLine(reason)
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.TriageAgent != nil && s.TriageAgent.StrandGUID == agent.StrandGUID {
			s.TriageAgent.HandOn = agent.HandOn
		}
		return nil
	})
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "record the triage agent's hand-on", err)
		return
	}
	d.logLine(now, "triage agent ended without settling its line: "+agent.HandOn)
	d.postTriageHandOn(ctx, now, agent)
}

// postTriageHandOn posts the line agent owes the orch, rendered over the board as it reads now.
// The post is recorded as a triage event.
// Once it posts, the line's notes enter the triage memory and the agent leaves the state record.
// A state update that fails after the post is tried again on the next tick without posting the line twice.
func (d *daemon) postTriageHandOn(ctx context.Context, now time.Time, agent TriageAgentState) {
	if d.triageHandOnPostedStrand != agent.StrandGUID {
		line, err := d.triageHandOnLine(agent, now)
		if err != nil {
			stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "read the board for the triage agent's hand-on", err)
			return
		}
		if err := d.deps.Triage.Post(ctx, line, agent.Level); err != nil {
			stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "post the triage agent's hand-on", err)
			return
		}
		d.triageHandOnPostedStrand = agent.StrandGUID
		d.recordEvent(hubevents.KindTriage, "", eventText(line))
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		markTriageListed(&s.Triage, agent)
		s.TriageAgent = nil
		return nil
	})
	if err != nil {
		stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "record the triage agent's hand-on", err)
		return
	}
	d.triageHandOnPostedStrand = ""
	stepFailed(&d.triageAgentFailures, d.geom.WorktreeName, "", nil)
	d.logLine(now, fmt.Sprintf("triage agent's line handed on at %s: %s", agent.Level, agent.HandOn))
}

// triageHandOnLine renders the line agent hands on.
// It is the `[dobby triage]` line of the agent's level over the listed notes still covered, with their new and due marks.
// The line of an agent that took a sweep line is that sweep line over the listed notes still notes.
// It ends with the tasks the agent made and the notes it removed, read from the board against the listing.
// Where the agent held the release write, it asks for the release of each task the agent left a draft.
// It then also names the waits of each listed note still covered.
// While a task is left a draft, it names those of each removed note too, which a bundle may have folded in.
// The agent's question or reason closes it.
func (d *daemon) triageHandOnLine(agent TriageAgentState, now time.Time) (string, error) {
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
	line := triageLine(agent.Level, listed, agent.New, agent.Due, now)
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
func markTriageListed(memory *TriageState, agent TriageAgentState) {
	if agent.Sweep {
		if memory.SweptAt == nil {
			memory.SweptAt = map[string]time.Time{}
		}
		for _, slug := range agent.Listing {
			memory.SweptAt[slug] = agent.Started
		}
		return
	}
	for _, slug := range agent.New {
		if !slices.Contains(memory.Seen, slug) {
			memory.Seen = append(memory.Seen, slug)
		}
	}
	memory.Held = slices.DeleteFunc(memory.Held, func(slug string) bool { return slices.Contains(agent.New, slug) })
	for _, slug := range agent.Due {
		if !slices.Contains(memory.DueListed, slug) {
			memory.DueListed = append(memory.DueListed, slug)
		}
	}
}

// endTriageAgent stops the strand of agent and removes the triage record.
// With the record gone, the board refuses any later write of the strand.
// A failure is logged: the strand ends on its own at its timeout.
func (d *daemon) endTriageAgent(agent TriageAgentState) {
	if err := d.deps.Triage.Agent.Shuttle.StopStrand(agent.StrandGUID); err != nil {
		logger.Warn("dobbyengine: a triage agent's strand did not stop", "worktree", d.geom.WorktreeName, "strand", agent.StrandGUID, "error", err)
	}
	if err := boardengine.RemoveTriageRecord(d.geom.TriageRecord); err != nil {
		logger.Warn("dobbyengine: the triage record was not removed", "worktree", d.geom.WorktreeName, "path", d.geom.TriageRecord, "error", err)
	}
}
