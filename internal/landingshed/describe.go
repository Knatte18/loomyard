// describe.go implements the Describe row's two halves:
// the session that writes the one description file, on the model resolved from landing.describe,
// and the mechanical gate over that file; neither derives a path of its own.

package landingshed

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// NewDescriptionGate returns the Describe row's gate over descriptionPath.
// The gate validates the description, and a line that one of forbidden matches is refused.
// A description with no findings passes;
// a failed result's Findings holds every finding, separated by `"; "`.
// The findings are also logged as a warning, which is the only durable record of why a description was refused.
func NewDescriptionGate(descriptionPath string, forbidden []*regexp.Regexp) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		findings, err := summaryparser.ValidateDescription(descriptionPath, forbidden)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		if len(findings) == 0 {
			return shuttleengine.GateResult{Passed: true}, nil
		}

		parts := make([]string, len(findings))
		for i, f := range findings {
			parts[i] = f.Error()
		}
		formatted := strings.Join(parts, "; ")
		logger.Warn("landingshed: description gate failed validation", "gate", "Describe-Gate", "description", descriptionPath, "findings", formatted)
		return shuttleengine.GateResult{Passed: false, Findings: formatted}, nil
	}
}

// describeStencilName is the registered name of the Describe prompt.
const describeStencilName = "landing-template-describe"

// describeRole is the agent-name role this module's Describe spawn carries.
const describeRole = "describe"

// noUnrunTests stands in the prompt for the changed tests left unrun when none is told.
const noUnrunTests = "none"

// WriterStart is the earlier description a Describe session starts from, and what the task branch holds beside it.
// The zero value means there is none, so the session writes its description from the task's whole diff.
type WriterStart struct {
	// Commit is the task commit the earlier description was written over, an ancestor of the task branch's tip.
	Commit string
	// LaterCommits are the task's own commits after Commit, newest first, each a short SHA and its subject.
	LaterCommits []string
	// Files are the files the task's whole diff changes.
	Files []fabriclayout.FileLines
}

// values returns the prompt values of s, every one of them blank for the zero value.
func (s WriterStart) values() map[string]string {
	if s.Commit == "" {
		return map[string]string{"writer_commit": "", "later_commits": "", "changed_files": ""}
	}
	files := make([]string, len(s.Files))
	for i, file := range s.Files {
		files[i] = fmt.Sprintf("`%s` +%d -%d", file.Path, file.Added, file.Deleted)
		if file.Binary {
			files[i] = fmt.Sprintf("`%s` binary", file.Path)
		}
	}
	return map[string]string{
		"writer_commit": s.Commit,
		"later_commits": nestedBullets(s.LaterCommits),
		"changed_files": nestedBullets(files),
	}
}

// nestedBullets renders items as the bullets of a list inside a list item, or as the one bullet `(none)` for no items.
func nestedBullets(items []string) string {
	if len(items) == 0 {
		return noBullets
	}
	return "  - " + strings.Join(items, "\n  - ")
}

// noBullets is the one bullet of a nested list with nothing to name.
const noBullets = "  - (none)"

// DescribeInputs carries the told values one Describe session needs.
// Every field but RunRecordPath, DriftVerdict, UnrunTests and Writer is required.
type DescribeInputs struct {
	// StencilsDir is the absolute directory the landing stencils are read from.
	StencilsDir string
	// DecisionRecordPath is the run's decision record, which the agent reads.
	DecisionRecordPath string
	// RunRecordPath is the run's summary.md, read only for manual-check items.
	// Optional: a run with no such record passes a path that does not exist, or an empty string.
	RunRecordPath string
	// DescriptionPath is the file the agent writes: the change description.
	DescriptionPath string
	// ReviewDir is the never-tracked directory of the review's files.
	// It holds the reviewer's report and end marker, and the records of the review's release and delivery.
	ReviewDir string
	// TaskBranch is the branch whose diff the description covers.
	TaskBranch string
	// ParentBranch is the branch the task lands on.
	ParentBranch string
	// MergeBase is the commit the task's diff is taken from:
	// the merge base of the task branch with the parent tip the task last merged.
	MergeBase string
	// Slug is the task's slug, the key for `lym board get`.
	Slug string
	// DriftVerdict is the task's regression check as a markdown section, which is appended to the description.
	// Optional: empty when no regression check ran.
	DriftVerdict string
	// UnrunTests are lines, joined by newlines, naming changed tests a passing verify call left unrun and no later one ran.
	// Optional: empty when none is recorded, or no verify call has passed.
	UnrunTests string
	// Writer is the description the change's writer left, which the session starts from.
	// Optional: the zero value has the session read the whole diff.
	Writer WriterStart
}

// runRecordBullet renders the run record at path as one bullet.
// The bullet reads `(none)` when path is empty or names no file.
func runRecordBullet(path string) (string, error) {
	if path == "" {
		return noBullets, nil
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return noBullets, nil
	} else if err != nil {
		return "", fmt.Errorf("stat run record %s: %w", path, err)
	}
	return "  - `" + path + "`", nil
}

// DescribeTable builds the seatengine.Table of the Describe session:
// the lead, which writes the change description, and the reviewer, an assistant that reviews it.
// The reviewer writes its report and end marker in in.ReviewDir, and the report is one of the lead's inputs.
// An empty landing.describe_review keeps the reviewer from starting.
// While a reviewer runs, the lead's budget is the reviewer's,
// so a lead that finishes within landing.describe_timeout_min leaves the review its time before the lead's deadline.
// A run record that does not exist is left out of the prompt.
// An empty DriftVerdict renders as a line saying no regression check ran, and an empty UnrunTests as `none`.
// With in.Writer set, the lead alone is told of it and corrects the earlier description from the commits after it;
// the reviewer reads the whole diff either way.
// The table's gate is one entry over the review.
// It releases the reviewer, holds the lead's turn end until the review has ended or its time has run out,
// and hands the lead the findings.
// The row's own gates go ahead of it.
func DescribeTable(in DescribeInputs, cfg Config, reg modelspec.Registry) (seatengine.Table, error) {
	if err := requireValues("DescribeTable", [][2]string{
		{"StencilsDir", in.StencilsDir},
		{"DecisionRecordPath", in.DecisionRecordPath},
		{"DescriptionPath", in.DescriptionPath},
		{"ReviewDir", in.ReviewDir},
		{"TaskBranch", in.TaskBranch},
		{"ParentBranch", in.ParentBranch},
		{"MergeBase", in.MergeBase},
		{"Slug", in.Slug},
	}); err != nil {
		return seatengine.Table{}, err
	}
	runRecord, err := runRecordBullet(in.RunRecordPath)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("landingshed: DescribeTable: %w", err)
	}

	verdict := in.DriftVerdict
	if verdict == "" {
		verdict = noDriftVerdict
	}
	unrunTests := in.UnrunTests
	if unrunTests == "" {
		unrunTests = noUnrunTests
	}
	values := map[string]string{
		"drift_verdict":        verdict,
		"unrun_tests":          unrunTests,
		"slug":                 in.Slug,
		"decision_record_path": in.DecisionRecordPath,
		"run_record_paths":     runRecord,
		"description_path":     in.DescriptionPath,
		"task_branch":          in.TaskBranch,
		"parent_branch":        in.ParentBranch,
		"merge_base":           in.MergeBase,
	}
	writerValues := in.Writer.values()
	table, err := soloSession{
		stencilsDir: in.StencilsDir,
		stencil:     describeStencilName,
		role:        describeRole,
		// The describe segment, because the session writes the pull request description.
		segment:    segmentcolor.Describe,
		configRole: agentconfig.RoleDescriber,
		modelKey:   "describe",
		modelSpec:  cfg.Describe,
		timeoutMin: cfg.DescribeTimeoutMin,
		output:     in.DescriptionPath,
		parentForm: seatengine.ParentAsk,
		values:     values,
		optional:   slices.Sorted(maps.Keys(writerValues)),
	}.table(reg)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("landingshed: DescribeTable: %w", err)
	}

	// A seat value may not be blank, and the optional names render as blank wherever no value fills them.
	if in.Writer.Commit != "" {
		table.Seats[0].Values = writerValues
	}

	files := describeReviewFilesIn(in.ReviewDir)
	reviewer, err := describeReviewSeat(cfg, reg, table.Seats[0].ModelChoice, files)
	if err != nil {
		return seatengine.Table{}, fmt.Errorf("landingshed: DescribeTable: %w", err)
	}
	table.Seats[0].Inputs = append(table.Seats[0].Inputs, files.report)
	if reviewer.SkipReason == "" {
		table.Seats[0].Timeout = reviewer.Timeout
	}
	table.Seats = append(table.Seats, reviewer)
	table.Gate = shuttleengine.GateSpec{describeReviewGateEntry(files, time.Duration(cfg.DescribeReviewTimeoutMin)*time.Minute, time.Now)}
	return table, nil
}
