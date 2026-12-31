// forwarding.go holds the hub's forwarding record: whether each orch's slack button is on.

package slackengine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// forwardingRecord is the forwarding file's content, keyed by the orch's creel name.
type forwardingRecord struct {
	Orchs map[string]orchForwarding `json:"orchs"`
}

// orchForwarding is one orch's button state and when it last changed.
type orchForwarding struct {
	On        bool      `json:"on"`
	ChangedAt time.Time `json:"changed_at"`
}

// ReadForwarding returns the creel names of the hub's orchs whose slack button is on, sorted.
// A missing file holds none.
func ReadForwarding(path string) ([]string, error) {
	record, err := readForwardingRecord(path)
	if err != nil {
		return nil, err
	}
	return record.orchsOn(), nil
}

// readForwardingRecord returns the forwarding file's content, empty for a missing file.
func readForwardingRecord(path string) (forwardingRecord, error) {
	record, _, err := state.ReadJSON[forwardingRecord](path, recordLockPath(path))
	if err != nil {
		return forwardingRecord{}, fmt.Errorf("slack: read the forwarding file %s: %w", path, err)
	}
	return record, nil
}

// wroteBeforeButton reports whether a Slack message with timestamp ts is older than the orch's present button state.
func (f orchForwarding) wroteBeforeButton(ts string) bool {
	return !f.ChangedAt.IsZero() && compareTS(ts, slackTimestamp(f.ChangedAt)) < 0
}

// orchsOn returns the creel names of the orchs whose slack button the record holds as on, sorted.
func (r forwardingRecord) orchsOn() []string {
	orchs := make([]string, 0, len(r.Orchs))
	for orch, forwarding := range r.Orchs {
		if forwarding.On {
			orchs = append(orchs, orch)
		}
	}
	sort.Strings(orchs)
	return orchs
}

// readForwardingIn returns the orchs of the hub in geom whose slack button is on, sorted.
// A missing file holds none.
func readForwardingIn(geom Geometry) ([]string, error) {
	return ReadForwarding(geom.ForwardingPath)
}

// forwardingOnIn reports whether the slack button of the orch with creel name orch is on in the hub in geom.
func forwardingOnIn(geom Geometry, orch string) (bool, error) {
	return ForwardingOn(geom.ForwardingPath, orch)
}

// ForwardingOn reports whether the slack button of the orch with creel name orch is on.
func ForwardingOn(path, orch string) (bool, error) {
	orchs, err := ReadForwarding(path)
	if err != nil {
		return false, err
	}
	return sortedContains(orchs, orch), nil
}

// WriteForwarding records whether the slack button of the orch with creel name orch is on, with now as its change time.
// It reports whether the stored state changed.
// A repeat leaves the file unwritten.
func WriteForwarding(path, orch string, on bool, now time.Time) (bool, error) {
	if err := os.MkdirAll(filepath.Dir(path), privateDirMode); err != nil {
		return false, fmt.Errorf("slack: create the directory of the forwarding file %s: %w", path, err)
	}
	changed := false
	err := state.UpdateJSON(path, recordLockPath(path), func(current forwardingRecord, _ bool) (forwardingRecord, error) {
		if current.Orchs[orch].On == on {
			return current, nil
		}
		if current.Orchs == nil {
			current.Orchs = map[string]orchForwarding{}
		}
		current.Orchs[orch] = orchForwarding{On: on, ChangedAt: now}
		changed = true
		return current, nil
	})
	if err != nil {
		return false, fmt.Errorf("slack: write the forwarding file %s: %w", path, err)
	}
	return changed, nil
}

// dropForwarding removes the orch's entry from the forwarding file.
func dropForwarding(path, orch string) error {
	err := state.UpdateJSON(path, recordLockPath(path), func(current forwardingRecord, _ bool) (forwardingRecord, error) {
		delete(current.Orchs, orch)
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("slack: write the forwarding file %s: %w", path, err)
	}
	return nil
}

// sortedContains reports whether the sorted list holds name.
func sortedContains(sorted []string, name string) bool {
	i := sort.SearchStrings(sorted, name)
	return i < len(sorted) && sorted[i] == name
}
