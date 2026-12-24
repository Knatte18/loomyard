// holdwrite.go holds the adopt hold's setters.
// They are the plain hold write, the one-commit adopt write, and the fix and clear setters.
//
// WriteHold appends one hold in a pull-first Bolt commit and pushes it before it returns.
// WriteAdopt writes the hold, the owners and this machine's registry entry in one such commit.
// FixHold and ClearHold turn this machine's hold into an adopt-fix hold and remove it, each pushed before it returns.

package boardengine

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/machinename"
)

// holdSetterBeforePushHooks maps a board directory to a func() that runs once,
// between the commit and the first push of a FixHold or ClearHold over that board.
// It is empty in production; a test stores one for its own board to plant another clone's write.
var holdSetterBeforePushHooks sync.Map

// runHoldSetterHook removes the hook stored for boardDir and runs it, and does nothing when none is stored.
// A stored hook is taken only when the push is reached.
func runHoldSetterHook(boardDir string) {
	if hook, stored := holdSetterBeforePushHooks.LoadAndDelete(boardDir); stored {
		hook.(func())()
	}
}

// HoldWrite describes the outcome of a hold write.
type HoldWrite struct {
	// Wrote reports whether the hold was appended and pushed.
	Wrote bool
	// Standing is the hold of another machine that stands instead, nil when none does.
	Standing *Hold
}

// WriteHold writes hold to the board at boardDir in one commit and pushes it before it returns.
// A hold of another machine that stands is returned in Standing and nothing is written.
// A hold of the same machine with the same kind and subjects already stands, so nothing is written and Standing is nil.
// A hold of the same machine with another kind or other subjects is appended beside the standing one.
// A hold another machine pushes in the meantime wins over this write.
// A machine under a former name counts as the same machine.
// The hold's Kind must be HoldKindAdopt or HoldKindAdoptFix, with a FixTask for the latter.
// With origin unreachable, the error matches ErrOwnerOriginUnreachable under errors.Is.
// BOARD_SKIP_GIT writes board.json with no pull, commit or push, and BOARD_SKIP_PUSH commits with no pull or push.
func WriteHold(boardDir string, hold Hold) (HoldWrite, error) {
	if hold.Kind != HoldKindAdopt && hold.Kind != HoldKindAdoptFix {
		return HoldWrite{}, fmt.Errorf("board: the hold's Kind is %q, and a hold is %q or %q", hold.Kind, HoldKindAdopt, HoldKindAdoptFix)
	}
	if hold.Kind == HoldKindAdoptFix && hold.FixTask == "" {
		return HoldWrite{}, fmt.Errorf("board: an %q hold names its fix task in FixTask, and this one has none", HoldKindAdoptFix)
	}

	var result HoldWrite
	write := func() ([]string, error) {
		store := NewStore(boardDir)
		if err := store.Load(); err != nil {
			return nil, err
		}
		standing, repeated := judgeHoldWrite(store.holds, store.machines.sameMachine, hold)
		if standing != nil {
			result.Standing = standing
			return nil, nil
		}
		if repeated {
			return nil, nil
		}
		store.holds = append(store.holds, hold)
		paths, err := saveAndRenderOwnerWrite(boardDir, store)
		if err != nil {
			return nil, err
		}
		result.Wrote = true
		return paths, nil
	}
	message := fmt.Sprintf("board: %s hold by %s", hold.Kind, hold.Machine)
	if err := commitBoardWriteAndPush(context.Background(), boardDir, message, write, nil); err != nil {
		return HoldWrite{}, err
	}
	return result, nil
}

// judgeHoldWrite judges the write of hold against the holds that stand.
// It returns the first hold of another machine as standing;
// sameMachine decides whether two machine names are one machine.
// With none, repeated reports whether a standing hold has hold's kind and the same subjects in the same order.
func judgeHoldWrite(holds []Hold, sameMachine func(a, b string) bool, hold Hold) (standing *Hold, repeated bool) {
	for _, held := range holds {
		if !sameMachine(held.Machine, hold.Machine) {
			return &held, false
		}
		if held.Kind == hold.Kind && slices.Equal(held.Subjects, hold.Subjects) {
			repeated = true
		}
	}
	return nil, repeated
}

// saveAndRenderOwnerWrite saves store and renders its board, and returns the board-relative paths the write changed.
func saveAndRenderOwnerWrite(boardDir string, store *Store) ([]string, error) {
	if err := store.Save(); err != nil {
		return nil, fmt.Errorf("save store: %w", err)
	}
	rendered, err := renderOwnerWrite(boardDir, store)
	if err != nil {
		return nil, err
	}
	return append([]string{boardFile}, rendered...), nil
}

// HoldRefusal is the refusal of an adopt or of a hold setter over a hold that stands or that was lost.
type HoldRefusal struct {
	// Reason says which hold stands and why the write is refused.
	Reason string
	// Machine is the other machine whose hold stands, empty when none does.
	Machine string
	// OwnStands reports whether this machine's hold stood when the setter re-read the board after its push.
	OwnStands bool
	// WayForward says what the caller does next.
	WayForward string
}

// Error reads `adopt hold refused: <reason>; way forward: <way forward>`.
func (e *HoldRefusal) Error() string {
	return fmt.Sprintf("adopt hold refused: %s; way forward: %s", e.Reason, e.WayForward)
}

// AdoptRequest describes the one-commit write of an adopt.
type AdoptRequest struct {
	// Machine is this machine's name, the owner and the hold's machine to record.
	Machine string
	// Identity is this machine's identity, registered in the same commit after a check against the registry the pull brought.
	// A refused registration returns its *RegistrationError with nothing written.
	Identity machinename.Identity
	// Slugs names the beam subjects adopted.
	Slugs []string
	// Prime reports whether the root is a subject.
	Prime bool
	// TakeHold moves another machine's hold over the same subjects to this machine.
	// It moves only such a hold, skips no check and lets no run go on.
	TakeHold bool
	// ParentOf gives an entry's parent slug, "" for the prime, as a read judges it; nil reads every parent as the prime.
	ParentOf func(slug string) (string, error)
	// Now is the time the hold is written at.
	Now time.Time
	// BeforePush runs once between the commit and the first push; nil in production.
	// A nil BeforePush runs nothing.
	BeforePush func()
}

// AdoptWrite describes the outcome of an adopt write.
type AdoptWrite struct {
	// Hold is the hold that stands after the push.
	Hold Hold
	// Kept reports that this machine's hold over the same subjects stood already and was left as it was.
	Kept bool
	// Recorded lists the subjects whose owner reads as this machine after the push, OwnerWritePrime for the root.
	Recorded []string
}

// WriteAdopt writes the adopt in one commit and pushes it before it returns:
// the hold, the owner of each subject and this machine's registry entry.
// With no hold standing, it appends an adopt hold naming each subject's prior owner.
// This machine's hold over the same subjects is kept as it stands, with its kind, fix task and try counts.
// This machine must hold nothing over other subjects, an overlapping set included.
// Another machine's hold must not stand, unless TakeHold rewrites it over the same subjects to name this machine.
// The rewrite keeps the hold's kind, fix task, try counts and prior owners.
// After the push, the adopt is final only when each subject's owner and the hold read as this machine.
// A hold another machine pushes in the meantime wins over this write.
// With origin unreachable, the error matches ErrOwnerOriginUnreachable under errors.Is.
// BOARD_SKIP_GIT writes board.json with no pull, commit or push, and BOARD_SKIP_PUSH commits with no pull or push.
func WriteAdopt(boardDir string, req AdoptRequest) (AdoptWrite, error) {
	subjects := adoptSubjects(req)
	var written []string
	var kept bool
	write := func() ([]string, error) {
		store := NewStore(boardDir)
		store.parentOf = req.ParentOf
		if err := store.Load(); err != nil {
			return nil, err
		}
		var changed bool
		var err error
		written, kept, changed, err = planAdopt(store, req, subjects)
		if err != nil || !changed {
			return nil, err
		}
		return saveAndRenderOwnerWrite(boardDir, store)
	}
	message := fmt.Sprintf("board: adopt by %s of %s", req.Machine, strings.Join(subjects, ", "))
	if err := commitBoardWriteAndPush(context.Background(), boardDir, message, write, req.BeforePush); err != nil {
		return AdoptWrite{}, err
	}
	owners, err := ReadOwners(boardDir)
	if err != nil {
		return AdoptWrite{}, err
	}
	return settleAdopt(owners, req.Identity, subjects, written, kept)
}

// FixHold rewrites this machine's hold to kind adopt-fix naming fixTask, with FixMachine set to this machine's name.
// It pushes in one commit.
// Each subject's Tries comes from tries,
// and a subject absent from tries keeps its own.
// The hold is returned only when this machine's hold still stands as written after the push.
// This machine's hold must already stand, written by an adopt,
// and another machine's hold is never rewritten.
// With origin unreachable, the error matches ErrOwnerOriginUnreachable under errors.Is.
func FixHold(boardDir string, here machinename.Identity, fixTask string, tries map[string]int) (Hold, error) {
	var want Hold
	write := func() ([]string, error) {
		store := NewStore(boardDir)
		if err := store.Load(); err != nil {
			return nil, err
		}
		var changed bool
		var err error
		want, changed, err = planFixHold(store, here, fixTask, tries)
		if err != nil || !changed {
			return nil, err
		}
		return saveAndRenderOwnerWrite(boardDir, store)
	}
	message := fmt.Sprintf("board: adopt-fix hold by %s for %s", here.Name, fixTask)
	if err := commitBoardWriteAndPush(context.Background(), boardDir, message, write, func() { runHoldSetterHook(boardDir) }); err != nil {
		return Hold{}, err
	}
	owners, err := ReadOwners(boardDir)
	if err != nil {
		return Hold{}, err
	}
	return settleFixHold(owners, here, want)
}

// ClearHold removes this machine's hold in one commit, pushes it, and reports whether a hold stood.
// With no hold standing, nothing is written.
// Another machine's hold is never removed.
// The removal is final only when no hold of this machine or of another machine still stands after the push.
// With origin unreachable, the error matches ErrOwnerOriginUnreachable under errors.Is.
func ClearHold(boardDir string, here machinename.Identity) (bool, error) {
	var cleared bool
	var subjects []string
	write := func() ([]string, error) {
		store := NewStore(boardDir)
		if err := store.Load(); err != nil {
			return nil, err
		}
		var err error
		subjects, cleared, err = planClearHold(store, here)
		if err != nil || !cleared {
			return nil, err
		}
		return saveAndRenderOwnerWrite(boardDir, store)
	}
	message := fmt.Sprintf("board: clear hold by %s", here.Name)
	if err := commitBoardWriteAndPush(context.Background(), boardDir, message, write, func() { runHoldSetterHook(boardDir) }); err != nil {
		return false, err
	}
	if !cleared {
		return false, nil
	}
	owners, err := ReadOwners(boardDir)
	if err != nil {
		return false, err
	}
	if err := settleClearHold(owners, here, subjects); err != nil {
		return false, err
	}
	return true, nil
}
