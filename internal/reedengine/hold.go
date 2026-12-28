// hold.go implements the reed ops that end a strand's process while keeping its record.
// It also holds the op that relaunches such a strand under the same GUID.
// A held strand is one whose process was ended on purpose.
// Resume and reconcile leave it down until a caller ends the hold.

package reedengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// RelaunchSpec is the launch a held strand comes back up with.
// Its commands and session id replace those on the strand's record.
type RelaunchSpec struct {
	Cmd       string
	ResumeCmd string
	SessionID string
}

// EndStrandProcess marks guid held and ends its pane and its pane's process tree, keeping the record.
// The record keeps its GUID and its commands, and its pane binding is cleared, its identity record's binding too.
// A server that gives no answer in time while the pane is ended leaves the hold and the binding as they were.
// Any other failure after the hold is saved leaves the strand held.
// The caller ends the hold with ReleaseStrandHold or RelaunchStrand.
// It requires a live session, and an unknown guid wraps ErrUnknownStrand.
func (e *Engine) EndStrandProcess(guid string) error {
	return e.withSessionState(func(st *ReedState) error {
		idx := strandIndex(st.Strands, guid)
		if idx == -1 {
			return fmt.Errorf("%w %q", ErrUnknownStrand, guid)
		}

		wasHeld := st.Strands[idx].Held
		st.Strands[idx].Held = true
		if err := SaveState(e.stateDir(), st); err != nil {
			return fmt.Errorf("persist hold: %w", err)
		}

		var paneIDs []string
		if paneID := st.Strands[idx].PaneID; paneID != "" {
			paneIDs = []string{paneID}
		}
		reapTargets, leftWindows, _, err := e.killStrandPanes(st, paneIDs, true)
		if err != nil {
			st.Strands[idx].Held = wasHeld
			if saveErr := SaveState(e.stateDir(), st); saveErr != nil {
				return errors.Join(err, fmt.Errorf("persist the released hold: %w", saveErr))
			}
			return err
		}
		st.Strands[idx].PaneID = ""
		e.clearIdentityBindingsLocked([]string{guid})
		if warning := e.relayoutSharedWindowsLocked(leftWindows); warning != "" {
			logger.Warn("reed: ending a strand's process skipped the shared-window layout",
				"socket", e.Socket(), "session", e.SessionName(), "cause", warning)
		}

		// The reap runs even when the layout repair failed,
		// since the panes are already killed and their subtrees are dying either way.
		_, applyErr := e.reconcileApplyPersistLocked(st)
		reapPaneChildren(reapTargets, e.reapTimeout)
		return applyErr
	})
}

// ReleaseStrandHold clears guid's held mark and saves the state, leaving its pane as it is.
// It touches only the strand table, so it needs no live session.
// An unknown guid wraps ErrUnknownStrand.
func (e *Engine) ReleaseStrandHold(guid string) error {
	return e.withOpLock(func() error {
		st, err := LoadState(e.stateDir())
		if err != nil {
			return err
		}
		if st == nil {
			return fmt.Errorf("%w %q", ErrUnknownStrand, guid)
		}
		idx := strandIndex(st.Strands, guid)
		if idx == -1 {
			return fmt.Errorf("%w %q", ErrUnknownStrand, guid)
		}
		st.Strands[idx].Held = false
		return SaveState(e.stateDir(), st)
	})
}

// RelaunchStrand brings the held strand guid back up under the same GUID, in a pane running spec.Cmd.
// It replaces the strand's stored commands and session id with spec's, clears the held mark and saves.
// A failed launch leaves the strand held with its old commands.
// A strand removed in the meantime stays removed, and an unknown guid wraps ErrUnknownStrand.
// It requires a live session.
func (e *Engine) RelaunchStrand(guid string, spec RelaunchSpec) error {
	return e.withSessionState(func(st *ReedState) error {
		idx := strandIndex(st.Strands, guid)
		if idx == -1 {
			return fmt.Errorf("%w %q", ErrUnknownStrand, guid)
		}
		strand := &st.Strands[idx]
		if !strand.Held {
			return fmt.Errorf("strand %q is not held, so it is not relaunched", guid)
		}

		strand.Cmd = spec.Cmd
		strand.ResumeCmd = spec.ResumeCmd
		strand.SessionID = spec.SessionID
		if err := e.launchStrandLocked(st, strand, spec.Cmd); err != nil {
			return fmt.Errorf("launch strand: %w", err)
		}
		strand.Held = false
		// Persist after the launch and before the layout apply, so the new pane is tracked even if the apply fails.
		if err := SaveState(e.stateDir(), st); err != nil {
			return fmt.Errorf("persist strand: %w", err)
		}
		_, err := e.reconcileApplyPersistLocked(st)
		return err
	})
}
