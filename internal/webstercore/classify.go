// classify.go decides how severe an audit finding is and what a rebaseline makes of a begun card.

package webstercore

// The finding classes whose severity is not policy by class alone.
const (
	classForkContractWrite = "fork-contract-write"
	classForkPlanWrite     = "fork-plan-write"
	classForkStateWrite    = "fork-state-write"
	classFabricReference   = "fabric-reference"
	classParentWrite       = "parent-write"
)

// ViolationFacts is what has been read about one audit finding.
// The pointer fields concern the path a parent write names, and each stays nil until read.
type ViolationFacts struct {
	Class string
	// ReadOnly reports whether the finding's command is accepted as one that only reads.
	ReadOnly    bool
	UnderRunDir *bool
	// InOtherWorktree reports whether the path lies in another worktree of the repository or in its `_lym`.
	// The innermost worktree holding the path decides.
	InOtherWorktree *bool
	InWorktree      *bool
	Ignored         *bool
}

// ViolationStep is a finding's severity, or the read due before it can be told.
type ViolationStep int

const (
	// ViolationPolicy is a finding that breaks a process rule only.
	ViolationPolicy ViolationStep = iota
	// ViolationCorrectness is a finding that can change the run's state or the code under review.
	ViolationCorrectness
	// ReadViolationRunDirs asks whether the written path lies under a run directory.
	ReadViolationRunDirs
	// ReadViolationOtherWorktrees asks whether the written path lies in another worktree.
	ReadViolationOtherWorktrees
	// ReadViolationInWorktree asks whether the written path lies inside this worktree.
	ReadViolationInWorktree
	// ReadViolationIgnored asks whether git ignores the written path.
	ReadViolationIgnored
)

// StepClassifyViolation returns the severity of the finding f describes, or the next read it turns on.
// Fork writes of contract, plan and state files are correctness.
// A fabric reference is correctness unless its command only reads.
// A parent write is correctness in any of these places:
// under a run directory, in another worktree, or inside this worktree where git does not ignore it.
// Every other finding is policy.
func StepClassifyViolation(f ViolationFacts) ViolationStep {
	switch f.Class {
	case classForkContractWrite, classForkPlanWrite, classForkStateWrite:
		return ViolationCorrectness
	case classFabricReference:
		if f.ReadOnly {
			return ViolationPolicy
		}
		return ViolationCorrectness
	case classParentWrite:
	default:
		return ViolationPolicy
	}

	switch {
	case f.UnderRunDir == nil:
		return ReadViolationRunDirs
	case *f.UnderRunDir:
		return ViolationCorrectness
	case f.InOtherWorktree == nil:
		return ReadViolationOtherWorktrees
	case *f.InOtherWorktree:
		return ViolationCorrectness
	case f.InWorktree == nil:
		return ReadViolationInWorktree
	case !*f.InWorktree:
		return ViolationPolicy
	case f.Ignored == nil:
		return ReadViolationIgnored
	case *f.Ignored:
		return ViolationPolicy
	default:
		return ViolationCorrectness
	}
}

// BegunCardFacts describes one card of a begun batch whose card set the edited plan leaves unchanged.
type BegunCardFacts struct {
	// BatchHashed reports whether the batch recorded card hashes, and CardHashed whether this card is among them.
	BatchHashed bool
	CardHashed  bool
	// Recorded is the card's hash in the run's record, and Current the hash of the card file now.
	Recorded string
	Current  string
	Terminal bool
	// Editable reports whether the batch's status accepts a named card edit.
	Editable bool
	// Uncheckable reports whether the batch records findings that recovery cannot check.
	Uncheckable bool
	// Named reports whether the rebaseline was told the card was edited.
	Named bool
}

// BegunCardVerdict is what a rebaseline makes of one begun card.
type BegunCardVerdict int

const (
	// BegunCardUnchanged is a card that reads as recorded, or has no recorded hash to compare.
	BegunCardUnchanged BegunCardVerdict = iota
	// BegunCardDoneChanged refuses an edit to a card whose work has landed.
	BegunCardDoneChanged
	// BegunCardUncheckableChanged refuses an edit to a card of a batch with uncheckable findings.
	BegunCardUncheckableChanged
	// BegunCardUnnamed refuses an edit the rebaseline was not told about.
	BegunCardUnnamed
	// BegunCardRestamp accepts the edit, so the card's current hash is recorded.
	BegunCardRestamp
)

// JudgeBegunCard decides whether a rebaseline leaves a begun card alone, accepts its edit or refuses it.
func JudgeBegunCard(f BegunCardFacts) BegunCardVerdict {
	switch {
	case !f.BatchHashed || !f.CardHashed || f.Recorded == f.Current:
		return BegunCardUnchanged
	case f.Terminal && !f.Editable:
		return BegunCardDoneChanged
	case f.Terminal && f.Uncheckable:
		return BegunCardUncheckableChanged
	case !f.Named:
		return BegunCardUnnamed
	default:
		return BegunCardRestamp
	}
}
