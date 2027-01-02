// agent.go starts the triage agent through a shuttle.
// It holds the agent's board writes as its prompt words them, its prompt, its launch spec and its start.

package triageagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/agentprompt"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	// Role is the agent-name role of a triage agent's strand.
	Role = agentname.RoleTriage
	// ReportFile is the file in a triage agent's attempt directory that the agent writes its report to.
	ReportFile = "report.yaml"
	// stencilName is the registered name of the triage agent's opening stencil.
	stencilName = "beam-template-triage-agent"
	// dirLayout names an attempt directory by its start's UTC time.
	dirLayout = "20060102T150405Z"
)

// writes are how the prompt words the triage agent's board writes, in the order it lists them.
var writes = []string{
	"A create write turns one group into a draft darn task: " +
		"kind `task` with recipe `darn`, the profile `lym board entry-types` gives it, where that is `speed`, `lean`, `light` or `solid`, " +
		"with the `lean_quotes` it asks for beside `lean`, " +
		"priority `normal`, a body, labels and the project, and naming no status, so the board drafts the task. " +
		"A note whose profile is another is left a note, reported `waits` and escalated to the orch with that profile. " +
		"A group of one note takes `lym board upsert` of that note with these fields, and keeps its title and its `depends_on`. " +
		"A bundle takes `lym board merge`, which keeps one note and folds the group's other notes into it, " +
		"its `upsert` giving the kept note these fields, a `title` that covers every note in the group, " +
		"and a `depends_on` holding every entry the group's notes' `depends_on` name. " +
		"Run `lym board merge --help` for its payload. " +
		"In `touches`, name the files the task's body names and not a directory that holds them, unless the change reaches the whole directory. " +
		"A notice that asks for files in place of a directory in `touches` is left alone, since the task is already made.",
	"A note `lym board entry-types` makes a motif task, " +
		"never a `bug` or `enhancement` note with no `motif_reason` already on it, becomes a draft motif task of its own: " +
		"a create write of that note alone, with recipe `motif` in place of `darn` and the other fields as for a darn task.",
	"A skip write sets `triage_skip` on a listed note that carries none, and changes nothing else: " +
		"`lym board upsert '{\"slug\":\"<slug>\",\"triage_skip\":\"<reason>\",\"why\":\"<why>\"}'`, the reason opening as What you do says.",
	"A mark write marks a listed note under an approved goal as one that can wait, where it carries no `goal_need`, and changes nothing else: " +
		"`lym board upsert '{\"slug\":\"<slug>\",\"goal_need\":\"can_wait\",\"why\":\"<why>\"}'`. Report the note `waits`.",
}

// ReleaseWrite is how the prompt words the release write, open where the agent releases the tasks it makes.
const ReleaseWrite = "A release write releases a task you made, once it is made, " +
	"your bug tasks before your enhancement tasks, since a task you released takes no further wait from you, " +
	"unless it carries the `feature` label and stands under no approved goal, or its body records an operator hold. " +
	"`lym board goal <slug>` of the task prints the approved goal it stands under, and is an error when there is none. " +
	"First set the task's `depends_on` with `lym board set-deps '{\"slug\":\"<slug>\",\"depends_on\":[...],\"why\":\"<why>\"}'`: " +
	"every entry its notes' `depends_on` name and every wait its notes' items above name, " +
	"less a task it bundles itself and a wait on the task made from a note that became no task, " +
	"a wait on a note folded into a bundle naming the bundle's task, " +
	"and the chain each notice of your board writes asks for, less a wait that would close a cycle. " +
	"Where your task is a bug and one of those waits, from a note's item or a notice's chain, " +
	"rests only on overlap with an enhancement no run holds, the wait goes the way `lym board entry-types` gives it: " +
	"leave the enhancement out of your task's `depends_on` and add your task to the enhancement's instead. " +
	"Then, for each task a note's item says its task is to be waited on by, add your task to that task's `depends_on`, " +
	"read with `lym board get` and passed whole; where a run holds that task by now, have your task wait on it instead. " +
	"In both, leave out a wait that would close a cycle. " +
	"Then release it with `lym board set-status '{\"slug\":\"<slug>\",\"status\":null,\"why\":\"<why>\"}'`."

// PromptInput carries what the triage agent stencil's markers are filled from.
type PromptInput struct {
	// Notes is the line's listing, one markdown list item per note with its handle, slug, labels, age and marks.
	Notes string
	// Writes are the agent's board writes, one markdown list item each.
	Writes string
	// Date is the start's date, which opens the reason of a skip.
	Date string
	// ReportPath is the one file the agent writes.
	ReportPath string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
}

// Prompt composes a triage agent's launch prompt for the engine named engine,
// from the triage agent stencil in stencilsDir as it stands at call time, with its markers filled from in.
// The hand-back parent directive names in.Parent, since the report file is the agent's channel to the orch.
func Prompt(stencilsDir, engine string, in PromptInput) (string, error) {
	directive, err := parentdirective.HandBack(stencilsDir, in.Parent)
	if err != nil {
		return "", err
	}
	opening := agentprompt.Opening{
		StencilsDir:     stencilsDir,
		Engine:          engine,
		Stencil:         stencilName,
		ParentDirective: directive,
	}
	prompt, err := agentprompt.Compose(opening, map[string]string{
		"notes":       in.Notes,
		"writes":      in.Writes,
		"date":        in.Date,
		"report_path": in.ReportPath,
	})
	if err != nil {
		return "", fmt.Errorf("triageagent: %w", err)
	}
	return prompt, nil
}

// Spec composes the shuttle spec a triage agent launches from, with reportPath as its only output file.
// engine is the engine the prompt was rendered for, and must be the one model resolves to.
// The spec takes the triage config role, and the coordinator segment since the agent acts for the orch;
// the session is autonomous and its context is not capped.
func Spec(prompt, reportPath, engine string, model shuttleengine.ModelChoice, timeout time.Duration) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RoleTriage,
		OutputFiles:  []string{reportPath},
		ModelChoice:  model,
		Timeout:      timeout,
		Role:         Role,
		Segment:      segmentcolor.Coordinator,
	}
}

// Shuttle starts and stops the triage agent's strand.
type Shuttle interface {
	// EngineName names the engine a launch with choice resolves to, which the prompt is rendered for.
	EngineName(choice shuttleengine.ModelChoice) (string, error)
	// StartNamed launches spec in a fresh window and returns its strand's GUID and full agent name once the agent runs.
	StartNamed(spec shuttleengine.Spec) (guid, name string, err error)
	// StopStrand ends the strand guid names.
	StopStrand(guid string) error
}

// StartRequest is what Start launches the triage agent with.
type StartRequest struct {
	// RecordPath is the triage record's path.
	RecordPath string
	// AttemptsDir holds one attempt directory per start, named by the start's UTC time.
	AttemptsDir string
	// StencilsDir is the directory the stencils are read from.
	StencilsDir string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
	// Model is the model choice the agent launches on, and Timeout bounds its run before its waits at a usage limit.
	Model   shuttleengine.ModelChoice
	Timeout time.Duration
	// Starter is who starts the agent: the caller's agent name, or the operator.
	Starter string
	// Level is the autonomy level of the line.
	Level stopclass.Level
	// Notes are the notes the agent works, New and Due the slugs the line marks new and due.
	Notes []Note
	New   []string
	Due   []string
	// Sweep marks a sweep line, whose notes triage did not take.
	Sweep bool
	// Releases opens the release write to the agent.
	Releases bool
	// Now is the start's time.
	Now time.Time
}

// StandsError is the refusal of a start while a triage record stands, whatever its strand's state.
// A record that stands may owe the orch its hand-on, which a new record would overwrite.
type StandsError struct {
	// Record is the record that stands.
	Record Record
}

// Error names the agent the standing record names.
func (e *StandsError) Error() string {
	return fmt.Sprintf("the triage agent %s, started at %s, still stands on the triage record, and one triage agent stands at a time",
		e.Record.Strand, e.Record.Started.UTC().Format(time.RFC3339))
}

// Start launches the triage agent over req.Notes and writes its record.
// A board write of the strand waits until the record stands,
// and a second start waits and then finds the first agent.
// It refuses with a *StandsError while any record stands.
// A record that does not decode refuses with an error wrapping state.ErrDecode.
// The prompt opens the release write, and words each note's waits, where req.Releases is set.
// A record that cannot be written ends the agent again, so no agent works the board unrecorded.
func Start(shuttle Shuttle, req StartRequest) (Record, error) {
	if len(req.Notes) == 0 {
		return Record{}, errors.New("triageagent: no note to take, so no triage agent starts")
	}
	var lines []string
	for _, how := range writes {
		lines = append(lines, "- "+how)
	}
	if req.Releases {
		lines = append(lines, "- "+ReleaseWrite)
	}
	engine, err := shuttle.EngineName(req.Model)
	if err != nil {
		return Record{}, fmt.Errorf("resolve the triage agent's engine: %w", err)
	}
	record := Record{
		Starter: req.Starter, Level: req.Level, New: slices.Clone(req.New), Due: slices.Clone(req.Due), Sweep: req.Sweep,
		Dir: filepath.Join(req.AttemptsDir, req.Now.UTC().Format(dirLayout)), Started: req.Now, Deadline: req.Now.Add(req.Timeout),
		Releases: req.Releases,
	}
	for _, note := range req.Notes {
		record.Listing = append(record.Listing, note.Slug)
	}
	if req.Releases {
		record.Waits = NoteWaits(req.Notes)
	}
	prompt, err := Prompt(req.StencilsDir, engine, PromptInput{
		Notes: "- " + strings.Join(Items(req.Notes, req.New, req.Due, req.Now, req.Releases), "\n- "), Writes: strings.Join(lines, "\n"),
		Date: req.Now.UTC().Format(time.DateOnly), ReportPath: record.ReportPath(), Parent: req.Parent,
	})
	if err != nil {
		return Record{}, err
	}
	err = state.UpdateJSON(req.RecordPath, lockPath(req.RecordPath), func(current Record, found bool) (Record, error) {
		if found {
			return current, &StandsError{Record: current}
		}
		// A directory left by an agent started in the same second holds its report, which this agent must not be read as.
		if err := os.RemoveAll(record.Dir); err != nil {
			return current, err
		}
		if err := os.MkdirAll(record.Dir, 0o755); err != nil {
			return current, err
		}
		guid, name, err := shuttle.StartNamed(Spec(prompt, record.ReportPath(), engine, req.Model, req.Timeout))
		if err != nil {
			return current, fmt.Errorf("start the triage agent: %w", err)
		}
		record.StrandGUID, record.Strand = guid, name
		return record, nil
	})
	if err != nil && record.StrandGUID != "" {
		if stopErr := shuttle.StopStrand(record.StrandGUID); stopErr != nil {
			logger.Warn("triageagent: the triage agent's strand did not stop", "strand", record.StrandGUID, "error", stopErr)
		}
		return Record{}, fmt.Errorf("record the triage agent %s, now ended again: %w", record.Strand, err)
	}
	if err != nil {
		return Record{}, err
	}
	return record, nil
}
