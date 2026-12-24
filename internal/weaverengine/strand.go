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

// batchGateSite labels the verify runs of the batch attempt gates in the running marker.
const batchGateSite = "weaver batch gate"

// driftAmendStep is the parent's step a NEEDS_PARENT report's need names to hand an intended drift over.
const driftAmendStep = "lym drift amend"

// batchGateWayForward opens the findings of a failed batch gate entry.
const batchGateWayForward = "Fix every failure below, commit your fixes, and end your turn."

// The kinds of verdict that `classifyAttempt` gives a waited attempt.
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

// StrandRunner is the set of operations on gated strands:
// starting one, probing for a live one, and stopping one by guid.
type StrandRunner interface {
	shuttleengine.EngineNamer
	// StartGated starts spec with gate and returns once the strand is past its provider's startup gates.
	StartGated(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (*shuttleengine.Run, error)
	// ProbeGated finds the live run matching spec's output files and reports whether one exists, without waiting on it.
	ProbeGated(spec shuttleengine.Spec, gate shuttleengine.GateSpec) (*shuttleengine.Run, bool, error)
	// StopStrand ends the strand guid names.
	StopStrand(guid string) error
}

var _ StrandRunner = (*shuttleengine.Runner)(nil)

// attemptLaunch holds the inputs of one batch attempt's spawn.
type attemptLaunch struct {
	Prompt []byte
	// Engine names the engine Prompt was rendered for, the one Choice launches on.
	Engine string
	// ReportPath is the attempt's report file, the strand's only output file.
	ReportPath string
	// Choice is the model choice of the attempt's ladder rung.
	Choice shuttleengine.ModelChoice
	// Label names the batch as NN-<slug>.
	Label string
	// Skills are the hub's language skills.
	Skills []string
	// Timeout bounds how long the attempt's strand runs.
	Timeout time.Duration
	// RowName is the recipe row the run serves.
	RowName string
}

// attemptSpec returns the spawn of one batch attempt.
func attemptSpec(in attemptLaunch) shuttleengine.Spec {
	return shuttleengine.Spec{
		Timeout:      in.Timeout,
		Prompt:       string(in.Prompt),
		PromptEngine: in.Engine,
		OutputFiles:  []string{in.ReportPath},
		ModelChoice:  in.Choice,
		ConfigRole:   agentconfig.RoleWeaver,
		Skills:       in.Skills,
		Role:         BatchStrandRole,
		RowName:      in.RowName,
		Segment:      segmentcolor.Weaver,
		Round:        in.Label,
	}
}

// batchGateName names the one must-pass gate entry a batch attempt carries of its own.
const batchGateName = "batch"

// batchGateCall returns the gate call of one batch attempt: one `card` call over every card of the batch.
// geom must carry a gate config reader.
// The config it reads must have a `card` key.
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

// batchGateSpec returns the must-pass gates of one batch attempt's strand.
// The batch's own gate comes first, with batchGateAttempts re-prompts, and rowGates follow.
// Of rowGates, only the entry named driftGate changes:
// its failure becomes terminal once the report at reportPath asks the parent for a drift amendment.
// A pass_on_cap entry may not fail terminally, so it is left as it is.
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

// driftGateHandedToParent returns gate with its failures made terminal once the report at reportPath
// asks the parent for a drift amendment.
// A drift the batch intends is accepted only by that amendment, which no re-prompt can make.
// The failure therefore ends the attempt at once, and its NEEDS_PARENT stops the row for the parent.
// A NEEDS_PARENT report for another step leaves the failure to the re-prompts.
// A gate that passes stays passing, whatever the report says.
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

// batchGateClosure returns the gate that runs call at each arrival.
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
	// It is set for a needs-parent verdict alone.
	DriftGateFailed bool
	// Report is the attempt's parsed report, nil when none parsed.
	Report *runplan.Report
}

// classifyAttempt returns the verdict of one waited attempt.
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

// Error returns the message that names the strand and the way forward.
func (e *StrandStopError) Error() string {
	return fmt.Sprintf("weaver: could not stop strand %s: %v; way forward: remove it with `lym reed remove %s`, then re-step the row", e.GUID, e.Err, e.GUID)
}

// Unwrap returns the stop's own error.
func (e *StrandStopError) Unwrap() error { return e.Err }

// stopAttempt stops the strand guid names.
// A failure returns a `*StrandStopError`.
// An empty guid names no strand, so nothing is stopped.
func stopAttempt(runner StrandRunner, guid string) error {
	if guid == "" {
		return nil
	}
	if err := runner.StopStrand(guid); err != nil {
		return &StrandStopError{GUID: guid, Err: err}
	}
	return nil
}
