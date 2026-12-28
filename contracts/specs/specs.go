// specs.go embeds every normative doc deployed alongside stencils and declares the name-to-default registry.
// Each doc lives in this directory because //go:embed reaches only files at or below its own directory,
// and its patterns may not contain "..".

package specs

import (
	_ "embed"

	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// LoomPlanSpec is the shipped-default content of the plan format contract.
// It is the grammar a written plan is parsed against.
//
//go:embed loom-plan-spec.md
var LoomPlanSpec []byte

// LoomPlanChecksSpec is the shipped-default catalogue of the plan gate's validation checks.
// It is read when a check's printed finding does not settle it.
//
//go:embed loom-plan-checks-spec.md
var LoomPlanChecksSpec []byte

// LoomPlanCSharpSpec is what the plan format adds for a plan under `language: csharp`.
//
//go:embed loom-plan-csharp-spec.md
var LoomPlanCSharpSpec []byte

// LoomPartsSpec is the parts file format contract's shipped-default content.
// The parts file is written against its format and checks, and it is parsed.
//
//go:embed loom-parts-spec.md
var LoomPartsSpec []byte

// LoomFinalSummarySpec is the final-summary format contract's shipped-default content.
// Every task's final summary is written against its format, validation and content rules, and it is parsed.
// The spec is read through `lym loom description-rules`, or by its deployed path.
//
//go:embed loom-final-summary-spec.md
var LoomFinalSummarySpec []byte

// LoomFinalSummarySpecName is the registered name of the final-summary spec.
const LoomFinalSummarySpecName = "loom-final-summary-spec"

// LoomRunCallsSpec is the shipped-default rule set for the calls made on a run while it goes:
// the causes of a review escalation, who settles a call, how one is recorded and what a closed scope takes.
// It is read through `lym loom call-rules`.
//
//go:embed loom-run-calls-spec.md
var LoomRunCallsSpec []byte

// LoomRunCallsSpecName is the registered name of the run-calls spec.
const LoomRunCallsSpecName = "loom-run-calls-spec"

// LoomDiscussionSpec is the decision-record, support-log and relevant-list format contract's shipped-default content.
// Every such file is written against its format and checked.
//
//go:embed loom-discussion-spec.md
var LoomDiscussionSpec []byte

// LandingFixerReportSpec is the merge fixer's report format contract's shipped-default content.
// The end-of-turn report is written against it and parsed.
//
//go:embed landing-fixer-report-spec.md
var LandingFixerReportSpec []byte

// LandingFixReviewSpec is the fix review's report format contract's shipped-default content.
// The report is written against it and parsed.
//
//go:embed landing-fix-review-spec.md
var LandingFixReviewSpec []byte

// TwillLensReportSpec is the lens report format contract's shipped-default content.
// In every lens review, each lens fork's report is saved against its format.
//
//go:embed twill-lens-report-spec.md
var TwillLensReportSpec []byte

// RaddleProposalSpec is the raddle proposal format contract's shipped-default content.
// A raddle proposal is written against its format and parsed.
//
//go:embed raddle-proposal-spec.md
var RaddleProposalSpec []byte

// BoardEntryTypesSpec is the shipped-default rule set for what each board entry type becomes as a task.
// It names the recipe and profile of each type, the bundling rule and the rules on paths and waits.
// It is read through `lym board entry-types` when a task is made, promoted, bundled or changed.
//
//go:embed board-entry-types-spec.md
var BoardEntryTypesSpec []byte

// BoardEntryTypesSpecName is the registered name of the entry-type rule set.
const BoardEntryTypesSpecName = "board-entry-types-spec"

// The board policy's topics: the rules a session keeping the board for the operator follows, one spec per step.
// `lym board policy <topic>` prints a topic.
var (
	// BoardPolicyNotesSpec is how a note is filed, written and curated, and what any entry's labels, waits and body hold.
	//
	//go:embed board-policy-notes-spec.md
	BoardPolicyNotesSpec []byte
	// BoardPolicyTasksSpec is when a task is made, promoted, bundled or released.
	//
	//go:embed board-policy-tasks-spec.md
	BoardPolicyTasksSpec []byte
	// BoardPolicyBenchesSpec is what the entry of a bench, spike, trial or measurement states.
	//
	//go:embed board-policy-benches-spec.md
	BoardPolicyBenchesSpec []byte
	// BoardPolicyOperatorWordSpec is what counts as the operator's go-ahead, and where a decision made in chat is written.
	//
	//go:embed board-policy-operator-word-spec.md
	BoardPolicyOperatorWordSpec []byte
	// BoardPolicyGoalSpec is how a project states its goal, checks and budget, and who may change them.
	//
	//go:embed board-policy-goal-spec.md
	BoardPolicyGoalSpec []byte
	// BoardPolicyLevelsSpec is what the levels manual, auto and full auto of a beam mean, and how a goal takes one.
	//
	//go:embed board-policy-levels-spec.md
	BoardPolicyLevelsSpec []byte
	// BoardPolicyEvaluationSpec is the instruction of the run that evaluates a project's approved goal.
	//
	//go:embed board-policy-evaluation-spec.md
	BoardPolicyEvaluationSpec []byte
	// BoardPolicySessionSpec is how a session opened from the prime's board button does its work.
	//
	//go:embed board-policy-session-spec.md
	BoardPolicySessionSpec []byte
)

// The registered names of the board policy's topics.
const (
	// BoardPolicyNotesSpecName is the registered name of the board policy's notes topic.
	BoardPolicyNotesSpecName = "board-policy-notes-spec"
	// BoardPolicyTasksSpecName is the registered name of the board policy's tasks topic.
	BoardPolicyTasksSpecName = "board-policy-tasks-spec"
	// BoardPolicyBenchesSpecName is the registered name of the board policy's benches topic.
	BoardPolicyBenchesSpecName = "board-policy-benches-spec"
	// BoardPolicyOperatorWordSpecName is the registered name of the board policy's operator-word topic.
	BoardPolicyOperatorWordSpecName = "board-policy-operator-word-spec"
	// BoardPolicyGoalSpecName is the registered name of the board policy's goal topic.
	BoardPolicyGoalSpecName = "board-policy-goal-spec"
	// BoardPolicyLevelsSpecName is the registered name of the board policy's levels topic.
	BoardPolicyLevelsSpecName = "board-policy-levels-spec"
	// BoardPolicyEvaluationSpecName is the registered name of the board policy's evaluation topic.
	BoardPolicyEvaluationSpecName = "board-policy-evaluation-spec"
	// BoardPolicySessionSpecName is the registered name of the board policy's session topic.
	BoardPolicySessionSpecName = "board-policy-session-spec"
)

// BoardIntakeSpec is the shipped-default rule set for intake:
// which issues it takes in, who runs it, and how an issue from an account the hub does not trust is vetted.
// It is read through `lym board intake rules`.
//
//go:embed board-intake-spec.md
var BoardIntakeSpec []byte

// BoardIntakeSpecName is the registered name of the intake rule set.
const BoardIntakeSpecName = "board-intake-spec"

// BeamTriageSpec is the shipped-default triage instruction: how the notes of a triage line become tasks.
// It is read through `lym beam triage-rules`.
//
//go:embed beam-triage-spec.md
var BeamTriageSpec []byte

// BeamTriageSpecName is the registered name of the triage instruction.
const BeamTriageSpecName = "beam-triage-spec"

// GateTimedHostSpec is the shipped-default rule on the `--host` value of the gate calls whose times a run compares.
// It is read through `lym gate timed-host-rule` when such calls are run or allowed.
//
//go:embed gate-timed-host-spec.md
var GateTimedHostSpec []byte

// GateTimedHostSpecName is the registered name of the timed-host rule.
const GateTimedHostSpecName = "gate-timed-host-spec"

// RewriteCoordinatorSpec is the shipped-default instruction of a rewrite's coordinator, its leads and its checkers.
// It is read at its deployed path, which a `lym rewrite new` task points at.
//
//go:embed rewrite-coordinator-spec.md
var RewriteCoordinatorSpec []byte

// RewriteCoordinatorSpecName is the registered name of the rewrite instruction.
const RewriteCoordinatorSpecName = "rewrite-coordinator-spec"

// SelfreportContentSpec is the shipped-default rule on what a report to LoomYard's public repository may hold.
// It is read through `lym selfreport content-rule` before a report is written.
//
//go:embed selfreport-content-spec.md
var SelfreportContentSpec []byte

// SelfreportContentSpecName is the registered name of the report content rule.
const SelfreportContentSpecName = "selfreport-content-spec"

// registryEntry pairs one spec's registered name with the embedded default bytes behind it.
type registryEntry struct {
	name string
	def  *[]byte
}

// entries is the ordered name-to-default registry.
// `lym stencil list` prints the specs in this order.
// A registered name starts with its owning product's name:
// the text before the first "-" names the family directory the spec deploys under.
var entries = []registryEntry{
	{"loom-plan-spec", &LoomPlanSpec},
	{"loom-plan-checks-spec", &LoomPlanChecksSpec},
	{"loom-plan-csharp-spec", &LoomPlanCSharpSpec},
	{"loom-parts-spec", &LoomPartsSpec},
	{LoomFinalSummarySpecName, &LoomFinalSummarySpec},
	{LoomRunCallsSpecName, &LoomRunCallsSpec},
	{"loom-discussion-spec", &LoomDiscussionSpec},
	{"landing-fixer-report-spec", &LandingFixerReportSpec},
	{"landing-fix-review-spec", &LandingFixReviewSpec},
	{"twill-lens-report-spec", &TwillLensReportSpec},
	{"raddle-proposal-spec", &RaddleProposalSpec},
	{BoardEntryTypesSpecName, &BoardEntryTypesSpec},
	{BoardPolicyNotesSpecName, &BoardPolicyNotesSpec},
	{BoardPolicyTasksSpecName, &BoardPolicyTasksSpec},
	{BoardPolicyBenchesSpecName, &BoardPolicyBenchesSpec},
	{BoardPolicyOperatorWordSpecName, &BoardPolicyOperatorWordSpec},
	{BoardPolicyGoalSpecName, &BoardPolicyGoalSpec},
	{BoardPolicyLevelsSpecName, &BoardPolicyLevelsSpec},
	{BoardPolicyEvaluationSpecName, &BoardPolicyEvaluationSpec},
	{BoardPolicySessionSpecName, &BoardPolicySessionSpec},
	{BoardIntakeSpecName, &BoardIntakeSpec},
	{BeamTriageSpecName, &BeamTriageSpec},
	{GateTimedHostSpecName, &GateTimedHostSpec},
	{RewriteCoordinatorSpecName, &RewriteCoordinatorSpec},
	{SelfreportContentSpecName, &SelfreportContentSpec},
}

// registry gives the name and shipped-default content of every registered spec.
type registry struct{}

// Names returns every registered spec's name, in registration order.
func (registry) Names() []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.name
	}
	return names
}

// Default returns name's shipped default content, and whether name is a known spec.
func (registry) Default(name string) ([]byte, bool) {
	for _, e := range entries {
		if e.name == name {
			return *e.def, true
		}
	}
	return nil, false
}

// Registry returns the stencilstore.Registry backed by this package's embedded defaults.
// No engine may import this package:
// an engine reads a deployed spec by path, never through the registry.
func Registry() stencilstore.Registry {
	return registry{}
}
