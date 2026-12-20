// updaterules.go decides whether the farm takes an update, how it judges a release report and when a keep-off ends.

package farmserve

import (
	"fmt"

	"github.com/Knatte18/lymnet/farmcore"
)

// updateBeginFacts is what has been read about a caller's request to update the farm to a build.
type updateBeginFacts struct {
	draining bool
	// recordRefusal is why the update record refuses the build for good, empty when it does not.
	recordRefusal string
	// pending says another update is being taken; installed, shared and pendingBuild describe it.
	pending      bool
	installed    bool
	shared       bool
	pendingBuild string
}

// updateBeginRefusal returns why the farm takes no update, empty when it may take it.
// blocked says the caller was refused for the pending update, so its connection is closed once that update ends.
func updateBeginRefusal(f updateBeginFacts) (refusal string, blocked bool) {
	switch {
	case f.draining:
		return drainRefusal, false
	case f.recordRefusal != "":
		return f.recordRefusal, false
	case !f.pending:
		return "", false
	case f.installed:
		return fmt.Sprintf("the farm restarts as lym build %s, which its machine installed; "+
			"way forward: this caller asks again at its next connection, once the farm has restarted",
			shortBuild(f.pendingBuild)), true
	case f.shared:
		return fmt.Sprintf("the farm takes lym build %s, which its machine shares; "+
			"way forward: this caller asks again at its next connection, once that update has ended",
			shortBuild(f.pendingBuild)), true
	}
	return takenFromAnother(f.pendingBuild), true
}

// judgeFacts is what a caller's last release report reads as against the farm's pin.
type judgeFacts struct {
	// takeFailed says the caller's release key could not be judged.
	takeFailed bool
	// refusal is why the caller's key is refused, empty when it matches the pin.
	refusal string
	// keyRefused says the caller was refused runs for its key before.
	keyRefused bool
	// mismatch is why the caller is granted no run so far, empty while it may be.
	mismatch string
}

// judgeAction is what the farm does about a release report it judges anew.
type judgeAction int

const (
	// judgeWarn logs that the key was not judged.
	judgeWarn judgeAction = iota
	// judgeClose closes the connection, so a caller whose key now matches connects again.
	judgeClose
	// judgeRefuseKey refuses the caller runs for its key.
	judgeRefuseKey
	// judgeOffer offers the caller the farm's release.
	judgeOffer
)

// judgeReport returns what the farm does about a release report.
func judgeReport(f judgeFacts) judgeAction {
	switch {
	case f.takeFailed:
		return judgeWarn
	case f.refusal == "" && f.keyRefused:
		return judgeClose
	case f.refusal != "" && f.refusal != f.mismatch:
		return judgeRefuseKey
	}
	return judgeOffer
}

// keptOffFacts is what decides whether a kept-off refusal of a connection still stands.
type keptOffFacts struct {
	// refused says the caller's Provision was refused for a kept-off row.
	refused bool
	// admission is the policy's verdict as just read.
	admission farmcore.Admission
}

// keptOffEnded reports whether a Provision was refused for a kept-off row and the policy no longer says so.
func keptOffEnded(f keptOffFacts) bool {
	return f.refused && f.admission != farmcore.AdmitRowKeptOff && f.admission != farmcore.AdmitRowUnnamed
}
