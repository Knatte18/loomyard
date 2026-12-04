// record.go owns the supervisor record in the area state directory: its type, its one reader and its one writer.

package areaengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/state"
)

// Names of the supervisor record and the lock beside it, inside the area state directory.
const (
	recordName     = "supervisor.json"
	recordLockName = "supervisor.json.lock"
)

// Record is what a running supervisor says about itself and the processes it answers for.
type Record struct {
	// PID is the supervisor's process id.
	PID int `json:"pid"`
	// Scope is the name of the scope the supervisor runs in.
	Scope string `json:"scope"`
	// Scopes is every scope the supervisor made for its area.
	Scopes []MadeScope `json:"scopes,omitempty"`
	// Attaches is every attach client the supervisor serves.
	Attaches []AttachClient `json:"attaches,omitempty"`
	// RelayPID is the process id of the Slack relay the supervisor runs, 0 when it runs none.
	RelayPID int `json:"relay_pid"`
}

// MadeScope is one scope a supervisor made for its area.
type MadeScope struct {
	// Name is the scope's whole name.
	Name string `json:"name"`
	// Kind is the scope's kind.
	Kind ScopeKind `json:"kind"`
	// PID is the process the scope was made for.
	PID int `json:"pid"`
	// Cgroup is the scope's cgroup path.
	Cgroup string `json:"cgroup"`
}

// AttachClient is one operator's attach client a supervisor serves.
type AttachClient struct {
	// PID is the client's process id.
	PID int `json:"pid"`
	// Scope is the name of the scope the client runs in.
	Scope string `json:"scope"`
}

// ReadRecord reads the supervisor record in the area state directory stateDir, and answers false when there is none.
func ReadRecord(stateDir string) (Record, bool, error) {
	record, found, err := state.ReadJSON[Record](filepath.Join(stateDir, recordName), filepath.Join(stateDir, recordLockName))
	if err != nil {
		return Record{}, false, fmt.Errorf("area: read the supervisor record in %s: %w", stateDir, err)
	}
	return record, found, nil
}

// WriteRecord writes record as the supervisor record in the area state directory stateDir, creating the directory.
// It keeps every key of the record it replaces that Record does not declare.
func WriteRecord(stateDir string, record Record) error {
	if err := state.WriteJSON(filepath.Join(stateDir, recordName), filepath.Join(stateDir, recordLockName), record); err != nil {
		return fmt.Errorf("area: write the supervisor record in %s: %w", stateDir, err)
	}
	return nil
}
