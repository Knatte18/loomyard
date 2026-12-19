// strand.go declares how one batch attempt runs as a gated cold strand and how its end is judged.
// It holds the strand seam, the attempt's spawn spec, the batch's must-pass gates and the verdict of a waited result.

package weaverengine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// batchGateAttempts is the re-prompt budget of each of a batch attempt's own gate entries.
const batchGateAttempts = 3

// batchGateSite labels the batch attempt gates' verify runs in the running marker.
const batchGateSite = "weaver batch gate"

// driftAmendStep is the parent's step a NEEDS_PARENT report's need names to hand an intended drift over.
const driftAmendStep = "lym drift amend"

// batchGateWayForward opens the findings of a failed batch gate entry.
const batchGateWayForward = "Fix every failure below, commit your fixes, and end your turn."

// The kinds of verdict classifyAttempt reaches over a waited attempt.
const (
	// verdictRecordable is a done attempt whose report is OK and whose gates all passed.
	verdictRecordable = "recordable"
	// verdictFailed is an attempt that ended without a recordable result.
	verdictFailed = "failed"
	// verdictLost is an attempt that ended on a machinery loss, which says nothing of its work.
	verdictLost = "lost"
	// verdictNeedsParent is an attempt that stopped on a step only the run's parent can take.
	verdictNeedsParent = "needs_parent"
)

// StrandRunner is the part of *shuttleengine.Runner that Weaver drives:
// starting a gated strand, probing for a live one, and stopping one by guid.
// EngineName names the engine a rung's model choice launches on, which the attempt's prompt is rendered for.
type StrandRunner interface {
	shuttleengine.EngineNamer
	// StartGated starts spec with gate and returns once the strand is past its provider's startup gates.
	StartGated(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (*shuttleengine.Run, error)
	// ProbeGated finds the live run matching spec's output files and reports whether one exists, without waiting on it.
	ProbeGated(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (*shuttleengine.Run, bool, error)
	// StopStrand ends the strand guid names and records the stop on its run.
	StopStrand(guid string) error
}

var _ StrandRunner = (*shuttleengine.Runner)(nil)

// attemptLaunch is what attemptSpec builds one attempt's spawn from.
type attemptLaunch struct {
	// Prompt is the rendered batch prompt.
	Prompt []byte
	// Engine names the engine Prompt was rendered for, the one Choice launches on.
	Engine string
	// ReportPath is the attempt's report file, the strand's only output file.
	ReportPath string
	// Choice is the model choice of the attempt's ladder rung.
	Choice shuttleengine.ModelChoice
	// Label names the batch as NN-<slug> and names the strand's run directory.
	Label string
	// Skills are the hub's language skills, loaded after the implementer role's own.
	Skills []string
	// Timeout bounds the attempt's strand from its spawn, or from an attach for a strand a crash left.
	Timeout time.Duration
	// RowName is the recipe row the run serves, which the attempt's session records as its kind.
	RowName string
}

// attemptSpec builds the spawn of one batch attempt.
// The attempt runs autonomously under the implementer role's skills, in a pane with no operator.
func attemptSpec(in attemptLaunch) shuttleengine.Spec {
	return shuttleengine.Spec{
		Timeout:      in.Timeout,
		Prompt:       string(in.Prompt),
		PromptEngine: in.Engine,
		OutputFiles:  []string{in.ReportPath},
		ModelChoice:  in.Choice,
		ConfigRole:   agentconfig.RoleWebster,
		Skills:       in.Skills,
		Role:         BatchStrandRole,
		RowName:      in.RowName,
		Segment:      segmentcolor.Webster,
		Round:        in.Label,
	}
}

// batchGateName names the one must-pass gate entry a batch attempt carries of its own.
const batchGateName = "batch"

// batchGateCall returns the gate call of one batch attempt: one `card` call over every card of the batch.
// It runs the cards' own packages alone.
// The plan-level verify after the last batch runs the dependent packages, the guard tests and the main packages once.
// A gate config without the `card` key refuses with the config's way forward.
func batchGateCall(geom Geometry, cards []planparser.Card) (string, error) {
	if geom.GateConfig == nil {
		return "", errors.New("weaver: the geometry carries no gate config reader; way forward: the CLI layer must set Geometry.GateConfig")
	}
	cfg, err := geom.GateConfig()
	if err != nil {
		return "", fmt.Errorf("weaver: read the gate config for the batch gate: %w", err)
	}
	ids := make([]string, 0, len(cards))
	for _, card := range cards {
		ids = append(ids, card.ID())
	}
	return cfg.GateCall(gateslot.CardGateKey, ids...)
}

// batchGateSpec returns the must-pass gates of one batch attempt's strand, so the agent fixes its own gate failures.
// The batch's gate call comes first, then rowGates.
// The batch's entry runs its call through verifytree.Verify under the geometry's pause hold, with a budget of re-prompts.
// The attempt's report at reportPath may ask the parent for a drift amendment.
// The row entry named driftGate then hands its failure to the parent.
// Every other row entry is unchanged, and so is a pass_on_cap drift entry, which may not fail terminally.
func batchGateSpec(geom Geometry, cards []planparser.Card, rowGates shuttleengine.GateSpec, driftGate, reportPath string) (shuttleengine.GateSpec, error) {
	call, err := batchGateCall(geom, cards)
	if err != nil {
		return nil, err
	}
	spec := shuttleengine.GateSpec{{Name: batchGateName, Gate: batchGateClosure(geom, batchGateName, call), Attempts: batchGateAttempts}}
	for _, entry := range rowGates {
		if driftGate != "" && entry.Name == driftGate && entry.Gate != nil && !entry.PassOnCap {
			entry.Gate = driftGateHandedToParent(entry.Gate, reportPath)
		}
		spec = append(spec, entry)
	}
	return spec, nil
}

// asksForDriftAmend reports whether report is a NEEDS_PARENT report whose need names the drift amendment.
func asksForDriftAmend(report *runplan.Report) bool {
	return report.Status == runplan.ReportStatusNeedsParent && strings.Contains(report.Need, driftAmendStep)
}

// driftGateHandedToParent returns gate with one change to its failures.
// A failure is terminal once the report at reportPath asks the parent for a drift amendment.
// A drift the batch intends is accepted only by the parent's drift amendment, which no re-prompt of the attempt can make,
// so the attempt ends at once and its NEEDS_PARENT stops the row for the parent.
// A NEEDS_PARENT report for another step leaves the failure to the entry's re-prompts.
// The gate still runs first, so a drift the code has cleared passes whatever the report says.
func driftGateHandedToParent(gate shuttleengine.Gate, reportPath string) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		result, err := gate()
		if err != nil || result.Passed || result.Pending || result.Terminal {
			return result, err
		}
		report, parseErr := runplan.ParseReport(reportPath)
		if parseErr != nil || !asksForDriftAmend(report) {
			return result, nil
		}
		result.Terminal = true
		result.Findings = fmt.Sprintf("The attempt reported NEEDS_PARENT (%s), so the drift below goes to the parent's lym drift amend.\n\n%s", report.Need, result.Findings)
		return result, nil
	}
}

// batchGateClosure returns the gate that runs call through verifytree.Verify at each arrival.
// A dirty tree and a failed run fail with findings the agent reads.
// A run that judged no code fails terminally.
// So does one whose only failures are test packages over their time budget, cost baseline or test count.
func batchGateClosure(geom Geometry, name, call string) shuttleengine.Gate {
	paths := verifytree.NewPaths(geom.PaneCwd, geom.VerifyDir)
	attempt := 0
	return func() (shuttleengine.GateResult, error) {
		attempt++
		site := verifytree.Site{Label: batchGateSite, Attempt: attempt, Hold: geom.VerifyHold}
		res, err := verifytree.Verify(context.Background(), paths, site, call)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("weaver: batch gate %s: %w", name, err)
		}
		switch res.Status {
		case verifytree.StatusPassed, verifytree.StatusSkipped:
			return shuttleengine.GateResult{Passed: true}, nil
		case verifytree.StatusDirty:
			return shuttleengine.GateResult{Findings: verifytree.UncommittedFindings(res.Dirty)}, nil
		}
		if res.Unjudged() {
			return shuttleengine.GateResult{Terminal: true, Findings: unjudgedFindings(res)}, nil
		}
		if res.BudgetOnly() {
			return shuttleengine.GateResult{Terminal: true, Findings: budgetFindings(res)}, nil
		}
		output, err := readVerifyLog(res.Log)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		report := failureReport(call, attempt, batchGateAttempts, res, output)
		return shuttleengine.GateResult{Findings: runplan.RenderVerifyGateFindings(report, batchGateWayForward)}, nil
	}
}

// unjudgedFindings words a verify that judged no code, which no code change mends.
func unjudgedFindings(res verifytree.Result) string {
	return fmt.Sprintf("The verify command's %s, so no test judged the code: %s. No change to the code mends it; before it runs again, note that %s; output: %s.", res.UnjudgedStop(), res.Detail, res.UnjudgedAdvice(), res.Log)
}

// budgetFindings words a verify whose only failures are test packages over time budget, cost baseline or test count.
// No fixer gets such a verify.
func budgetFindings(res verifytree.Result) string {
	return fmt.Sprintf("The verify command's %s. No rerun or fixer mends it, so the run stops here; way forward: %s; output: %s.", res.BudgetStop(), res.BudgetAdvice(), res.Log)
}

// readVerifyLog returns the content of the verify log at path.
func readVerifyLog(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("weaver: read verify log %s: %w", path, err)
	}
	return string(data), nil
}

// failureReport builds the verify-failure record of a failed run of command.
// A timed-out run carries its timeout and the log tail.
// A failure that names no test carries the log tail alone, and any other carries its failing identities.
func failureReport(command string, attempt, budget int, res verifytree.Result, output string) runplan.VerifyGateReport {
	report := runplan.VerifyGateReport{Attempt: attempt, Cap: budget, Command: command, ExitCode: res.ExitCode, LogPath: res.Log}
	if res.TimedOut {
		report.TimedOut = res.Detail
		report.LogTail = runplan.LogTail(output)
		return report
	}
	failures := runplan.ParseVerifyRun(output, false)
	if len(failures) == 1 && failures[0].Kind == runplan.FailureKindOpaque {
		report.LogTail = runplan.LogTail(output)
		return report
	}
	report.Failures = failures
	return report
}

// attemptVerdict is how one waited attempt ended.
type attemptVerdict struct {
	// Kind is one of the verdict constants.
	Kind string
	// Cause says why a failed or lost attempt ended so.
	Cause string
	// Need is the step only the parent can take, set for a needs-parent verdict.
	Need string
	// DriftGateFailed reports that the drift gate entry still failed when the attempt asked for a drift amendment.
	// Only the parent's drift amendment then settles the stop; it is set for a needs-parent verdict alone.
	DriftGateFailed bool
	// Report is the attempt's parsed report, nil when none parsed.
	Report *runplan.Report
}

// classifyAttempt judges one waited result into a verdict.
// A wait error from reed, a dead strand and a provider API error are machinery losses.
// A timeout, a missing or unparseable report, a FAILED report and a gate that failed after its re-prompts are failures.
// A NEEDS_PARENT report stops for its need, and an OK report with every gate passed is recordable.
// A needs-parent verdict records whether it asks for a drift amendment while the gate entry named driftGate fails.
func classifyAttempt(result shuttleengine.Result, waitErr error, reportPath, driftGate string) attemptVerdict {
	if waitErr != nil {
		return attemptVerdict{Kind: verdictLost, Cause: fmt.Sprintf("waiting on the strand failed: %v", waitErr)}
	}
	switch result.Outcome {
	case shuttleengine.OutcomeDied:
		return attemptVerdict{Kind: verdictLost, Cause: "the strand died before it wrote its report"}
	case shuttleengine.OutcomeAPIError:
		return attemptVerdict{Kind: verdictLost, Cause: fmt.Sprintf("the provider's API ended the strand's turn on an error: %s", result.APIError)}
	case shuttleengine.OutcomeTimeout:
		return attemptVerdict{Kind: verdictFailed, Cause: "the attempt timed out before it wrote its report"}
	case shuttleengine.OutcomeDone:
	default:
		return attemptVerdict{Kind: verdictFailed, Cause: fmt.Sprintf("the strand ended with outcome %q", result.Outcome)}
	}

	report, err := runplan.ParseReport(reportPath)
	if errors.Is(err, fs.ErrNotExist) {
		return attemptVerdict{Kind: verdictFailed, Cause: fmt.Sprintf("the attempt wrote no report at %s", reportPath)}
	}
	if err != nil {
		return attemptVerdict{Kind: verdictFailed, Cause: fmt.Sprintf("the attempt's report does not parse: %v", err)}
	}
	switch report.Status {
	case runplan.ReportStatusNeedsParent:
		return attemptVerdict{Kind: verdictNeedsParent, Need: report.Need, DriftGateFailed: asksForDriftAmend(report) && entryFailed(result.Gate, driftGate), Report: report}
	case runplan.ReportStatusFailed:
		return attemptVerdict{Kind: verdictFailed, Cause: "the attempt reported status FAILED", Report: report}
	}
	if result.Gate != nil && !result.Gate.Passed {
		return attemptVerdict{Kind: verdictFailed, Cause: gateFailureCause(result.Gate), Report: report}
	}
	return attemptVerdict{Kind: verdictRecordable, Report: report}
}

// entryFailed reports whether gate holds a failed entry named name; a nil gate and an empty name hold none.
func entryFailed(gate *shuttleengine.GateOutcome, name string) bool {
	if gate == nil || name == "" {
		return false
	}
	for _, entry := range gate.Entries {
		if entry.Name == name && entry.State == shuttleengine.GateEntryFailed {
			return true
		}
	}
	return false
}

// gateFailureCause words the gate failure of an attempt that ended with a failing gate.
func gateFailureCause(gate *shuttleengine.GateOutcome) string {
	cause := "a batch gate still failed after its re-prompts"
	for _, entry := range gate.Entries {
		if entry.State == shuttleengine.GateEntryFailed {
			cause += fmt.Sprintf(": entry %q after %d re-prompt(s)", entry.Name, entry.Attempts)
			break
		}
	}
	findings := gate.Findings
	if gate.Reason != "" {
		findings = gate.Reason
	}
	if findings = strings.TrimSpace(findings); findings != "" {
		cause += "\n" + findings
	}
	return cause
}

// StrandStopError is a strand that could not be stopped, with its guid and the cause.
type StrandStopError struct {
	GUID string
	Err  error
}

// Error names the strand and the way forward: remove it with reed, then re-step the row.
func (e *StrandStopError) Error() string {
	return fmt.Sprintf("weaver: could not stop strand %s: %v; way forward: remove it with `lym reed remove %s`, then re-step the row", e.GUID, e.Err, e.GUID)
}

// Unwrap returns the stop's own error.
func (e *StrandStopError) Unwrap() error { return e.Err }

// stopAttempt stops the strand guid names through the runner's stop verb, which records the stop on the strand's run.
// A failure returns a *StrandStopError.
// An empty guid names no strand, so nothing is stopped.
func stopAttempt(runner StrandRunner, guid string) error {
	if guid == "" {
		return nil
	}
	if err := shuttleengine.IgnoreStrandNotListed(runner.StopStrand(guid)); err != nil {
		return &StrandStopError{GUID: guid, Err: err}
	}
	return nil
}
