// tacklerprompt.go implements the tackler session's launch prompt and shuttle spec.

package sheddriver

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// tacklerStencilName is the registered name of the tackler's opening stencil.
const tacklerStencilName = "shed-template-tackler"

// TacklerPromptInput carries what the tackler stencil's markers are filled from.
// ParentName, ReportPath, TraceCopy, StderrPath, TraceDir and DriverLog may be empty;
// every other field is required.
type TacklerPromptInput struct {
	RunID string
	Slug  string
	// ParentName is the run's parent orch, empty for a run with no parent.
	ParentName string
	// Recipe is the one-line description of the recipe the run belongs to.
	Recipe string
	// GotoRows names the rows a resume may name in its goto.
	GotoRows      string
	Worktree      string
	EnvelopePath  string
	ReportPath    string
	TraceCopy     string
	StderrPath    string
	TraceDir      string
	DriverLog     string
	VerdictPath   string
	CaseBriefPath string
}

// RenderTacklerPrompt composes the tackler session's launch prompt for the engine named engine.
// It fills the tackler stencil in stencilsDir with the input and the edit directive of engine.
// It also fills in the hand-back parent directive, naming the input's parent.
// The hand-back directive is rendered because the verdict file is the tackler's only channel.
// An empty report or log path is filled as the literal "none".
func RenderTacklerPrompt(stencilsDir, engine string, in TacklerPromptInput) (string, error) {
	for _, required := range []struct{ marker, value string }{{"recipe", in.Recipe}, {"goto_rows", in.GotoRows}} {
		if required.value == "" {
			return "", fmt.Errorf("sheddriver: tackler prompt: the %s marker is empty", required.marker)
		}
	}
	directive, err := parentdirective.HandBack(stencilsDir, in.ParentName)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.Read(stencilsDir, tacklerStencilName)
	if err != nil {
		return "", fmt.Errorf("sheddriver: tackler prompt: read stencil %q: %w", tacklerStencilName, err)
	}
	filled, err := stencil.Fill(template, map[string]string{
		"run_id":                   in.RunID,
		"slug":                     in.Slug,
		"recipe":                   in.Recipe,
		"goto_rows":                in.GotoRows,
		"worktree":                 in.Worktree,
		"envelope_path":            in.EnvelopePath,
		"report_path":              pathOrNone(in.ReportPath),
		"trace_copy":               pathOrNone(in.TraceCopy),
		"stderr_path":              pathOrNone(in.StderrPath),
		"trace_dir":                pathOrNone(in.TraceDir),
		"driver_log":               pathOrNone(in.DriverLog),
		"verdict_path":             in.VerdictPath,
		"case_brief_path":          in.CaseBriefPath,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("sheddriver: tackler prompt: fill stencil %q: %w", tacklerStencilName, err)
	}
	return string(filled), nil
}

// pathOrNone returns path, or the literal "none" for an empty one.
func pathOrNone(path string) string {
	if path == "" {
		return "none"
	}
	return path
}

// tacklerSpec composes the shuttleengine.Spec the tackler session launches from.
// engine is the engine the prompt was rendered for, and must be the engine settings' model choice resolves to.
// settings are the resolved tackler settings.
//
// The prompt is the tackler's whole procedure.
// The verdict file is the only output file.
// The case brief is not an output file, since only an escalate writes it;
// caseBriefPath reaches the prompt input alone, which is why it is not read here.
// NameOverride is left empty so a second attempt numbers its role.
// Segment is the coordinator, the driver's, because the tackler acts for the driver.
// Interactive is false, the autonomous posture, which adds the operator-prompt deny an unattended session needs.
// ForkSubagents is false and Parent is empty: the tackler spawns nothing and has no session to message.
func tacklerSpec(prompt, verdictPath, caseBriefPath, engine string, settings TacklerSettings) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:          prompt,
		PromptEngine:    engine,
		ConfigRole:      agentconfig.RoleTackler,
		OutputFiles:     []string{verdictPath},
		ModelChoice:     settings.ModelChoice,
		Timeout:         settings.Timeout,
		Role:            TacklerRole,
		Segment:         segmentcolor.Coordinator,
		Interactive:     false,
		ForkSubagents:   false,
		Parent:          "",
		APIErrorRetries: SettlerAPIErrorRetries,
	}
}
