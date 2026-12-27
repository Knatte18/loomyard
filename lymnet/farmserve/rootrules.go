// rootrules.go decides how the free space and caches of a root weigh on a grant,
// and whether the head of the lease queue is granted, held for a trim or refused.
// It reads nothing itself.

package farmserve

import (
	"fmt"
	"strings"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// minFreeMB is the free space in MB a root must have before a run is granted while no other run holds slots on it.
	minFreeMB = 4096
	// runGrowthMB is the free space in MB kept for each run that holds slots, whose files may still grow.
	runGrowthMB = 1024
	// tempShareMB is the space in MB of the RAM root counted for the temporary files of one run on disk.
	// It is about what a run of a large test suite takes there.
	tempShareMB = 1536
)

// rootName returns what a refusal or hold calls the disk root, or else the RAM root.
func rootName(disk bool) string {
	if disk {
		return "disk root"
	}
	return "RAM root"
}

// floorMB returns the free space in MB that a root of sizeMB must have before a run is granted beside active runs.
// The share kept for those runs never raises it past half the root, so that a small root still takes several runs.
func floorMB(sizeMB int64, active int) int64 {
	return max(minFreeMB, min(minFreeMB+int64(active)*runGrowthMB, sizeMB/2))
}

// tempFacts is what was read of the RAM root before a run on disk gets its temporary files there.
type tempFacts struct {
	freeMB, sizeMB int64
	// promisedMB is what earlier such runs may still write of their shares.
	promisedMB int64
	// active is how many runs hold slots on the RAM root.
	active int
}

// tempFits reports whether the RAM root has room for the temporary files of one more run on disk.
// Its floor stays free beside every share, so such files alone never keep a run off the root.
func tempFits(f tempFacts) bool {
	return f.freeMB-f.promisedMB-tempShareMB >= floorMB(f.sizeMB, f.active)
}

// pressureFacts is what was read of a root's free space, size and caches, and how many runs hold slots on it.
type pressureFacts struct {
	// disk says the root is the disk root, whose heldMB counts the files of its runs beside the caches.
	disk                            bool
	freeMB, sizeMB, heldMB, boundMB int64
	// promisedMB is what runs on disk may still write of their shares of the RAM root, which raises its floor.
	promisedMB int64
	active     int
}

// floorPressure returns how free space under its floor weighs on a grant: it holds the grant and marks a live trim due.
// It reports false for free space at or over the floor, which decides nothing by itself.
func floorPressure(f pressureFacts) (rootPressure, bool) {
	floor := floorMB(f.sizeMB, f.active) + f.promisedMB
	if f.freeMB >= floor {
		return rootPressure{}, false
	}
	hold := fmt.Sprintf("the %s has %d MB free of %d MB, under its floor of %d MB", rootName(f.disk), f.freeMB, f.sizeMB, floor)
	return rootPressure{hold: hold, pastMark: true, shortMB: floor - f.freeMB}, true
}

// cachePressure returns how the caches weigh on a grant.
// Caches past their low mark mark a live trim due, and caches over their bound hold the grant as well.
func cachePressure(f pressureFacts) rootPressure {
	pressure := rootPressure{pastMark: f.heldMB*100 > f.boundMB*lowMarkPercent}
	if f.heldMB > f.boundMB {
		pressure.hold = fmt.Sprintf("the caches hold %d MB, over their bound of %d MB", f.heldMB, f.boundMB)
		if f.disk {
			pressure.hold = fmt.Sprintf("the disk root holds %d MB with the files of its runs, over its bound of %d MB", f.heldMB, f.boundMB)
		}
	}
	return pressure
}

// weighFacts is what the weighing of the queue's head goes by.
type weighFacts struct {
	// disk says the head's run goes to the disk root.
	disk     bool
	trimming bool
	// hold names the trim new grants wait for.
	hold string
	// trimmed says a trim ran since the last weighing.
	trimmed  bool
	measured measurement
	ownUser  bool
}

// weighRoot returns how the head of the queue is answered.
// A running trim keeps its hold, and a root that cannot be read refuses it.
// A root under pressure holds it for a trim on a first pass.
// markConsumed says the mark that a trim ran is spent by this weighing.
// checkDue says the pass follows a trim that left the root under pressure:
// the free space is then to be read anew, and the answer is empty until it is.
func weighRoot(f weighFacts) (answer admission, markConsumed, checkDue bool) {
	switch {
	case f.trimming:
		return admission{hold: f.hold}, false, false
	case f.measured.err != nil:
		return admission{refusal: noRootRefusal(f.measured.err, f.disk, f.ownUser)}, true, false
	case f.measured.pressure.hold == "":
		return admission{}, true, false
	case !f.trimmed:
		return admission{hold: "trim: " + f.measured.pressure.hold +
			"; new runs wait for a trim to lift it, a live one beside the runs or a full one once the active runs end"}, true, false
	}
	return admission{}, true, true
}

// noRootRefusal returns the refusal of a farm whose root cannot be read, err saying why.
// disk says it is the disk root, and ownUser that the farm serves as the operator's own user.
func noRootRefusal(err error, disk, ownUser bool) string {
	forward := "run `lym peer start` in the farm machine's distribution, then run " + netdirs.WindowsSetupScriptName +
		" it prints as administrator, which mounts the RAM root for the farm user, " +
		"then end the farm's server as the farm user there, which that machine's peer service starts again"
	switch {
	case disk:
		forward = "run `lym peer disk-root off` on that machine, which keeps every hub in its RAM"
	case ownUser:
		forward = "end the farm server on that machine, then run `lym machine start` there"
	}
	return fmt.Sprintf("the farm has no usable %s: %v; way forward: %s", rootName(disk), err, forward)
}

// busyFacts is what was read of a root right after a trim.
type busyFacts struct {
	// disk says the root is the disk root.
	disk           bool
	freeMB, sizeMB int64
	ownUser        bool
}

// busyAfterTrim refuses as busy a root whose free space is still under its floor after a trim, and grants otherwise.
func busyAfterTrim(f busyFacts) admission {
	if f.freeMB >= minFreeMB {
		return admission{}
	}
	stuck := fmt.Sprintf("remove the cache directories `%s` of each peer under `%s` in the RAM root",
		strings.Join(languageCacheDirNames(), "`, `"), netdirs.FarmPeersDirName)
	switch {
	case f.disk:
		stuck = "free space on that machine's disk, or run `lym peer disk-root off` there, which keeps every hub in its RAM"
	case f.ownUser:
		// An own-user server's RAM root is in its own mount namespace, so its operator reaches nothing there.
		stuck = "end the farm server on that machine, then run `lym machine start` there, which starts it with an empty RAM root"
	}
	return admission{refusal: fmt.Sprintf("busy: the farm's %s has %d MB free of %d MB after a trim, under %d MB; "+
		"way forward: a later run is granted once the farm's other runs free their space; when it stays busy, %s",
		rootName(f.disk), f.freeMB, f.sizeMB, minFreeMB, stuck)}
}
