// watchdog.go holds the watchdog's pure helpers.
// They cover the config validator, the discover signal file's name, and the daemons' wake cadence.
// They also cover the window-resized hook's name.

package reedengine

import (
	"fmt"
	"strings"
	"time"
)

// watchdogOption reports whether the reed.watchdog config value raw enables the watchdog.
// "on" yields true and "off" yields false, ignoring case and surrounding space.
func watchdogOption(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "on":
		return true, nil
	case "off":
		return false, nil
	default:
		return false, fmt.Errorf("invalid watchdog value %q: want \"on\" or \"off\"", raw)
	}
}

// DiscoverSignalFileName is the name of the discover signal file inside the hub scratch directory.
// The file wakes the watchdog daemon: it is touched on a cold session boot,
// and DiscoverStopMarker is written into it when the server is shut down.
const DiscoverSignalFileName = "reed-discover.signal"

// DiscoverStopMarker is the fixed content of the discover signal file that asks the watchdog daemon to stop.
const DiscoverStopMarker = "stop"

// NextWakeCadence returns the backoff wait after a cycle.
// It returns base when the cycle changed something; otherwise it returns twice current, capped at ceiling.
func NextWakeCadence(current, base, ceiling time.Duration, changed bool) time.Duration {
	if changed {
		return base
	}
	return min(2*current, ceiling)
}

// windowResizedHookName is the name of the tmux window-resized hook option.
const windowResizedHookName = "window-resized"
