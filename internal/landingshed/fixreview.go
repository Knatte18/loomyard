// fixreview.go implements the fix review, the one solo session that judges a merge fixer's change over the caps.
// The session reads only the fixer's commits.
// ParseFixReviewReport is the one reader of the report format that contracts/specs/landing-fix-review-spec.md defines.

package landingshed

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// fixReviewStencilName is the registered name of the fix review's prompt.
const fixReviewStencilName = "landing-template-fix-review"

// fixReviewRole is the agent-name role the fix review's spawn carries.
const fixReviewRole = "fix-reviewer"

// fixReviewGateName labels the gate entry that re-prompts the fix review session when its report does not parse.
const fixReviewGateName = "fix-review-report"

// fixReviewReprompts is how many times the session is re-prompted over a missing or unparseable report.
const fixReviewReprompts = 1

// fixReviewSpecName is the spec every fix review report error points the reader to.
const fixReviewSpecName = "landing-fix-review-spec.md"

// FixReviewVerdict is the verdict on a fix review report's first line.
type FixReviewVerdict string

const (
	// FixReviewApproved is the verdict of a review that finds the change fixes the failure and keeps every test's meaning.
	FixReviewApproved FixReviewVerdict = "approved"
	// FixReviewRejected is the verdict of a review that finds the change weakens or dodges a test, or is wrong in itself.
	FixReviewRejected FixReviewVerdict = "rejected"
)

// FixReviewReport is the parsed form of a fix review's report.
// Findings holds one entry per `## Findings` bullet with the bullet marker removed.
type FixReviewReport struct {
	Verdict  FixReviewVerdict
	Findings []string
}

// ParseFixReviewReport reads the fix review report at path.
// A missing file is an error wrapping fs.ErrNotExist.
// A first line that is no known verdict, and a rejected report with no finding, are errors naming the line and the spec.
func ParseFixReviewReport(path string) (FixReviewReport, error) {
	parsed, err := parseVerdictReport(path, "fix review", fixReviewSpecName, string(FixReviewApproved), string(FixReviewRejected))
	if err != nil {
		return FixReviewReport{}, err
	}
	report := FixReviewReport{Verdict: FixReviewVerdict(parsed.verdict), Findings: bullets(parsed.sections["Findings"])}
	if report.Verdict == FixReviewRejected && len(report.Findings) == 0 {
		return FixReviewReport{}, fmt.Errorf("landingshed: fix review report %s: a rejected report needs at least one \"## Findings\" bullet, per %s", path, fixReviewSpecName)
	}
	return report, nil
}

// fixReviewInputs carries the told values one fix review session needs.
// Every field is required except FixerReportPath and LanguageSkills.
type fixReviewInputs struct {
	// StencilsDir is the absolute directory the landing stencils are read from.
	StencilsDir string
	// DecisionRecordPath is the run's decision record, which the agent reads.
	DecisionRecordPath string
	// FixerReportPath is the merge fixer's last report; empty when none is on disk.
	FixerReportPath string
	// Baseline and Head bound the fixer's commits, the only range the agent reviews.
	Baseline string
	Head     string
	// CapReason is why the change is over the caps.
	CapReason string
	// ReportPath is the file the agent writes: its report.
	ReportPath string
	// TaskBranch is the branch under review.
	TaskBranch string
	// ParentBranch is the branch the task lands on.
	ParentBranch string
	// Slug is the task's slug.
	Slug string
	// LanguageSkills are the run's language skills the session loads before its prompt.
	LanguageSkills []string
}

// fixReviewTable builds the seatengine.Table of the fix review session:
// one lead that reads the fixer's commits and writes the report at in.ReportPath.
// It runs on the merge fixer's model-spec and timeout.
// An empty required input field is an error naming the field, and so is a stencil missing from in.StencilsDir.
func fixReviewTable(in fixReviewInputs, cfg Config, reg modelspec.Registry) (seatengine.Table, error) {
	if err := requireValues("fixReviewTable", [][2]string{
		{"StencilsDir", in.StencilsDir},
		{"DecisionRecordPath", in.DecisionRecordPath},
		{"Baseline", in.Baseline},
		{"Head", in.Head},
		{"CapReason", in.CapReason},
		{"ReportPath", in.ReportPath},
		{"TaskBranch", in.TaskBranch},
		{"ParentBranch", in.ParentBranch},
		{"Slug", in.Slug},
	}); err != nil {
		return seatengine.Table{}, err
	}
	table, err := soloSession{
		stencilsDir: in.StencilsDir,
		stencil:     fixReviewStencilName,
		role:        fixReviewRole,
		segment:     segmentcolor.Landing,
		configRole:  agentconfig.RoleFixReview,
		modelKey:    "fixer",
		modelSpec:   cfg.Fixer,
		timeoutMin:  cfg.FixerTimeoutMin,
		output:      in.ReportPath,
		skills:      in.LanguageSkills,
		parentForm:  seatengine.ParentHandBack,
		values: map[string]string{
			"slug":                 in.Slug,
			"decision_record_path": in.DecisionRecordPath,
			"fixer_report_path":    in.FixerReportPath,
			"baseline":             in.Baseline,
			"head":                 in.Head,
			"cap_reason":           in.CapReason,
			"report_path":          in.ReportPath,
			"task_branch":          in.TaskBranch,
			"parent_branch":        in.ParentBranch,
		},
		optional: []string{"fixer_report_path"},
	}.table(reg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("landingshed: fixReviewTable: %w", err)
	}
	return table, nil
}

// FixReviewSeatTable builds the seatengine.Table of the fix review session over stand-in values for a run's own inputs.
// The stand-in paths, refs and slug fill the prompt's markers, and no file is read or written there.
// The table runs on cfg's fixer model-spec and carries languageSkills after the role's own, as a run's does.
// stencilsDir is the directory the fix review's stencil is read from.
func FixReviewSeatTable(stencilsDir string, languageSkills []string, cfg Config, reg modelspec.Registry) (seatengine.Table, error) {
	return fixReviewTable(fixReviewInputs{
		StencilsDir:        stencilsDir,
		DecisionRecordPath: filepath.Join(stencilsDir, "decision-record.md"),
		Baseline:           "baseline",
		Head:               "head",
		CapReason:          "the change is over the caps",
		ReportPath:         filepath.Join(stencilsDir, "fix-review.md"),
		TaskBranch:         "task",
		ParentBranch:       "parent",
		Slug:               "stand-in",
		LanguageSkills:     languageSkills,
	}, cfg, reg)
}

// fixReviewEnd names how one fix review session ended.
type fixReviewEnd string

const (
	// fixReviewEndApproved is a report that approves the change.
	fixReviewEndApproved fixReviewEnd = "approved"
	// fixReviewEndRejected is a report that rejects the change.
	fixReviewEndRejected fixReviewEnd = "rejected"
	// fixReviewEndNoVerdict is a session that timed out or left no report that parses.
	fixReviewEndNoVerdict fixReviewEnd = "no-verdict"
	// fixReviewEndChanged is a session that left the tree dirty or moved the task head.
	fixReviewEndChanged fixReviewEnd = "changed"
)

// fixReviewOutcome is how a fix review session ended, with the report it wrote and the session that wrote it.
// It also carries a rejected report's findings, and the cause of a no-verdict or changed end.
type fixReviewOutcome struct {
	end fixReviewEnd
	// reportPath is the report the session writes.
	reportPath string
	// session names the session by its engine session id, and by its run directory while that survives.
	session string
	// findings are the rejected report's findings.
	findings []string
	// cause is why a no-verdict or changed session ended so.
	cause string
}

// runFixReview runs the fix review over the fixer's commits, baseline..head, inside row, and returns how it ended.
// capReason is why the change is over the caps.
// A session that fails to start is an error marked transient.
func runFixReview(deps Deps, gate verifyGate, row string, entry int, baseline, head, capReason string) (fixReviewOutcome, error) {
	reportPath := filepath.Join(deps.ScratchDir, row+"-fix-review.md")
	fixerReport := filepath.Join(deps.ScratchDir, row+"-fixer-report.md")
	if _, err := os.Stat(fixerReport); err != nil {
		fixerReport = ""
	}
	table, err := fixReviewTable(fixReviewInputs{
		StencilsDir:        deps.StencilsDir,
		DecisionRecordPath: deps.DecisionRecordPath,
		FixerReportPath:    fixerReport,
		Baseline:           baseline,
		Head:               head,
		CapReason:          capReason,
		ReportPath:         reportPath,
		TaskBranch:         deps.TaskBranch,
		ParentBranch:       deps.ParentBranch,
		Slug:               deps.Slug,
		LanguageSkills:     deps.LanguageSkills,
	}, deps.Config, deps.Registry)
	if err != nil {
		return fixReviewOutcome{}, fmt.Errorf("landingshed: %s: %w", row, err)
	}
	if err := archiveStaleReport(reportPath, gate.now(), row, "fix review"); err != nil {
		return fixReviewOutcome{}, err
	}
	table.Gate = shuttleengine.GateSpec{{Name: fixReviewGateName, Attempts: fixReviewReprompts, Gate: func() (shuttleengine.GateResult, error) {
		if _, err := ParseFixReviewReport(reportPath); err != nil {
			return shuttleengine.GateResult{Findings: err.Error()}, nil
		}
		return shuttleengine.GateResult{Passed: true}, nil
	}}}
	table.RowName = row

	result, runErr := deps.FixerSeats.Run(table)
	if cause := startFailure(result, runErr); cause != nil {
		return fixReviewOutcome{}, markStartFailure(cause, fmt.Errorf("landingshed: %s: the fix review session did not start: %w", row, cause))
	}
	if runErr != nil {
		return fixReviewOutcome{}, fmt.Errorf("landingshed: %s: run the fix review session: %w", row, runErr)
	}

	keepLandingReport(deps, row, entry, shedrun.LandingReportFixReview, reportPath, nil)
	outcome := fixReviewOutcome{reportPath: reportPath, session: sessionRef(result.Chair)}
	defer func() {
		logger.Info("landingshed: fix review ended", "row", row, "end", string(outcome.end), "range", baseline+".."+head)
	}()
	dirty, err := gate.clean(row, "after the fix review")
	if err != nil {
		return fixReviewOutcome{}, err
	}
	after, err := deps.TaskHead()
	if err != nil {
		return fixReviewOutcome{}, fmt.Errorf("landingshed: %s: read the task head: %w", row, err)
	}
	facts := landingcore.FixReviewFacts{Dirty: dirty != "", HeadMoved: after != head, TimedOut: result.Chair.Outcome == shuttleengine.OutcomeTimeout}
	end := landingcore.JudgeFixReview(facts)
	var report FixReviewReport
	var parseErr error
	if end == landingcore.ReviewReadReport {
		report, parseErr = ParseFixReviewReport(reportPath)
		facts.ReportRead, facts.ParseFailed = true, parseErr != nil
		facts.Approved = parseErr == nil && report.Verdict == FixReviewApproved
		end = landingcore.JudgeFixReview(facts)
	}
	switch end {
	case landingcore.ReviewChanged:
		outcome.end = fixReviewEndChanged
		// The halt names its own way forward: a commit would move the head past the range the review judged.
		outcome.cause = strings.TrimSuffix(dirty, dirtyWayForward)
		if !facts.Dirty {
			outcome.cause = fmt.Sprintf("the task head moved from %s to %s", head, after)
		}
	case landingcore.ReviewNoVerdict:
		outcome.end = fixReviewEndNoVerdict
		if facts.TimedOut {
			outcome.cause = "the session ran past " + keyName(fixerTimeoutMinKey)
		} else {
			outcome.cause = singleLine(parseErr.Error())
		}
	case landingcore.ReviewApproved:
		outcome.end = fixReviewEndApproved
	default:
		outcome.end, outcome.findings = fixReviewEndRejected, report.Findings
	}
	return outcome, nil
}

// verdictSummary returns, on one line, why a rejected or verdict-less review did not approve the change.
func (o fixReviewOutcome) verdictSummary() string {
	if o.end == fixReviewEndRejected {
		return fmt.Sprintf("the fix review rejected it: %s; review: %s", singleLine(strings.Join(o.findings, "; ")), o.reportPath)
	}
	return fmt.Sprintf("the fix review gave no verdict (%s); session: %s", o.cause, o.session)
}

// openFindings returns what a rejected or verdict-less review left open.
// For a rejection it returns the findings, each on one line.
// Otherwise it returns a single line saying why no verdict came.
func (o fixReviewOutcome) openFindings() []string {
	if o.end != fixReviewEndRejected {
		return []string{o.verdictSummary()}
	}
	findings := make([]string, 0, len(o.findings))
	for _, finding := range o.findings {
		findings = append(findings, singleLine(finding))
	}
	return findings
}
