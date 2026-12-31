// farmlines.go renders the lines that say where a tier run waits or runs, and why.

package gatecli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// queueLine renders the line that says a farm-first run waits for the slots of the farm choice names.
// That farm is full or holds new runs back.
// The line names the expected wait there and the expected finish here.
// It names hold, the farm's hold, when it is not empty.
func queueLine(run tierRun, choice gateslot.Choice, hold string) string {
	line := fmt.Sprintf("gate test: %s waits for a slot of the farm %s, expected in %s; it would finish here in %s",
		runLabel(run), choice.FarmHost, choice.FarmWait.Round(time.Second), choice.LocalFinish.Round(time.Second))
	if hold != "" {
		line += "; the farm holds new runs back: " + hold
	}
	return line
}

// moveLine renders the line that says a tier run's wait moves to the machine choice names.
// fromFarm is the farm machine the run leaves, empty when it leaves this machine.
// farmUp false says no farm takes the run any more, so the move weighed no finish;
// the line then names hold when it is set.
// pinned says the call's host is the farm, so a move to the farm weighed no finish either.
// Nor does a move a farm-first run makes to a farm's free slots.
// A move weighed against the wait for a slot names that wait and the finish here.
func moveLine(run tierRun, choice gateslot.Choice, fromFarm string, farmUp, pinned bool, hold farmHold) string {
	if !farmUp {
		why := fmt.Sprintf("the farm %s is no longer up", fromFarm)
		if hold != (farmHold{}) {
			why = hold.String()
		}
		return fmt.Sprintf("gate test: %s moves its wait to this machine, since %s", runLabel(run), why)
	}
	if choice.WaitDecided {
		wait, finish := choice.FarmWait.Round(time.Second), choice.LocalFinish.Round(time.Second)
		if choice.Machine == gateslot.MachineLocal && choice.FarmWait >= gateslot.NoSlotWait {
			return fmt.Sprintf("gate test: %s moves its wait from the farm %s to this machine, where it is expected to finish in %s, since the farm %s has no slot for this hub's peer now",
				runLabel(run), fromFarm, finish, choice.FarmHost)
		}
		if choice.Machine == gateslot.MachineLocal {
			return fmt.Sprintf("gate test: %s moves its wait from the farm %s to this machine, where it is expected to finish in %s, while a slot of the farm %s is expected in %s",
				runLabel(run), fromFarm, finish, choice.FarmHost, wait)
		}
		from := "this machine"
		if fromFarm != "" {
			from = "the farm " + fromFarm
		}
		return fmt.Sprintf("gate test: %s moves its wait from %s to the farm %s, where a slot is expected in %s; it would finish here in %s",
			runLabel(run), from, choice.FarmHost, wait, finish)
	}
	if fromFarm != "" && choice.Machine == gateslot.MachineFarm {
		return fmt.Sprintf("gate test: %s moves its wait from the farm %s to the farm %s, which is expected to finish it in %s",
			runLabel(run), fromFarm, choice.FarmHost, choice.FarmFinish.Round(time.Second))
	}
	if pinned && choice.Machine == gateslot.MachineFarm {
		return fmt.Sprintf("gate test: %s moves its wait from this machine back to the farm %s, which is up again, since the call's host is farm",
			runLabel(run), choice.FarmHost)
	}
	if choice.FarmFirst {
		return fmt.Sprintf("gate test: %s moves its wait from this machine to the farm %s, which has free slots for it, since the call prefers the farm",
			runLabel(run), choice.FarmHost)
	}
	to, from, finish, left := "this machine", "the farm "+fromFarm, choice.LocalFinish, choice.FarmFinish
	if choice.Machine == gateslot.MachineFarm {
		to, from, finish, left = "the farm "+choice.FarmHost, "this machine", choice.FarmFinish, choice.LocalFinish
	}
	return fmt.Sprintf("gate test: %s moves its wait from %s to %s, which is expected to finish it in %s instead of %s",
		runLabel(run), from, to, finish.Round(time.Second), left.Round(time.Second))
}

// stayLine renders the line that says run takes slots on this machine and not the farm, for cause.
func stayLine(run tierRun, cause string) string {
	return fmt.Sprintf("gate test: %s runs on this machine, not the farm: %s", runLabel(run), cause)
}

// localPickLine renders the line that says the machine choice keeps run on this machine, with the figures it compared.
func localPickLine(run tierRun, choice *gateslot.ChoiceRecord) string {
	return stayLine(run, localPickCause(choice))
}

// localPickCause returns why the machine choice keeps a run on this machine, naming the figures it compared.
// A run that already waited here and stayed though the farm's figure was lower says the farm was not a tenth ahead.
func localPickCause(choice *gateslot.ChoiceRecord) string {
	if choice.FarmWaitSec >= gateslot.NoSlotWait.Seconds() {
		cause := fmt.Sprintf("the farm %s has no slot for this hub's peer now", choice.FarmHost)
		if choice.WaitDecided {
			cause += fmt.Sprintf(", and it is expected to finish here in %s", roundedSeconds(choice.LocalFinishSec))
		}
		return cause
	}
	if choice.WaitDecided {
		cause := fmt.Sprintf("the machine choice expects it to finish here in %s, from a run of %s after a wait of %s, and a slot of the farm %s in %s",
			roundedSeconds(choice.LocalFinishSec), roundedSeconds(choice.LocalRunSec), roundedSeconds(choice.LocalWaitSec),
			choice.FarmHost, roundedSeconds(choice.FarmWaitSec))
		if choice.Waiting == gateslot.MachineLocal.String() && choice.FarmWaitSec < choice.LocalFinishSec {
			cause += "; the wait stayed here since the farm's slot was not a tenth ahead"
		}
		return cause
	}
	cause := fmt.Sprintf("the machine choice expects it to finish here in %s and on the farm %s in %s, "+
		"from a run of %s after a wait of %s here and a run of %s after a wait of %s there",
		roundedSeconds(choice.LocalFinishSec), choice.FarmHost, roundedSeconds(choice.FarmFinishSec),
		roundedSeconds(choice.LocalRunSec), roundedSeconds(choice.LocalWaitSec), roundedSeconds(choice.FarmRunSec), roundedSeconds(choice.FarmWaitSec))
	if choice.Waiting == gateslot.MachineLocal.String() && choice.FarmFinishSec < choice.LocalFinishSec {
		cause += "; the wait stayed here since the farm was not a tenth ahead"
	}
	return cause
}

// roundedSeconds returns seconds as a duration rounded to the second.
func roundedSeconds(seconds float64) time.Duration {
	return time.Duration(seconds * float64(time.Second)).Round(time.Second)
}
