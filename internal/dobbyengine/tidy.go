// tidy.go implements dobby's board-tidy step.
// It counts landings, composes the board-tidy agent's prompt and launch spec, and spawns and settles the agent.

package dobbyengine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

const (
	// BoardTidyRole is the agent-name role of the board-tidy agent's strand.
	BoardTidyRole = "board-tidy"
	// tidyStencilName is the registered name of the board-tidy agent's opening stencil.
	tidyStencilName = "beam-template-board-tidy"
	// tidyUpkeepStencilName is the registered name of the board-tidy prompt's step that runs the upkeep checks.
	tidyUpkeepStencilName = "beam-fragment-board-tidy-upkeep"
	// tidyNoUpkeepStencilName is the registered name of the board-tidy prompt's step that runs no upkeep checks.
	tidyNoUpkeepStencilName = "beam-fragment-board-tidy-no-upkeep"
)

// AgentShuttle is the part of shuttle the agents dobby spawns run through.
type AgentShuttle interface {
	// EngineName names the engine a launch with choice resolves to, which the prompt is rendered for.
	// It returns an error when the shuttle behind the launch cannot be built, so no prompt is rendered for it.
	EngineName(choice shuttleengine.ModelChoice) (string, error)
	// Start launches spec in a fresh window and returns the new strand's GUID once the agent is running.
	Start(spec shuttleengine.Spec) (strandGUID string, err error)
	// StopStrand ends the strand guid names through shuttle's stop verb.
	StopStrand(guid string) error
	// UsageLimitWaitWithin reports how long the run of strand guid waited at usage limits inside the window from to.
	UsageLimitWaitWithin(guid string, from, to time.Time) (time.Duration, error)
}

// NamedAgentShuttle starts and stops the agents whose records carry their strand's full agent name.
// A reader of such a record compares that name with the name of a session acting under it.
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
	// ReportPath is the one file the agent writes.
	ReportPath string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
	// UpkeepCall is the gate call of the upkeep checks the agent runs and files notes from; empty runs none.
	UpkeepCall string
}

// TidyPrompt composes the board-tidy agent's launch prompt for the engine named engine.
// It reads the board-tidy stencil from stencilsDir at call time and fills its markers from in.
// The parent directive names in.Parent, and the edit directive is the one of engine.
// The upkeep step runs in.UpkeepCall, and a prompt with no call gets the step that runs no upkeep.
// The agent removes no note: it lists each note a landed commit did whole in its report's removal list.
// A stencil read or fill error is returned wrapped with the stencil's name.
func TidyPrompt(stencilsDir, engine string, in TidyPromptInput) (string, error) {
	upkeep, err := tidyUpkeepStep(stencilsDir, in.UpkeepCall)
	if err != nil {
		return "", err
	}
	directive, err := parentdirective.Directive(stencilsDir, in.Parent, false)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.ReadForEngine(stencilsDir, engine, tidyStencilName)
	if err != nil {
		return "", fmt.Errorf("dobby: board-tidy prompt: read stencil %q: %w", tidyStencilName, err)
	}
	var landed strings.Builder
	for _, slug := range in.Landed {
		fmt.Fprintf(&landed, "- `%s`\n", slug)
	}
	values := map[string]string{
		"landed":                   strings.TrimSuffix(landed.String(), "\n"),
		"report_path":              in.ReportPath,
		"upkeep":                   upkeep,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	}
	filled, err := stencil.Fill(template, values)
	if err != nil {
		return "", fmt.Errorf("dobby: board-tidy prompt: fill stencil %q: %w", tidyStencilName, err)
	}
	return string(filled), nil
}

// tidyUpkeepStep returns the board-tidy prompt's upkeep step.
// The step is the upkeep fragment filled with call, or the no-upkeep fragment when call is empty.
// A stencil read or fill error is returned wrapped with the fragment's name.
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

// countLandings reads the landings the batten history of every run of this worktree holds.
// It records each one not yet counted in the state record.
// The first read of a record baselines it: every landing already there is marked seen and none is counted.
// So run records left from before the dobby, or a record rewritten fresh, trigger no tidy.
// While a board-tidy agent is in flight nothing is counted,
// so the record's slugs since the last tidy are exactly the agent's.
// A dobby that rewrites its beam's description also records each landing into its own beam as one to describe.
// A dobby with driven-beam rewrite seams records each landing into a root-driven beam it drives.
// That landing is one to describe for that beam.
// While the beams it drives do not read, no fresh landing is counted, so a later tick counts each once they read.
// A landing into any other beam counts for the tidy alone.
// So does a landing whose run's parent does not read, which is logged.
// Deps.MachineLandings also marks a landing into any beam on this machine as one since the last build cache trim started.
// A baselined record not yet marked machine-only has its landed-since-tidy list emptied once, ahead of the count.
// The list may hold other machines' landings.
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
			s.LandingsMachineOnly = true
			return nil
		}
		if s.Tidy != nil {
			return nil
		}
		if !s.LandingsMachineOnly {
			s.LandedSinceTidy = nil
			s.LandingsMachineOnly = true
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
	if cfg.BoardTidyEvery == 0 || len(current.LandedSinceTidy) < cfg.BoardTidyEvery {
		return nil
	}
	return d.spawnTidy(now, cfg, current.LandedSinceTidy)
}

// spawnTidy starts the board-tidy agent over landed and records it in the state record.
// A record that cannot be written ends the agent again, so no unrecorded agent is left running.
func (d *daemon) spawnTidy(now time.Time, cfg Config, landed []string) error {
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
	prompt, err := TidyPrompt(d.deps.StencilsDir, engine, TidyPromptInput{
		Landed: landed, ReportPath: reportPath, Parent: orch, UpkeepCall: d.upkeepCall(),
	})
	if err != nil {
		return err
	}
	timeout := time.Duration(cfg.BoardTidyTimeoutMin) * time.Minute
	guid, err := d.deps.TidyShuttle.Start(TidySpec(prompt, reportPath, engine, d.deps.TidyModel, timeout))
	if err != nil {
		return fmt.Errorf("start the board-tidy agent: %w", err)
	}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		s.Tidy = &TidyState{StrandGUID: guid, ReportPath: reportPath, Deadline: now.Add(timeout)}
		return nil
	})
	if err != nil {
		d.stopTidyStrand(guid)
		return err
	}
	logger.Info("dobbyengine: the board-tidy agent started", "worktree", d.geom.WorktreeName, "landings", len(landed), "report", reportPath)
	d.logLine(now, fmt.Sprintf("board tidy started over %d landings: %s", len(landed), reportPath))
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
// It reports whether the agent is still running.
// While the autonomy module runs, the module is handed the report with every open note's reading.
// It takes the report's removals and mails the orch the rest; otherwise the line goes to the orch through Notice.
// The line of a tidy that gave no report goes the same way.
// The line goes out before the state record is cleared, so a line not sent is handed or posted again on the next tick.
func (d *daemon) settleTidy(ctx context.Context, now time.Time, current State) (waiting bool, err error) {
	tidy := current.Tidy
	landings := len(current.LandedSinceTidy)
	if _, statErr := os.Stat(tidy.ReportPath); statErr == nil {
		line := fmt.Sprintf("board tidy after %d landings: report %s; put each removal or scope change the report lists to the operator", landings, tidy.ReportPath)
		handed := autonomyengine.Line{Kind: autonomyengine.LineTidy, Text: fmt.Sprintf("board tidy after %d landings: report %s", landings, tidy.ReportPath), ReportPath: tidy.ReportPath}
		if err := d.postTidyLine(ctx, line, handed); err != nil {
			return false, fmt.Errorf("post the board-tidy report: %w", err)
		}
		d.logLine(now, "board tidy report "+tidy.ReportPath)
		d.stopTidyStrand(tidy.StrandGUID)
		return false, UpdateState(d.geom.StatePath, func(s *State) error {
			s.Tidy, s.LandedSinceTidy = nil, nil
			return nil
		})
	}
	if now.Before(d.agentDeadline(d.deps.TidyShuttle, tidy.StrandGUID, tidy.Deadline, now)) {
		return true, nil
	}
	d.stopTidyStrand(tidy.StrandGUID)
	line := fmt.Sprintf("board tidy after %d landings gave no report; its slugs carry to the next tidy: %s", landings, strings.Join(current.LandedSinceTidy, ", "))
	if err := d.postTidyLine(ctx, line, autonomyengine.Line{Kind: autonomyengine.LineTidy, Text: line}); err != nil {
		return false, fmt.Errorf("post the board-tidy timeout: %w", err)
	}
	d.logLine(now, "board tidy timed out: "+strings.Join(current.LandedSinceTidy, ", "))
	return false, UpdateState(d.geom.StatePath, func(s *State) error {
		s.Tidy = nil
		return nil
	})
}

// postTidyLine sends a board-tidy line: handed to the autonomy module while it runs, and else text through Notice.
// A handed report carries every open note's reading.
func (d *daemon) postTidyLine(ctx context.Context, text string, handed autonomyengine.Line) error {
	if d.moduleRuns() && handed.ReportPath != "" {
		readings, err := d.openNoteReadings()
		if err != nil {
			return err
		}
		handed.NoteReadings = readings
	}
	return d.handOrPost(ctx, handed, func(ctx context.Context) error { return d.deps.Notice(ctx, text) })
}

// stopTidyStrand ends the board-tidy agent's strand;
// a failure is logged, since the agent ends on its own at its timeout.
func (d *daemon) stopTidyStrand(guid string) {
	if err := d.deps.TidyShuttle.StopStrand(guid); err != nil {
		logger.Warn("dobbyengine: the board-tidy agent's strand did not stop", "worktree", d.geom.WorktreeName, "strand", guid, "error", err)
	}
}
