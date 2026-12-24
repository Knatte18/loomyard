// raddlestate.go holds the raddle run's state record and the one-time storing of the cold proposal.

package loomshed

import (
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/state"
)

// RaddleApprovalRecord is the approval of one proposal:
// the hash of the proposal file approved and the Raddle-Write session it was approved in.
// It is the content of the run's approval file and of the approval the state records.
type RaddleApprovalRecord struct {
	Hash    string `json:"hash"`
	Session int    `json:"session"`
}

// RaddleState is the raddle run's state record, `state.json` in the run's raddle directory.
// A key it does not declare is accepted and survives a rewrite.
type RaddleState struct {
	// Mode is empty until the first spawn of a writing session records it.
	Mode       loomengine.RaddleMode `json:"mode"`
	ColdStored bool                  `json:"cold_stored"`
	// Session numbers the current writing session, raised at every call of the row.
	Session int `json:"session"`
	// ProposedSession is the session of the last passing propose.
	ProposedSession int `json:"proposed_session"`
	// NoticeSession is the session whose waiting notice went out.
	NoticeSession int `json:"notice_session"`
	// Approval is nil while no proposal is approved.
	Approval *RaddleApprovalRecord `json:"approval,omitempty"`
	// Returns counts the times the filing sent the proposal back.
	Returns int `json:"returns"`
	// ReturnReason holds the reason of a return no new session has taken up yet.
	ReturnReason string `json:"return_reason,omitempty"`
	// EntryPosition is the history position of the row entry the last fresh-entry reset took up.
	EntryPosition int `json:"entry_position"`
	// NoticeSent marks that the notice of what was filed went out.
	NoticeSent bool `json:"notice_sent"`
	// PartsReleasedHash is the hash of the proposal whose draft-filed tasks have been released.
	PartsReleasedHash string `json:"parts_released_hash,omitempty"`
}

// ReadRaddleState reads the run's state at path under the lock at lockPath.
// An absent file reads as the zero state.
func ReadRaddleState(path, lockPath string) (RaddleState, error) {
	current, _, err := state.ReadJSON[RaddleState](path, lockPath)
	return current, err
}

// UpdateRaddleState applies mutate to the run's state at path under one exclusive lock, writes the result and returns it.
// It starts from the zero state when the file is absent.
func UpdateRaddleState(path, lockPath string, mutate func(*RaddleState)) (RaddleState, error) {
	var updated RaddleState
	err := state.UpdateJSON(path, lockPath, func(current RaddleState, _ bool) (RaddleState, error) {
		mutate(&current)
		updated = current
		return current, nil
	})
	return updated, err
}

// StoreColdProposal copies the proposal at proposalPath to coldPath and sets cold_stored in the state, in one state update.
// It does nothing once cold_stored is set, so the cold proposal is stored once per run and never overwritten.
func StoreColdProposal(proposalPath, coldPath, statePath, lockPath string) error {
	return state.UpdateJSON(statePath, lockPath, func(current RaddleState, _ bool) (RaddleState, error) {
		if current.ColdStored {
			return current, nil
		}
		proposal, err := os.ReadFile(proposalPath)
		if err != nil {
			return current, fmt.Errorf("loomshed: read the proposal to store as the cold proposal: %w", err)
		}
		if err := fsx.AtomicWriteBytes(coldPath, proposal); err != nil {
			return current, fmt.Errorf("loomshed: store the cold proposal: %w", err)
		}
		current.ColdStored = true
		return current, nil
	})
}
