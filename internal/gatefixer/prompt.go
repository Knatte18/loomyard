// prompt.go renders a fixer's prompt.
// It joins the shared cold frame ahead of one caller body stencil and fills the result from the told values.

package gatefixer

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// FrameStencil is the name of the shared cold frame every fixer prompt opens with.
const FrameStencil = "gatefix-frame-cold"

// patternDirectiveMarker is the frame's optional marker the PATTERN directive fills.
const patternDirectiveMarker = "pattern_directive"

// timeBudgetMarker is the frame's marker the fixer's time budget fills.
const timeBudgetMarker = "time_budget"

// PromptInputs is what RenderPrompt fills the frame and one body stencil from.
type PromptInputs struct {
	// StencilsDir is the told stencils directory every stencil is read from.
	StencilsDir string
	// BodyStencil names the caller body stencil joined behind the frame.
	BodyStencil string
	// BodyValues are the body's marker values; a key naming the report or reply path is overwritten by the frame's own.
	BodyValues map[string]string
	// ReportPath is the report the fixer reads, and ReplyPath the reply file it writes; both are required.
	ReportPath string
	ReplyPath  string
	// AnchorPath, RepoRoot and PatternChanges render the PATTERN directive.
	// PATTERN.md is read at the anchor, and at the repository root when the anchor holds none.
	AnchorPath     string
	RepoRoot       string
	PatternChanges []string
	// ParentName renders the hand-back parent directive; an empty one renders its no-parent variant.
	ParentName string
	// NotePath is the friction note path, empty when friction capture is off.
	NotePath string
	// Engine names the engine the fixer launches on; the edit directive is that engine's copy.
	Engine string
	// Timeout is the time the fixer's run is stopped after, which the prompt states as its time budget; zero states none.
	Timeout time.Duration
}

// RenderPrompt reads FrameStencil and in.BodyStencil from in.StencilsDir, joins them frame first and fills the result.
// Both are read for in.Engine, so the engine blocks they include are that engine's copies.
// The report and reply paths, the time budget in.Timeout states and every body value are filled,
// and the frame's own values win over a body value of the same key.
// The PATTERN, parent, edit and friction directives are filled alongside them, the edit directive in.Engine's copy.
// It refuses an empty ReportPath or ReplyPath.
// It returns an error for a stencil that cannot be read or a directive that cannot be rendered.
// A friction directive that cannot be rendered is logged and left out.
func RenderPrompt(in PromptInputs) ([]byte, error) {
	if strings.TrimSpace(in.ReportPath) == "" {
		return nil, fmt.Errorf("gatefixer: render the %s prompt: ReportPath is empty", in.BodyStencil)
	}
	if strings.TrimSpace(in.ReplyPath) == "" {
		return nil, fmt.Errorf("gatefixer: render the %s prompt: ReplyPath is empty", in.BodyStencil)
	}

	frame, err := stencilstore.ReadForEngine(in.StencilsDir, in.Engine, FrameStencil)
	if err != nil {
		return nil, fmt.Errorf("gatefixer: read the fixer frame: %w", err)
	}
	body, err := stencilstore.ReadForEngine(in.StencilsDir, in.Engine, in.BodyStencil)
	if err != nil {
		return nil, fmt.Errorf("gatefixer: read the fixer body: %w", err)
	}
	template := []byte(stencil.StripLeadingComment(string(frame)) + "\n\n" + stencil.StripLeadingComment(string(body)))

	patternDirective, err := pattern.Directive(in.AnchorPath, in.RepoRoot, in.StencilsDir, pattern.RoleFixer, in.PatternChanges)
	if err != nil {
		return nil, fmt.Errorf("gatefixer: the %s prompt's PATTERN directive: %w", in.BodyStencil, err)
	}
	parentDirective, err := parentdirective.HandBack(in.StencilsDir, in.ParentName)
	if err != nil {
		return nil, fmt.Errorf("gatefixer: the %s prompt's parent directive: %w", in.BodyStencil, err)
	}
	editDirective, err := editdirective.Directive(in.StencilsDir, in.Engine)
	if err != nil {
		return nil, fmt.Errorf("gatefixer: the %s prompt's edit directive: %w", in.BodyStencil, err)
	}
	frictionDirective, err := friction.Directive(in.NotePath, in.StencilsDir, friction.RoleImplementer)
	if err != nil {
		logger.Warn("gatefixer: friction directive failed, continuing without one", "stencil", in.BodyStencil, "error", err)
		frictionDirective = ""
	}

	values := make(map[string]string, len(in.BodyValues)+7)
	for key, value := range in.BodyValues {
		values[key] = value
	}
	values["report_path"] = in.ReportPath
	values["reply_path"] = in.ReplyPath
	values[timeBudgetMarker] = timeBudgetText(in.Timeout)
	values[patternDirectiveMarker] = patternDirective
	values[parentdirective.MarkerName] = parentDirective
	values[editdirective.MarkerName] = editDirective
	values[friction.MarkerName] = frictionDirective

	friction.WarnIfMarkerAbsent(template, FrameStencil, frictionDirective)
	prompt, err := stencil.FillOptional(template, values, []string{patternDirectiveMarker, friction.MarkerName, parentdirective.MarkerName})
	if err != nil {
		return nil, fmt.Errorf("gatefixer: fill the %s prompt: %w", in.BodyStencil, err)
	}
	return prompt, nil
}

// timeBudgetText renders timeout as the prompt states it: whole minutes as minutes, "not set" for zero.
func timeBudgetText(timeout time.Duration) string {
	switch {
	case timeout <= 0:
		return "not set"
	case timeout == time.Minute:
		return "1 minute"
	case timeout%time.Minute == 0:
		return fmt.Sprintf("%d minutes", int(timeout/time.Minute))
	}
	return timeout.String()
}
