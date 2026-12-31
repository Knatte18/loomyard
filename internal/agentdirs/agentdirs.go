// Package agentdirs names the folders of a worktree's records that an agent writes in.
// Most hold no file of lym's own.
// In those an agent writes whole, such as the plan's and the discussion's, lym changes or archives a file too.
// An assisting reviewer's report lies under `.lym`, at the subpath that Review gives under `_lym`.
// Every agent also writes scratch files and lym's trace logs, whose folders are no part of a run's records.
// The package also knows where an earlier layout kept each agent's file, and moves such a file to its folder.
package agentdirs

import (
	"path/filepath"
	"strconv"
	"strings"
)

// The names of the agent folders.
const (
	// agentDirName is the folder of a directory that a single agent writes in.
	agentDirName = "agent"
	// writerDirName is the folder of a shed run's directory that the run's writer leaves its stop markers in.
	writerDirName = "writer"
	// expectDirName and judgeDirName are the folders of the drift directory, each named for the agent that writes it.
	expectDirName = "expect"
	judgeDirName  = "judge"
	// roundDirPrefix starts the name of a review round's directory, which holds a folder per role; the round follows it.
	roundDirPrefix = "round-"
)

// WeaverReportsName is the name of the reports folder in Weaver's run directory.
const WeaverReportsName = "reports"

// The names of the folders an agent writes whole.
const (
	// PlanName is the folder of the plan.
	PlanName = "plan"
	// PartsName is the folder of the parts file and the parts' plans.
	PartsName = "parts"

	discussionName     = "discussion"
	projectName        = "project"
	landingName        = "landing"
	frictionName       = "friction"
	describeReviewName = "describe-review"

	fixReviewName          = "fix-review"
	mergeFixerName         = "merge-fixer"
	aheadAlignName         = "ahead-align"
	conflictResolutionName = "conflict-resolution"
	aheadCheckName         = "ahead-check"
	replyDirName           = "reply"
	handoffsName           = "handoffs"
)

// Plan returns the folder of a worktree's `_lym` directory that the planning agent writes the plan in.
func Plan(lymDir string) string { return filepath.Join(lymDir, PlanName) }

// Parts returns the folder of a worktree's `_lym` directory that the planning agents write the parts of a task in.
func Parts(lymDir string) string { return filepath.Join(lymDir, PartsName) }

// Handoffs returns the folder of a worktree's orch directory that the orch writes its handoffs in.
func Handoffs(orchDir string) string { return filepath.Join(orchDir, handoffsName) }

// Discussion returns the folder of a worktree's `_lym` directory that the discussion's agents write in.
func Discussion(lymDir string) string { return filepath.Join(lymDir, discussionName) }

// Project returns the folder of a worktree's `_lym` directory that holds the project record of the beam slug.
func Project(lymDir, slug string) string { return filepath.Join(lymDir, projectName, slug) }

// Landing returns the folder of a worktree's `_lym` directory that the writer leaves the change description in.
// Under a worktree's `.lym` directory it is the folder above the one DescribeReview returns.
func Landing(lymDir string) string { return filepath.Join(lymDir, landingName) }

// Friction returns the folder of loom's durable directory that each agent of a run leaves its friction note in.
func Friction(loomDir string) string { return filepath.Join(loomDir, frictionName) }

// DescribeReview returns the folder of a landing directory that the reviewer of the change description writes in.
func DescribeReview(landingDir string) string { return filepath.Join(landingDir, describeReviewName) }

// WeaverReports returns the folder of Weaver's run directory that its agents write their reports in.
func WeaverReports(weaverDir string) string { return filepath.Join(weaverDir, WeaverReportsName) }

// FixReview returns the folder of loom's scratch directory that the review of a landing's fixes is written in.
func FixReview(loomScratchDir string) string { return filepath.Join(loomScratchDir, fixReviewName) }

// MergeFixer returns the folder of loom's scratch directory that a landing's fixer writes its report in.
func MergeFixer(loomScratchDir string) string { return filepath.Join(loomScratchDir, mergeFixerName) }

// AheadAlign returns the folder of loom's scratch directory that the re-align agent writes its report in.
func AheadAlign(loomScratchDir string) string { return filepath.Join(loomScratchDir, aheadAlignName) }

// ConflictResolution returns the folder of loom's scratch directory that a conflict's resolver writes its report in.
func ConflictResolution(loomScratchDir string) string {
	return filepath.Join(loomScratchDir, conflictResolutionName)
}

// AheadCheck returns the folder of loom's durable directory that the plan-ahead check writes its verdict in.
func AheadCheck(loomDir string) string { return filepath.Join(loomDir, aheadCheckName) }

// FixerReply returns the folder of a directory of lym's records that a fixer writes its reply in.
func FixerReply(recordsDir string) string { return filepath.Join(recordsDir, replyDirName) }

// ReviewRole names an agent's role in a round of a review segment, and the folder of that role's files.
type ReviewRole string

// The roles of a review round.
const (
	// Reviewer writes the round's review.
	Reviewer ReviewRole = "reviewer"
	// Fixer writes the round's fixer report.
	Fixer ReviewRole = "fixer"
	// Judge writes the round's verdict and ledger.
	Judge ReviewRole = "judge"
	// Verifier writes the round's fix verification.
	Verifier ReviewRole = "verifier"
	// Focus is the seed's or the judge's part of the round before, the focus file the round is reviewed under.
	Focus ReviewRole = "focus"
)

// Hooks returns the folder of a launched session's run directory that the session's own hooks write in.
func Hooks(runDir string) string { return filepath.Join(runDir, agentDirName) }

// Markers returns the folder of a shed run's directory that the run's writer leaves its stop markers in.
func Markers(shedRunDir string) string { return filepath.Join(shedRunDir, writerDirName) }

// Verdict returns the folder of a stop judge's attempt directory that the judge writes its verdict in.
func Verdict(attemptDir string) string { return filepath.Join(attemptDir, agentDirName) }

// Review returns the folder of a review segment's directory that role writes in for round, a whole number above zero.
func Review(segmentDir string, role ReviewRole, round int) string {
	return filepath.Join(segmentDir, roundDirPrefix+strconv.Itoa(round), string(role))
}

// DriftExpectation returns the folder of the drift directory that holds the expectation.
func DriftExpectation(driftDir string) string { return filepath.Join(driftDir, expectDirName) }

// DriftJudgement returns the folder of the drift directory that holds the judge's rulings.
func DriftJudgement(driftDir string) string { return filepath.Join(driftDir, judgeDirName) }

// RaddleProposal returns the folder of the raddle directory that holds the proposal.
func RaddleProposal(raddleDir string) string { return filepath.Join(raddleDir, agentDirName) }

// ReviewSegment returns the directory of the review segment that the review file at path belongs to.
// For a file outside the reviewer's folder that is the file's own directory.
func ReviewSegment(path string) string {
	dir := filepath.Dir(path)
	round := filepath.Dir(dir)
	if ReviewRole(filepath.Base(dir)) == Reviewer && strings.HasPrefix(filepath.Base(round), roundDirPrefix) {
		return filepath.Dir(round)
	}
	return dir
}
