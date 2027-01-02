// fix.go implements the fix half of a round: a fresh fixer over an accepted review, or one a previous session left live.
// The half neither waits on, messages nor knows of the review half;
// it knows the review only by the digest it is told and the file it reads.

package burlerengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/friction"
	"github.com/Knatte18/loomyard/internal/lenses"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tentconfig"
)

// fixRolePrefix is the role prefix of the fix half's one seat.
const fixRolePrefix = "burler-fix"

// FixChairRole returns the strand role the fix half's chair runs under for a profile whose RolePrefix is rolePrefix.
func FixChairRole(rolePrefix string) string {
	return ledRole(rolePrefix, fixRolePrefix)
}

// skippedFixerReport is the fixer report written when the fix half is skipped.
// It applies when the review held no findings and the round's gates passed.
var skippedFixerReport = "---\nspawned: false\ndispositions: []\n---\n\n" +
	"# Fixer report\n\n" +
	"## Changes\n\n" +
	"Nothing fixed: the review held no findings and the round's gates passed, so no fixer was spawned.\n\n" +
	"## Disputed\n\n" +
	"(none)\n\n" +
	"## Deferred\n\n" +
	"(none)\n"

// skippedRoutedFixerReport is the fixer report written when the fix half is skipped.
// It applies when the review's only findings are decision-class ones sent to the run's parent
// and the round's gates passed.
var skippedRoutedFixerReport = "---\nspawned: false\ndispositions: []\n---\n\n" +
	"# Fixer report\n\n" +
	"## Changes\n\n" +
	"Nothing fixed: the review held only decision findings, which went to the run's parent, and the round's gates passed, so no fixer was spawned.\n\n" +
	"## Disputed\n\n" +
	"(none)\n\n" +
	"## Deferred\n\n" +
	"(none)\n"

// skippedTerminalFixerReport is the fixer report written when the fix half is skipped.
// It applies when the review holds no fixer work and a gate stopped on a failure that no fixer mends.
var skippedTerminalFixerReport = "---\nspawned: false\ndispositions: []\n---\n\n" +
	"# Fixer report\n\n" +
	"## Changes\n\n" +
	"Nothing fixed: the review held no fixer work and a gate stopped on a failure that no fixer mends, so no fixer was spawned.\n\n" +
	"## Disputed\n\n" +
	"(none)\n\n" +
	"## Deferred\n\n" +
	"(none)\n"

// FixRerun says why a fix runs again over a review an earlier fixer session already worked.
// The zero value is a first fix over the review.
type FixRerun struct {
	// Reason says why the earlier session's work did not finish the round.
	Reason string
	// Report is where the earlier session's fixer report was archived, "" when it left none.
	Report string
}

// FixResult is the fix half's outcome.
type FixResult struct {
	Outcome         shuttleengine.Outcome
	FixerReportPath string
	Fix             Half
	// Gate is the fixer's gate outcome; nil means the fixer ran ungated or never ran.
	// A skipped fix whose gate stopped terminally holds a failed Gate whose Reason is the stop's findings.
	Gate *shuttleengine.GateOutcome
	// Skipped is true when no fixer was spawned: the review held no fixer work,
	// and the round's gates passed or one stopped on a failure that no fixer mends.
	// The fixer report was then written by the engine and Fix holds no session.
	Skipped bool
	// NotStarted is true when the fixer's provider never came up, as distinct from an agent that died mid-run.
	NotStarted bool
	// Lenses names the lenses of the fixer fan in fan order; nil for a single fixer.
	Lenses []string
	// Forks is the number of self-check forks the audit counted for a done twill fixer, 0 otherwise.
	Forks int
	// Warnings holds the audit's warnings for a done twill fixer.
	// It names a fork count other than the lens count and a fork that never returned a report.
	// It also names a point of the target that was not compared and a push the audit could not place.
	Warnings []string
}

// fixTable builds the fix half's one-seat table for p under opts: the fixer as the chair.
// The table is gated by opts.Gate, each entry repairing the fixer-report before it judges,
// and then by the fixer-report check, so a spawned, probed and resumed fixer are gated alike.
// The fixer reads the review file, writes the fixer-report and forks exactly when the profile names a fixer fan.
// The seat's model key stays zero in every round; opts.FixKey is read only to name the key in an engine refusal.
// values carries the marker values the seat's stencil is filled from; skills lists the skills the seat loads.
func (p *Profile) fixTable(opts RunOpts, values map[string]string, skills []string) seatengine.Table {
	// A fresh copy, so the caller's slice is never mutated;
	// off entries are wrapped too, since they never run and the wrap is harmless there.
	fixGate := make(shuttleengine.GateSpec, 0, len(opts.Gate)+1)
	for _, entry := range opts.Gate {
		entry.Gate = repairReportBeforeGate(entry.Gate, p.FixerReportPath)
		fixGate = append(fixGate, entry)
	}
	fixGate = append(fixGate, FixerReportGateEntry(p.FixerReportPath, p.ReviewPath, opts.DecisionsRouted))
	return seatengine.Table{
		RolePrefix: FixChairRole(p.RolePrefix),
		Segment:    p.segment(),
		Gate:       fixGate,
		Round:      opts.Round,
		RowName:    opts.RowName,
		Timeout:    opts.Timeout,
		ParentForm: seatengine.ParentAsk,
		Seats: []seatengine.Seat{
			{
				Stencil:       "burler-template-fixer",
				ModelChoice:   opts.Fix,
				Inputs:        []string{p.ReviewPath},
				Outputs:       []string{p.FixerReportPath},
				ConfigRole:    agentconfig.RoleBurler,
				TentKind:      tentconfig.KindBurlerFixer,
				TentFolders:   p.tentFolders(),
				Skills:        skills,
				Values:        values,
				ForkSubagents: p.FixFan != "",
			},
		},
	}
}

// tentFolders returns the folders of records that an overlay fix edits:
// each directory among the target's paths, and the directory of each file there.
// A fix of any other scope edits code alone and has none.
func (p *Profile) tentFolders() []string {
	if p.FixScope != FixScopeOverlay {
		return nil
	}
	var folders []string
	for _, path := range p.Target.Paths {
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			path = filepath.Dir(path)
		}
		if !slices.Contains(folders, path) {
			folders = append(folders, path)
		}
	}
	return folders
}

// Fix runs the fix half for p, tuned by opts, over the review whose accepted bytes hash to digest.
// It returns ErrReviewChanged when the review file no longer hashes to digest.
// A review with findings of any severity spawns the fixer.
// With opts.Rerun set, the fixer's work says why it runs again and names the report the earlier session left.
// With opts.DecisionsRouted, decision-class findings are no fixer work: the fixer's work line names them as not its own,
// and a review holding only those counts as one with none.
// A review with none runs opts.Gate once.
// When every gate passes, Fix writes the fixer report itself and returns a skipped OutcomeDone with no session.
// When a gate fails, the fixer is spawned with the failing gates' findings as its work.
// A gate that fails terminally spawns nothing:
// Fix writes the fixer report itself and returns a skipped OutcomeDone whose failed Gate holds the stop.
// A fixer that never starts because its provider never came up is OutcomeDied with NotStarted set and a nil error.
// A fixer that died or timed out is its outcome with a nil error.
// A fixer whose gate failed returns its Gate with a nil error.
// A fixer that is done while the review file changed is ErrReviewChanged.
// A fixer that could not be stopped is returned wrapped in ErrHalfNotStopped.
func (e *Engine) Fix(p Profile, opts RunOpts, digest string) (FixResult, error) {
	if err := p.validateFix(e.geom.WorktreeRoot, e.cfg); err != nil {
		return FixResult{}, err
	}
	findings, err := acceptedReview(&p, digest)
	if err != nil {
		return FixResult{}, err
	}

	work := findings
	if opts.DecisionsRouted {
		work = withoutClass(findings, ClassDecision)
	}
	routed := len(findings) - len(work)

	logger.Info("burler: fix starting", "round", opts.Round, "findings", len(findings), "routedDecisions", routed, "fixerReportPath", p.FixerReportPath)

	gateFindings := ""
	if len(work) == 0 {
		var terminalStop string
		gateFindings, terminalStop, err = checkGates(opts.Gate)
		if err != nil {
			return FixResult{}, err
		}
		if terminalStop != "" {
			return e.skipFix(&p, skippedTerminalFixerReport, &shuttleengine.GateOutcome{Reason: terminalStop, Findings: terminalStop})
		}
		if gateFindings == "" {
			report := skippedFixerReport
			if routed > 0 {
				report = skippedRoutedFixerReport
			}
			return e.skipFix(&p, report, nil)
		}
	}

	// The friction directive is optional bookkeeping, not a binding constraint,
	// so a transient stencil read failure here must never kill the round.
	notePath := friction.NotePath(e.frictionDir, opts.NoteID)
	frictionDirective, err := friction.Directive(notePath, e.stencilsDir, friction.RoleReviewFix)
	if err != nil {
		logger.Warn("burler: friction directive failed, continuing without one", "role", "review-fix", "stencil", "burler-step-fix", "error", err)
		frictionDirective = ""
	}

	dir, err := e.instructionDir("fix")
	if err != nil {
		return FixResult{}, err
	}
	paths := fixFilesIn(dir)
	gateFindingsPath := ""
	if gateFindings != "" {
		gateFindingsPath = filepath.Join(dir, "gate-findings.md")
		if err := os.WriteFile(gateFindingsPath, []byte(gateFindings), 0o644); err != nil {
			return FixResult{}, fmt.Errorf("burler: materialize instruction files: %w", err)
		}
	}
	conditions := fixConditions{guardsAccepted: e.geom.GuardsAccepted, decisionsRouted: opts.DecisionsRouted}
	prompt, err := composeFixPrompt(e.stencilsDir, e.geom.SpecsDir, e.seatEngine(opts.Fix), &p, frictionDirective, fixWork(p.ReviewPath, gateFindingsPath, routed > 0, opts.Rerun), conditions, paths)
	if err != nil {
		return FixResult{}, err
	}
	if err := writeInstructionFiles(prompt.Files); err != nil {
		return FixResult{}, err
	}

	seats, err := e.seats.Run(e.withForkTarget(p.fixTable(opts, prompt.Values, e.seatSkills(&p))))
	return e.concludeFix(&p, opts, digest, seats, err)
}

// withoutClass returns the findings whose class is not class, in order.
func withoutClass(findings []Finding, class Class) []Finding {
	kept := make([]Finding, 0, len(findings))
	for _, f := range findings {
		if f.Class != class {
			kept = append(kept, f)
		}
	}
	return kept
}

// skipFix writes report as the fixer report for p and returns the skipped fix result, carrying gate.
func (e *Engine) skipFix(p *Profile, report string, gate *shuttleengine.GateOutcome) (FixResult, error) {
	if err := os.MkdirAll(filepath.Dir(p.FixerReportPath), 0o755); err != nil {
		return FixResult{}, fmt.Errorf("burler: create the fixer report directory for %q: %w", p.FixerReportPath, err)
	}
	if err := os.WriteFile(p.FixerReportPath, []byte(report), 0o644); err != nil {
		return FixResult{}, fmt.Errorf("burler: write the skipped fixer report %q: %w", p.FixerReportPath, err)
	}
	logger.Info("burler: fix skipped, the review held no fixer work", "fixerReportPath", p.FixerReportPath, "gateStopped", gate != nil)
	return FixResult{Outcome: shuttleengine.OutcomeDone, FixerReportPath: p.FixerReportPath, Skipped: true, Gate: gate}, nil
}

// acceptedReview reads the review file at p.ReviewPath and returns its findings.
// It returns ErrReviewChanged when the bytes no longer hash to digest.
func acceptedReview(p *Profile, digest string) ([]Finding, error) {
	content, err := os.ReadFile(p.ReviewPath)
	if err != nil {
		return nil, fmt.Errorf("burler: read review file %q: %w", p.ReviewPath, err)
	}
	if reviewDigest(content) != digest {
		return nil, fmt.Errorf("%w: %q no longer holds the bytes the review half accepted; only the review half writes it", ErrReviewChanged, p.ReviewPath)
	}
	_, findings, err := ParseCurrentReview(content)
	if err != nil {
		return nil, fmt.Errorf("burler: the accepted review file is invalid: %w", err)
	}
	return findings, nil
}

// checkGates runs every entry of gate whose Attempts is above 0 once, in order.
// It returns the findings of the entries that did not pass, each under its entry name.
// It returns "" when every entry passes.
// An entry that fails terminally ends the run of the entries at once:
// its findings are returned as terminalStop, since no fixer mends such a stop.
// A closure error is returned wrapped with the entry's name.
func checkGates(gate shuttleengine.GateSpec) (findings, terminalStop string, err error) {
	var failed []string
	for _, entry := range gate {
		if entry.Attempts <= 0 {
			continue
		}
		result, err := entry.Gate()
		if err != nil {
			return "", "", fmt.Errorf("burler: gate %q could not run: %w", entry.Name, err)
		}
		if result.Passed {
			continue
		}
		if result.Terminal {
			return "", strings.TrimSpace(result.Findings), nil
		}
		failed = append(failed, fmt.Sprintf("## Gate %s\n\n%s\n", entry.Name, strings.TrimSpace(result.Findings)))
	}
	return strings.Join(failed, "\n"), "", nil
}

// ProbeFix reports the state of the fix half p describes under opts, without waiting on it.
// The state is live when there is a live fixer run.
// It is done when there is no live run and the fixer report is present; otherwise it is gone.
// A fixer that could not be stopped is wrapped in ErrHalfNotStopped.
func (e *Engine) ProbeFix(p Profile, opts RunOpts) (LiveHalf, error) {
	if err := p.validateFix(e.geom.WorktreeRoot, e.cfg); err != nil {
		return LiveHalf{}, err
	}
	table := e.withForkTarget(p.fixTable(opts, fixSeatValues(&p, fixFilesIn(e.probeDirOf())), e.seatSkills(&p)))
	return e.probeHalf(table, p.FixerReportPath)
}

// promptDeliverer is the optional capability of a live handle that can deliver a task prompt its agent never received.
// DeliverPendingPrompt delivers the prompt when the prompt's turn never started and reports whether it did.
type promptDeliverer interface {
	DeliverPendingPrompt() (bool, error)
}

// ResumeFix completes the fix half that ProbeFix reported live, attaching to that fixer instead of starting one.
// It then concludes the half against digest.
// Nothing is stopped or started.
// A task prompt the fixer never received is delivered first, when its live handle can deliver one.
func (e *Engine) ResumeFix(p Profile, opts RunOpts, digest string, live LiveHalf) (FixResult, error) {
	if live.State != HalfLive {
		return FixResult{}, fmt.Errorf("burler: resume needs the fix half live (state %d)", live.State)
	}
	if live.table == nil {
		return FixResult{}, fmt.Errorf("burler: resume needs the table ProbeFix found; way forward: take the LiveHalf from ProbeFix, or run the row again so it starts the fix fresh")
	}
	if err := p.validateFix(e.geom.WorktreeRoot, e.cfg); err != nil {
		return FixResult{}, err
	}

	logger.Info("burler: resuming a live fix", "round", opts.Round, "fixStrand", live.Handle.StrandGUID())

	if deliverer, ok := live.Handle.(promptDeliverer); ok {
		sent, err := deliverer.DeliverPendingPrompt()
		if err != nil {
			return FixResult{}, fmt.Errorf("burler: deliver the fix's task prompt before resuming: %w", err)
		}
		if sent {
			logger.Info("burler: delivered the fix's task prompt before resuming", "round", opts.Round, "fixStrand", live.Handle.StrandGUID())
		}
	}

	table := e.withForkTarget(p.fixTable(opts, fixSeatValues(&p, fixFilesIn(e.probeDirOf())), e.seatSkills(&p)))
	seats, err := e.seats.Resume(table, *live.table)
	return e.concludeFix(&p, opts, digest, seats, err)
}

// concludeFix turns the seats answer, the fixer's result and the run error into the fix half's one result.
// The accepted review is checked against digest.
func (e *Engine) concludeFix(p *Profile, opts RunOpts, digest string, seats seatengine.Result, runErr error) (FixResult, error) {
	fixer := seats.Chair
	facts := factsOfRun(fixer, runErr)
	facts.Fix, facts.FixFan, facts.LensCount = true, p.FixFan != "", len(p.fixLenses)
	decided := concludeHalf(facts)
	switch decided.Shape {
	case shapeNotStarted:
		return FixResult{Outcome: shuttleengine.OutcomeDied, FixerReportPath: p.FixerReportPath, Fix: Half{StartError: runErr.Error()}, NotStarted: true}, nil
	case shapeEmpty:
		if decided.TwillRefusal {
			return FixResult{}, twillEngineRefusal(opts, runErr)
		}
		return FixResult{}, decided.Err
	}

	if runErr == nil {
		logger.Info("burler: fix joined", "round", opts.Round, "fixOutcome", fixer.Outcome)
	}

	result := FixResult{Outcome: fixer.Outcome, FixerReportPath: p.FixerReportPath, Fix: halfOf(fixer, "", "")}
	if p.FixFan != "" {
		result.Lenses = lensNames(p.fixLenses)
	}
	if decided.Shape == shapeFull {
		result.Gate = fixer.Gate
	}
	if decided.AuditRan {
		for _, warning := range decided.Warnings {
			logger.Warn("burler: "+warning, "round", opts.Round)
		}
		result.Forks, result.Warnings = decided.Forks, decided.Warnings
	}
	for _, read := range decided.Reads {
		if read == readAcceptedReview {
			if _, err := acceptedReview(p, digest); err != nil {
				return result, err
			}
		}
	}
	return result, decided.Err
}

// lensNames returns the names of resolved in order.
func lensNames(resolved []lenses.Lens) []string {
	names := make([]string, len(resolved))
	for i, lens := range resolved {
		names[i] = lens.Name
	}
	return names
}

// engineRefusalError is a refusal whose text is its message.
// It matches shuttleengine.ErrRequirementsUnmet under errors.Is.
type engineRefusalError struct{ message string }

// Error implements error.
func (e *engineRefusalError) Error() string { return e.message }

// Unwrap supports errors.Is and errors.As.
func (e *engineRefusalError) Unwrap() error { return shuttleengine.ErrRequirementsUnmet }

// twillEngineRefusal words the refusal of a twill fixer whose engine cannot run fork subagents.
// It names the model key and the fan key from opts.
// err is the start error wrapping shuttleengine.ErrRequirementsUnmet.
// The message carries its own way-forward clause in place of the last one in err's text.
// With a key in opts.FixKey, that clause says to move the key to an engine with forks and resume;
// with none, to set shuttle.engine to such an engine or remove the fan from the profile, and re-run.
func twillEngineRefusal(opts RunOpts, err error) error {
	const wayForwardMarker = "; way forward: "
	refusal := err.Error()
	if cut := strings.LastIndex(refusal, wayForwardMarker); cut >= 0 {
		refusal = refusal[:cut]
	}
	modelKey := configengine.KeyName("shuttle", "engine")
	step := fmt.Sprintf("set %s to an engine with forks, or remove %s from the profile, and re-run", modelKey, opts.FixFanKey)
	if opts.FixKey.Key != "" {
		modelKey = configengine.KeyName(opts.FixKey.Module, opts.FixKey.Key)
		step = fmt.Sprintf("move %s to an engine with forks, then resume; setting the %s entry to \"\" reaches only rounds whose reviewer is spawned after the edit", modelKey, opts.FixFanKey)
	}
	return &engineRefusalError{message: fmt.Sprintf("burler: the twill fixer's fan from %s needs forks, which the engine of %s cannot run: %s%s%s", opts.FixFanKey, modelKey, refusal, wayForwardMarker, step)}
}
