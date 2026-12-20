// clioutcome.go decides what a verb's records sync does and what a recovery call answers.
// It also decides which check set validate runs and how a verb is refused under a pause.

package webstercore

import "fmt"

// SyncStep is what a records sync does.
type SyncStep int

const (
	// SyncSkip touches no git and answers not committed.
	SyncSkip SyncStep = iota
	// SyncOpenAndCommit opens the fabric and commits the records.
	SyncOpenAndCommit
)

// StepFabricSync returns what a records sync does in a standalone run or with git skipped.
func StepFabricSync(standalone, skipGit bool) SyncStep {
	if standalone || skipGit {
		return SyncSkip
	}
	return SyncOpenAndCommit
}

// recoveryWaiting is the digest status of a recovery that waits for its parent's reply.
const recoveryWaiting = "waiting"

// RecoverAnswerFacts is how far a recovery call got.
type RecoverAnswerFacts struct {
	// Rechecked reports whether the re-check of a failed batch recorded it.
	Rechecked bool
	// BatchFailed reports whether persisting the digest failed the batch.
	BatchFailed bool
	// PlanDrifted reports whether persisting the digest found the plan drifted.
	PlanDrifted bool
	// Failed reports whether persisting the digest returned an error.
	Failed bool
	// HasDigest reports whether the wait returned a terminal digest.
	HasDigest bool
	// Status is the digest's status, empty without a digest.
	Status string
}

// RecoverAnswer is what a recovery call answers.
type RecoverAnswer int

const (
	// RecoverRechecked answers the digest the re-check recorded.
	RecoverRechecked RecoverAnswer = iota
	// RecoverBatchFailed refuses with the batch failed.
	RecoverBatchFailed
	// RecoverPlanDrifted refuses with the plan drifted.
	RecoverPlanDrifted
	// RecoverError refuses with the error.
	RecoverError
	// RecoverRunning answers that the recovery still runs.
	RecoverRunning
	// RecoverDoneOrWaiting succeeds with the digest.
	RecoverDoneOrWaiting
	// RecoverNotDone refuses with the digest of a recovery that did not recover the batch.
	RecoverNotDone
)

// AnswerRecover returns the answer for a recovery call that got as far as f describes.
func AnswerRecover(f RecoverAnswerFacts) RecoverAnswer {
	switch {
	case f.Rechecked:
		return RecoverRechecked
	case f.BatchFailed:
		return RecoverBatchFailed
	case f.PlanDrifted:
		return RecoverPlanDrifted
	case f.Failed:
		return RecoverError
	case !f.HasDigest:
		return RecoverRunning
	case f.Status == runDone || f.Status == recoveryWaiting:
		return RecoverDoneOrWaiting
	default:
		return RecoverNotDone
	}
}

// ValidateScopeFacts is what decides which check set a plan validation runs.
type ValidateScopeFacts struct {
	// StateLoaded reports whether a run's state is loaded.
	StateLoaded bool
	// Begun counts the cards of begun batches, nil until the batches are computed.
	Begun *int
}

// ValidateScope is a plan validation's next step.
type ValidateScope int

const (
	// ValidateWholePlan checks the whole plan.
	ValidateWholePlan ValidateScope = iota
	// ValidateComputeBatches computes the run's batches and asks again.
	ValidateComputeBatches
	// ValidatePending checks the plan against the cards already begun.
	ValidatePending
)

// ChooseValidateScope returns the next step of the validation f describes.
func ChooseValidateScope(f ValidateScopeFacts) ValidateScope {
	switch {
	case !f.StateLoaded:
		return ValidateWholePlan
	case f.Begun == nil:
		return ValidateComputeBatches
	case *f.Begun == 0:
		return ValidateWholePlan
	default:
		return ValidatePending
	}
}

// PauseFacts is what a verb reads about a pause, each fact unset until read.
type PauseFacts struct {
	// GeometrySet reports whether the run has a place to read a pause record from.
	GeometrySet bool
	// RecordRead reports whether the pause record was read.
	RecordRead bool
	// Covered reports whether a pause holds the pair.
	Covered bool
	// Scope names what the covering pause was set over.
	Scope string
	// HubWide reports whether the covering pause holds the whole hub.
	HubWide bool
	// Call is the refused verb with its arguments.
	Call string
	// Held says what the refused call does not start.
	Held string
	// Running says what keeps running meanwhile; it is empty or ends in a space.
	Running string
	// Claimed reports whether Master was claimed into the pause.
	Claimed bool
	// StillCovered reports whether the pause still held the pair at the claim.
	StillCovered bool
}

// BatchPauseRefusal returns the refusal of the call f describes, or "" when it goes on.
// A claimed Master is told to wait for its resume line, and an unclaimed one that none comes.
func BatchPauseRefusal(f PauseFacts) string {
	if !f.GeometrySet || !f.RecordRead || !f.Covered || (f.Claimed && !f.StillCovered) {
		return ""
	}
	holder := "a hub-wide pause"
	if !f.HubWide {
		holder = "the pause of " + f.Scope
	}
	if f.Claimed {
		return fmt.Sprintf("webster: %s holds this pair, so %s; way forward: end your turn now; %sonce the resume line arrives run \"lym webster %s\" again", holder, f.Held, f.Running, f.Call)
	}
	return fmt.Sprintf("webster: %s holds this pair, so %s, and no resume line will come; way forward: end your turn now, then run \"lym webster %s\" again once \"lym tender status\" shows no pause", holder, f.Held, f.Call)
}
