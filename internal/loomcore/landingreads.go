// landingreads.go decides what the landing wiring makes of the git, status and lock reads it takes.

package loomcore

import "strings"

// LocalBranchRef returns the full ref name of the local branch.
func LocalBranchRef(branch string) string {
	return "refs/heads/" + branch
}

// OriginTrackingRef returns the full ref name of the remote-tracking ref of branch on origin.
func OriginTrackingRef(branch string) string {
	return "refs/remotes/origin/" + branch
}

// FirstParentRevision returns the revision that names the first parent of commit.
func FirstParentRevision(commit string) string {
	return commit + "^1"
}

// UpstreamRead is how the read of a branch's upstream came out.
type UpstreamRead int

const (
	// UpstreamPresent means the branch has an upstream whose tip the read returned.
	UpstreamPresent UpstreamRead = iota
	// UpstreamAbsent means the branch has no upstream configured.
	UpstreamAbsent
	// UpstreamPruned means the branch has an upstream whose tracking ref a fetch pruned.
	UpstreamPruned
)

// ClassifyUpstreamRead returns how an upstream read came out.
// noUpstream reports that the branch has none, and trackingRefPruned that the tracking ref is gone.
// A read that failed for neither reason reads as present, and the caller handles the failure.
func ClassifyUpstreamRead(noUpstream, trackingRefPruned bool) UpstreamRead {
	switch {
	case noUpstream:
		return UpstreamAbsent
	case trackingRefPruned:
		return UpstreamPruned
	}
	return UpstreamPresent
}

// CommitLacksUpstream reports whether a commit is missing from a branch's upstream.
// A branch with no upstream lacks every commit, and one whose tracking ref a fetch pruned lacks none.
// onUpstream reports whether the upstream's tip holds the commit; it is read only for a present upstream.
func CommitLacksUpstream(read UpstreamRead, onUpstream bool) bool {
	switch read {
	case UpstreamAbsent:
		return true
	case UpstreamPruned:
		return false
	}
	return !onUpstream
}

// HeldCommitRead returns the answer and error of a read of whether a branch holds a commit.
// A failed read of a commit the repository does not hold, as after git pruned it, reads as not held with no error.
// Every other read keeps its answer and error.
// commitExists is asked only when the read failed.
func HeldCommitRead(held bool, readErr error, commitExists func() bool) (bool, error) {
	if readErr != nil && !commitExists() {
		return false, nil
	}
	return held, readErr
}

// TrackingTipRead returns the tip and error of a read of a branch's remote-tracking ref.
// refNotFound reports that the ref does not exist, which reads as no tip with no error.
func TrackingTipRead(tip string, readErr error, refNotFound bool) (string, error) {
	if refNotFound {
		return "", nil
	}
	return tip, readErr
}

// RowEntryIndex returns the history index just after the last entry made by a producer other than row.
// It returns 0 when row made every entry.
// Every entry the row adds while it is resumed keeps that index.
// An entry reached again from another row gets a new one.
// producers lists the producer of each history entry in order.
func RowEntryIndex(producers []string, row string) int {
	for index := len(producers) - 1; index >= 0; index-- {
		if producers[index] != row {
			return index + 1
		}
	}
	return 0
}

// HoldsLockAsLoop reports whether the parent lock is taken as the run's detached loop rather than the calling process.
// It is the loop when its pid record read, names a loop other than the teardown's mark, and that loop is alive.
// Taking the lock as the loop lets it follow the loop across the loop's step children.
// loopAlive is asked only once the record names a loop.
func HoldsLockAsLoop(recordReadFailed, recordFound, teardownMark bool, loopAlive func() bool) bool {
	if recordReadFailed || !recordFound || teardownMark {
		return false
	}
	return loopAlive()
}

// PauseRequested reports whether the run's status file asks a pause after the row now running.
// found reports whether the status file exists.
// A pause_after that names another row, or only a pause_requested, is no pause here.
func PauseRequested(found bool, pauseAfter, currentProducer string) bool {
	return found && pauseAfter != "" && pauseAfter == currentProducer
}

// NextErrorReport decides whether a repeating read failure is logged.
// last is the failure text last reported, empty when none stands.
// A failure is reported when its text differs from last, and a read that succeeded clears last.
// It returns whether to report and the text to carry into the next call.
func NextErrorReport(last, failure string, failed bool) (report bool, next string) {
	if !failed {
		return false, ""
	}
	return failure != last, failure
}

// VerifyFailure is one failure parsed from a verify log.
type VerifyFailure struct {
	// IsTest reports whether the failure names a test, rather than a package or an opaque identity.
	IsTest bool
	// Package is the failure's import path and ID its full identity, which starts with the package for a test.
	Package string
	ID      string
}

// FailedTestName is a failed test as its import path and its test path.
type FailedTestName struct {
	Package string
	Test    string
}

// FailedTests returns the failed tests among failures in first-seen order.
// Package and opaque identities name no test and are left out.
// A test's path is its identity without the leading "<package>.".
func FailedTests(failures []VerifyFailure) []FailedTestName {
	var tests []FailedTestName
	for _, failure := range failures {
		if !failure.IsTest {
			continue
		}
		tests = append(tests, FailedTestName{Package: failure.Package, Test: strings.TrimPrefix(failure.ID, failure.Package+".")})
	}
	return tests
}

// RecordCommitStep is what follows the commit of the run's pull request record.
type RecordCommitStep int

const (
	// RecordCommitStopped means a pre-push check stopped the commit, which leaves the records local with no error.
	RecordCommitStopped RecordCommitStep = iota
	// RecordCommitFailed means the commit failed and its error is returned.
	RecordCommitFailed
	// RecordCommitUnchanged means the commit changed nothing, so there is nothing to push.
	RecordCommitUnchanged
	// RecordCommitStaysLocal means the commit was made inside a tent, which refuses every push.
	RecordCommitStaysLocal
	// RecordCommitPush means the commit is pushed next.
	RecordCommitPush
)

// StepAfterRecordCommit decides what follows the commit of the run's pull request record.
// A stop by the pre-push check is no failure and takes precedence over the commit's error.
// A tent refuses every push, and that refusal is not one a caller retries, so a commit made in one stays local.
func StepAfterRecordCommit(stopped, failed, committed, tented bool) RecordCommitStep {
	switch {
	case stopped:
		return RecordCommitStopped
	case failed:
		return RecordCommitFailed
	case !committed:
		return RecordCommitUnchanged
	case tented:
		return RecordCommitStaysLocal
	}
	return RecordCommitPush
}

// RecordPushOutcome is how the push of the run's pull request record ended.
type RecordPushOutcome int

const (
	// RecordPushSettled means the push succeeded or failed in a way the caller returns as it is.
	RecordPushSettled RecordPushOutcome = iota
	// RecordPushStopped means a pre-push check stopped the push, which leaves its commit local with no error.
	RecordPushStopped
	// RecordPushOwed means the push is owed, so the pair's next push carries the commit.
	RecordPushOwed
)

// OutcomeOfRecordPush returns how the push of the run's pull request record ended.
// A stop by the pre-push check takes precedence over an owed push.
func OutcomeOfRecordPush(stopped, owed bool) RecordPushOutcome {
	switch {
	case stopped:
		return RecordPushStopped
	case owed:
		return RecordPushOwed
	}
	return RecordPushSettled
}

// RetriesDeferredWrite reports whether a board write is made again.
// It is made again while a held board lock defers its push, until attempts writes have been made.
// attempt counts the writes made so far, starting at 1.
func RetriesDeferredWrite(attempt, attempts int, deferred bool) bool {
	return deferred && attempt < attempts
}
