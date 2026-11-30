// battenwatch.go reads the marker a batten leaves while it watches a run.

package loomcli

import (
	"os"

	"github.com/Knatte18/loomyard/internal/shedrun"
)

// driverWatched reports whether a live batten watches the run.
// markerPath names a file whose first line holds a pid in decimal, and isAlive confirms that pid.
// An absent or unreadable marker, one that does not parse as a pid and one whose pid is dead are all unwatched,
// so the marker a batten left behind when it died never silences a fresh driver.
func driverWatched(markerPath string, isAlive func(pid int) bool) bool {
	_, watched := liveBattenPID(markerPath, isAlive)
	return watched
}

// liveBattenPID returns the pid that the marker at markerPath names, and true when isAlive confirms it.
// It returns false when the marker is absent, unreadable, unparseable, or its pid is dead.
func liveBattenPID(markerPath string, isAlive func(pid int) bool) (int, bool) {
	watch, alive := readBattenWatch(markerPath, isAlive)
	if !alive {
		return 0, false
	}
	return watch.PID, true
}

// battenWatch is a batten-watched marker's reading.
// It holds the batten's pid.
// When the batten recorded them, it also holds the prime's batten scratch directory and the Run-Shed row's name.
type battenWatch struct {
	PID        int
	ScratchDir string
	Producer   string
}

// readBattenWatch parses the marker at markerPath and returns what it holds whenever it parses.
// The bool is true only when isAlive confirms the pid.
// An unwatched driver still learns the prime a dead batten named.
// An absent, unreadable or unparseable marker returns the zero battenWatch.
func readBattenWatch(markerPath string, isAlive func(pid int) bool) (battenWatch, bool) {
	data, err := os.ReadFile(markerPath)
	if err != nil {
		return battenWatch{}, false
	}
	pid, scratchDir, producer, err := shedrun.ParseBattenWatched(data)
	if err != nil {
		return battenWatch{}, false
	}
	return battenWatch{PID: pid, ScratchDir: scratchDir, Producer: producer}, isAlive(pid)
}
