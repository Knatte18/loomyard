// recordbatch.go decides what a batch's secret files fail it with and what its post-batch pass leads to.

package webstercore

import (
	"fmt"
	"strings"
)

// SecretPathFacts is what is read about the secret files one batch's commits add.
type SecretPathFacts struct {
	// Batch is the batch's number.
	Batch int
	// Opening is the text that opens the failure's first reason.
	Opening string
	// Hits describes the secret files the commits add, empty when they add none.
	Hits string
	// Findings are the texts of the audit findings the batch also tripped.
	Findings []string
}

// SecretPathFailure is what a batch whose commits add a secret file fails with.
type SecretPathFailure struct {
	// Reasons holds the secret files first and each audit finding after.
	Reasons []string
	// WayForward is the step for the run's parent, without the way-forward label.
	WayForward string
}

// JudgeSecretPaths returns the failure of a batch whose commits add a secret file, or nil when they add none.
// The commits sit in the branch's history and a recovery would build on them,
// so the way forward is the run's parent's: a reset to the batch's start, then the recovery.
func JudgeSecretPaths(f SecretPathFacts) *SecretPathFailure {
	if f.Hits == "" {
		return nil
	}
	steps := WayForwardSteps(
		ResetVerb(resetToBatchStart, f.Batch),
		fmt.Sprintf("lym webster recover-batch %02d", f.Batch),
	)
	return &SecretPathFailure{
		Reasons:    append([]string{f.Opening + ": " + f.Hits}, f.Findings...),
		WayForward: "for the run's parent, once the run has stopped: " + strings.TrimPrefix(steps, "way forward: "),
	}
}

// SecretCheckDue reports whether the secret-file check runs.
// A batch failing on a correctness finding is checked only once its report head resolved, ahead of that failure;
// every other batch is always checked, ahead of its report's status.
func SecretCheckDue(correctness bool, headResolved bool) bool {
	return !correctness || headResolved
}

// PostBatchFacts is the result of one batch's post-batch pass and what happened while its attempt ran.
type PostBatchFacts struct {
	// CardNotDone is set when the pass found a card of the batch not done.
	CardNotDone bool
	// Failed is set when the pass failed for any other cause.
	Failed bool
	// Amended is set when a card amendment was accepted while the attempt ran.
	Amended bool
}

// PostBatchAnswer is what a batch does after its post-batch pass.
type PostBatchAnswer int

// The answers a post-batch pass leads to.
const (
	// PostBatchStop returns the pass's own error and leaves the batch as it was.
	PostBatchStop PostBatchAnswer = iota
	// PostBatchFailNotDone fails the batch on the cards found not done.
	PostBatchFailNotDone
	// PostBatchFailAmended fails the batch because its attempt built a card as it read before the amendment.
	PostBatchFailAmended
	// PostBatchRecord records the batch terminal with the pass's deviations.
	PostBatchRecord
)

// AnswerPostBatch returns what a batch does after its post-batch pass.
// A failing pass is answered ahead of an amendment.
func AnswerPostBatch(f PostBatchFacts) PostBatchAnswer {
	switch {
	case f.CardNotDone:
		return PostBatchFailNotDone
	case f.Failed:
		return PostBatchStop
	case f.Amended:
		return PostBatchFailAmended
	}
	return PostBatchRecord
}
