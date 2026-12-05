// prompt.go implements the arbiter session's launch prompt, shuttle spec and verdict gate.
// The prompt and spec are composers.
// The arbiter stencil is filled over one stop's paths and the recipe's description,
// and the spec is what the arbiter launches from.

package shedarbiter

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/sheddriver"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// stencilName is the registered name of the arbiter's opening stencil.
const stencilName = "loom-template-arbiter"

// AbsentPath is the value filled into a path marker, or the recipe marker, when the stop has no such file.
const AbsentPath = "none"

// verdictGateAttempts is how many times the verdict gate re-prompts an arbiter whose verdict file does not read.
const verdictGateAttempts = 2

// The fragments the arbiter stencil's edit_scope marker carries:
// the one-shot fix an arbiter may make and commit, or the rule that it edits nothing.
const (
	fixStencilName   = "loom-fragment-arbiter-fix"
	noFixStencilName = "loom-fragment-arbiter-no-fix"
)

// editScopeMarker is the arbiter stencil's marker for the fragment that states what the arbiter may edit.
const editScopeMarker = "edit_scope"

// PromptInput carries what the arbiter stencil's markers are filled from.
// Recipe, ParentName, ReportPath, BriefPath, CaseBriefPath and HandBackPath may be empty.
// DecisionRecordPath, SupportLogPath and AmendmentTarget may be empty too.
// Every other field is required.
// Recipe is the description of the run's recipe, including the repair verbs the arbiter may run.
// AmendmentTarget is the row a plan amendment routes to.
// MayEdit lets the arbiter make one fix of its own and commit it in Worktree; false keeps it to a verdict.
// Autonomy is the run's autonomy level, empty reading dobbyengine.AutonomyOff.
// BudgetFacts is the rendered facts of a budget escalation, empty for any other stop.
// Rulings says whether the settlement table gives the arbiter its rulings, empty reading none.
// ExtraRound says whether the segment's extra round past the hard cap is open, empty for a stop with no escalation.
type PromptInput struct {
	MayEdit     bool
	Autonomy    dobbyengine.AutonomyLevel
	BudgetFacts string
	Rulings     string
	ExtraRound  string
	Recipe      string
	// ParentName is the run's parent orch, empty for a run with no parent.
	ParentName    string
	RunID         string
	Slug          string
	Worktree      string
	EnvelopePath  string
	ReportPath    string
	BriefPath     string
	CaseBriefPath string
	// HandBackPath is the verdict file of the tackler's hand-back the arbiter takes before the run's parent.
	HandBackPath       string
	DecisionRecordPath string
	SupportLogPath     string
	VerdictPath        string
	AmendmentTarget    string
}

// Prompt composes the arbiter session's launch prompt for the engine named engine.
// It reads the arbiter stencil in stencilsDir and fills it with in.
// It renders the hand-back parent directive naming in.ParentName, since the verdict file is the arbiter's only channel.
// It also renders the edit directive of engine.
// Its edit rules are the one-shot fix fragment when in.MayEdit is set, and the no-fix fragment otherwise.
// Some inputs are filled as the literal "none" when empty.
// They are the recipe description, report, brief, case brief and tackler's hand-back.
// They are also the decision record, support log, amendment target, budget facts, rulings and extra round.
// It returns the read or fill error wrapped with the stencil's name.
func Prompt(stencilsDir, engine string, in PromptInput) (string, error) {
	directive, err := parentdirective.HandBack(stencilsDir, in.ParentName)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(stencilsDir, engine)
	if err != nil {
		return "", err
	}
	editScope, err := editScope(stencilsDir, in)
	if err != nil {
		return "", err
	}
	template, err := stencilstore.Read(stencilsDir, stencilName)
	if err != nil {
		return "", fmt.Errorf("loom: arbiter prompt: read stencil %q: %w", stencilName, err)
	}
	filled, err := stencil.Fill(template, map[string]string{
		"recipe":                   pathOrNone(in.Recipe),
		"run_id":                   in.RunID,
		"slug":                     in.Slug,
		"worktree":                 in.Worktree,
		"envelope_path":            in.EnvelopePath,
		"report_path":              pathOrNone(in.ReportPath),
		"brief_path":               pathOrNone(in.BriefPath),
		"case_brief_path":          pathOrNone(in.CaseBriefPath),
		"tackler_hand_back":        pathOrNone(in.HandBackPath),
		"decision_record_path":     pathOrNone(in.DecisionRecordPath),
		"support_log_path":         pathOrNone(in.SupportLogPath),
		"verdict_path":             in.VerdictPath,
		"amendment_target":         pathOrNone(in.AmendmentTarget),
		"autonomy":                 string(cmp.Or(in.Autonomy, dobbyengine.AutonomyOff)),
		"budget_facts":             pathOrNone(in.BudgetFacts),
		"rulings":                  pathOrNone(in.Rulings),
		"extra_round":              pathOrNone(in.ExtraRound),
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
		editScopeMarker:            editScope,
	})
	if err != nil {
		return "", fmt.Errorf("loom: arbiter prompt: fill stencil %q: %w", stencilName, err)
	}
	return string(filled), nil
}

// editScope returns the arbiter's edit rules.
// When in.MayEdit is set, they are the fix fragment filled with in's worktree and run.
// Otherwise they are the no-fix fragment.
// It returns the read or fill error wrapped with the fragment's name.
func editScope(stencilsDir string, in PromptInput) (string, error) {
	name := noFixStencilName
	if in.MayEdit {
		name = fixStencilName
	}
	template, err := stencilstore.Read(stencilsDir, name)
	if err != nil {
		return "", fmt.Errorf("loom: arbiter prompt: read stencil %q: %w", name, err)
	}
	filled, err := stencil.Fill(template, map[string]string{"worktree": in.Worktree, "run_id": in.RunID})
	if err != nil {
		return "", fmt.Errorf("loom: arbiter prompt: fill stencil %q: %w", name, err)
	}
	return strings.TrimSpace(string(filled)), nil
}

// pathOrNone returns path, or the literal "none" for an empty one.
func pathOrNone(path string) string {
	if path == "" {
		return AbsentPath
	}
	return path
}

// Spec composes the shuttleengine.Spec the arbiter session launches from.
// It takes a composed prompt, the verdict path, the engine the prompt was rendered for and the resolved arbiter settings.
//
// Prompt is the argument verbatim, so the prompt is the arbiter's whole procedure.
// PromptEngine is engine, which must be the engine settings' model choice resolves to.
// ConfigRole is the arbiter role, whose skills come from agents.yaml (role `arbiter`).
// OutputFiles holds verdictPath alone, so the completion check reads the verdict file,
// and a resumed run drops a finished strand.
// ModelChoice is the settings' choice whole, carrying the resolved engine, provider model id, effort and version.
// Timeout is the settings' timeout, which bounds the arbiter's run.
// Role is loomengine.ArbiterRole, which reed forms into `<shortname>:<slug>:arbiter`;
// NameOverride is left empty, so a second attempt numbers its role.
// Segment is the coordinator, the driver's, because the arbiter acts for the driver.
// Interactive is false, the autonomous posture, which adds the operator-prompt deny an unattended session needs.
// ForkSubagents is false and Parent is empty: the arbiter spawns nothing and has no session to message.
// Display is left at its zero value.
// APIErrorRetries is sheddriver.SettlerAPIErrorRetries, so a turn the provider's API ended is re-sent;
// past the re-sends, the run ends and the stop is handed on.
func Spec(prompt, verdictPath, engine string, settings sheddriver.ArbiterSettings) shuttleengine.Spec {
	return shuttleengine.Spec{
		Prompt:          prompt,
		PromptEngine:    engine,
		ConfigRole:      agentconfig.RoleArbiter,
		OutputFiles:     []string{verdictPath},
		ModelChoice:     settings.ModelChoice,
		Timeout:         settings.Timeout,
		Role:            loomengine.ArbiterRole,
		Segment:         segmentcolor.Coordinator,
		Interactive:     false,
		ForkSubagents:   false,
		Parent:          "",
		APIErrorRetries: sheddriver.SettlerAPIErrorRetries,
	}
}

// VerdictGate returns the gate the arbiter's run carries.
// It re-prompts the arbiter while the verdict file at verdictPath does not read as a valid verdict.
// An absent file passes, so a run that ends without a verdict still reads as missing.
// A file that fails the reader is a failed result whose findings carry the reader's error and the path to rewrite.
// The entry lets the run through once its budget is spent;
// the call's own read after the run still hands on with cause unparseable.
func VerdictGate(verdictPath string) shuttleengine.GateSpec {
	gate := func() (shuttleengine.GateResult, error) {
		if _, _, err := loomengine.ReadArbiterVerdict(verdictPath); err != nil {
			return shuttleengine.GateResult{
				Findings: fmt.Sprintf("%s\n\nRewrite the verdict file (%s) so it reads: write reason, question and each verbs item as a literal block scalar (|-).", err.Error(), verdictPath),
			}, nil
		}
		return shuttleengine.GateResult{Passed: true}, nil
	}
	return shuttleengine.GateSpec{{Name: "verdict", Gate: gate, Attempts: verdictGateAttempts, PassOnCap: true}}
}
