// spec.go implements DarnTable, the darn writer's seat-table builder, and DarnInputs, the told values it is built from.
// The writer is one non-interactive lead seat, producing the change description and, for a dossier run, the report.
// DarnTable is a pure builder: it stats nothing it was not told to read, and spawns nothing.

package darnengine

import (
	"fmt"
	"path"
	"strings"
	"time"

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
// The first serves a writer that runs the gate itself;
// the second serves one whose verify gate has a cold fixer.
// Both are followed by the two fragments every writer reads: measurementsStencil, then docsAndCommitsStencil.
const (
	makeChangeStencil      = "darn-fragment-make-change"
	makeChangeGatedStencil = "darn-fragment-make-change-gated"
	measurementsStencil    = "darn-fragment-measurements"
	docsAndCommitsStencil  = "darn-fragment-docs-and-commits"
)

// reportStencil and dossierStencil are the passages that say where the writer's report goes:
// committed under the configured directory, or written to the file the run's board entry takes as its body.
// studyStencil follows either and holds the rules on how to run the study.
const (
	reportStencil  = "darn-fragment-report"
	dossierStencil = "darn-fragment-dossier"
	studyStencil   = "darn-fragment-study"
)

// The passages that the writer's prompt carries only where they apply.
// They hold how to hand the task back, for a run that can switch its profile.
// They hold the rules on a sealed drift expectation, for a run that has one.
// They also hold the red-first rules of an entry labelled bug and the two rules on tests, for a run that may change one.
const (
	profileSwitchStencil     = "darn-fragment-profile-switch"
	sealedExpectationStencil = "darn-fragment-sealed-expectation"
	bugEntryStencil          = "darn-fragment-bug-entry"
	testEconomyStencil       = "loom-fragment-test-economy"
	loosenedCheckStencil     = "loom-fragment-loosened-check"
)

// ConditionalPassageStencils returns the names of the stencils the writer's prompt reads only where they apply.
func ConditionalPassageStencils() []string {
	return []string{profileSwitchStencil, sealedExpectationStencil, bugEntryStencil, testEconomyStencil, loosenedCheckStencil}
}

// reportIndexName is the file name of the index in the report directory.
// An index that defines a report preamble has every report open with it.
const reportIndexName = "README.md"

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
	// FrictionDir is the directory the writer's friction note goes in;
	// empty turns the friction directive off.
	FrictionDir string
	// Slug is the board entry's slug the writer reads its task from.
	Slug string
	// DescriptionPath is the absolute path the writer writes the change description to.
	DescriptionPath string
	// DossierPath is the absolute path the writer writes its report to when Config.Dossier is on.
	DossierPath string
	// DecisionRecordPath is the absolute path of the decision record the writer reads as its scope.
	DecisionRecordPath string
	// StopMarkerPath is the absolute path the writer creates a marker at when it stops instead of making the change.
	StopMarkerPath string
	// ConditionStopMarkerPath is the absolute path of the marker the writer creates when a task-named condition stops it.
	ConditionStopMarkerPath string
	// ProfileSwitchMarkerPath is the absolute path the writer writes its reason to when it hands the task back.
	// It must be set when Config.SwitchProfileTo is.
	ProfileSwitchMarkerPath string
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
	GateFixed bool
	// Tier3TestCall is the call the writer runs one `tier3` test by, on a hub whose `tier3` is not billed.
	// Only the Step 4 list of a writer whose verify gate has a cold fixer names it.
	// Empty has that list tell the writer to ask its parent for the operator's leave before it runs such a test.
	Tier3TestCall string
	// MeasureCall is the gate call the writer runs to measure one test class, in a form the hub's gate config can run.
	// Only the Step 4 list of a writer whose verify gate has a cold fixer names it.
	// Empty means the hub declares no test tier.
	// That list then tells the writer no test run exists and has it name each unconfirmed value in the change description.
	MeasureCall string
	// NamesEmptyInvocations reports that a passing gate run may name a project that ran no test,
	// so the Step 4 list says how to run that project's tests.
	NamesEmptyInvocations bool
	// EntryLabels are the labels of the task's board entry.
	// Empty means they are not known, and the prompt then leaves out no passage on their account.
	EntryLabels []string
	// FollowupNote is the slug of the open follow-up note the run writes its result into.
	// Empty means the task has none, and the prompt then names none.
	FollowupNote string
	// Vocabulary is the hub's label vocabulary, which tells the type labels among EntryLabels.
	Vocabulary boardengine.Vocabulary
	// ExpectationSealed reports that the run sealed a drift expectation before the writer starts,
	// so the prompt carries the passage on it.
	ExpectationSealed bool
	// BugEntry reports that the task's board entry carries the bug label, so the prompt carries the red-first passage.
	BugEntry bool
}

// DarnTable builds the seatengine.Table of one darn writer spawn: one lead that writes the change description.
// The lead is non-interactive, carries the change description as its output file,
// and its model is cfg.Writer, resolved against reg.
// With cfg.Dossier on, in.DossierPath is a second output file,
// and a passage after Step 4 has the writer write its report there.
// The table runs for cfg.WriterTimeoutMin minutes.
// The writer and the run's parent are warned cfg.WriterTimeoutNoticeMin minutes before that runs out.
// The parent's notice names darn.writer_timeout_min.
// The table carries no gate.
// Of the two test runs in.GateFixed leaves the writer,
// the one of the test a task's reported failure names comes before the writer diagnoses it,
// and the one that measures a test class is for a value only a test run shows
// or a fact about how an external tool behaves.
// With in.GateFixed, the writer and its subagents act only on what the verify gate's fixer leaves.
// Otherwise the prompt's Step 4 has the writer run the gate after each commit, and its subagents run none.
// Either way the writer asks its parent before the measurement calls of an entry whose deliverable is gate measurements.
// It leaves the rules on tests out of a run that changes nothing but its report.
// With cfg.Dossier off and cfg.ReportDir set, that passage has the writer commit the report under that directory instead.
// When the directory's index defines a report preamble, the report opens with it, with an open status.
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
	outputs := []string{in.DescriptionPath}
	if cfg.Dossier {
		required = append(required, struct{ field, value string }{"DossierPath", in.DossierPath})
		outputs = append(outputs, in.DossierPath)
	}
	if cfg.SwitchProfileTo != "" {
		required = append(required, struct{ field, value string }{"ProfileSwitchMarkerPath", in.ProfileSwitchMarkerPath})
	}
	for _, r := range required {
		if r.value == "" {
			return seatengine.Table{}, fmt.Errorf("darn: DarnTable: %s must not be empty", r.field)
		}
	}

	choice, err := shuttleengine.ResolveModelChoice(cfg.Writer, reg)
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
	makeChange, err := makeChangeList(in, choice.Engine)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: Step 4 list: %w", err)
	}
	reportDirective, err := reportPassage(in, choice.Engine, cfg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: report passage: %w", err)
	}
	profileSwitch, err := profileSwitchPassage(in, cfg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: profile switch passage: %w", err)
	}
	sealedExpectation, err := conditionalPassage(in.StencilsDir, sealedExpectationStencil, in.ExpectationSealed)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: sealed expectation passage: %w", err)
	}
	bugEntry, err := conditionalPassage(in.StencilsDir, bugEntryStencil, in.BugEntry)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: bug entry passage: %w", err)
	}
	mayChangeTests := !onlyWritesReport(in.EntryLabels, in.Vocabulary, cfg)
	testEconomy, err := conditionalPassage(in.StencilsDir, testEconomyStencil, mayChangeTests)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: test economy passage: %w", err)
	}
	loosenedCheck, err := conditionalPassage(in.StencilsDir, loosenedCheckStencil, mayChangeTests)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("darn: DarnTable: loosened check passage: %w", err)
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
			"profile_switch":             profileSwitch,
			"sealed_expectation":         sealedExpectation,
			"bug_entry":                  bugEntry,
			"test_rules":                 testEconomy + loosenedCheck,
			"pattern_directive":          patternDirective,
			friction.MarkerName:          frictionDirective,
		},
		Optional: []string{"pattern_directive", "project_directive", "report_directive", "profile_switch", "sealed_expectation", "bug_entry", "test_rules", friction.MarkerName},
		Seats: []seatengine.Seat{{
			Stencil:     darnStencilName,
			ModelChoice: choice,
			Outputs:     outputs,
			ConfigRole:  agentconfig.RoleDarn,
			Skills:      in.LanguageSkills,
		}},
	}, nil
}

// makeChangeList returns the writer prompt's Step 4 list from in.StencilsDir,
// worded for engine, the engine the writer launches on.
// The list names in.SubagentModel only in the Claude wording.
// It names in.MeasureCall and in.Tier3TestCall only when in.GateFixed is set.
// It opens with the test items for a writer whose verify gate has a cold fixer when in.GateFixed is set,
// and with those for a writer that runs the gate itself otherwise.
func makeChangeList(in DarnInputs, engine string) (string, error) {
	names := []string{makeChangeStencil, measurementsStencil, docsAndCommitsStencil}
	if in.GateFixed {
		names[0] = makeChangeGatedStencil
	}
	var parts []string
	for _, name := range names {
		content, err := stencilstore.ReadForEngine(in.StencilsDir, engine, name)
		if err != nil {
			return "", err
		}
		parts = append(parts, strings.Trim(stencil.StripLeadingComment(string(content)), "\n"))
	}
	filled, err := stencil.Fill([]byte(strings.Join(parts, "\n")), map[string]string{
		"subagent_model":          in.SubagentModel,
		"measure_call":            in.MeasureCall,
		"tier3_test_call":         in.Tier3TestCall,
		"names_empty_invocations": conditionValue(in.NamesEmptyInvocations),
	})
	if err != nil {
		return "", fmt.Errorf("fill stencils %s: %w", strings.Join(names, ", "), err)
	}
	return strings.TrimSpace(string(filled)), nil
}

// conditionValue returns the value a stencil's {{if}} reads as on: a non-empty text when on is set, and "" otherwise.
func conditionValue(on bool) string {
	if on {
		return "true"
	}
	return ""
}

// reportPassage returns the passage that says where the writer's report goes and how to run the study, worded for engine.
// The passage leads with a blank line, so it follows the Step 4 list on that list's line.
// With cfg.Dossier on, the report goes to in.DossierPath.
// Otherwise it is committed under cfg.ReportDir, at `<report dir>/<slug>.md` when the task names no path.
// When `<report dir>/README.md` defines a report preamble, a committed report opens with it, with an open status.
// A committed report's passage has the writer fill in.FollowupNote when the task has one.
// It returns "" when cfg asks for no report.
func reportPassage(in DarnInputs, engine string, cfg Config) (string, error) {
	var name string
	var values map[string]string
	switch {
	case cfg.Dossier:
		name = dossierStencil
		values = map[string]string{"dossier_path": in.DossierPath}
	case cfg.ReportDir != "":
		name = reportStencil
		values = map[string]string{
			"report_dir":    cfg.ReportDir,
			"report_path":   path.Join(cfg.ReportDir, in.Slug+".md"),
			"report_index":  path.Join(cfg.ReportDir, reportIndexName),
			"followup_slug": in.FollowupNote,
		}
	default:
		return "", nil
	}
	var parts []string
	for _, part := range []string{name, studyStencil} {
		content, err := stencilstore.ReadForEngine(in.StencilsDir, engine, part)
		if err != nil {
			return "", err
		}
		parts = append(parts, strings.TrimSpace(stencil.StripLeadingComment(string(content))))
	}
	filled, err := stencil.Fill([]byte(strings.Join(parts, "\n\n")), values)
	if err != nil {
		return "", fmt.Errorf("fill stencils %s and %s: %w", name, studyStencil, err)
	}
	return "\n\n" + strings.TrimSpace(string(filled)), nil
}

// profileSwitchPassage returns the passage that tells the writer when and how to hand the task back, led by a blank line.
// It returns "" when cfg names no profile to switch to.
func profileSwitchPassage(in DarnInputs, cfg Config) (string, error) {
	passage, err := conditionalPassage(in.StencilsDir, profileSwitchStencil, cfg.SwitchProfileTo != "")
	if err != nil || passage == "" {
		return "", err
	}
	filled, err := stencil.Fill([]byte(passage), map[string]string{
		"profile_switch_marker_path": in.ProfileSwitchMarkerPath,
		"switch_profile_to":          cfg.SwitchProfileTo,
	})
	if err != nil {
		return "", fmt.Errorf("fill stencil %s: %w", profileSwitchStencil, err)
	}
	return string(filled), nil
}

// conditionalPassage returns the passage stencilsDir holds under name, led by a blank line, when on is set.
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
