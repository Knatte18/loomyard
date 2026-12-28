// cancelowed.go judges what a finished cancel that kept its pair still owes.
// A cancel writes its finish before its last steps, so one that stopped in between has some of them left.

package battencli

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// refuseSettledCancel refuses another cancel of slug, whose finished cancel kept the pair, when no step of it is owed.
// Owed are a run-form board status, a live pause of the slug's own, and finish where origin's record lacks it.
// finish is the finish that the local record holds.
// With endOnly set, origin was unreachable, and it refuses whatever is owed:
// a cancel that only ends processes would replace the finish and settle nothing.
// rerun is the quoted command a refusal names as the step to run again.
func refuseSettledCancel(slug, rerun string, endOnly bool, finish shedengine.CancelFinish, deps cancelDeps) error {
	if endOnly {
		return fmt.Errorf("%s is already cancelled, and origin was unreachable, so nothing the cancel may still owe was settled; way forward: run %s once origin answers", slug, rerun)
	}
	boardStatus, _, err := deps.BoardStatus()
	if err != nil {
		return probeRefusal("the board entry", slug, rerun, err)
	}
	if boardengine.IsRunStatus(boardStatus) {
		return nil
	}
	paused, err := deps.SlugPaused()
	if err != nil {
		return probeRefusal("the pause record", slug, rerun, err)
	}
	if paused {
		return nil
	}
	onOrigin, err := deps.FinishOnOrigin(finish)
	if err != nil {
		return probeRefusal("the run's record on origin", slug, rerun, err)
	}
	if !onOrigin {
		return nil
	}
	return fmt.Errorf("%s is already cancelled with its pair kept; way forward: run %q", slug, cancelCommand(slug, true))
}

// cancelFinishOnOrigin reports whether origin's copy of batten's record of slug holds finish.
// With pushes off nothing is owed to origin, so it reports true.
func cancelFinishOnOrigin(location *lymcwd.Location, slug string, finish shedengine.CancelFinish) (bool, error) {
	if options := fabricengine.EnvSyncOptions(); options.SkipGit || options.SkipPush {
		return true, nil
	}
	data, at, found, err := fabricengine.OriginBattenStatus(context.Background(), location, slug)
	if err != nil || !found {
		return false, err
	}
	record, err := shedengine.ParseStatusTolerant(data)
	if err != nil {
		return false, fmt.Errorf("parse %s: %w", at, err)
	}
	return record.Cancel != nil && record.Cancel.Finish != nil && *record.Cancel.Finish == finish, nil
}
