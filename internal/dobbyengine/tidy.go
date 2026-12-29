// tidy.go implements dobby's board-tidy step.
// It counts landings, composes the board-tidy agent's prompt and launch spec, and spawns and settles the agent.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/agentprompt"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

const (
	// BoardTidyRole is the agent-name role of the board-tidy agent's strand.
	BoardTidyRole = agentname.RoleBoardTidy
	// tidyStencilName is the registered name of the board-tidy agent's opening stencil.
	tidyStencilName = "beam-template-board-tidy"
	// tidyUpkeepStencilName is the registered name of the board-tidy prompt's step that runs the upkeep checks.
	tidyUpkeepStencilName = "beam-fragment-board-tidy-upkeep"
	// tidyNoUpkeepStencilName is the registered name of the board-tidy prompt's step that runs no upkeep checks.
	tidyNoUpkeepStencilName = "beam-fragment-board-tidy-no-upkeep"
)

// AgentShuttle starts and stops dobby's agents and names their engine.
// It also reports their waits at usage limits and whether they took their start line.
type AgentShuttle interface {
	// EngineName names the engine a launch with choice resolves to, which the prompt is rendered for.
	EngineName(choice shuttleengine.ModelChoice) (string, error)
	// Start launches spec in a fresh window and returns the new strand's GUID once the agent is running.
	Start(spec shuttleengine.Spec) (strandGUID string, err error)
	// StopStrand ends the strand guid names.
	StopStrand(guid string) error
	// UsageLimitWaitWithin reports how long the run of strand guid waited at usage limits inside the window from to.
	UsageLimitWaitWithin(guid string, from, to time.Time) (time.Duration, error)
	// LineUndelivered reads whether the start line of strand guid has started a turn, and else whether its session is idle.
	LineUndelivered(guid string) (AgentLineReading, error)
}

// NamedAgentShuttle starts and stops the agents whose records carry their strand's full agent name.
// That name is the one to compare with the name of a session acting under such a record.
type NamedAgentShuttle interface {
	AgentShuttle
	// StartNamed launches spec in a fresh window and returns the new strand's GUID and full agent name once the agent runs.
	StartNamed(spec shuttleengine.Spec) (guid, name string, err error)
}

// agentDeadline returns deadline moved later by every wait at a usage limit the agent of strand guid recorded up to now.
// A wait that cannot be read counts as none, and the read is logged.
func (d *daemon) agentDeadline(shuttle AgentShuttle, guid string, deadline, now time.Time) time.Time {
	waited, err := shuttle.UsageLimitWaitWithin(guid, time.Time{}, now)
	if err != nil {
		logger.Info("dobbyengine: an agent's usage-limit wait is unreadable; its deadline stands", "worktree", d.geom.WorktreeName, "strand", guid, "error", err)
		return deadline
	}
	return deadline.Add(waited)
}

// TidyPromptInput carries what the board-tidy stencil's markers are filled from.
type TidyPromptInput struct {
	// Landed holds the slugs landed since the last tidy.
	Landed []string
	// Waits holds the waits between tasks the agent judges.
	Waits []boardengine.CandidateWait
	// ReportPath is the one file the agent writes.
	ReportPath string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
	// UpkeepCall is the gate call of the upkeep checks the agent runs and files notes from; empty runs none.
	UpkeepCall string
}

// TidyPrompt composes the board-tidy agent's launch prompt for the engine named engine.
// The prompt is the board-tidy stencil of stencilsDir, read at call time, with its markers filled from in.
// The parent directive names in.Parent, and the edit directive is the one of engine.
// The upkeep step runs in.UpkeepCall, and a prompt with no call gets the step that runs no upkeep.
// The agent removes no note: it lists each note a landed commit did whole in its report's removal list.
func TidyPrompt(stencilsDir, engine string, in TidyPromptInput) (string, error) {
	upkeep, err := tidyUpkeepStep(stencilsDir, in.UpkeepCall)
	if err != nil {
		return "", err
	}
	directive, err := parentdirective.Directive(stencilsDir, in.Parent, false)
	if err != nil {
		return "", err
	}
	var landed, waits []string
	for _, slug := range in.Landed {
		landed = append(landed, "`"+slug+"`")
	}
	for _, wait := range in.Waits {
		waits = append(waits, fmt.Sprintf("`%s` waits on `%s`", wait.Task, wait.Dependency))
	}
	opening := agentprompt.Opening{
		StencilsDir:     stencilsDir,
		Engine:          engine,
		Stencil:         tidyStencilName,
		ParentDirective: directive,
	}
	prompt, err := agentprompt.Compose(opening, map[string]string{
		"landed":      bulletedOrNone(landed),
		"waits":       bulletedOrNone(waits),
		"report_path": in.ReportPath,
		"upkeep":      upkeep,
	})
	if err != nil {
		return "", fmt.Errorf("dobby: board-tidy prompt: %w", err)
	}
	return prompt, nil
}

// bulletedOrNone returns items as a bulleted list, and the one item none when there are none.
func bulletedOrNone(items []string) string {
	if len(items) == 0 {
		return "- none"
	}
	return "- " + strings.Join(items, "\n- ")
}

// tidyUpkeepStep returns the board-tidy prompt's upkeep step.
// The step is the upkeep fragment filled with call, or the no-upkeep fragment when call is empty.
func tidyUpkeepStep(stencilsDir, call string) (string, error) {
	name := tidyNoUpkeepStencilName
	if call != "" {
		name = tidyUpkeepStencilName
	}
	template, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return "", fmt.Errorf("dobby: board-tidy prompt: read stencil %q: %w", name, err)
	}
	values := map[string]string{}
	if call != "" {
		values["upkeep_call"] = call
	}
	filled, err := stencil.Fill(template, values)
	if err != nil {
		return "", fmt.Errorf("dobby: board-tidy prompt: fill stencil %q: %w", name, err)
	}
	return strings.TrimSpace(string(filled)), nil
}

// TidySpec composes the shuttle spec the board-tidy agent launches from.
// PromptEngine is engine, the engine the prompt was rendered for, which must be the one model resolves to.
// OutputFiles holds reportPath alone.
// ConfigRole is the board-tidy role, whose skills come from agents.yaml (role `board-tidy`).
// Segment is the coordinator, since the agent acts for the beam's driver,
// and the agent is autonomous with no parent session to message.
func TidySpec(prompt, reportPath, engine string, model shuttleengine.ModelChoice, timeout time.Duration) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RoleBoardTidy,
		OutputFiles:  []string{reportPath},
		ModelChoice:  model,
		Timeout:      timeout,
		Role:         BoardTidyRole,
		Segment:      segmentcolor.Coordinator,
	}
}

// countLandings records in the state record each landing not yet counted
// that the batten history of every run of this worktree holds.
// The first count of a record baselines it: every landing already there is marked seen and none is counted,
// so run records left from before the dobby, or a record rewritten fresh, trigger no tidy.
// While a board-tidy agent is in flight nothing is counted,
// so the record's slugs since the last tidy are exactly the agent's.
// A landing into the dobby's own beam, where it rewrites that beam's description,
// or into a root-driven beam it drives, where it can rewrite that one's, is also one to describe for that beam.
// Any other counts for the tidy alone, as does one whose run's parent does not read, which is logged.
// While the driven beams do not read, no fresh landing is counted, so a later tick counts each once they read.
// Where the dobby is given this machine's landings, one into any beam on it
// is also marked as one since the last build cache trim started.
func (d *daemon) countLandings(now time.Time) error {
	if d.deps.Landings == nil {
		return nil
	}
	landed, err := d.deps.Landings()
	if err != nil {
		return fmt.Errorf("read the landings: %w", err)
	}
	d.landed = landed
	var machineLanded []string
	if d.deps.MachineLandings != nil {
		if machineLanded, err = d.deps.MachineLandings(); err != nil {
			return fmt.Errorf("read the machine's landings: %w", err)
		}
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		if s.CountedLandings == nil {
			s.CountedLandings = map[string]bool{}
		}
		if d.deps.MachineLandings != nil {
			markMachineLandings(&s.CacheTrim, machineLanded, !s.LandingsBaselined)
		}
		if !s.LandingsBaselined {
			for _, slug := range landed {
				s.CountedLandings[slug] = true
			}
			s.LandingsBaselined = true
			return nil
		}
		if s.Tidy != nil {
			return nil
		}
		fresh := slices.DeleteFunc(slices.Clone(landed), func(slug string) bool { return s.CountedLandings[slug] })
		sort.Strings(fresh)
		var driven []string
		if len(fresh) > 0 {
			var read bool
			if driven, read = d.drivenDescribed(); !read {
				return nil
			}
		}
		for _, slug := range fresh {
			s.CountedLandings[slug] = true
			s.LandedSinceTidy = append(s.LandedSinceTidy, slug)
			beam, described := d.describedBeamOf(slug, driven)
			switch {
			case !described:
			case beam == d.geom.Slug:
				s.LandedSinceDescribe = append(s.LandedSinceDescribe, slug)
			default:
				record := s.DrivenDescribes[beam]
				record.Landed = append(record.Landed, slug)
				setDrivenDescribe(s, beam, record)
			}
		}
		return nil
	})
}

// describedBeamOf returns the beam whose description the landing of the run slug is one to describe for.
// That is the dobby's own beam when it describes it, or a beam of driven.
// driven lists the root-driven beams whose descriptions it rewrites.
// described is false for a landing into any other beam and for a run whose parent does not read, which is logged.
func (d *daemon) describedBeamOf(slug string, driven []string) (beam string, described bool) {
	describesOwn := d.describes()
	if !describesOwn && len(driven) == 0 {
		return "", false
	}
	parent, err := d.deps.RunParent(slug)
	if err != nil {
		logger.Warn("dobbyengine: a landed run's parent is unreadable; its landing is not described", "worktree", d.geom.WorktreeName, "slug", slug, "error", err)
		return "", false
	}
	if (describesOwn && parent == d.geom.Slug) || (parent != "" && slices.Contains(driven, parent)) {
		return parent, true
	}
	return "", false
}

// tidyStep spawns the board-tidy agent at every beam.board_tidy_every landings unless one is in flight.
// It also spawns it when places stand free, no released task is ready to start and a wait between tasks is new to judge.
// It also settles the agent in flight.
// A report the agent wrote is posted to the nearest live orch by path and ends the agent;
// an agent past beam.board_tidy_timeout_min is ended, and its slugs carry to the next tidy.
// An agent in flight keeps the loop out of its idle backoff.
func (d *daemon) tidyStep(ctx context.Context, now time.Time) error {
	if d.deps.TidyShuttle == nil {
		return nil
	}
	cfg, err := d.deps.LoadConfig()
	if err != nil {
		return fmt.Errorf("load beam.yaml: %w", err)
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	if current.Tidy != nil {
		waiting, err := d.settleTidy(ctx, now, current)
		d.busy = d.busy || waiting
		return err
	}
	if cfg.BoardTidyEvery == 0 {
		return nil
	}
	if len(current.LandedSinceTidy) >= cfg.BoardTidyEvery {
		list, err := d.readTidyWaits(current)
		if err != nil {
			logger.Warn("dobbyengine: the waits between tasks do not read; the board tidy judges none", "worktree", d.geom.WorktreeName, "error", err)
		}
		return d.spawnTidy(now, cfg, current.LandedSinceTidy, list)
	}
	list, due, err := d.freePlacesWait(now, cfg, current)
	if err == nil && due {
		err = d.spawnTidy(now, cfg, current.LandedSinceTidy, list)
	}
	if err != nil {
		// The next tick checks again at once, so one standing failure stays one logged episode.
		d.tidyWaitsCheckedAt = time.Time{}
	}
	return err
}

// spawnTidy starts the board-tidy agent over landed and the waits of list, and records it in the state record.
// With no landing the agent runs no upkeep checks.
// A record that cannot be written ends the agent again, so no unrecorded agent is left running.
func (d *daemon) spawnTidy(now time.Time, cfg Config, landed []string, list tidyWaitList) error {
	orch, err := d.deps.NearestOrch()
	if err != nil {
		return fmt.Errorf("read the nearest live orch: %w", err)
	}
	if err := os.MkdirAll(d.geom.TidyDir, 0o755); err != nil {
		return err
	}
	reportPath := filepath.Join(d.geom.TidyDir, now.UTC().Format("20060102T150405Z")+".md")
	engine, err := d.deps.TidyShuttle.EngineName(d.deps.TidyModel)
	if err != nil {
		return fmt.Errorf("resolve the board-tidy agent's engine: %w", err)
	}
	input := TidyPromptInput{Landed: landed, Waits: list.waits, ReportPath: reportPath, Parent: orch}
	over := fmt.Sprintf("%d waits", len(list.waits))
	if len(landed) > 0 {
		input.UpkeepCall = d.upkeepCall()
		over = fmt.Sprintf("%d landings", len(landed))
	}
	prompt, err := TidyPrompt(d.deps.StencilsDir, engine, input)
	if err != nil {
		return err
	}
	timeout := time.Duration(cfg.BoardTidyTimeoutMin) * time.Minute
	guid, err := d.deps.TidyShuttle.Start(TidySpec(prompt, reportPath, engine, d.deps.TidyModel, timeout))
	if err != nil {
		return fmt.Errorf("start the board-tidy agent: %w", err)
	}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		s.Tidy = &TidyState{StrandGUID: guid, ReportPath: reportPath, Deadline: now.Add(timeout), Waits: len(list.waits)}
		if list.memory != nil {
			s.TidyWaits = list.memory
		}
		return nil
	})
	if err != nil {
		d.stopTidyStrand(guid)
		return err
	}
	logger.Info("dobbyengine: the board-tidy agent started", "worktree", d.geom.WorktreeName, "landings", len(landed), "waits", len(list.waits), "report", reportPath)
	d.logLine(now, "board tidy started over "+over+": "+reportPath)
	return nil
}

// upkeepCall returns the upkeep checks' gate call for the board-tidy agent, empty when the dobby runs none.
// A call that does not render is logged, and the tidy runs without the upkeep checks.
func (d *daemon) upkeepCall() string {
	if d.deps.UpkeepCall == nil {
		return ""
	}
	call, err := d.deps.UpkeepCall()
	if err != nil {
		logger.Warn("dobbyengine: the upkeep gate call does not render; the board tidy runs no upkeep checks", "worktree", d.geom.WorktreeName, "error", err)
		return ""
	}
	return call
}

// settleTidy ends the agent in flight once its report exists or its deadline has passed.
// The deadline moves out by the time the agent waited at usage limits.
// Before it, an agent whose line never reached its session may be ended, and the next tick starts another.
// It reports whether an agent is still running or to be started again.
// While the autonomy module runs, the module is handed the report with every open note's reading;
// otherwise the line goes to the orch as a notice.
// The line of a tidy that gave no report goes the same way.
// A report with nothing in it for the orch or the operator goes to no one, and stands in the log alone.
// The line goes out before the state record is cleared, so a line not sent is handed or posted again on the next tick.
func (d *daemon) settleTidy(ctx context.Context, now time.Time, current State) (waiting bool, err error) {
	tidy := current.Tidy
	opening := fmt.Sprintf("board tidy after %d landings", len(current.LandedSinceTidy))
	lost := strings.Join(current.LandedSinceTidy, ", ")
	carried := "its slugs carry to the next tidy: " + lost
	if len(current.LandedSinceTidy) == 0 && tidy.Waits > 0 {
		lost = fmt.Sprintf("%d waits between tasks", tidy.Waits)
		opening, carried = "board tidy of "+lost, "the next tidy judges them"
	}
	if _, statErr := os.Stat(tidy.ReportPath); statErr == nil {
		report := opening + ": report " + tidy.ReportPath
		line := report + "; put each removal and each matter under `## Left to decide` to the operator"
		handed := autonomyengine.Line{Kind: autonomyengine.LineTidy, Text: report, ReportPath: tidy.ReportPath}
		asked, err := d.postTidyLine(ctx, line, handed)
		if err != nil {
			return false, fmt.Errorf("post the board-tidy report: %w", err)
		}
		logged := "board tidy report " + tidy.ReportPath
		if !asked {
			logged += "; not sent, since nothing in it is for the orch or the operator"
		}
		d.logLine(now, logged)
		d.stopTidyStrand(tidy.StrandGUID)
		return false, UpdateState(d.geom.StatePath, func(s *State) error {
			s.Tidy, s.LandedSinceTidy = nil, nil
			if tidy.Waits > 0 {
				for key, wait := range s.TidyWaits {
					wait.Judged = true
					s.TidyWaits[key] = wait
				}
			}
			return nil
		})
	}
	if now.Before(d.agentDeadline(d.deps.TidyShuttle, tidy.StrandGUID, tidy.Deadline, now)) {
		return true, d.restartUndeliveredTidy(now, *tidy)
	}
	d.stopTidyStrand(tidy.StrandGUID)
	line := opening + " gave no report; " + carried
	if _, err := d.postTidyLine(ctx, line, autonomyengine.Line{Kind: autonomyengine.LineTidy, Text: line}); err != nil {
		return false, fmt.Errorf("post the board-tidy timeout: %w", err)
	}
	d.logLine(now, "board tidy timed out: "+lost)
	return false, UpdateState(d.geom.StatePath, func(s *State) error {
		s.Tidy = nil
		return nil
	})
}

// restartUndeliveredTidy ends the agent of tidy when its line never reached its session.
// Its landings stay counted and its waits read as given to no agent, so another agent is due for them at once.
func (d *daemon) restartUndeliveredTidy(now time.Time, tidy TidyState) error {
	agent := lineAgent{shuttle: d.deps.TidyShuttle, guid: tidy.StrandGUID, name: "board-tidy agent " + tidy.StrandGUID}
	if !d.lineLost(now, &d.tidyLine, agent) {
		return nil
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.Tidy = nil
		if tidy.Waits > 0 {
			maps.DeleteFunc(s.TidyWaits, func(_ string, wait TidyWaitState) bool { return !wait.Judged })
		}
		return nil
	})
	if err != nil {
		return err
	}
	d.tidyWaitsCheckedAt = time.Time{}
	d.stopTidyStrand(tidy.StrandGUID)
	d.noteLineRestart(now, &d.tidyLine, agent.name)
	return nil
}

// postTidyLine sends a board-tidy line: handed to the autonomy module while it runs, and else text as a notice.
// A handed report carries every open note's reading.
// asked is false, with nothing sent, for a report that has nothing in it for the orch or the operator.
func (d *daemon) postTidyLine(ctx context.Context, text string, handed autonomyengine.Line) (asked bool, err error) {
	if !d.moduleRuns() {
		if handed.ReportPath != "" && autonomyengine.TidyReportAsksNothing(handed.ReportPath) {
			return false, nil
		}
		return true, d.deps.Notice(ctx, text)
	}
	if handed.ReportPath != "" {
		if handed.NoteReadings, err = d.openNoteReadings(); err != nil {
			return true, err
		}
	}
	outcome := d.deps.Module.Hand(ctx, handed)
	if outcome.Kind == autonomyengine.OutcomeNothingAsked {
		return false, nil
	}
	return true, unmailed(handed, outcome)
}

// stopTidyStrand ends the board-tidy agent's strand;
// a failure is logged, since the agent ends on its own at its timeout.
func (d *daemon) stopTidyStrand(guid string) {
	if err := d.deps.TidyShuttle.StopStrand(guid); err != nil {
		logger.Warn("dobbyengine: the board-tidy agent's strand did not stop", "worktree", d.geom.WorktreeName, "strand", guid, "error", err)
	}
}
