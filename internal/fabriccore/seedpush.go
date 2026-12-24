// seedpush.go holds the rules of a one-repository clone's seed push that failed:
// whether origin may have taken it all the same, and what is done about a push origin never answered.

package fabriccore

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// SeedPushFailure is what is read of the error of a failed seed push.
type SeedPushFailure struct {
	// LeaseLost and AuthRefused report a lost lease and a refused credential.
	LeaseLost   bool
	AuthRefused bool
	// GitRan reports that the push's git ran; the fields after it are read only then.
	GitRan bool
	// Stalled reports that origin sent no answer within the stall bound.
	Stalled bool
	// Killed reports that git was killed before it exited.
	Killed bool
	Stderr string
}

// SeedPushMayHaveLanded reports whether a failed seed push may have landed on origin all the same.
// A git killed before it exited, or one that exited printing no rejection line, leaves that open:
// origin's receive-pack can apply the update after its client is gone.
// A lost lease, a rejection, a stall origin never answered and a git that never ran each leave origin as it was.
// So does a refused credential, since origin refuses it before it takes any update.
func SeedPushMayHaveLanded(f SeedPushFailure) bool {
	switch {
	case f.LeaseLost || f.AuthRefused || !f.GitRan || f.Stalled:
		return false
	case f.Killed:
		return true
	}
	return !strings.Contains(f.Stderr, "[remote rejected]") && !strings.Contains(f.Stderr, "! [rejected]")
}

// UnansweredSeedPush is what is read of one seed push that ended without origin's answer.
type UnansweredSeedPush struct {
	// Board reports the board's push; otherwise it is the push of the prime's records branch.
	Board bool
	// Ref is the pushed branch's ref on origin, and RecordsRef the records branch's ref there.
	Ref         string
	RecordsRef  string
	HubPath     string
	RecordsPath string
	// PushedTip is the tip the seed pushed.
	// ObservedTip is the records branch's tip on origin at the precondition check, empty when origin held none.
	PushedTip   string
	ObservedTip string
	// Cause is the failed push's error.
	Cause error
	// ListRead reports that origin's ref was listed.
	// ListError is the failure of the listing, and ListedTip the tip it found, empty for none.
	ListRead  bool
	ListError error
	ListedTip string
	// WithdrawRan reports that the pushed tip was taken off origin, and WithdrawError the failure of that.
	WithdrawRan   bool
	WithdrawError error
}

// SeedPushStep is what is done next about a seed push origin never answered.
type SeedPushStep int

const (
	// SeedPushListOrigin lists origin's ref of the pushed branch.
	SeedPushListOrigin SeedPushStep = iota + 1
	// SeedPushWithdraw takes the pushed tip off origin again.
	SeedPushWithdraw
	// SeedPushRollBack lets the seed roll back and remove the hub, failing with the verdict's error.
	SeedPushRollBack
	// SeedPushKeep keeps the hub and fails with the verdict's error.
	SeedPushKeep
)

// SeedPushVerdict is the answer about a seed push origin never answered.
type SeedPushVerdict struct {
	Step SeedPushStep
	// Err is the failure the seed stops on, set for SeedPushRollBack and SeedPushKeep.
	Err error
	// LeaseLost reports a board push that met another clone's board, which the seed fails as a lost lease.
	LeaseLost bool
}

// JudgeUnansweredSeedPush answers what is done about a seed push that ended without origin's answer.
// Origin's ref is listed first.
// A ref at the pushed tip is withdrawn, and the seed then rolls back, its error saying what was withdrawn.
// A ref still at the tip the push was leased on keeps the hub, since a push origin is still applying can land later;
// rolling back before it lands would leave origin a ref of this seed with no hub.
// A ref at any other tip is another clone's and is left alone, and the seed rolls back.
// For the board, which is leased on absence, that means another clone's board stands, a lost lease.
// A failed listing or withdrawal keeps the hub too.
// A kept hub's error names the refs origin may hold and how to delete them.
func JudgeUnansweredSeedPush(f UnansweredSeedPush) SeedPushVerdict {
	what, leasedTip, mayHold := "records branch", f.ObservedTip, []string{f.Ref}
	if f.Board {
		// The board is pushed once the records branch landed, so origin may hold both refs.
		what, leasedTip, mayHold = "board", "", []string{f.Ref, f.RecordsRef}
	}
	keep := func(reason string) SeedPushVerdict {
		return SeedPushVerdict{Step: SeedPushKeep, Err: fmt.Errorf(
			"the seed push of the %s ended without origin's answer: %w; %s, so the hub at %s is kept and origin may hold %s; "+
				"way forward: list what origin holds with `git -C %s ls-remote origin %s`, delete each ref listed with `git -C %s push origin --delete <ref>`%s, "+
				"then remove the hub at %s and run the same clone again",
			what, f.Cause, reason, f.HubPath, strings.Join(mayHold, " and "), f.RecordsPath, strings.Join(mayHold, " "), f.RecordsPath, fabriclayout.RawPushOwner, f.HubPath)}
	}
	rollBack := func(err error) SeedPushVerdict {
		return SeedPushVerdict{Step: SeedPushRollBack, Err: err}
	}

	switch {
	case !f.ListRead:
		return SeedPushVerdict{Step: SeedPushListOrigin}
	case f.ListError != nil:
		return keep(fmt.Sprintf("origin's %s could not be read afterwards (%v)", what, f.ListError))
	case f.ListedTip == f.PushedTip && !f.WithdrawRan:
		return SeedPushVerdict{Step: SeedPushWithdraw}
	case f.ListedTip == f.PushedTip && f.WithdrawError != nil:
		return keep(fmt.Sprintf("origin took the %s, and withdrawing it failed (%v)", what, f.WithdrawError))
	case f.ListedTip == f.PushedTip && f.Board:
		return rollBack(fmt.Errorf("origin took the records branch and, after its push ended without an answer, the board; the seed deleted the board: %w", f.Cause))
	case f.ListedTip == f.PushedTip:
		return rollBack(fmt.Errorf("origin took the records branch after its push ended without an answer, and the seed withdrew it: %w", f.Cause))
	case f.ListedTip == leasedTip:
		return keep(fmt.Sprintf("origin does not hold the pushed %s yet, and may still take it", what))
	case f.Board:
		verdict := rollBack(fmt.Errorf("origin's board stands at another tip after the board's push ended without an answer (%v)", f.Cause))
		verdict.LeaseLost = true
		return verdict
	}
	return rollBack(f.Cause)
}
