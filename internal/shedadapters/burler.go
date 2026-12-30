// burler.go holds what the Burler review row and the fix row share about a segment's run directory.
// It holds the round file paths, the complete-round predicate, and the highest-complete-round scan.
// It also holds the prior-round hydration paths and the one-line description of a half.

package shedadapters

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// wrapAPIErrorStall marks err as the failure of a half that ended stalled on an API error.
// The result also wraps shuttleengine.ErrAgentDiedOnAPIError and names the error's text.
// It returns err unchanged for any other half.
func wrapAPIErrorStall(err error, half burlerengine.Half) error {
	if half.DeathCause != shuttleengine.SessionCauseAPIError {
		return err
	}
	return fmt.Errorf("%w: %w: %s", err, shuttleengine.ErrAgentDiedOnAPIError, half.APIError)
}

// roundReviewFilePrefix and roundReviewFileSuffix are the literal text on either side of a round's decimal token.
const (
	roundReviewFilePrefix = "round-"
	roundReviewFileSuffix = "-review.md"
)

// roundReviewPath returns the path of round n's "round-<n>-review.md" in the reviewer's folder under runDir.
// n is rendered as a plain positive decimal with no leading zeros and no attempt suffix.
func roundReviewPath(runDir string, n int) string {
	return filepath.Join(agentdirs.Review(runDir, agentdirs.Reviewer, n), fmt.Sprintf("round-%d-review.md", n))
}

// roundFixerReportPath returns the path of round n's "round-<n>-fixer-report.md" in the fixer's folder under runDir.
// n is rendered as a plain decimal with no leading zeros.
func roundFixerReportPath(runDir string, n int) string {
	return filepath.Join(agentdirs.Review(runDir, agentdirs.Fixer, n), fmt.Sprintf("round-%d-fixer-report.md", n))
}

// RoundReview is the review file of one round.
type RoundReview struct {
	Round int
	Path  string
}

// RoundReviews returns the review files under the run directory runDir, by ascending round.
// The review of a run that an earlier build started is found in the place that build kept it in.
func RoundReviews(runDir string) ([]RoundReview, error) {
	entries, err := os.ReadDir(runDir)
	if err != nil {
		return nil, fmt.Errorf("shedadapters: read run dir %q: %w", runDir, err)
	}
	var reviews []RoundReview
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			// A round's directory is named as its review file is, up to that name's suffix.
			name += roundReviewFileSuffix
		}
		round, ok := ParseRoundReviewName(name)
		if !ok || slices.ContainsFunc(reviews, func(found RoundReview) bool { return found.Round == round }) {
			continue
		}
		path := agentdirs.Find(roundReviewPath(runDir, round))
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("shedadapters: stat review file %s: %w", path, err)
		}
		reviews = append(reviews, RoundReview{Round: round, Path: path})
	}
	slices.SortFunc(reviews, func(a, b RoundReview) int { return cmp.Compare(a.Round, b.Round) })
	return reviews, nil
}

// roundComplete reports whether round n's review, fixer-report and acceptance record all exist in runDir.
// The triple is the single completion test.
// A complete round may still have a live fixer, whose gate has not passed.
func roundComplete(runDir string, n int) bool {
	if _, err := os.Stat(roundReviewPath(runDir, n)); err != nil {
		return false
	}
	if _, err := os.Stat(roundFixerReportPath(runDir, n)); err != nil {
		return false
	}
	_, accepted, err := readAcceptance(runDir, n)
	return err == nil && accepted
}

// ParseRoundReviewName reports whether name has the exact round-<n>-review.md shape, and returns n on a match.
// The digits between the affixes must be a non-empty run with no leading zero and a value of at least 1.
// A stamped archive sibling (round-2-review-20260820T101500Z.md) fails the match,
// and so does an attempt-suffixed token (round-3b-review.md).
func ParseRoundReviewName(name string) (int, bool) {
	if !strings.HasPrefix(name, roundReviewFilePrefix) || !strings.HasSuffix(name, roundReviewFileSuffix) {
		return 0, false
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(name, roundReviewFilePrefix), roundReviewFileSuffix)
	if mid == "" || (len(mid) > 1 && mid[0] == '0') {
		return 0, false
	}
	for _, r := range mid {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(mid)
	if err != nil || n < 1 {
		return 0, false
	}
	return n, true
}

// highestCompleteRound returns the highest n whose round is complete in runDir,
// and 0 (and a nil error) when runDir is absent.
// Only names of the exact round-<n>-review.md shape are considered.
// The completion test must never be the review alone.
// A process killed between the review row and the fix row leaves a review with no fixer report beside it,
// and no exit path runs to clean it up.
// Under a review-only test the next call would hydrate that missing fixer report, which is rejected,
// and the segment would be wedged permanently.
// Such a round is incomplete and is re-run.
// The segment's Bouncer does not run this test: it resolves its round from the review file alone.
// That is safe only because a killed process leaves current_producer naming the review or fix row,
// so that row re-resolves the same round and archives the orphan before the Bouncer runs.
// The arrangement is not safe by construction.
// A change that lets the Bouncer run with an orphaned review present would judge a review no fixer round stands behind.
func highestCompleteRound(runDir string) (int, error) {
	reviews, err := RoundReviews(runDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	for _, review := range slices.Backward(reviews) {
		if roundComplete(runDir, review.Round) {
			return review.Round, nil
		}
	}
	return 0, nil
}

// hydrationPaths returns the review path and the fixer-report path of every complete round below current.
// The paths come in ascending round order.
// So every fixer report it names exists.
func hydrationPaths(runDir string, current int) (reviews []string, fixerReports []string, err error) {
	for n := 1; n < current; n++ {
		if !roundComplete(runDir, n) {
			continue
		}
		reviews = append(reviews, roundReviewPath(runDir, n))
		fixerReports = append(fixerReports, roundFixerReportPath(runDir, n))
	}
	return reviews, fixerReports, nil
}

// describeHalf names one half by its session and run directory.
// It names the half by its start error when it never came up, and as not started when it carries nothing.
func describeHalf(label string, half burlerengine.Half) string {
	switch {
	case half.StartError != "":
		return fmt.Sprintf("%s never started (%s)", label, half.StartError)
	case half == (burlerengine.Half{}):
		return label + " not started"
	}
	return fmt.Sprintf("%s session %s run dir %s", label, half.SessionID, half.RunDir)
}
