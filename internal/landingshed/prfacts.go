// prfacts.go holds ReadPullRequestFacts, the read of a run's pull-request record for a reader that calls no GitHub.

package landingshed

import "github.com/Knatte18/loomyard/internal/pullrequest"

// PullRequestFacts is what a run's pull-request record says about its pull request, read without GitHub.
type PullRequestFacts struct {
	// Number is the pull request's number.
	Number int
	// URL is the pull request's web address, empty on a record that names none.
	URL string
	// AwaitsWord reports whether a wait on the pull request still wants the operator's word:
	// no `lym loom pr-continue` has been asked for and the review has not ended.
	AwaitsWord bool
}

// ReadPullRequestFacts reads the run's pull-request record at path, guarded by lockPath.
// It reads the record alone and calls no GitHub, so a view that refreshes often may call it.
// It reports false, with no error, when the run holds no record.
func ReadPullRequestFacts(path, lockPath string) (PullRequestFacts, bool, error) {
	record, found, err := pullrequest.ReadRecord(path, lockPath)
	if err != nil || !found {
		return PullRequestFacts{}, false, err
	}
	return PullRequestFacts{
		Number:     record.Number,
		URL:        record.URL,
		AwaitsWord: !record.Continue && !record.ReviewEnded,
	}, true, nil
}
