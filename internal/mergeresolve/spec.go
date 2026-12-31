// spec.go builds the spec and the prompt for one conflict-resolution attempt from that attempt's told values.

package mergeresolve

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// conflictStencilName is the registered name of the conflict-resolution prompt.
const conflictStencilName = "landing-template-conflict"

// ConflictRole is the agent-name role this module's conflict-resolution spawn carries.
const ConflictRole = "conflict"

// reportNamePrefix is the filename prefix of every attempt's resolution report.
// The attempt number and ".md" follow it.
const reportNamePrefix = "conflict-resolution-r"

// ConflictPaths are the worktree-relative conflicted paths one session is told to resolve.
type ConflictPaths struct {
	// All holds every path the session resolves.
	All []string
	// Markerless holds those of All that git left no conflict marker in.
	Markerless []string
}

// buildConflictSpec returns the spec of the session numbered attempt, which resolves paths.
// attempt is 1 for the first try and one higher for each retry.
// The spec's one output file is the session's resolution report.
// Its path is absolute, lies in a folder of its own in the scratch directory and differs per attempt.
// That folder exists afterwards.
func buildConflictSpec(deps Deps, paths ConflictPaths, attempt int) (shuttleengine.Spec, error) {
	choice, err := shuttleengine.ResolveModelChoice(deps.ConflictSpec, deps.Registry)
	if err != nil {
		return shuttleengine.Spec{}, fmt.Errorf("mergeresolve: buildConflictSpec: conflict model-spec: %w", err)
	}

	reportDir := agentdirs.ConflictResolution(deps.ScratchDir)
	if err := os.MkdirAll(reportDir, 0o755); err != nil {
		return shuttleengine.Spec{}, fmt.Errorf("mergeresolve: buildConflictSpec: create report directory %s: %w", reportDir, err)
	}

	reportPath := filepath.Join(reportDir, fmt.Sprintf("%s%d.md", reportNamePrefix, attempt))

	engine := deps.Shuttle.EngineName(choice)
	prompt, err := RenderConflictPrompt(deps, paths, reportPath, engine)
	if err != nil {
		return shuttleengine.Spec{}, fmt.Errorf("mergeresolve: buildConflictSpec: %w", err)
	}

	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		OutputFiles:  []string{reportPath},
		ModelChoice:  choice,
		Interactive:  false,
		Role:         ConflictRole,
		RowName:      deps.RowName,
		Segment:      segmentcolor.Landing,
		ConfigRole:   agentconfig.RoleConflictResolver,
		Skills:       deps.LanguageSkills,
		Timeout:      deps.Timeout,
	}, nil
}

// RenderConflictPrompt renders the conflict-resolution prompt for paths.
// The session writes its resolution report to reportPath.
// The edit directive in it is the copy for the named engine, so the prompt suits the engine the session runs on.
// It reads the stencils from deps.StencilsDir and needs no shuttle.
func RenderConflictPrompt(deps Deps, paths ConflictPaths, reportPath, engine string) (string, error) {
	template, err := stencilstore.ReadForEngine(deps.StencilsDir, engine, conflictStencilName)
	if err != nil {
		return "", err
	}
	directive, err := parentdirective.HandBack(deps.StencilsDir, deps.ParentName)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(deps.StencilsDir, engine)
	if err != nil {
		return "", err
	}
	markerless := "None: every listed path holds marker lines."
	if len(paths.Markerless) > 0 {
		markerless = renderConflictedPaths(paths.Markerless)
	}
	prompt, err := stencil.Fill(template, map[string]string{
		"conflicted_paths":         renderConflictedPaths(paths.All),
		"markerless_paths":         markerless,
		"markerless_choices":       fmt.Sprintf("`%s`, `%s` or `%s`", choiceKept, choiceEdited, choiceDeleted),
		"decision_record_path":     deps.DecisionRecordPath,
		"open_conflict_heading":    openConflictHeading,
		"report_path":              reportPath,
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("fill conflict prompt: %w", err)
	}
	return string(prompt), nil
}

// renderConflictedPaths renders paths as a markdown bullet list, one path per line.
func renderConflictedPaths(paths []string) string {
	lines := make([]string, len(paths))
	for i, p := range paths {
		lines[i] = "- " + p
	}
	return strings.Join(lines, "\n")
}
