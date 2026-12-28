// farmthrottle.go holds a farm machine's throttle record and its read.

package gateslot

import (
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// FarmThrottle is the machine-wide record of one farm machine's throttle.
type FarmThrottle struct {
	// Until is when the throttle ends; a time not after now is no throttle.
	Until time.Time `json:"until"`
	// PublicKey is the farm machine's public key in the peer record, empty in a record of an earlier build.
	PublicKey string `json:"public_key,omitempty"`
}

// On reports whether the throttle holds at now.
func (t FarmThrottle) On(now time.Time) bool {
	return now.Before(t.Until)
}

// FarmThrottlePath returns the path of the throttle record of the farm machine whose directory is dir.
func FarmThrottlePath(dir string) string {
	return filepath.Join(dir, lymdirs.FarmThrottleRecordName)
}

// ReadFarmThrottle returns the throttle of the farm machine whose directory is dir, the zero FarmThrottle with no record.
func ReadFarmThrottle(dir string) (FarmThrottle, error) {
	path := FarmThrottlePath(dir)
	throttle, _, err := state.ReadJSON[FarmThrottle](path, path+".lock")
	return throttle, err
}
