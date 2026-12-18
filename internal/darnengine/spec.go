// spec.go implements DarnTable, the darn writer's seat-table builder, and DarnInputs, the told values it is built from.
// The writer is one non-interactive lead seat, producing the change description as its one output file.
// DarnTable is a pure builder: it stats nothing it was not told to read, and spawns nothing.

package darnengine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// darnStencilName is the registered name of the darn writer's stencil.
const darnStencilName = "darn-template-write"

// makeChangeStencil and makeChangeGatedStencil are the fragments that open the writer stencil's Step 4 list.
// They hold its test items.
// The first serves a writer that runs the gate itself; the second serves one whose verify gate has a cold fixer.
// Both are followed by the two fragments every writer reads: measurementsStencil, then docsAndCommitsStencil.
const (
	makeChangeStencil      = "darn-fragment-make-change"
	makeChangeGatedStencil = "darn-fragment-make-change-gated"
	measurementsStencil    = "darn-fragment-measurements"
	docsAndCommitsStencil  = "darn-fragment-docs-and-commits"
)

// reportStencil is the passage that has the writer commit the task's report under the configured directory.
const reportStencil = "darn-fragment-report"

// sealedExpectationStencil and bugEntryStencil are the passages the writer's prompt carries only where they apply:
// the rules on a sealed drift expectation, and the red-first rules of an entry labelled bug.
const (
	sealedExpectationStencil = "darn-fragment-sealed-expectation"
	bugEntryStencil          = "darn-fragment-bug-entry"
)

// ConditionalPassageStencils returns the names of the stencils the writer's prompt reads only where they apply.
// A check that every stencil the prompt can read exists reads these too, since a table build reads only those that apply.
func ConditionalPassageStencils() []string {
	return []string{sealedExpectationStencil, bugEntryStencil}
}

// reportIndexName is the file name of the index in the report directory.
// An index that defines a report preamble has every report open with it.
const reportIndexName = "README.md"

// The parts of the slug of a research task's follow-up note.
const (
	// followupNoteSuffix ends the slug.
	followupNoteSuffix = "-decisions"
	// followupNoteHashDigits is the count of hex digits of the task slug's SHA-256 a cut slug carries.
	followupNoteHashDigits = 6
)

// darnRole is the agent-name role the darn writer's spawn carries.
const darnRole = "darn"

// noneToken is what the stencil renders for a prior-work value the spawn has nothing to tell for.
const noneToken = "(none)"

// DarnInputs are the told values one darn writer spawn is composed from.
type DarnInputs struct {
	// StencilsDir is the directory the writer's stencil and the directive stencils are read from.
	StencilsDir string
	// SpecsDir is the deployed-specs directory the stencil points the writer at for the change description's format.
	SpecsDir string
	// WorktreeRoot is the task worktree, where the PATTERN overview is read when the anchor holds none.
	WorktreeRoot string
	// AnchorPath is the task worktree's anchor, where the PATTERN overview is read first.
	AnchorPath string
	// FrictionDir is the directory the writer's friction note goes in; empty turns the friction directive off.
	FrictionDir string
	// Slug is the board entry's slug the writer reads its task from.
	Slug string
	// DescriptionPath is the absolute path the writer writes the change description to.
	DescriptionPath string
	// DecisionRecordPath is the absolute path of the decision record the writer reads as its scope.
	DecisionRecordPath string
	// StopMarkerPath is the absolute path the writer creates a marker at when it stops instead of making the change.
	StopMarkerPath string
	// ConditionStopMarkerPath is the absolute path of the marker the writer creates when a task-named condition stops it.
	ConditionStopMarkerPath string
	// PriorWork tells of an earlier spawn's outcome or interruption and of the work already on the branch or in scratch.
	// It is empty when there is none of these to tell.
	PriorWork string
	// LanguageSkills are the hub's language skills the writer loads after the darn role's agents.yaml skills.
	// Empty means none.
	LanguageSkills []string
	// SubagentModel is the model the writer on Claude gives the fresh subagents it hands work to.
	// A writer on Codex runs them on its own model.
	SubagentModel string
	// GateFixed reports that a cold fixer clears the writer's verify gate,
	// so the writer and its subagents run no gate.
	// The exceptions are the writer's one run of a reported failure's test and its one measuring run of a test class.
	// No `tier3` test is the writer's to run unasked: it asks its parent for the operator's leave first.
	GateFixed bool
	// MeasureCall is the gate call the writer runs to measure one test class, in a form the hub's gate config can run.
	// Only the Step 4 list of a writer whose verify gate has a cold fixer names it.
	// Empty means the hub declares no test tier.
	// That list then tells the writer no test run exists and has it name each unconfirmed value in the change description.
	MeasureCall string
	// ExpectationSealed reports that the run sealed a drift expectation before the writer starts,
	// so the prompt carries the passage on it.
	ExpectationSealed bool
	// BugEntry reports that the task's board entry carries the bug label, so the prompt carries the red-first passage.
	BugEntry bool
}

// DarnTable builds the seatengine.Table of one darn writer spawn: one lead that writes the change description.
// An empty required field of in is refused by name, and cfg.Writer is resolved against reg.
// The lead is non-interactive, carries the change description as its one output file,
// and the table runs for cfg.WriterTimeoutMin minutes.
// The writer and the run's parent are warned cfg.WriterTimeoutNoticeMin minutes before that runs out.
// The parent's notice names darn.writer_timeout_min.
// The table's values are the stencil's markers,
// and the seat engine renders the parent and edit directives from its geometry.
// The table carries no gate; the producer entry sets it.
// With in.GateFixed, the prompt's Step 4 has the writer and its subagents run no gate.
// The writer still makes two single runs of its own.
// One is of the test a task's reported failure names, before the writer diagnoses it.
// The other measures one test class, for a value only a test run shows or a fact about how an external tool behaves.
// On a hub that declares no test tier, the step says neither run exists.
// It then has the writer name each value no test run confirmed in the change description.
// No `tier3` test is the writer's to run unasked: it asks its parent for the operator's leave first.
// The writer and its subagents act only on what the verify gate's fixer leaves.
// Otherwise the step has the writer run the gate after each commit, and its subagents run none.
// Either way the writer asks its parent before the measurement calls of an entry whose deliverable is gate measurements.
// With cfg.ReportDir set, a passage after the step has the writer commit the task's report under that directory.
// When the directory's index defines a report preamble, the report opens with it, with an open status.
// The passage on a sealed drift expectation renders only with in.ExpectationSealed.
// The red-first passage of a bug entry renders only with in.BugEntry.
// A friction directive that fails to render is logged and left empty, because the note is optional bookkeeping.
func DarnTable(in DarnInputs, cfg Config, reg modelspec.Registry) (seatengine.Table, error) {
	required := []struct{ field, value string }{
		{"StencilsDir", in.StencilsDir},
		{"SpecsDir", in.SpecsDir},
		{"WorktreeRoot", in.WorktreeRoot},
		{"Slug", in.Slug},
		{"DescriptionPath", in.DescriptionPath},
		{"DecisionRecordPath", in.DecisionRecordPath},
		{"StopMarkerPath", in.StopMarkerPath},
		{"ConditionStopMarkerPath", in.ConditionStopMarkerPath},
		{"SubagentModel", in.SubagentModel},
	}
	for _, r := range required {
		if r.value == "" {
			return seatengine.Table{}, fmt.Errorf("darn: DarnTable: %s must not be empty", r.field)
		}
	}

	parsed, err := modelspec.Parse(cfg.Writer)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: writer model-spec: %w", err)
	}
	resolved, err := reg.Resolve(parsed)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: writer model-spec: %w", err)
	}

	patternDirective, err := pattern.Directive(in.AnchorPath, in.WorktreeRoot, in.StencilsDir, pattern.RoleImplementer, nil)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: %w", err)
	}
	frictionDirective, err := friction.Directive(friction.NotePath(in.FrictionDir, "Darn-Write"), in.StencilsDir, friction.RoleImplementer)
	if err != nil {
		logger.Warn("darn: friction directive failed, continuing without one", "role", darnRole, "stencil", darnStencilName, "error", err)
		frictionDirective = ""
	}
	engine := shuttleengine.NewModelChoice(resolved).Engine
	makeChange, err := makeChangeList(in.StencilsDir, engine, in.GateFixed, in.SubagentModel, in.MeasureCall)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: Step 4 list: %w", err)
	}
	reportDirective, err := reportPassage(in.StencilsDir, engine, cfg.ReportDir, in.Slug)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: report passage: %w", err)
	}
	sealedExpectation, err := conditionalPassage(in.StencilsDir, sealedExpectationStencil, in.ExpectationSealed)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: sealed expectation passage: %w", err)
	}
	bugEntry, err := conditionalPassage(in.StencilsDir, bugEntryStencil, in.BugEntry)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: bug entry passage: %w", err)
	}

	return seatengine.Table{
		RolePrefix: darnRole,
		Segment:    segmentcolor.Darn,
		Timeout:    time.Duration(cfg.WriterTimeoutMin) * time.Minute,
		DeadlineNotice: shuttleengine.DeadlineNotice{
			Lead:     time.Duration(cfg.WriterTimeoutNoticeMin) * time.Minute,
			LimitKey: keyName(writerTimeoutMinKey),
		},
		Values: map[string]string{
			"slug":                       in.Slug,
			"description_path":           in.DescriptionPath,
			"decision_record_path":       in.DecisionRecordPath,
			"stop_marker_path":           in.StopMarkerPath,
			"condition_stop_marker_path": in.ConditionStopMarkerPath,
			"specs_dir":                  in.SpecsDir,
			"prior_work":                 orNone(in.PriorWork),
			"make_change":                makeChange,
			"report_directive":           reportDirective,
			"sealed_expectation":         sealedExpectation,
			"bug_entry":                  bugEntry,
			"pattern_directive":          patternDirective,
			friction.MarkerName:          frictionDirective,
		},
		Optional: []string{"pattern_directive", "project_directive", "report_directive", "sealed_expectation", "bug_entry", friction.MarkerName},
		Seats: []seatengine.Seat{{
			Stencil:     darnStencilName,
			ModelChoice: shuttleengine.NewModelChoice(resolved),
			Outputs:     []string{in.DescriptionPath},
			ConfigRole:  agentconfig.RoleDarn,
			Skills:      in.LanguageSkills,
		}},
	}, nil
}

// makeChangeList returns the writer prompt's Step 4 list, worded for engine, the engine the writer launches on.
// It reads the list's three parts at call time from stencilsDir and joins them in order.
// It fills subagentModel and measureCall into the result;
// only the Claude wording names that model, and only the gated head names the call.
// The list opens with the gated head when gateFixed is set, and the ungated one otherwise.
func makeChangeList(stencilsDir, engine string, gateFixed bool, subagentModel, measureCall string) (string, error) {
	head := makeChangeStencil
	if gateFixed {
		head = makeChangeGatedStencil
	}
	var parts []string
	for _, name := range []string{head, measurementsStencil, docsAndCommitsStencil} {
		content, err := stencilstore.ReadForEngine(stencilsDir, engine, name)
		if err != nil {
			return "", err
		}
		parts = append(parts, strings.Trim(stencil.StripLeadingComment(string(content)), "\n"))
	}
	filled, err := stencil.Fill([]byte(strings.Join(parts, "\n")), map[string]string{"subagent_model": subagentModel, "measure_call": measureCall})
	if err != nil {
		return "", fmt.Errorf("fill stencils %s, %s and %s: %w", head, measurementsStencil, docsAndCommitsStencil, err)
	}
	return strings.TrimSpace(string(filled)), nil
}

// reportPassage returns the passage that has the writer commit the task's report under reportDir, worded for engine.
// The passage leads with a blank line, so it follows the Step 4 list on that list's line,
// and it names `<reportDir>/<slug>.md` as the report's path when the task names none.
// When `<reportDir>/README.md` defines a report preamble, it has the report open with it, with an open status.
// It names the slug of a research task's follow-up note, which the board accepts whatever the task slug's length.
// An empty reportDir returns "".
func reportPassage(stencilsDir, engine, reportDir, slug string) (string, error) {
	if reportDir == "" {
		return "", nil
	}
	content, err := stencilstore.ReadForEngine(stencilsDir, engine, reportStencil)
	if err != nil {
		return "", err
	}
	filled, err := stencil.Fill(content, map[string]string{
		"report_dir":    reportDir,
		"report_path":   path.Join(reportDir, slug+".md"),
		"report_index":  path.Join(reportDir, reportIndexName),
		"followup_slug": followupNoteSlug(slug),
	})
	if err != nil {
		return "", fmt.Errorf("fill stencil %s: %w", reportStencil, err)
	}
	return "\n\n" + strings.TrimSpace(string(filled)), nil
}

// followupNoteSlug returns the slug of the follow-up note a research task with slug files.
// It is slug then followupNoteSuffix when that fits the board's slug length.
// Otherwise slug is cut at a rune boundary, with no trailing hyphen,
// and a hash of the whole slug goes before the suffix, so two task slugs sharing their cut name two notes.
// Every spawn of the task names the same note.
func followupNoteSlug(slug string) string {
	if len(slug)+len(followupNoteSuffix) <= boardengine.MaxSlugLength {
		return slug + followupNoteSuffix
	}
	sum := sha256.Sum256([]byte(slug))
	tail := "-" + hex.EncodeToString(sum[:])[:followupNoteHashDigits] + followupNoteSuffix
	room := boardengine.MaxSlugLength - len(tail)
	for room > 0 && !utf8.RuneStart(slug[room]) {
		room--
	}
	return strings.TrimRight(slug[:room], "-") + tail
}

// conditionalPassage returns the marker-free passage stencilsDir holds under name, led by a blank line, when on is set.
// It returns "" when on is unset, and reads nothing then.
// The leading blank line lets the passage follow the paragraph whose last line its marker ends.
func conditionalPassage(stencilsDir, name string, on bool) (string, error) {
	if !on {
		return "", nil
	}
	content, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return "", err
	}
	return "\n\n" + strings.TrimSpace(stencil.StripLeadingComment(string(content))), nil
}

// orNone returns value, or noneToken when value is empty.
func orNone(value string) string {
	if value == "" {
		return noneToken
	}
	return value
}
