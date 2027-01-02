// holdlift.go reads what lifts a hold from the pause verb's flags.
// It also lifts a hold whose board entry has landed.

package tendercli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/tenderengine"
	"github.com/spf13/cobra"
)

// holdLiftFlags are the flags of the pause verb that name what lifts a hold, empty while not given.
type holdLiftFlags struct {
	// landed is a slug or handle of a board entry.
	landed string
	// step is the operator's step in words.
	step string
	// until is an RFC 3339 time, or a duration from now.
	until string
}

// register adds the flags to cmd.
func (f *holdLiftFlags) register(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.landed, "until-landed", "", "with --hold: the board entry, by slug or handle, whose landing lifts the hold")
	cmd.Flags().StringVar(&f.step, "until-step", "", "with --hold: the step of the operator the hold waits for")
	cmd.Flags().StringVar(&f.until, "until", "", "with --hold: the time the hold waits for, an RFC 3339 time or a duration from now such as 90m")
}

// read returns what the flags name as the lift of a hold of slug for the reason hold, at now.
// It reads the board of the hub location belongs to.
func (f *holdLiftFlags) read(location *lymcwd.Location, slug, hold string, now time.Time) (pauserecord.HoldLift, error) {
	given := 0
	for _, value := range []string{f.landed, f.step, f.until} {
		if value != "" {
			given++
		}
	}
	switch {
	case given == 0:
		return pauserecord.HoldLift{}, nil
	case hold == "":
		return pauserecord.HoldLift{}, errors.New("pause: --until-landed, --until-step and --until name what lifts a hold; way forward: add --hold <reason>")
	case given > 1:
		return pauserecord.HoldLift{}, errors.New("pause: a hold names one thing that lifts it; way forward: pass one of --until-landed, --until-step and --until")
	case f.step != "":
		return pauserecord.HoldLift{Step: f.step}, nil
	case f.until != "":
		until, err := clihelp.ParseUntil(f.until, now)
		if err != nil {
			return pauserecord.HoldLift{}, fmt.Errorf("pause: %w", err)
		}
		return pauserecord.HoldLift{At: until.UTC()}, nil
	}
	return landedLift(location, slug, f.landed)
}

// landedLift returns the lift of a hold of slug that waits for the board entry named entry, a slug or a handle.
func landedLift(location *lymcwd.Location, slug, entry string) (pauserecord.HoldLift, error) {
	board, err := boardengine.OpenHub(location.HubPath)
	if err != nil {
		return pauserecord.HoldLift{}, err
	}
	task, found, err := board.GetTask(entry)
	if err != nil {
		return pauserecord.HoldLift{}, err
	}
	ended := found && (boardengine.IsDoneStatus(task.Status) || task.Status != nil && *task.Status == boardengine.StatusAbandoned)
	switch {
	case !found:
		return pauserecord.HoldLift{}, fmt.Errorf("pause: --until-landed names %q, which is no entry of the board; way forward: pass the slug or handle of an open entry", entry)
	case ended:
		return pauserecord.HoldLift{}, fmt.Errorf("pause: --until-landed names %s, which has status %s and lands no more; way forward: pass an open entry, or hold the run with no --until-landed", task.Slug, *task.Status)
	case task.Slug == slug:
		return pauserecord.HoldLift{}, fmt.Errorf("pause: --until-landed names %s, the run to hold, which cannot land while it is held; way forward: pass another entry", slug)
	}
	return pauserecord.HoldLift{Landed: task.Slug}, nil
}

// LiftLandedHold lifts the hold of the run slug in the hub location belongs to, as `lym tender resume <slug>` does.
// It does so only while the hold waits for the board entry landed, and reports whether it lifted one.
// The caller has seen that the entry landed.
func LiftLandedHold(location *lymcwd.Location, slug, landed string) (lifted bool, err error) {
	deps, _, err := HubDeps(location, os.Getenv(agentname.StrandNameEnv))
	if err != nil {
		return false, err
	}
	intents, err := hubRunIntents(location, slug)
	if err != nil {
		return false, err
	}
	report, err := tenderengine.Resume(deps, tenderengine.ResumeRequest{Slug: slug, Landed: landed, Verdict: intents.Verdict, Clear: intents.Clear})
	// A report can name the slug beside an error, and then the record was not written.
	return err == nil && len(report.Resumed) > 0, err
}
