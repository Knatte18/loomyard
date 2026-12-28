// drivehandover.go hands a run over to a fresh shed driver of the newer build on disk.

package sheddriver

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// handedOver reports whether the settle records hold a hand-over for key under the build labelled build.
func handedOver(records []SettleRecord, key StopKey, build string) bool {
	for _, record := range records {
		if record.StopKey == key && record.Action == shedrun.SettleHandOver && record.Build == build {
			return true
		}
	}
	return false
}

// handOver hands the run to a fresh driver of the on-disk build at a binary-eligible stop.
// It holds any pause first; the last step must have run another build.
// It hands over whatever the tree holds, uncommitted output included:
// only the on-disk build can re-step a step of the old build that failed midway.
// An on-disk build that cannot be read hands the run back.
// The hand-over seam must be set.
func (d *goDriver) handOver(ctx context.Context, stop Stop) error {
	if err := d.holdPause(ctx); err != nil {
		return err
	}
	// A stop not handed over loses the hand-over's class and counts as a halt.
	untracked := classOf(stop, driveDecision{}, driveFacts{})
	onDisk, err := d.deps.HandOver.OnDiskBuild()
	if err != nil {
		d.trackStop(stop, untracked)
		return d.handBackAs(stop, driveHandBack{Rules: []string{"reading the on-disk build: " + err.Error()}}, "the on-disk build could not be read")
	}
	return d.handOverTo(stop, onDisk, untracked)
}

// handOverOnNewerBoardCopy hands the run over to a fresh driver of the on-disk build on a newer board copy refusal.
// The refusal is a judgeErr that wraps a stencilstore.NewerBoardCopyError.
// The tackler's or the arbiter's call returned it at stop.
// The running build refuses to render a stencil a newer build wrote, and the on-disk build may render it.
// agent names the agent whose call failed, for the rule the stop report quotes.
// It holds any pause before it reads the on-disk build, so a build deployed during the pause is the one read.
// The stop is classed as stale-build before the hand-over, which therefore counts as no halt.
// settled is false when nothing was handed over, and the run is then still to be handed back.
// That is the case for any other error and for an unwired hand-over seam.
// It is also the case for an on-disk build that cannot be read or is the running build.
// So it is for settle records that cannot be read or already hold a hand-over at the stop's key under that build.
// While settled is true, err is the hold's or the hand-over's own error.
func (d *goDriver) handOverOnNewerBoardCopy(ctx context.Context, stop Stop, agent string, judgeErr error) (settled bool, err error) {
	var newer *stencilstore.NewerBoardCopyError
	seam := d.deps.HandOver
	if !errors.As(judgeErr, &newer) || seam == nil {
		return false, nil
	}
	if err := d.holdPause(ctx); err != nil {
		return true, err
	}
	onDisk, err := seam.OnDiskBuild()
	if err != nil {
		logger.Warn("sheddriver: drive: the on-disk build is unreadable; handing back the newer board copy refusal", "run", d.deps.RunID, "error", err)
		return false, nil
	}
	build := onDisk.Label()
	if build == buildvcs.Running().Label() {
		logger.Warn("sheddriver: drive: the on-disk build is the running build; handing back the newer board copy refusal", "run", d.deps.RunID, "build", build)
		return false, nil
	}
	records, err := ReadSettleRecords(d.deps.SettlePath)
	if err != nil {
		logger.Warn("sheddriver: drive: the settle records are unreadable; handing back the newer board copy refusal", "run", d.deps.RunID, "error", err)
		return false, nil
	}
	if handedOver(records, stop.Key(), build) {
		return false, nil
	}

	d.rules = append(d.rules, fmt.Sprintf("the %s's prompt refused a stencil board copy a newer build wrote: hand over to a fresh driver of the on-disk build", agent))
	d.loadStops()
	untracked := classOf(stop, driveDecision{}, driveFacts{})
	if d.stops.Open && d.stops.Stop.StopKey == stop.Key() {
		untracked = stopclass.Class(d.stops.Stop.Class)
	}
	d.trackStop(stop, stopclass.ClassStaleBuild)
	return true, d.handOverTo(stop, onDisk, untracked)
}

// handOverTo hands the run at stop to a fresh driver of the build onDisk.
// It records the hand-over and leaves the stop report, the park and the unwatched parent's notice.
// It then releases the driver lock and spawns the successor.
// A hand-over that cannot be recorded hands back.
// Before that hand-back it retracks the stop under untracked, the class the stop holds when not handed over.
// A failed spawn leaves the run parked with its report for the parent.
func (d *goDriver) handOverTo(stop Stop, onDisk buildvcs.Identity, untracked stopclass.Class) error {
	seam := d.deps.HandOver
	build := onDisk.Label()
	d.ensureTracked(stop)
	record := SettleRecord{StopKey: stop.Key(), Settler: shedrun.SettlerGoRule, Action: shedrun.SettleHandOver, Outcome: "handed over to a fresh driver", At: d.deps.Now(), Build: build}
	if err := d.recordSettle(record); err != nil {
		d.trackStop(stop, untracked)
		return d.handBackAs(stop, driveHandBack{Rules: []string{"recording the hand-over: " + err.Error()}}, "the hand-over could not be recorded")
	}
	if err := d.handBack(stop, driveHandBack{Rules: []string{"handing the run over to a fresh driver of the on-disk build " + build}}); err != nil {
		return err
	}
	d.exit = ExitHandOver
	if err := seam.ReleaseLock(); err != nil {
		return fmt.Errorf("sheddriver: drive: release the driver lock for the hand-over: %w", err)
	}
	if err := seam.SpawnSuccessor(seam.Executable); err != nil {
		logger.Warn("sheddriver: drive: spawning the successor driver failed; the run stays parked", "run", d.deps.RunID, "build", build, "error", err)
		return nil
	}
	logger.Info("sheddriver: drive: handed the run over to a fresh driver", "run", d.deps.RunID, "build", build)
	return nil
}
