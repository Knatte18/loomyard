// farmfallback.go moves the runs of a finalize call to this machine once its farm is gone:
// the bound on the call's waits for peers, the cause a run names as it stays here, and the rerun of a lost farm run.

package gatecli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/gateslot"
)

// finalizePrefersFarm reports whether the call is a `gateslot.FinalizeGateKey` call that places its runs farm-first:
// one with no --host under a beam.gate_host of auto or farm-first.
// A call that may start no farm listener is none.
func (e *execution) finalizePrefersFarm() bool {
	return e.request.gate == gateslot.FinalizeGateKey && e.request.host == "" &&
		(e.placeOn == beamsetting.GateHostAuto || e.placeOn == beamsetting.GateHostFarmFirst)
}

// peerWait returns the time already waited that counts against the bound of the next run, which adds to it:
// waits for peers, and waits on a farm that held new runs back.
// The runs of a finalize call that prefers the farm share one, and every other run has its own.
func (e *execution) peerWait() *time.Duration {
	if e.finalizePrefersFarm() {
		return &e.waitedForPeers
	}
	return new(time.Duration)
}

// goneCause returns the cause a run names as it stays on this machine because no peer takes it.
// A farm-first run's opens with how long it waited for a peer, and any other run's is cause itself.
func (e *execution) goneCause(cause string, waited time.Duration) string {
	if !e.farmFirst() {
		return cause
	}
	return fmt.Sprintf("the farm is gone or takes no run, after a wait of %s for a peer: %s", waited.Round(time.Second), cause)
}

// rerunHere runs run once more on this machine, as the rerun of a farm attempt that no peer repeats for cause.
// choice is the weighing that sent it here, nil for none.
// It runs in held, or in slots of its own when held is nil.
func (e *execution) rerunHere(run tierRun, wait slotWait, rerun farmRerun, cause string, choice *gateslot.ChoiceRecord, held *heldSlots) runEnd {
	e.notePlacement(run, gateslot.PlacementRecord{Machine: gateslot.MachineLocal.String(), Cause: cause, Choice: choice})
	rerun.line = fmt.Sprintf("gate test: %s is rerun on this machine, not the farm: %s", runLabel(run), cause)
	return e.rerunAfterFarm(run, wait, rerun, held)
}
