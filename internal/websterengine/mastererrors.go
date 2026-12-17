// mastererrors.go holds the errors of a Master run that ended before it reached its outcome file.

package websterengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// masterRerunWayForward is the trailing way-forward clause of the Master-ended-early errors.
const masterRerunWayForward = "; way forward: re-run `lym webster run` (re-step the Weave row); a fresh Master resumes from state.json"

// MasterDiedError marks a Master spawn whose shuttle outcome was OutcomeDied.
// The Master pane died, or never became ready, before it reached its outcome-file final action.
type MasterDiedError struct {
	SessionID string
	RunDir    string
}

func (e *MasterDiedError) Error() string {
	return fmt.Sprintf("webster: master pane died (session %s, kept run dir %s)%s", e.SessionID, e.RunDir, masterRerunWayForward)
}

// Unwrap lets a caller match this error via errors.Is(err, ErrMasterDied).
func (e *MasterDiedError) Unwrap() error { return ErrMasterDied }

// ErrMasterDied reports that a Master pane died before its run finished.
var ErrMasterDied = errors.New("webster: master died")

// MasterTimeoutError marks a Master spawn whose shuttle outcome was OutcomeTimeout.
// The run exceeded its wall-clock timeout, MasterTimeoutMin, before it reached its outcome-file final action.
type MasterTimeoutError struct {
	SessionID string
	RunDir    string
}

func (e *MasterTimeoutError) Error() string {
	return fmt.Sprintf("webster: master run timed out (session %s, kept run dir %s)%s", e.SessionID, e.RunDir, masterRerunWayForward)
}

// Unwrap lets a caller match this error via errors.Is(err, ErrMasterTimeout).
func (e *MasterTimeoutError) Unwrap() error { return ErrMasterTimeout }

// ErrMasterTimeout reports that a Master run exceeded its wall-clock timeout.
var ErrMasterTimeout = errors.New("webster: master timed out")

// masterStalledError is the error of a Master run that ended api-error on a stall its re-send did not clear.
// It wraps shuttleengine.ErrAgentDiedOnAPIError.
func masterStalledError(result shuttleengine.Result) error {
	return fmt.Errorf("webster: master run ended stalled on an API error (session %s, kept run dir %s): %w: %s%s", result.SessionID, result.RunDir, shuttleengine.ErrAgentDiedOnAPIError, result.APIError, masterRerunWayForward)
}
