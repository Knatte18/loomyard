// gates.go holds loomshed's discussion and plan gates and their checks, `lym loom validate-plan --rework`'s included.
// A gate and its self-check verb run the same check, so they never disagree about what is valid:
// this is the gate half of the Gate Self-Check Parity Invariant.

package loomshed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// formatDiscussionFindings returns findings as one semicolon-separated list.
// Each finding reads as its Error text,
// so that no second copy of the format can drift from it.
func formatDiscussionFindings(findings []discussionparser.Finding) string {
	parts := make([]string, len(findings))
	for i, f := range findings {
		parts[i] = f.Error()
	}
	return strings.Join(parts, "; ")
}

// formatPlanFindings returns findings as one semicolon-separated list.
// Each finding reads as its Error text, which carries its check, card, detail and severity,
// so that no second copy of the format can drift from it.
func formatPlanFindings(findings []planindex.Finding) string {
	parts := make([]string, len(findings))
	for i, f := range findings {
		parts[i] = f.Error()
	}
	return strings.Join(parts, "; ")
}

// writeInformationalFindings writes findings, one per line, to <gateName>-informational-findings.txt under dir.
// It creates dir when it is missing and returns the path of the file it wrote.
func writeInformationalFindings(dir, gateName string, findings []planindex.Finding) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	lines := make([]string, len(findings))
	for i, f := range findings {
		lines[i] = formatPlanFindings([]planindex.Finding{f})
	}
	path := filepath.Join(dir, gateName+"-informational-findings.txt")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// hasBlockingFinding reports whether findings holds at least one entry that is not informational.
//
// A severity is an open string,
// so a value the code does not recognize, and the zero value a hand-built finding carries, must count as blocking.
// That costs at most a spurious bounce on a severity nobody has defined yet;
// treating such a finding as informational logs a warning and dispatches a batch over a defect the gate saw.
func hasBlockingFinding(findings []planindex.Finding) bool {
	for _, f := range findings {
		if f.Severity != planindex.SeverityInformational {
			return true
		}
	}
	return false
}

// DiscussionCheck carries the values the discussion check reads for one loom record.
// Every path is absolute.
type DiscussionCheck struct {
	// RecordPath is the decision record.
	RecordPath string
	// SupportLogPath is the support log.
	SupportLogPath string
	// RelevantPath is the relevant list, read only when Citations is set; a list nobody wrote passes.
	RelevantPath string
	// WorktreeRoot is the worktree the citation check tests the record's cited paths against; read only when Citations is set.
	WorktreeRoot string
	// Index resolves the symbols the record cites; read only when Citations is set.
	Index planindex.Index
	// History returns every committed version of the decision record, newest first.
	History func() ([][]byte, error)
	// Citations selects the citation and relevant-list checks, which a run whose record a person's discussion wrote takes.
	Citations bool
	// GoalInterview reports whether the record is a goal interview's, which also states the goal's checks, budget and level.
	// It is read only when Citations is set, and nil answers false.
	GoalInterview func() (bool, error)
}

// NewDiscussionGate returns the discussion gate of a loom record:
// a gate that checks the discussion artifacts check names.
// It commits nothing.
//
// An artifact the gate could not read is an infrastructure fault, not a defect to re-prompt over:
// it must never burn an attempt or reach the LLM.
// A check with findings fails the gate, with Findings set to them as one semicolon-separated list.
// The gate logs a warning with the gate name, the decision record path and the same formatted findings.
// That warning is the only durable record of why the artifact was refused,
// since the findings file lives in the ephemeral run directory, which is deleted on the Done cleanup.
// A check with no findings passes the gate.
func NewDiscussionGate(check DiscussionCheck) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		findings, err := ValidateDiscussion(check)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		if len(findings) == 0 {
			return shuttleengine.GateResult{Passed: true}, nil
		}

		formatted := formatDiscussionFindings(findings)
		logger.Warn("loomshed: discussion gate failed validation", "gate", "Discussion-Gate", "decisionRecord", check.RecordPath, "findings", formatted)
		return shuttleengine.GateResult{Passed: false, Findings: formatted}, nil
	}
}

// ValidateDiscussion checks the discussion artifacts of one loom record and returns the defects it finds.
// It checks the sections of the record and support log, the record's decision ids and acceptance, and its history.
// With check.Citations set, it also checks the record's citations and the relevant list.
// A goal interview's record is then checked for the form of its goal, its checks, its budget and its level too.
// The history check runs only when the section check is clean.
// A missing or section-less record has no history worth comparing yet.
// The history check refuses a record that dropped an `Added after Discussion` entry.
// It also refuses one that dropped an appended PATTERN bullet its committed versions held.
// The citation check tests the record's cited paths against the worktree and its cited symbols through the index.
// Every other check runs even when an earlier one finds defects, so one re-prompt names every defect.
// The findings come in the order section, decision id and acceptance, history, citation, goal form and relevant list,
// each stamped with its path.
// A missing decision record adds no decision id, citation or goal form finding.
// A missing relevant list adds no relevant finding.
func ValidateDiscussion(check DiscussionCheck) ([]discussionparser.Finding, error) {
	findings, err := discussionparser.Validate(check.RecordPath, check.SupportLogPath)
	if err != nil {
		return nil, err
	}
	sectionsClean := len(findings) == 0

	record, found, err := readDecisionRecord(check.RecordPath)
	if err != nil {
		return nil, err
	}
	if found {
		findings = append(findings, stampFindings(discussionparser.CheckDecisionIDs(record), check.RecordPath)...)
	}
	if sectionsClean {
		versions, err := check.History()
		if err != nil {
			return nil, err
		}
		findings = append(findings, stampFindings(discussionparser.CheckAddedDecisionsKept(record, versions), check.RecordPath)...)
	}
	if !check.Citations {
		return findings, nil
	}

	if found {
		citations, err := citationFindings(langtable.Shipped(), check.WorktreeRoot, check.Index, discussionparser.Citations(record))
		if err != nil {
			return nil, err
		}
		findings = append(findings, stampFindings(citations, check.RecordPath)...)
		goalForm, err := goalFormFindings(record, check.GoalInterview)
		if err != nil {
			return nil, err
		}
		findings = append(findings, stampFindings(goalForm, check.RecordPath)...)
	}
	relevantFindings, err := discussionparser.CheckRelevant(check.RelevantPath)
	if err != nil {
		return nil, err
	}
	return append(findings, relevantFindings...), nil
}

// goalFormFindings returns what keeps record from stating a goal, its checks, its budget and its level in their form.
// It returns none unless goalInterview answers true.
func goalFormFindings(record []byte, goalInterview func() (bool, error)) ([]discussionparser.Finding, error) {
	if goalInterview == nil {
		return nil, nil
	}
	if on, err := goalInterview(); err != nil || !on {
		return nil, err
	}
	var findings []discussionparser.Finding
	_, goalErr := boardengine.ParseGoal(string(record))
	_, budgetErr := boardengine.ParseGoalBudget(string(record))
	_, levelErr := boardengine.ParseGoalLevel(string(record))
	for _, err := range []error{goalErr, budgetErr, levelErr} {
		if err != nil {
			findings = append(findings, discussionparser.Finding{Check: "goal-form", Detail: err.Error()})
		}
	}
	return findings, nil
}

// readDecisionRecord reads the decision record, and reports found false for a record that does not exist.
func readDecisionRecord(decisionRecordPath string) (record []byte, found bool, err error) {
	record, err = os.ReadFile(decisionRecordPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return record, err == nil, err
}

// stampFindings sets the path of each of findings and returns them.
func stampFindings(findings []discussionparser.Finding, path string) []discussionparser.Finding {
	for i := range findings {
		findings[i].Path = path
	}
	return findings
}

// NewPlanGate returns the plan gate of the Plan-Write row:
// a gate that checks the plan under anchorPath against the tree at worktreeRoot, over index and pc.
//
// It must not demand `require_approved`:
// both plan gate sites run before the Plan-Review approve seam writes the approval flag,
// so demanding that flag would fail every fix round.
//
// A plan that does not parse fails the gate with the error text as its findings, a read failure aside.
// Such an error describes the bytes the agent wrote, the most LLM-fixable defect class there is:
// the live session that wrote the file still holds its full context, so it can be asked to fix the plan.
//
// A resolve or quarry failure must never become a finding:
// it means the gate could not read the code, not that it found a defect,
// and re-prompting over a missing quarry binary would hide the real fault.
//
// Findings with no blocking entry pass the gate.
// The pass is logged as a warning that names the findings informational.
// A create-new-unit finding on a brand-new package is something the writer cannot fix.
// Re-prompting on it would burn the whole budget on a condition that was never wrong.
// At least one blocking entry fails the gate, with Findings set to all the findings as one semicolon-separated list.
// The gate logs the same formatted text in a warning.
//
// A finding with an unrecognized or zero-valued severity counts as blocking.
//
// scratchDir is the ephemeral scratch directory of the run, where an informational pass records its findings.
// An empty scratchDir keeps them inline in the log line.
func NewPlanGate(anchorPath, worktreeRoot, scratchDir string, index planindex.Index, pc PlanContext) shuttleengine.Gate {
	return planGate("Plan-Gate", pc.PlanDefault, planparser.PlanDir(anchorPath), scratchDir, func(plan *planparser.Plan) ([]planindex.Finding, error) {
		return ValidatePlan(plan, anchorPath, worktreeRoot, index, pc)
	})
}

// ValidatePlan checks the format of plan against the tree at worktreeRoot and returns its findings.
// The cards the run record under anchorPath has as done skip the tree-dependent checks:
// a run moved back to plan review after Weaver executed batches keeps its run record,
// and a done card's work is already in the tree.
// With no run record, every card is checked.
//
// A done card whose file no longer hashes to what its batch recorded at begin is one blocking done-card-edited finding.
// A done card is frozen, so any change to its file is reported.
//
// Once a batch has begun, 00-overview.md outside its Card Index is frozen too.
// That part carries the plan's integration verify.
// An overview whose frame no longer hashes to the frame the record holds is one blocking overview-frame-edited finding.
// A record without the frame takes it from the run directory's baseline copy;
// with no frame either way, any edit to the recorded overview is the finding.
//
// The findings of the plan context checks over pc follow.
// They cover only the cards not recorded done, since a done card's rename already ran.
//
// A ref a dependency's snapshot plan creates counts as present: it passes path-missing and the glyph resolve pass.
// This holds while the plan-ahead record under anchorPath exists and is not marked merged.
// pc.SkipAheadSnapshots sets that aside.
func ValidatePlan(plan *planparser.Plan, anchorPath, worktreeRoot string, index planindex.Index, pc PlanContext) ([]planindex.Finding, error) {
	if err := setAheadScope(plan, anchorPath, pc.SkipAheadSnapshots); err != nil {
		return nil, err
	}
	pc.Progress.Report(runRecordStage)
	st, err := weaverengine.RunState(weaverengine.StateDeps{AnchorRoot: anchorPath})
	if err != nil {
		return nil, err
	}
	findings, err := index.ValidateFormat(plan, worktreeRoot, runplan.DoneCards(plan, st))
	if err != nil {
		return nil, err
	}
	pc.Progress.Report(doneCardStage)
	edited, err := runplan.EditedDoneCards(plan, st)
	if err != nil {
		return nil, err
	}
	for _, id := range edited {
		findings = append(findings, planindex.Finding{
			Check:    doneCardEditedCheck,
			Card:     id,
			Detail:   "a done card is frozen: its work has landed, so a finding against it goes in a follow-up card placed after the last begun batch, with its Card Index line in 00-overview.md",
			Severity: planindex.SeverityBlocking,
		})
	}
	frameFindings, err := overviewFrameEditedFindings(plan.Dir, weaverengine.Dir(anchorPath), st)
	if err != nil {
		return nil, err
	}
	findings = append(findings, frameFindings...)

	done := make(map[int]bool)
	for _, c := range runplan.DoneCards(plan, st) {
		done[c.Number] = true
	}
	var pending []planparser.Card
	for _, c := range plan.Cards {
		if !done[c.Number] {
			pending = append(pending, c)
		}
	}
	contextFindings, err := planContextFindings(plan, pending, worktreeRoot, index, pc)
	if err != nil {
		return nil, err
	}
	return append(findings, contextFindings...), nil
}

// PlanGateFindings runs the plan gate's checks over the plan under anchorPath and returns its blocking findings.
// They are numbered F1 on, in the order the checks give them, each carrying the card it names and its rendered text.
// A plan that does not parse is one finding naming no card.
func PlanGateFindings(anchorPath, worktreeRoot string, index planindex.Index, pc PlanContext) ([]PlanGateFinding, error) {
	plan, err := planparser.ParsePlan(pc.PlanDefault, planparser.PlanDir(anchorPath))
	if err != nil {
		if errors.As(err, new(*fs.PathError)) {
			return nil, err
		}
		return []PlanGateFinding{{ID: "F1", Text: err.Error()}}, nil
	}
	findings, err := ValidatePlan(plan, anchorPath, worktreeRoot, index, pc)
	if err != nil {
		return nil, err
	}
	var blocking []PlanGateFinding
	for _, finding := range findings {
		if finding.Severity == planindex.SeverityInformational {
			continue
		}
		blocking = append(blocking, PlanGateFinding{ID: fmt.Sprintf("F%d", len(blocking)+1), Card: finding.Card, Text: finding.Error()})
	}
	return blocking, nil
}

// doneCardEditedCheck names the check of a finding that reports an edited done card.
const doneCardEditedCheck = "done-card-edited"

// overviewFrameEditedCheck names the check of a finding that reports an overview edited outside its Card Index
// after a batch began.
const overviewFrameEditedCheck = "overview-frame-edited"

// overviewFrameEditedFindings returns one blocking overview-frame-edited finding, or none.
// The overview frame is the one recorded for st, which runDir's baseline copy supplies when st lacks it.
// With a frame, the finding comes when planDir's 00-overview.md no longer has it.
// With none, it comes when the overview differs from the one st recorded.
// A nil st, a record with no begun batch and a record with no overview hash give none.
func overviewFrameEditedFindings(planDir, runDir string, st *runplan.State) ([]planindex.Finding, error) {
	if st == nil || len(st.Batches) == 0 {
		return nil, nil
	}
	recorded, cause, _, err := runplan.RecordedOverviewFrame(st, runDir)
	if err != nil {
		return nil, err
	}
	if recorded == "" {
		return unframedOverviewFindings(planDir, cause, st)
	}
	frame, err := runplan.OverviewFrameHash(planDir)
	if err != nil {
		return nil, err
	}
	if frame == recorded {
		return nil, nil
	}
	return []planindex.Finding{{
		Check:    overviewFrameEditedCheck,
		Detail:   runplan.PlanOverviewFile + " changed outside its Card Index after a batch began: the rest of the overview carries the plan's integration verify and is frozen once a batch begins, so restore it and carry the change in a follow-up card placed after the last begun batch, with its Card Index line",
		Severity: planindex.SeverityBlocking,
	}}, nil
}

// unframedOverviewFindings returns the overview-frame-edited finding for a run that recorded no overview frame.
// The finding states cause, the reason no frame was recorded.
// The finding comes when planDir's 00-overview.md differs from the overview st recorded.
// A record with no overview hash gives none, since it holds nothing to compare against.
func unframedOverviewFindings(planDir, cause string, st *runplan.State) ([]planindex.Finding, error) {
	if cause == runplan.OverviewFrameCauseNoHash {
		return nil, nil
	}
	changed, err := runplan.ChangedPlanFiles(st, planDir)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(changed, runplan.PlanOverviewFile) {
		return nil, nil
	}
	return []planindex.Finding{{
		Check:    overviewFrameEditedCheck,
		Detail:   fmt.Sprintf("%s changed after a batch began, and the run recorded no overview frame (%s), so no change to it can be confined to its Card Index: restore it; a change to it needs a fresh run from the start", runplan.PlanOverviewFile, cause),
		Severity: planindex.SeverityBlocking,
	}}, nil
}

// NewLensReviewPlanGate returns the plan gate of a twill-spawned Plan-Write run:
// a gate that checks the plan under anchorPath against the tree at worktreeRoot, over index and pc.
//
// A plan that does not parse fails the gate with the error text as its findings, a read failure aside.
// An informational pass is logged, and only a blocking finding fails the gate.
// It adds one refusal to the plan checks: a writer that never records the lens review spends the re-prompt budget.
func NewLensReviewPlanGate(anchorPath, worktreeRoot, scratchDir string, index planindex.Index, pc PlanContext) shuttleengine.Gate {
	return planGate("Plan-Gate", pc.PlanDefault, planparser.PlanDir(anchorPath), scratchDir, func(plan *planparser.Plan) ([]planindex.Finding, error) {
		return ValidatePlanLensReview(plan, anchorPath, worktreeRoot, index, pc)
	})
}

// ValidatePlanLensReview checks plan for a twill Plan-Write run.
// It runs the plan checks and adds one blocking lens-review-missing finding.
// That finding is added when the plan directory's lens review file is absent or holds only whitespace.
// The file is checked for presence and for non-whitespace content only;
// it is never parsed, and its timing is not checked.
func ValidatePlanLensReview(plan *planparser.Plan, anchorPath, worktreeRoot string, index planindex.Index, pc PlanContext) ([]planindex.Finding, error) {
	findings, err := ValidatePlan(plan, anchorPath, worktreeRoot, index, pc)
	if err != nil {
		return nil, err
	}
	lensReviewPath := filepath.Join(plan.Dir, planparser.LensReviewFileName)
	content, err := os.ReadFile(lensReviewPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil || strings.TrimSpace(string(content)) == "" {
		findings = append(findings, planindex.Finding{
			Check:    lensReviewMissingCheck,
			Detail:   fmt.Sprintf("no lens review is recorded at %s: record it there as the lens review directive describes", lensReviewPath),
			Severity: planindex.SeverityBlocking,
		})
	}
	return findings, nil
}

// lensReviewMissingCheck names the check of a finding that reports an absent or empty lens review.
const lensReviewMissingCheck = "lens-review-missing"

// planFindingHead matches the start of one finding in a plan gate's findings text:
// its check, an optional card and its severity.
var planFindingHead = regexp.MustCompile(`(?:^|; )([a-z][a-z0-9-]*)(?:/[^\[;\s]+)?\[([a-z]*)\]: `)

// LensReviewOnly reports whether the findings text of a failed plan gate holds a blocking finding,
// and every blocking finding is the missing lens review.
// The text is the gate's findings joined by "; ", each rendered as check[/card][severity]: detail.
// Such a failure is the writer's own to clear, since only the writer records the lens review.
// A finding that is informational is not counted.
func LensReviewOnly(findings string) bool {
	blocking := false
	for _, head := range planFindingHead.FindAllStringSubmatch(findings, -1) {
		if head[2] == string(planindex.SeverityInformational) {
			continue
		}
		if head[1] != lensReviewMissingCheck {
			return false
		}
		blocking = true
	}
	return blocking
}

// ValidateReworkPlan checks the whole new plan:
// the format checks, and the check that first_card equals one past the highest card of the plan committed at HEAD.
// readCommitted returns an anchor-relative file as committed at HEAD, with found false when HEAD has no such file.
// The findings of the plan context checks over pc, run over every card of the fresh generation, follow.
func ValidateReworkPlan(plan *planparser.Plan, worktreeRoot string, index planindex.Index, readCommitted func(anchorRel string) ([]byte, bool, error), pc PlanContext) ([]planindex.Finding, error) {
	pc.Progress.Report(reworkHeadStage)
	told, err := NextReworkCardNumber(plan.Dir, readCommitted)
	if err != nil {
		return nil, fmt.Errorf("read the plan committed at HEAD: %w", err)
	}
	findings, err := index.ValidateRework(plan, worktreeRoot, told)
	if err != nil {
		return nil, err
	}
	contextFindings, err := planContextFindings(plan, plan.Cards, worktreeRoot, index, pc)
	if err != nil {
		return nil, err
	}
	return append(findings, contextFindings...), nil
}

// planGate returns a plan gate, named gateName in its log lines, that checks the plan in planDir with validate.
// planDefault says which language a plan that names none is of.
// On an informational pass it records the findings in a file under scratchDir and logs their count and the file's path;
// with no scratchDir, or when the file cannot be written, the log line carries the findings inline.
func planGate(gateName string, planDefault langtable.PlanDefault, planDir, scratchDir string, validate func(*planparser.Plan) ([]planindex.Finding, error)) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		plan, err := planparser.ParsePlan(planDefault, planDir)
		if err != nil {
			if errors.As(err, new(*fs.PathError)) {
				return shuttleengine.GateResult{}, err
			}
			return shuttleengine.GateResult{Passed: false, Findings: err.Error()}, nil
		}

		findings, err := validate(plan)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}

		if !hasBlockingFinding(findings) {
			if scratchDir != "" {
				path, writeErr := writeInformationalFindings(scratchDir, gateName, findings)
				if writeErr == nil {
					logger.Warn("loomshed: plan gate surfaced informational findings", "gate", gateName, "planDir", planDir, "count", len(findings), "file", path)
					return shuttleengine.GateResult{Passed: true}, nil
				}
				logger.Warn("loomshed: plan gate could not record its informational findings", "gate", gateName, "error", writeErr.Error())
			}
			logger.Warn("loomshed: plan gate surfaced informational findings", "gate", gateName, "planDir", planDir, "findings", formatPlanFindings(findings))
			return shuttleengine.GateResult{Passed: true}, nil
		}

		formatted := formatPlanFindings(findings)
		logger.Warn("loomshed: plan gate failed validation", "gate", gateName, "planDir", planDir, "findings", formatted)
		return shuttleengine.GateResult{Passed: false, Findings: formatted}, nil
	}
}
