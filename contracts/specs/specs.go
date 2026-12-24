// specs.go embeds every normative doc deployed alongside stencils and declares the name-to-default registry.
// The registry is what internal/stencilstore.Registry consumes.
// Each doc lives in this directory because //go:embed reaches only files at or below its own directory,
// and its patterns may not contain "..".

package specs

import (
	_ "embed"

	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// LoomPlanSpec is the shipped-default content of the plan format contract.
// It is the grammar the plan gates parse a written plan against.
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
// Parts-Write writes the parts file against its format and checks, and internal/partsparser parses it.
//
//go:embed loom-parts-spec.md
var LoomPartsSpec []byte

// LoomFinalSummarySpec is the final-summary format contract's shipped-default content.
// Every producer of a task's final summary writes against its format, validation and content rules.
// Its consumers parse it.
// Its writers and reviewers read it through `lym loom description-rules`, or by its deployed path.
//
//go:embed loom-final-summary-spec.md
var LoomFinalSummarySpec []byte

// LoomFinalSummarySpecName is the registered name of the final-summary spec, which a reader passes to stencilstore.
const LoomFinalSummarySpecName = "loom-final-summary-spec"

// LoomRunCallsSpec is the shipped-default rule set for the calls made on a run while it goes:
// the causes of a review escalation, who settles a call, how one is recorded and what a closed scope takes.
// The run's parent, its forks and the arbiter read it through `lym loom call-rules`.
//
//go:embed loom-run-calls-spec.md
var LoomRunCallsSpec []byte

// LoomRunCallsSpecName is the registered name of the run-calls spec, which a reader passes to stencilstore.
const LoomRunCallsSpecName = "loom-run-calls-spec"

// LoomDiscussionSpec is the decision-record, support-log and relevant-list format contract's shipped-default content.
// Every writer of these files writes against its format, and internal/discussionparser checks it.
//
//go:embed loom-discussion-spec.md
var LoomDiscussionSpec []byte

// LandingFixerReportSpec is the merge fixer's report format contract's shipped-default content.
// The fixer writes its end-of-turn report against it, and internal/landingshed parses it.
//
//go:embed landing-fixer-report-spec.md
var LandingFixerReportSpec []byte

// LandingFixReviewSpec is the fix review's report format contract's shipped-default content.
// The fix review writes its report against it, and internal/landingshed parses it.
//
//go:embed landing-fix-review-spec.md
var LandingFixReviewSpec []byte

// TwillLensReportSpec is the lens report format contract's shipped-default content.
// Every lens review's writer saves each lens fork's report against its format.
//
//go:embed twill-lens-report-spec.md
var TwillLensReportSpec []byte

// RaddleProposalSpec is the raddle proposal format contract's shipped-default content.
// The raddle agent writes its proposal against its format, and internal/raddleparser parses it.
//
//go:embed raddle-proposal-spec.md
var RaddleProposalSpec []byte

// BoardEntryTypesSpec is the shipped-default rule set for what each board entry type becomes as a task.
// It names the recipe and profile of each type, the bundling rule and the rules on paths and waits,
// and every session that makes, promotes, bundles or changes a task reads it through `lym board entry-types`.
//
//go:embed board-entry-types-spec.md
var BoardEntryTypesSpec []byte

// BoardEntryTypesSpecName is the registered name of the entry-type rule set, which a reader passes to stencilstore.
const BoardEntryTypesSpecName = "board-entry-types-spec"

// The board policy's topics: the rules a session keeping the board for the operator follows, one spec per step.
// The board-policy skill names each topic's verb, and any other reader prints a topic through `lym board policy <topic>`.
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
	// BoardPolicySessionSpec is how a session opened from the prime's board button does its work.
	//
	//go:embed board-policy-session-spec.md
	BoardPolicySessionSpec []byte
)

// The registered names of the board policy's topics, which a reader passes to stencilstore.
const (
	// BoardPolicyNotesSpecName is the registered name of the board policy's notes topic.
	// A reader passes it to stencilstore.
	BoardPolicyNotesSpecName = "board-policy-notes-spec"
	// BoardPolicyTasksSpecName is the registered name of the board policy's tasks topic.
	// A reader passes it to stencilstore.
	BoardPolicyTasksSpecName = "board-policy-tasks-spec"
	// BoardPolicyBenchesSpecName is the registered name of the board policy's benches topic.
	// A reader passes it to stencilstore.
	BoardPolicyBenchesSpecName = "board-policy-benches-spec"
	// BoardPolicyOperatorWordSpecName is the registered name of the board policy's operator-word topic.
	// A reader passes it to stencilstore.
	BoardPolicyOperatorWordSpecName = "board-policy-operator-word-spec"
	// BoardPolicySessionSpecName is the registered name of the board policy's session topic.
	// A reader passes it to stencilstore.
	BoardPolicySessionSpecName = "board-policy-session-spec"
)

// BoardIntakeSpec is the shipped-default rule set for intake:
// which issues it takes in, who runs it, and how an issue from an account the hub does not trust is vetted.
// The orch, the intake agent and every session with the board skill read it through `lym board intake rules`.
//
//go:embed board-intake-spec.md
var BoardIntakeSpec []byte

// BoardIntakeSpecName is the registered name of the intake rule set, which a reader passes to stencilstore.
const BoardIntakeSpecName = "board-intake-spec"

// BeamTriageSpec is the shipped-default triage instruction: how the notes of a triage line become tasks.
// The triage agent and the orch both settle a triage line by it, reading it through `lym beam triage-rules`.
//
//go:embed beam-triage-spec.md
var BeamTriageSpec []byte

// BeamTriageSpecName is the registered name of the triage instruction, which a reader passes to stencilstore.
const BeamTriageSpecName = "beam-triage-spec"

// GateTimedHostSpec is the shipped-default rule on the `--host` value of the gate calls whose times a run compares.
// Every session that runs or allows such calls reads it through `lym gate timed-host-rule`.
//
//go:embed gate-timed-host-spec.md
var GateTimedHostSpec []byte

// GateTimedHostSpecName is the registered name of the timed-host rule, which a reader passes to stencilstore.
const GateTimedHostSpecName = "gate-timed-host-spec"

// RewriteCoordinatorSpec is the shipped-default instruction of a rewrite's coordinator, its leads and its checkers.
// The body of the task `lym rewrite new` files points at its deployed path.
//
//go:embed rewrite-coordinator-spec.md
var RewriteCoordinatorSpec []byte

// RewriteCoordinatorSpecName is the registered name of the rewrite instruction, which a reader passes to stencilstore.
const RewriteCoordinatorSpecName = "rewrite-coordinator-spec"

// registryEntry pairs one spec's registered name with the embedded default bytes behind it.
type registryEntry struct {
	name string
	def  *[]byte
}

// entries is the ordered name-to-default registry.
// `lym stencil list` prints the specs in this order.
// A registered name starts with its owning product's name.
// stencilstore.RelPath derives the family directory from the text before the first "-".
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
	{BoardPolicySessionSpecName, &BoardPolicySessionSpec},
	{BoardIntakeSpecName, &BoardIntakeSpec},
	{BeamTriageSpecName, &BeamTriageSpec},
	{GateTimedHostSpecName, &GateTimedHostSpec},
	{RewriteCoordinatorSpecName, &RewriteCoordinatorSpec},
}

// registry implements stencilstore.Registry over entries.
type registry struct{}

// Names returns every registered spec's name, in entries' declared order.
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
// The returned registry is passed to stencilstore.Reconcile against a specs baseDir.
// No engine imports this package;
// an engine reads a deployed spec by path, never through the registry.
func Registry() stencilstore.Registry {
	return registry{}
}
