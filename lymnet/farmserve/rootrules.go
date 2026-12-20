// rootrules.go decides over the free space and caches of the RAM root.
// It decides how they weigh on a grant and whether the head of the lease queue is granted, held for a trim or refused.
// It reads nothing itself.

package farmserve

import (
	"fmt"
	"strings"

	"github.com/Knatte18/lymnet/netdirs"
)

// pressureFacts is what was read of the RAM root's free space, size and caches.
type pressureFacts struct {
	freeMB, sizeMB, heldMB, boundMB int64
}

// floorPressure returns how free space under its floor weighs on a grant: it holds the grant and marks a live trim due.
// It reports false for free space at or over the floor, which decides nothing by itself.
func floorPressure(f pressureFacts) (rootPressure, bool) {
	if f.freeMB >= minFreeMB {
		return rootPressure{}, false
	}
	hold := fmt.Sprintf("the RAM root has %d MB free of %d MB, under its floor of %d MB", f.freeMB, f.sizeMB, minFreeMB)
	return rootPressure{hold: hold, pastMark: true}, true
}

// cachePressure returns how the caches weigh on a grant.
// Caches past their low mark mark a live trim due, and caches over their bound hold the grant as well.
func cachePressure(f pressureFacts) rootPressure {
	pressure := rootPressure{pastMark: f.heldMB*100 > f.boundMB*lowMarkPercent}
	if f.heldMB > f.boundMB {
		pressure.hold = fmt.Sprintf("the caches hold %d MB, over their bound of %d MB", f.heldMB, f.boundMB)
	}
	return pressure
}

// weighFacts is what the weighing of the queue's head goes by.
type weighFacts struct {
	draining, trimming bool
	// hold names the trim new grants wait for.
	hold string
	// trimmed says a trim ran since the last weighing.
	trimmed  bool
	measured measurement
	ownUser  bool
}

// weighRoot returns how the head of the queue is answered.
// A drain refuses it, a running trim keeps its hold, and a RAM root that cannot be read refuses it.
// A root under pressure holds it for a trim on a first pass.
// markConsumed says the mark that a trim ran is spent by this weighing.
// checkDue says the pass follows a trim that left the root under pressure:
// the free space is then to be read anew, and the answer is empty until it is.
func weighRoot(f weighFacts) (answer admission, markConsumed, checkDue bool) {
	switch {
	case f.draining:
		return admission{refusal: drainRefusal}, false, false
	case f.trimming:
		return admission{hold: f.hold}, false, false
	case f.measured.err != nil:
		return admission{refusal: noRootRefusal(f.measured.err, f.ownUser)}, true, false
	case f.measured.pressure.hold == "":
		return admission{}, true, false
	case !f.trimmed:
		return admission{hold: "trim: " + f.measured.pressure.hold +
			"; new runs wait for a trim to lift it, a live one beside the runs or a full one once the active runs end"}, true, false
	}
	return admission{}, true, true
}

// busyFacts is what was read of the RAM root right after a trim.
type busyFacts struct {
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
	// An own-user server's RAM root is in its own mount namespace, so its operator reaches nothing there.
	if f.ownUser {
		stuck = "end the farm server on that machine, then run `lym machine start` there, which starts it with an empty RAM root"
	}
	return admission{refusal: fmt.Sprintf("busy: the farm's RAM root has %d MB free of %d MB after a trim, under %d MB; "+
		"way forward: a later run is granted once the farm's other runs free their space; when it stays busy, %s",
		f.freeMB, f.sizeMB, minFreeMB, stuck)}
}
