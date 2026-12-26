// seedstatus.go seeds the status of a fresh start.
// It holds the checks that still refuse the start under the status lock, and the claim of its board entry.

package battencli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/battenrecipe"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
)

// seedFreshStatus seeds the absent status.
// Once it seeded one, it commits the Worktree-Create running row through the seam, as it commits any transition.
// The seeding writes that row without a shed transition, so no seam call would otherwise carry it;
// a run that found its status makes no such commit.
// The commit runs after the status lock is released.
func (c *battenCLI) seedFreshStatus() error {
	seeded := false
	err := state.UpdateJSON(c.shedPaths.StatusPath, c.shedPaths.StatusLockPath, func(cur shedengine.Status, found bool) (shedengine.Status, error) {
		next, err := c.seedAbsentStatus(cur, found)
		seeded = err == nil && !found
		return next, err
	})
	// The closure succeeded, so the entry is claimed and the write of the status after it failed.
	if err != nil && seeded {
		return fmt.Errorf("battencli: write the status of %q after its board entry was claimed: %w; the entry stays claimed with no status; way forward: fix the cause it names, then run \"lym batten run %s\" again, which takes the same claim, or end it with \"lym batten cancel %s\"", c.slug, err, c.slug, c.slug)
	}
	if err != nil || !seeded || c.commitStatus == nil {
		return err
	}
	if err := c.commitStatus(battenrecipe.NameWorktreeCreate, string(shedengine.StateRunning)); err != nil {
		return seedCommitFailure{err}
	}
	return nil
}

// seedCommitFailure marks a failed commit of the seeded status, so a caller can tell it from a failed seeding:
// the status is durable, and the next run resumes it.
type seedCommitFailure struct{ error }

// Unwrap returns the seam's failure.
func (e seedCommitFailure) Unwrap() error { return e.error }

// preDriveRefusal marks a start that something else holds back: a cancel, an absent seed or a draft board entry.
// A caller tells it so from a failed marker clear, claim or write.
type preDriveRefusal struct{ error }

// Unwrap returns the refusal itself.
func (e preDriveRefusal) Unwrap() error { return e.error }

// seedAbsentStatus returns the status a start writes: a found status as it is, else a running Worktree-Create.
// Before it returns a new one, it clears the run markers and claims the run's board entry.
// A start that is held back returns a preDriveRefusal and claims nothing.
func (c *battenCLI) seedAbsentStatus(cur shedengine.Status, found bool) (shedengine.Status, error) {
	if found {
		return cur, nil
	}
	if c.preDrive != nil {
		if err := c.preDrive(); err != nil {
			return cur, preDriveRefusal{err}
		}
	}
	if err := battenshed.ClearRunMarkers(c.env.ScratchDir); err != nil {
		return cur, err
	}
	// Last, so that no later check or cleanup can fail and leave the entry claimed with no status.
	// Only the write of the status follows it.
	if err := c.claimFreshStart(); err != nil {
		return cur, err
	}
	return shedengine.Status{
		CurrentProducer: battenrecipe.NameWorktreeCreate,
		State:           shedengine.StateRunning,
		History:         []shedengine.HistoryEntry{},
	}, nil
}

// claimFreshStart writes the starting run status on the run's board entry.
// It returns a preDriveRefusal, with the entry unchanged, when the entry is a draft task or a reached budget holds it.
// A receiver with no claim seam claims nothing.
func (c *battenCLI) claimFreshStart() error {
	if c.owner.ClaimStart == nil {
		return nil
	}
	claimed, err := c.owner.ClaimStart(c.slug, worktreeCreateClaim())
	var reached *boardengine.BudgetReachedError
	if errors.As(err, &reached) {
		return preDriveRefusal{fmt.Errorf("battencli: %w", err)}
	}
	if err != nil {
		return fmt.Errorf("battencli: claim the board entry of %q for its start: %w; way forward: fix the cause it names, then run \"lym batten run %s\" again", c.slug, err, c.slug)
	}
	if !claimed {
		return preDriveRefusal{fmt.Errorf("battencli: %s was set to draft while its run was being started, so the start gave way; way forward: run %s once it may start, then \"lym batten run %s\"", c.slug, releaseCommand(c.slug), c.slug)}
	}
	return nil
}

// preDriveCheck re-reads the cancel's lock and the seed:
// a run that passed the arm-time checks before a cancel began must still be refused.
// A held cancel lock refuses with the cancel refusal.
// A cancel holds it from before it writes its intent until it ends, and this check runs under batten's status lock.
// An absent seed refuses naming the fresh start, since the run was cancelled or never started.
// It writes nothing.
func (c *battenCLI) preDriveCheck() error {
	cancelErr := c.refuseCancelLock()
	found := false
	if cancelErr == nil {
		var err error
		if _, found, err = shedrun.ReadSeed(c.location, c.slug); err != nil {
			return err
		}
	}
	switch preDriveStopOf(cancelErr != nil, found) {
	case preDriveStopCancel:
		return cancelErr
	case preDriveStopNoSeed:
		return fmt.Errorf("battencli: %s has no seed, so its run was cancelled or never started; way forward: run %s and \"lym batten run %s\" for a fresh start", c.slug, releaseCommand(c.slug), c.slug)
	}
	return nil
}
