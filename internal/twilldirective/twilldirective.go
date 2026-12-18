// twilldirective.go implements Directive, the renderer a spawning module calls.
// Directive reads the twill directive stencil from a stencils directory and fills it with the host's values.

package twilldirective

import (
	"fmt"
	"maps"
	"strings"

	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// MarkerName is the template marker a host carries for the rendered lens review directive.
const MarkerName = "twill_directive"

// directiveStencil names the stencil Directive reads.
const directiveStencil = "twill-directive"

// writerForkStencil names the part stencil Directive reads when a writer fork is asked for.
const writerForkStencil = "twill-writer-fork"

// writerForkGatedStencil names the part stencil Directive reads when a writer fork is asked for,
// and the host's files are checked by a gate after the turn ends.
const writerForkGatedStencil = "twill-writer-fork-gated"

// gatedClosingStep is the closing step of a directive whose writer runs no self-check.
const gatedClosingStep = "6. End your turn: the reviewed files are checked once it ends, so run no validator."

// ungatedCheckedClause is the clause that says the reviewed files passed the self-check.
// The writer-fork boilerplate carries it when the writer ran the self-check before the forks were spawned.
const ungatedCheckedClause = " and passed the self-check"

// relaunchStencil names the part stencil Directive reads when no writer fork is asked for.
const relaunchStencil = "twill-relaunch"

// criticalJudgeStencil names the part stencil Directive reads when the critical judge is asked for.
const criticalJudgeStencil = "twill-judge-critical"

// plainJudgeStencil names the part stencil Directive reads when no critical judge is asked for.
const plainJudgeStencil = "twill-judge-plain"

// Lens is one review lens: its name and the prose its fork is given.
type Lens struct {
	Name string
	Text string
}

// Values are the host-specific values Directive fills into the directive stencil's markers.
type Values struct {
	// Engine is the engine the writer launches on; every part is worded for it.
	// It must not be empty: a part that includes an engine block fails to read without one.
	Engine string
	// ReviewedFiles is the phrase naming the files each fork reviews, rendered verbatim with the host's own backticks.
	ReviewedFiles string
	// SpawnPoint is the sentence that opens the procedure and says when the writer runs it, rendered verbatim.
	SpawnPoint string
	// RejectionRule is the sentence telling the writer how to fix or reject a finding; the plain judge reads it.
	RejectionRule string
	// SeverityRule is the phrase that tells each fork how to grade a finding, rendered verbatim after "each with".
	SeverityRule string
	// RubricPath is the rubric the writer reads before spawning.
	RubricPath string
	// Lenses are the lenses to spawn, one fork each.
	Lenses []Lens
	// FormatStep names the host step that tells the writer how to write the reviewed files.
	FormatStep string
	// SelfCheckStep names the host step that tells the writer to run the self-check.
	SelfCheckStep string
	// SelfCheckCommand is the command the writer runs as the self-check; it may be empty only when Gated is set and WriterFork is set.
	SelfCheckCommand string
	// FinalSelfCheckCommand is the command the writer runs after recording the lens review; empty only when Gated is set.
	FinalSelfCheckCommand string
	// Gated reports that a gate checks the reviewed files after the writer ends its turn, so the writer runs no validator.
	Gated bool
	// DispositionPlace names where the writer records the lens review.
	DispositionPlace string
	// LensReportPath is the path the writer saves each fork's report at, with `<lens>` standing for the lens name.
	LensReportPath string
	// LensReportSpecPath is the deployed spec that defines a saved report's format.
	LensReportSpecPath string
	// RelaunchFiles names the files a relaunched writer finishes, rendered verbatim; read only without WriterFork.
	RelaunchFiles string
	// WriterFork, when set, has one fork write the reviewed files in place of the relaunch paragraphs; nil asks for none.
	WriterFork *WriterFork
	// CriticalJudge, when set, has the writer judge each finding as a critical fixer; nil selects the plain judge.
	CriticalJudge *CriticalJudge
}

// CriticalJudge holds the host values only the critical-judge part needs, each rendered verbatim.
type CriticalJudge struct {
	// GoverningInput is the phrase naming the input a finding's premise is weighed against, rendered verbatim.
	GoverningInput string
	// DisputeEvidence is the phrase listing the evidence kinds a dispute cites, rendered verbatim.
	DisputeEvidence string
}

// WriterFork holds the host values only the writer-fork part needs, each rendered verbatim.
type WriterFork struct {
	// ExploreStep names the host step the writer explores in.
	ExploreStep string
	// InputRecord is the phrase naming the input fork0's context holds.
	InputRecord string
	// LastFile is the file written last, which marks the reviewed files complete, with the host's own backticks.
	LastFile string
	// FilesDir is the directory the reviewed files are written into, with the host's own backticks.
	FilesDir string
}

// Directive returns the lens review directive read from stencilsDir, filled with v, without its leading banner and trailing newlines.
// Every marker is required: an empty value, or an empty Lenses, fails the fill with an error naming the marker.
// With v.WriterFork set the directive carries the writer-fork part, otherwise the relaunch paragraphs.
// With v.CriticalJudge set it carries the critical-judge part, otherwise the plain-judge part.
// With v.Gated set the writer runs no validator.
// The writer-fork part drops its self-check steps, the closing step ends the turn without a final self-check,
// and the reviewed files are not said to have passed one.
// Every part is read worded for v.Engine.
// Every error names the stencil it comes from.
func Directive(stencilsDir string, v Values) (string, error) {
	closingStep := "6. Run `" + v.FinalSelfCheckCommand + "` again until it passes, then end your turn."
	checkedClause := ungatedCheckedClause
	writerForkPart := writerForkStencil
	if v.Gated {
		closingStep = gatedClosingStep
		checkedClause = ""
		writerForkPart = writerForkGatedStencil
	} else if v.FinalSelfCheckCommand == "" {
		return "", fmt.Errorf("twilldirective: fill stencil %s: marker %q has no value", directiveStencil, "final_self_check_command")
	}
	values := map[string]string{
		"reviewed_files":        v.ReviewedFiles,
		"spawn_point":           v.SpawnPoint,
		"rejection_rule":        v.RejectionRule,
		"severity_rule":         v.SeverityRule,
		"rubric_path":           v.RubricPath,
		"lens_list":             bulletList(v.Lenses, func(l Lens) string { return l.Name + ": " + strings.Join(strings.Fields(l.Text), " ") }),
		"format_step":           v.FormatStep,
		"self_check_step":       v.SelfCheckStep,
		"self_check_command":    v.SelfCheckCommand,
		"closing_step":          closingStep,
		"checked_clause":        checkedClause,
		"disposition_place":     v.DispositionPlace,
		"fan_member":            "fork",
		"lens_report_path":      v.LensReportPath,
		"lens_report_spec_path": v.LensReportSpecPath,
	}
	if v.WriterFork != nil {
		part, err := fillPart(stencilsDir, v.Engine, writerForkPart, mergedValues(values, map[string]string{
			"explore_step": v.WriterFork.ExploreStep,
			"input_record": v.WriterFork.InputRecord,
			"last_file":    v.WriterFork.LastFile,
			"files_dir":    v.WriterFork.FilesDir,
		}), nil)
		if err != nil {
			return "", err
		}
		values["writer_fork"] = part + "\n\n"
	} else {
		part, err := fillPart(stencilsDir, v.Engine, relaunchStencil, mergedValues(values, map[string]string{"relaunch_files": v.RelaunchFiles}), nil)
		if err != nil {
			return "", err
		}
		values["relaunch_rules"] = part + "\n\n"
	}
	judge, err := judgePart(stencilsDir, v.Engine, values, v.CriticalJudge)
	if err != nil {
		return "", err
	}
	values["judge_steps"] = judge
	return fillPart(stencilsDir, v.Engine, directiveStencil, values, []string{"writer_fork", "relaunch_rules", "checked_clause"})
}

// judgePart returns the judge part filled over values.
// It fills the critical judge, with critical's values merged in, when critical is set, and the plain judge otherwise.
func judgePart(stencilsDir, engine string, values map[string]string, critical *CriticalJudge) (string, error) {
	if critical == nil {
		return fillPart(stencilsDir, engine, plainJudgeStencil, values, nil)
	}
	return fillPart(stencilsDir, engine, criticalJudgeStencil, mergedValues(values, map[string]string{
		"governing_input":  critical.GoverningInput,
		"dispute_evidence": critical.DisputeEvidence,
	}), nil)
}

// fillPart reads stencil name from stencilsDir, worded for engine.
// It returns the stencil filled with values, without trailing newlines.
// Markers named in optional may be left empty.
// Every error names the stencil.
func fillPart(stencilsDir, engine, name string, values map[string]string, optional []string) (string, error) {
	content, err := stencilstore.ReadForEngine(stencilsDir, engine, name)
	if err != nil {
		return "", fmt.Errorf("twilldirective: read stencil %s: %w", name, err)
	}
	filled, err := stencil.FillOptional(content, values, optional)
	if err != nil {
		return "", fmt.Errorf("twilldirective: fill stencil %s: %w", name, err)
	}
	return strings.TrimRight(string(filled), "\r\n"), nil
}

// mergedValues returns a copy of base with extra added.
func mergedValues(base, extra map[string]string) map[string]string {
	merged := make(map[string]string, len(base)+len(extra))
	maps.Copy(merged, base)
	maps.Copy(merged, extra)
	return merged
}

// bulletList renders one "- " bullet per item on its own line, or the empty string for no items.
func bulletList[T any](items []T, text func(T) string) string {
	lines := make([]string, len(items))
	for i, item := range items {
		lines[i] = "- " + text(item)
	}
	return strings.Join(lines, "\n")
}
