// turnend.go keeps the time of each orch strand's last turn end, which the turn-end hook reads and writes.
// The hook reads the operator mail delivered since that time as the answer the turn's reply carries.

package slackengine

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// turnEndRecord is the content of one strand's turn-end file.
type turnEndRecord struct {
	At time.Time `json:"at"`
}

// TurnEndPath returns the path of the turn-end file of the orch strand named strand.
// The file lies in a directory beside the forwarding file, in the hub's Slack directory.
// A confined orch session may write that directory.
func TurnEndPath(geom Geometry, strand string) string {
	return filepath.Join(filepath.Dir(geom.ForwardingPath), TurnEndsDirName, strings.ReplaceAll(strand, ":", "_")+".json")
}

// ReadTurnEnd reads the time of the last turn end recorded at path; found is false while none is recorded.
func ReadTurnEnd(path string) (at time.Time, found bool, err error) {
	record, found, err := state.ReadJSON[turnEndRecord](path, recordLockPath(path))
	if err != nil {
		return time.Time{}, false, fmt.Errorf("slack: read the turn-end file %s: %w", path, err)
	}
	return record.At, found && !record.At.IsZero(), nil
}

// WriteTurnEnd records at as the last turn end at path.
func WriteTurnEnd(path string, at time.Time) error {
	if err := state.WriteJSON(path, recordLockPath(path), turnEndRecord{At: at}); err != nil {
		return fmt.Errorf("slack: write the turn-end file %s: %w", path, err)
	}
	return nil
}
