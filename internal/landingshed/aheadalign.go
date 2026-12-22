// aheadalign.go implements the ahead-align fixer, the one cold session of the Dependency-Await row's re-align step.
// It reads what the parent merge brought in against the snapshots a plan was written ahead of.
// From that it proposes, in its re-align report, the decision entries that re-align the plan.
// It also holds the report's one parser and Go's check of the report against the plan gate's findings.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"gopkg.in/yaml.v3"
)

// aheadAlignStencilName is the registered name of the ahead-align fixer's prompt.
const aheadAlignStencilName = "landing-template-ahead-align"

// aheadAlignRole is the agent-name role the ahead-align fixer's spawn carries.
const aheadAlignRole = "ahead-align"

// aheadAlignTurns is the turns one ahead-align session may spend before its report passes Go's check.
const aheadAlignTurns = 3

// aheadAlignGateName labels the ahead-align session's one gate entry.
const aheadAlignGateName = "realign"

// RealignFinding is one finding of the plan gate over the merged tree, which the re-align report's entries cover.
type RealignFinding struct {
	// ID names the finding in the report, as F1, F2 and on.
	ID string `yaml:"id"`
	// Card is the plan card the finding names, empty when it names none.
	Card string `yaml:"card,omitempty"`
	// Text is the finding as the plan gate renders it.
	Text string `yaml:"text"`
}

// RealignEntry is one decision entry the ahead-align fixer proposes.
type RealignEntry struct {
	// Title, Decision and Rationale are the entry's fields as the decision record carries them.
	Title     string `yaml:"title"`
	Decision  string `yaml:"decision"`
	Rationale string `yaml:"rationale"`
	// Cards names each plan card the entry changes, by slug; empty when it names none.
	Cards []string `yaml:"cards"`
	// Findings names each plan gate finding the entry covers, by its ID.
	Findings []string `yaml:"findings"`
}

// RealignReport is the re-align report the ahead-align fixer writes: the decision entries it proposes.
// A report with no entry proposes none, as for dependencies that landed as their plans said.
type RealignReport struct {
	Entries []RealignEntry `yaml:"entries"`
}

// realignFindingsFile is the file of plan gate findings the ahead-align fixer reads.
type realignFindingsFile struct {
	Findings []RealignFinding `yaml:"findings"`
}

// ParseRealignReport reads the re-align report at path.
// A key the report does not declare is accepted.
// An absent file and bytes that are not YAML are each an error naming the defect.
// So are an entry with an empty title, decision or rationale and a title holding a line break.
// So are an empty card name and two entries sharing a title.
func ParseRealignReport(path string) (RealignReport, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return RealignReport{}, fmt.Errorf("no re-align report at %s: write it there", path)
	}
	if err != nil {
		return RealignReport{}, fmt.Errorf("landingshed: read the re-align report %s: %w", path, err)
	}
	var report RealignReport
	if err := yaml.Unmarshal(data, &report); err != nil {
		return RealignReport{}, fmt.Errorf("the re-align report %s does not parse as YAML: %v", path, err)
	}
	titles := map[string]int{}
	for i, entry := range report.Entries {
		n := i + 1
		for _, field := range []struct{ name, value string }{{"title", entry.Title}, {"decision", entry.Decision}, {"rationale", entry.Rationale}} {
			if strings.TrimSpace(field.value) == "" {
				return RealignReport{}, fmt.Errorf("entry %d of the re-align report %s has an empty %s", n, path, field.name)
			}
		}
		title := strings.TrimSpace(entry.Title)
		if strings.ContainsAny(title, "\r\n") {
			return RealignReport{}, fmt.Errorf("entry %d of the re-align report %s has a title holding a line break; keep the title on one line", n, path)
		}
		if first, seen := titles[title]; seen {
			return RealignReport{}, fmt.Errorf("entries %d and %d of the re-align report %s share the title %q; give each entry its own title", first, n, path, title)
		}
		titles[title] = n
		for _, card := range entry.Cards {
			if strings.TrimSpace(card) == "" {
				return RealignReport{}, fmt.Errorf("entry %d of the re-align report %s names an empty card; name each card by its slug", n, path)
			}
		}
	}
	return report, nil
}

// CheckRealignReport returns what is wrong with report against findings, the plan gate's findings it must cover.
// Every finding, one that names no card included, must be covered by some entry,
// and an entry may name only a finding that findings holds.
// It returns nil for a report that passes.
func CheckRealignReport(report RealignReport, findings []RealignFinding) []string {
	known := make(map[string]bool, len(findings))
	for _, finding := range findings {
		known[finding.ID] = true
	}
	covered := map[string]bool{}
	var problems []string
	for i, entry := range report.Entries {
		for _, id := range entry.Findings {
			id = strings.TrimSpace(id)
			if !known[id] {
				problems = append(problems, fmt.Sprintf("entry %d (%q) names the finding %q, which the findings file does not hold; name findings by their id", i+1, strings.TrimSpace(entry.Title), id))
			}
			covered[id] = true
		}
	}
	for _, finding := range findings {
		if !covered[finding.ID] {
			problems = append(problems, fmt.Sprintf("no entry covers the finding %s (%s); add it to the findings of the entry that settles it, or propose an entry for it", finding.ID, finding.Text))
		}
	}
	return problems
}

// AheadAlignInputs carries the told values one ahead-align session reads beyond its row's Deps.
type AheadAlignInputs struct {
	// Row is the row the fixer serves; it keys the attempt record and names the report and findings files.
	Row string
	// SnapshotsDir is the directory holding each recorded dependency's snapshot.
	SnapshotsDir string
	// FromTip and MergedTip bound what the merge brought in: the parent tip last merged into the task, and the merged tip.
	FromTip   string
	MergedTip string
	// LandingCommits names each recorded dependency's landing commits in that range, as one line.
	LandingCommits string
	// Findings are the plan gate's findings over the merged tree.
	Findings []RealignFinding
}

// AheadAlignTableInputs carries the told values of the ahead-align session's table.
// Every field is required but PlanDir.
type AheadAlignTableInputs struct {
	StencilsDir        string
	DecisionRecordPath string
	MergeRecordPath    string
	PlanDir            string
	SnapshotsDir       string
	FindingsPath       string
	ReportPath         string
	FromTip            string
	MergedTip          string
	LandingCommits     string
	TaskBranch         string
	ParentBranch       string
	Slug               string
}

// AheadAlignTable builds the seatengine.Table of the ahead-align session:
// one lead, on landing.fixer, whose one output is the re-align report at in.ReportPath.
// An empty required field and a stencil missing from in.StencilsDir are each an error.
// So is a model-spec that does not resolve.
// The table's timeout is one turn's, cfg.FixerTimeoutMin.
// The caller sets the gate and stretches the timeout over its turns.
func AheadAlignTable(in AheadAlignTableInputs, cfg Config, reg modelspec.Registry) (seatengine.Table, error) {
	if err := requireValues("AheadAlignTable", [][2]string{
		{"StencilsDir", in.StencilsDir},
		{"DecisionRecordPath", in.DecisionRecordPath},
		{"MergeRecordPath", in.MergeRecordPath},
		{"SnapshotsDir", in.SnapshotsDir},
		{"FindingsPath", in.FindingsPath},
		{"ReportPath", in.ReportPath},
		{"FromTip", in.FromTip},
		{"MergedTip", in.MergedTip},
		{"LandingCommits", in.LandingCommits},
		{"TaskBranch", in.TaskBranch},
		{"ParentBranch", in.ParentBranch},
		{"Slug", in.Slug},
	}); err != nil {
		return seatengine.Table{}, err
	}
	table, err := soloSession{
		stencilsDir: in.StencilsDir,
		stencil:     aheadAlignStencilName,
		role:        aheadAlignRole,
		segment:     segmentcolor.Landing,
		configRole:  agentconfig.RoleMergeFixer,
		modelKey:    "fixer",
		modelSpec:   cfg.Fixer,
		timeoutMin:  cfg.FixerTimeoutMin,
		output:      in.ReportPath,
		values: map[string]string{
			"slug":                 in.Slug,
			"mode":                 string(FixerModeAheadAlign),
			"decision_record_path": in.DecisionRecordPath,
			"merge_record_path":    in.MergeRecordPath,
			"plan_dir":             in.PlanDir,
			"snapshots_dir":        in.SnapshotsDir,
			"findings_path":        in.FindingsPath,
			"report_path":          in.ReportPath,
			"from_tip":             in.FromTip,
			"merged_tip":           in.MergedTip,
			"landing_commits":      in.LandingCommits,
			"task_branch":          in.TaskBranch,
			"parent_branch":        in.ParentBranch,
		},
		optional: []string{"plan_dir"},
	}.table(reg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("landingshed: AheadAlignTable: %w", err)
	}
	return table, nil
}

// AheadAlignOutcome is how one ahead-align run ended.
type AheadAlignOutcome struct {
	// Report is the report that passed Go's check; zero when Failure or Halt is set.
	Report RealignReport
	// ReportPath is the report's file.
	ReportPath string
	// Failure is why the session gave no report that passes, empty when it gave one; it names no way forward.
	Failure string
	// Halt is why no session could run, worded with its own way forward; empty otherwise.
	Halt string
}

// RunAheadAlign runs the ahead-align fixer for in.Row over deps: one cold session that writes the re-align report.
// It first writes in.Findings to the findings file the session reads.
// The session's gate passes once the report parses and covers every finding.
// Until then the gate re-prompts the session with what is wrong.
// Its turns are charged into in.Row's own attempt record as they start, so a crashed session's turns stay spent.
// A call that finds every turn spent starts a fresh session.
// The way forward from that halt is a resume that runs the fixer again.
// The record is removed once a report passes.
// A session that did not start is a transient error, with its first turn's charge taken back.
// A record that does not decode is a Halt naming how to remove it.
func RunAheadAlign(ctx context.Context, deps Deps, in AheadAlignInputs) (AheadAlignOutcome, error) {
	if landingcore.NextAheadAlignStep(landingcore.AheadAlignFacts{SeatsWired: deps.FixerSeats != nil}) == landingcore.AheadAlignFailNoSeats {
		return AheadAlignOutcome{}, fmt.Errorf("landingshed: %s: no seat runner is wired for the ahead-align fixer", in.Row)
	}
	reportPath := filepath.Join(deps.ScratchDir, in.Row+"-ahead-align-report.yaml")
	findingsPath := filepath.Join(deps.ScratchDir, in.Row+"-ahead-align-findings.yaml")
	attemptsPath := FixerAttemptsPath(deps.RecordsDir, in.Row)

	entry, err := deps.RowEntry(in.Row)
	if err != nil {
		return AheadAlignOutcome{}, fmt.Errorf("landingshed: %s: read the row entry: %w", in.Row, err)
	}
	rec, reason, err := readRowAttempts(in.Row, attemptsPath, entry)
	if err != nil {
		return AheadAlignOutcome{ReportPath: reportPath}, err
	}
	switch landingcore.NextAheadAlignStep(landingcore.AheadAlignFacts{Last: landingcore.AheadAlignReadRecord, Undecodable: reason != "", Spent: rec.Spent, Turns: aheadAlignTurns}) {
	case landingcore.AheadAlignHalt:
		return AheadAlignOutcome{ReportPath: reportPath, Halt: reason}, nil
	case landingcore.AheadAlignStartFresh:
		rec = FixerAttempts{Entry: entry}
	}

	findings, err := yaml.Marshal(realignFindingsFile{Findings: in.Findings})
	if err != nil {
		return AheadAlignOutcome{}, fmt.Errorf("landingshed: %s: encode the plan gate findings: %w", in.Row, err)
	}
	if err := writeBytesAtomic(findingsPath, "ahead-align-findings", findings); err != nil {
		return AheadAlignOutcome{}, fmt.Errorf("landingshed: %s: %w", in.Row, err)
	}
	table, err := AheadAlignTable(AheadAlignTableInputs{
		StencilsDir:        deps.StencilsDir,
		DecisionRecordPath: deps.DecisionRecordPath,
		MergeRecordPath:    deps.MergeRecordPath,
		PlanDir:            deps.PlanDir,
		SnapshotsDir:       in.SnapshotsDir,
		FindingsPath:       findingsPath,
		ReportPath:         reportPath,
		FromTip:            in.FromTip,
		MergedTip:          in.MergedTip,
		LandingCommits:     in.LandingCommits,
		TaskBranch:         deps.TaskBranch,
		ParentBranch:       deps.ParentBranch,
		Slug:               deps.Slug,
	}, deps.Config, deps.Registry)
	if err != nil {
		return AheadAlignOutcome{}, fmt.Errorf("landingshed: %s: %w", in.Row, err)
	}
	if err := archiveStaleRealignReport(reportPath, time.Now(), in.Row); err != nil {
		return AheadAlignOutcome{}, err
	}

	original := rec
	session := &aheadAlignSession{row: in.Row, rec: rec, attemptsPath: attemptsPath, reportPath: reportPath, findings: in.Findings}
	if err := session.chargeTurn(); err != nil {
		return AheadAlignOutcome{}, err
	}
	turnsLeft := aheadAlignTurns - original.Spent
	table.Timeout = time.Duration(deps.Config.FixerTimeoutMin) * time.Minute * time.Duration(turnsLeft)
	table.Gate = shuttleengine.GateSpec{{Name: aheadAlignGateName, Gate: session.check, Attempts: turnsLeft}}
	table.RowName = in.Row

	result, runErr := deps.FixerSeats.Run(table)
	cause := startFailure(result, runErr)
	facts := landingcore.AheadAlignFacts{
		Last:        landingcore.AheadAlignRun,
		GateFailed:  session.err != nil,
		StartFailed: cause != nil,
		RunFailed:   runErr != nil,
		Passed:      session.passed,
		Problems:    session.problems,
		Row:         in.Row,
		ReportPath:  reportPath,
	}
	switch landingcore.NextAheadAlignStep(facts) {
	case landingcore.AheadAlignFailGate:
		return AheadAlignOutcome{}, session.err
	case landingcore.AheadAlignRestoreRecord:
		if err := WriteFixerAttempts(attemptsPath, original); err != nil {
			return AheadAlignOutcome{}, err
		}
		return AheadAlignOutcome{}, markStartFailure(cause, fmt.Errorf("landingshed: %s: the ahead-align fixer session did not start: %w", in.Row, cause))
	case landingcore.AheadAlignFailRun:
		return AheadAlignOutcome{}, fmt.Errorf("landingshed: %s: run the ahead-align fixer session: %w", in.Row, runErr)
	case landingcore.AheadAlignRemoveRecord:
		if err := RemoveFixerAttempts(attemptsPath); err != nil {
			return AheadAlignOutcome{}, err
		}
		return AheadAlignOutcome{Report: session.report, ReportPath: reportPath}, nil
	}
	facts.SessionRef = sessionRef(result.Chair)
	return AheadAlignOutcome{ReportPath: reportPath, Failure: landingcore.AheadAlignFailure(facts)}, nil
}

// archiveStaleRealignReport renames a re-align report an earlier session of row left at reportPath, stamped with now.
// The rename keeps a new session from starting beside a finished report.
func archiveStaleRealignReport(reportPath string, now time.Time, row string) error {
	extension := filepath.Ext(reportPath)
	archived := strings.TrimSuffix(reportPath, extension) + "-" + now.UTC().Format("20060102T150405Z") + extension
	if err := os.Rename(reportPath, archived); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("landingshed: %s: archive the stale re-align report: %w", row, err)
	}
	return nil
}

// aheadAlignSession is the state one ahead-align run shares with the gate closure the seat run calls after each turn.
type aheadAlignSession struct {
	row          string
	rec          FixerAttempts
	attemptsPath string
	reportPath   string
	findings     []RealignFinding

	// passed is set once a report passed the check, and report holds it.
	passed bool
	report RealignReport
	// problems are what the last check found wrong.
	problems []string
	// err is an infrastructure error the closure met, which the run returns after the seat run ends.
	err error
}

// chargeTurn counts the turn that starts now into the record and writes it.
func (s *aheadAlignSession) chargeTurn() error {
	s.rec.Spent++
	return WriteFixerAttempts(s.attemptsPath, s.rec)
}

// check is the gate run after every ahead-align turn.
// A report that parses and covers every finding passes.
// Otherwise a turn left is charged and the session is re-prompted with what is wrong;
// with none left the result is terminal.
func (s *aheadAlignSession) check() (shuttleengine.GateResult, error) {
	facts := landingcore.AheadAlignFacts{Last: landingcore.AheadAlignCheckTurn, Passed: s.passed, Spent: s.rec.Spent, Turns: aheadAlignTurns}
	step := landingcore.NextAheadAlignStep(facts)
	if step == landingcore.AheadAlignReadReport {
		report, err := ParseRealignReport(s.reportPath)
		if err != nil {
			s.problems = []string{err.Error()}
		} else {
			s.problems = CheckRealignReport(report, s.findings)
		}
		facts.Last, facts.Problems = step, s.problems
		step = landingcore.NextAheadAlignStep(facts)
		if step == landingcore.AheadAlignPassTurn {
			s.passed, s.report = true, report
		}
	}
	if step == landingcore.AheadAlignPassTurn {
		return shuttleengine.GateResult{Passed: true}, nil
	}
	findings := strings.Join(s.problems, "\n")
	if step == landingcore.AheadAlignEndTerminal {
		return shuttleengine.GateResult{Findings: findings, Terminal: true}, nil
	}
	if err := s.chargeTurn(); err != nil {
		s.err = err
		return shuttleengine.GateResult{}, err
	}
	return shuttleengine.GateResult{Findings: findings}, nil
}
