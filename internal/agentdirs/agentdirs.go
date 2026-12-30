// Package agentdirs names folders of a run that an agent writes in apart from the folders of lym's own files.
// It also names the reports folder of the run's implementation.
// It does not name every place an agent writes in,
// so a policy that confines an agent cannot take its open folders from this package alone.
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

// WeaverReports returns the folder of Weaver's run directory that its agents write their reports in.
func WeaverReports(weaverDir string) string { return filepath.Join(weaverDir, WeaverReportsName) }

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
