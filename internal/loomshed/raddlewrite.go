// raddlewrite.go implements the Raddle-Write producer, a decorator around the table-driven session producer.
// It records the run's mode, numbers each session, starts a fresh session after a return or a goto,
// and commits the raddle directory once a session is done.

package loomshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// RaddleWriteDeps holds the paths and seams the Raddle-Write producer reads and writes.
type RaddleWriteDeps struct {
	// StatePath and StateLockPath are the run's state record and its lock.
	StatePath     string
	StateLockPath string
	// ProposalPath is the proposal file; ReturnedPath is where a return in auto mode sets it aside.
	ProposalPath string
	ReturnedPath string
	// ColdPath is where the run's first passing proposal is stored once.
	ColdPath string
	// ApprovalPath is the approval record.
	ApprovalPath string
	// Mode reports the mode the run's first call records, auto or parent, as the loom.raddle.auto_approve key decides.
	Mode func() (loomengine.RaddleMode, error)
	// FreshEntry reports whether the row's current attempt began with a Raddle-File return or an operator goto.
	// It also gives that entry's position in the status history, which is zero when fresh is false.
	FreshEntry func() (fresh bool, position int, err error)
	// StoreCold copies the proposal to ColdPath and sets cold_stored unless already stored.
	// It is a no-op in parent mode, where the cold proposal is stored at the propose verb.
	StoreCold func() error
	// Commit commits the raddle directory.
	Commit func() error
}

// raddleWrite is the Raddle-Write producer.
type raddleWrite struct {
	name  string
	inner shedengine.ShedProducer
	deps  RaddleWriteDeps
}

var _ shedengine.ShedProducer = (*raddleWrite)(nil)

// NewRaddleWrite returns the producer of the Raddle-Write row, named name.
// It wraps inner, the table-driven session producer.
func NewRaddleWrite(name string, inner shedengine.ShedProducer, deps RaddleWriteDeps) shedengine.ShedProducer {
	return &raddleWrite{name: name, inner: inner, deps: deps}
}

// Call implements shedengine.ShedProducer and returns the verdict of the wrapped session producer.
// The run's first call records the run's mode in the state, and that mode holds for every later call.
// Every call raises the state's session count.
// A fresh entry not yet taken up at its history position sets the last attempt's output aside,
// so the seat starts a new session:
// auto mode moves the proposal to the returned path,
// and parent mode removes the approval record and clears the state's approval.
// Only on Done does it clear the state's return reason and commit the raddle directory.
func (p *raddleWrite) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	recorded, err := ReadRaddleState(p.deps.StatePath, p.deps.StateLockPath)
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail("read the run's state", err)
	}
	mode := recorded.Mode
	if mode == "" {
		first, err := p.deps.Mode()
		if err != nil {
			return "", shedengine.OutputPointer{}, p.fail("read the run's raddle mode", err)
		}
		mode = first
	}
	current, err := UpdateRaddleState(p.deps.StatePath, p.deps.StateLockPath, func(stored *RaddleState) {
		if stored.Mode == "" {
			stored.Mode = mode
		}
		stored.Session++
	})
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail("record the session", err)
	}

	fresh, position, err := p.deps.FreshEntry()
	if err != nil {
		return "", shedengine.OutputPointer{}, p.fail("read the row's entry from the run's history", err)
	}
	if fresh && position != current.EntryPosition {
		if err := p.clearLastAttempt(current.Mode); err != nil {
			return "", shedengine.OutputPointer{}, p.fail("clear the last attempt's output", err)
		}
		if _, err := UpdateRaddleState(p.deps.StatePath, p.deps.StateLockPath, func(stored *RaddleState) {
			stored.EntryPosition = position
			if current.Mode.AwaitsApproval() {
				stored.Approval = nil
			}
		}); err != nil {
			return "", shedengine.OutputPointer{}, p.fail("record the taken entry", err)
		}
	}

	// In parent mode the seat's output is the approval record, so nothing else makes the proposal's folder.
	if err := os.MkdirAll(filepath.Dir(p.deps.ProposalPath), 0o755); err != nil {
		return "", shedengine.OutputPointer{}, p.fail("make the proposal's folder", err)
	}
	outcome, pointer, err := p.inner.Call(ctx)
	if err != nil || outcome != shedengine.Done {
		return outcome, pointer, err
	}

	if _, err := UpdateRaddleState(p.deps.StatePath, p.deps.StateLockPath, func(stored *RaddleState) { stored.ReturnReason = "" }); err != nil {
		return "", shedengine.OutputPointer{}, p.fail("clear the return reason", err)
	}
	if err := p.deps.Commit(); err != nil {
		return "", shedengine.OutputPointer{}, p.fail("commit the raddle directory", err)
	}
	return outcome, pointer, nil
}

// clearLastAttempt removes the output of the last attempt in mode.
// The seat's output file must not exist when its new session starts.
// A file already gone is no error, since a crash may have cleared it before the state recorded the entry.
func (p *raddleWrite) clearLastAttempt(mode loomengine.RaddleMode) error {
	var err error
	if mode.AwaitsApproval() {
		err = os.Remove(p.deps.ApprovalPath)
	} else {
		err = os.Rename(p.deps.ProposalPath, p.deps.ReturnedPath)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// fail returns the error of a failed step, naming the producer and the re-step that retries it.
func (p *raddleWrite) fail(step string, err error) error {
	return fmt.Errorf("loomshed: %s: %s: %w; way forward: the fault is transient, re-step the %s row", p.name, step, err, p.name)
}
