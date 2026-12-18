// agent.go starts and concludes the intake agent through shuttle.
// It holds the agent's prompt, launch spec, start, deadline and conclusion.

package intakeagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

const (
	// Role is the agent-name role of the intake agent's strand.
	Role = "intake"
	// StarterDobby is the starter the record names when a dobby started the agent.
	StarterDobby = "dobby"
	// Timeout is the intake agent's time limit before its waits at usage limits move it later.
	Timeout = 30 * time.Minute
	// ModelSpec is the model spec the intake agent runs on.
	ModelSpec = "sonnet[medium]"
	// DoneLine is the last line of a finished report.
	DoneLine = "done"
	// stencilName is the registered name of the intake agent's opening stencil.
	stencilName = "beam-template-intake"
)

// Strand is one started strand: its GUID and its full agent name.
type Strand struct {
	GUID string
	Name string
}

// StartRequest is what Start launches the intake agent with.
type StartRequest struct {
	// RecordPath is the intake record's path.
	RecordPath string
	// ReportDir is the directory the agent's report is written in, named by the start's UTC time.
	ReportDir string
	// StencilsDir is the directory the stencils are read from.
	StencilsDir string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
	// Model is the model choice the agent launches on.
	Model shuttleengine.ModelChoice
	// Starter is who starts the agent: StarterDobby, the caller's agent name, or the operator.
	Starter string
	// Issues is the listing the agent works, each with the verdict of the read that listed it.
	Issues []ListedIssue
	// Now is the start's time.
	Now time.Time
}

// Start launches the intake agent over req.Issues and writes its record.
// It holds the record's lock from its read to its write, so a second start waits and then finds the first agent.
// It refuses while the standing record names a strand that is still live, naming it.
// A record whose strand is gone is replaced.
// It refuses an empty listing, since the agent would have nothing to take in.
// A record that cannot be written ends the agent again, so no agent works the board unrecorded.
func Start(shuttle *Shuttle, req StartRequest) (Record, error) {
	if len(req.Issues) == 0 {
		return Record{}, errors.New("intakeagent: no issue to take in, so no intake agent starts")
	}
	var started Record
	err := state.UpdateJSON(req.RecordPath, lockPath(req.RecordPath), func(current Record, found bool) (Record, error) {
		if found {
			live, err := shuttle.StrandLive(current.AgentName)
			if err != nil {
				return current, fmt.Errorf("read whether the intake agent %s still runs: %w", current.AgentName, err)
			}
			if live {
				return current, fmt.Errorf("the intake agent %s, started by %s at %s, still runs, and one intake agent runs at a time; "+
					"way forward: wait for its report at %s, which concludes it, or for its time limit to end it",
					current.AgentName, current.Starter, current.StartedAt.UTC().Format(time.RFC3339), current.ReportPath)
			}
		}
		record, err := launch(shuttle, req)
		started = record
		return record, err
	})
	if err != nil && started.StrandGUID != "" {
		stopStrand(shuttle, started.StrandGUID)
		return Record{}, fmt.Errorf("record the intake agent %s, now ended again: %w", started.AgentName, err)
	}
	return started, err
}

// launch renders the agent's prompt and starts it, returning the record of the started agent.
func launch(shuttle *Shuttle, req StartRequest) (Record, error) {
	if err := os.MkdirAll(req.ReportDir, 0o755); err != nil {
		return Record{}, err
	}
	reportPath := filepath.Join(req.ReportDir, req.Now.UTC().Format("20060102T150405Z")+".md")
	engine := shuttle.EngineName(req.Model)
	prompt, err := Prompt(req.StencilsDir, engine, PromptInput{Issues: req.Issues, ReportPath: reportPath, Parent: req.Parent})
	if err != nil {
		return Record{}, err
	}
	strand, err := shuttle.Start(Spec(prompt, reportPath, engine, req.Model))
	if err != nil {
		return Record{}, fmt.Errorf("start the intake agent: %w", err)
	}
	return Record{
		StrandGUID: strand.GUID,
		AgentName:  strand.Name,
		StartedAt:  req.Now,
		ReportPath: reportPath,
		Starter:    req.Starter,
		Issues:     slices.Clone(req.Issues),
	}, nil
}

// PromptInput carries what the intake stencil's markers are filled from.
type PromptInput struct {
	// Issues is the listing the agent works.
	Issues []ListedIssue
	// ReportPath is the one file the agent writes.
	ReportPath string
	// Parent is the name of the nearest live orch, empty when there is none.
	Parent string
}

// Prompt composes the intake agent's launch prompt for the engine named engine.
// It reads the intake stencil from stencilsDir at call time and fills its markers from in.
// A stencil read or fill error is returned wrapped with the stencil's name.
func Prompt(stencilsDir, engine string, in PromptInput) (string, error) {
	directive, err := parentdirective.Directive(stencilsDir, in.Parent, false)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.Read(stencilsDir, stencilName)
	if err != nil {
		return "", fmt.Errorf("intakeagent: read stencil %q: %w", stencilName, err)
	}
	var issues strings.Builder
	var waiting []int
	for _, issue := range in.Issues {
		if issue.Untrusted {
			waiting = append(waiting, issue.Number)
			continue
		}
		fmt.Fprintf(&issues, "- #%d\n", issue.Number)
	}
	if len(waiting) > 0 {
		fmt.Fprintf(&issues, "- waiting for the operator's vetting: %s\n", WaitingSummary(waiting))
	}
	filled, err := stencil.Fill(template, map[string]string{
		"issues":                   strings.TrimSuffix(issues.String(), "\n"),
		"report_path":              in.ReportPath,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("intakeagent: fill stencil %q: %w", stencilName, err)
	}
	return string(filled), nil
}

// Spec composes the shuttle spec the intake agent launches from.
// PromptEngine is engine, the engine the prompt was rendered for, which must be the one model resolves to.
// Its skills come from agents.yaml under the intake role.
// Its segment is the coordinator's, since it acts for the hub.
func Spec(prompt, reportPath, engine string, model shuttleengine.ModelChoice) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ConfigRole:   agentconfig.RoleIntake,
		OutputFiles:  []string{reportPath},
		ModelChoice:  model,
		Timeout:      Timeout,
		Role:         Role,
		Segment:      segmentcolor.Coordinator,
	}
}

// Deadline returns when the agent of record runs past its time limit:
// Timeout after its start, moved later by every wait at a usage limit its strand recorded up to now.
func Deadline(shuttle *Shuttle, record Record, now time.Time) (time.Time, error) {
	waited, err := shuttle.UsageLimitWaitWithin(record.StrandGUID, record.StartedAt, now)
	if err != nil {
		return time.Time{}, fmt.Errorf("read the intake agent's usage-limit waits: %w", err)
	}
	return record.StartedAt.Add(Timeout + waited), nil
}

// Conclusion is what concluding the intake agent found.
type Conclusion struct {
	// Record is the record the conclusion cleared.
	Record Record
	// Report is the report's text, empty when the agent wrote none.
	Report string
	// Done reports whether the report's last line is the completion line.
	Done bool
}

// Conclude ends the intake agent the record at recordPath names.
// It clears the record, stops the strand and reads the report.
// It reports false when no record stands.
// The record goes first, so the board refuses the strand's writes from then on;
// a strand that does not stop is logged, since it ends on its own at its time limit.
func Conclude(shuttle *Shuttle, recordPath string) (Conclusion, bool, error) {
	record, found, err := takeRecord(recordPath)
	if err != nil || !found {
		return Conclusion{}, found, err
	}
	stopStrand(shuttle, record.StrandGUID)
	report, done, err := ReadReport(record.ReportPath)
	return Conclusion{Record: record, Report: report, Done: done}, true, err
}

// ReadReport reads the intake report at path and reports whether its last line is the completion line.
// An absent report reads as empty and not done.
func ReadReport(path string) (report string, done bool, err error) {
	data, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("read the intake report %s: %w", path, err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return string(data), strings.TrimSpace(lines[len(lines)-1]) == DoneLine, nil
}

// stopStrand ends the intake agent's strand; a failure is logged, since the agent ends on its own at its time limit.
func stopStrand(shuttle *Shuttle, guid string) {
	if err := shuttle.StopStrand(guid); err != nil {
		logger.Warn("intakeagent: the intake agent's strand did not stop", "strand", guid, "error", err)
	}
}
