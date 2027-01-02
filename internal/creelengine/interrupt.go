// interrupt.go implements the interrupt verb and the refusals of an interrupt that sends no key.

package creelengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// Interrupt sends the guarded interrupt to receiver at once, bypassing the queue.
// It reports whether a running turn was stopped.
// A receiver with no running turn gets nothing and false.
// A receiver whose pane shows no turn though its state says one runs gets nothing and ErrTurnNotShown.
// A receiver a pause covers is claimed into that pause and then interrupted,
// so the pause's resume gives it its resume line;
// an unreadable pause record and another sender's hold refuse the interrupt.
func (s *Store) Interrupt(sender Sender, receiver string) (bool, error) {
	if err := s.refuseOtherHub(receiver, "interrupt"); err != nil {
		return false, err
	}
	target, err := s.strandTarget(receiver)
	if err != nil {
		return false, err
	}
	if err := s.checkMayAct(sender, target.Name, "interrupt"); err != nil {
		return false, err
	}
	return s.interruptTarget(sender, target)
}

// interruptTarget sends the guarded interrupt to target and reports whether a running turn was stopped.
// The caller must already have checked that sender may act on target.
// Another sender's hold refuses the interrupt.
// A strand a live pause covers is recorded in that pause before the key,
// so the pause's resume gives it its resume line;
// an unreadable pause record refuses with nothing recorded, and so does a pause lifted before the key.
// No delivery reaches the receiver while the interrupt runs,
// and the receiver's worker is woken once it ends.
// An interrupt whose key was sent and whose clear failed counts as sent.
// A hold, a lifted pause and an unreadable pause record each refuse with an *interruptRefusal of their kind;
// its message names the interrupt.
func (s *Store) interruptTarget(sender Sender, target Strand) (bool, error) {
	var holdErr error
	_ = s.do(func() error {
		if hold := s.liveHoldLocked(target.Name); hold != nil && hold.Owner != sender.Name {
			holdErr = holdRefusal(target.Name, hold)
		}
		return nil
	})
	if holdErr != nil {
		return false, holdErr
	}
	claim, err := s.delivery.ClaimPause(target)
	if err != nil {
		return false, unreadablePauseRefusal(target.Name, err)
	}
	lock := s.paneLock(target.Name)
	lock.Lock()
	if claim.Covered {
		live, liveErr := claim.StillLive()
		if liveErr != nil || !live {
			lock.Unlock()
			if liveErr != nil {
				return false, unreadablePauseRefusal(target.Name, liveErr)
			}
			return false, pauseLiftedRefusal(target.Name)
		}
	}
	err = s.delivery.Interrupt(target)
	lock.Unlock()
	_ = s.do(func() error {
		s.wakeLocked(target.Name)
		return nil
	})
	switch {
	case err == nil, errors.Is(err, ErrClearFailed):
		if err != nil {
			logger.Warn("creel interrupt: the clear after the key failed", "receiver", target.Name, "error", err)
		}
		return true, s.do(func() error {
			return s.writer.append(record{Event: eventInterrupted, By: sender.Name, To: target.Name})
		})
	case errors.Is(err, ErrNoRunningTurn):
		return false, nil
	default:
		return false, err
	}
}

// refusalKind names why an interrupt was refused.
type refusalKind int

const (
	refusalHold refusalKind = iota
	refusalPauseLifted
	refusalPauseUnreadable
)

// interruptRefusal is a refusal of an interrupt that sent no key.
// It carries its kind, so a caller can word the refusal differently, while Error keeps the message.
type interruptRefusal struct {
	kind refusalKind
	err  error
}

// Error implements error.
func (r *interruptRefusal) Error() string { return r.err.Error() }

// Unwrap returns the refusal's underlying error, for `errors.Is` and `errors.As`.
func (r *interruptRefusal) Unwrap() error { return r.err }

// pauseLiftedRefusal returns the refusal of an interrupt of receiver whose covering pause was lifted first.
func pauseLiftedRefusal(receiver string) error {
	return &interruptRefusal{kind: refusalPauseLifted, err: fmt.Errorf("creel: the pause covering %s was lifted before the interrupt, so nothing was interrupted; way forward: run \"lym creel interrupt %s\" again", receiver, receiver)}
}

// unreadablePauseRefusal returns the refusal of an interrupt of receiver whose pause record could not be read.
// It wraps err.
func unreadablePauseRefusal(receiver string, err error) error {
	return &interruptRefusal{kind: refusalPauseUnreadable, err: fmt.Errorf("creel: could not read the pause record for %s, so nothing was interrupted: %w", receiver, err)}
}

// holdRefusal returns the refusal that says who holds receiver and until when.
func holdRefusal(receiver string, hold *holdEntry) error {
	return &interruptRefusal{kind: refusalHold, err: fmt.Errorf("creel: %s is held by %s until %s", receiver, hold.Owner, hold.Expires.UTC().Format(holdTimeLayout))}
}
