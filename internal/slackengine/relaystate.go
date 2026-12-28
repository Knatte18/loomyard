// relaystate.go holds the relay's state record and the functions that read it and mark the relay stopped.

package slackengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// RelayState is the recorded state of a hub's relay process.
type RelayState struct {
	// PID is the relay's process id.
	PID int `json:"pid"`
	// StartTime is a reading of when the relay's process started, empty when none could be read.
	StartTime string `json:"start_time"`
	// FirstReadAt is when the relay's first read was accepted, zero until then.
	FirstReadAt time.Time `json:"first_read_at"`
	// FirstReadRefusal is the text of the refusal the relay's first read met, empty when it met none.
	FirstReadRefusal string `json:"first_read_refusal"`
	// LastSlackOK is the relay's last-healthy time: the end of its latest outbound read and its latest Socket Mode pong.
	LastSlackOK time.Time `json:"last_slack_ok"`
	// StartFailures counts the starts in a row whose relay did not live long enough to count as healthy.
	StartFailures int `json:"start_failures"`
	// NextStartAt is the earliest time the relay may be started again.
	NextStartAt time.Time `json:"next_start_at"`
	// LastSpawnAt is when the relay was last started.
	LastSpawnAt time.Time `json:"last_spawn_at"`
	// Stopped is set while the operator's stop holds the relay down.
	// A start made while the operator is away then spawns none, and any other start clears it.
	Stopped bool `json:"stopped"`
}

// MarkRelayStopped records that the operator stopped the relay of the hub in geom.
func MarkRelayStopped(geom Geometry) error {
	return updateRelayState(geom, func(relayState *RelayState) { relayState.Stopped = true })
}

// ReadRelayState reads the relay state of the hub in geom, and reports whether a relay has recorded one.
func ReadRelayState(geom Geometry) (RelayState, bool, error) {
	relayState, found, err := state.ReadJSON[RelayState](geom.RelayStatePath, recordLockPath(geom.RelayStatePath))
	if err != nil {
		return RelayState{}, false, fmt.Errorf("slack: read the relay state %s: %w", geom.RelayStatePath, err)
	}
	return relayState, found, nil
}
