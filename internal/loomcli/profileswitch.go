// profileswitch.go switches a darn run to another run profile once its writer hands the task back.
// The switch moves the run's record, its task branch, its board entry and its local config.

package loomcli

import (
	"cmp"
	"fmt"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// darnConfigModule is the config module that holds the profile a run switches to.
const darnConfigModule = "darn"

// switchRunProfile returns the seam that switches the run runID at l, of recipe, to the profile to.
// The seam keeps the writer's commits under a tag and puts the task branch back at the run's start commit.
// The run's usage record then names both profiles and the reason, and the board entry names the new profile.
// The local config is written last, so until it is, a further call finishes the switch.
func switchRunProfile(l *lymcwd.Location, runID, recipe, to string) func(reason string) error {
	return func(reason string) error {
		if err := runProfileSwitch(l, runID, recipe, loomshed.ProfileSwitch{To: to, Reason: reason}); err != nil {
			return fmt.Errorf("switch the run to the profile %s: %w; way forward: clear what this names, then run \"lym loom resume\", which finishes the switch", to, err)
		}
		return nil
	}
}

// runProfileSwitch makes the switch change, whose From is read from the run's records.
func runProfileSwitch(l *lymcwd.Location, runID, recipe string, change loomshed.ProfileSwitch) error {
	slug := seedSlug(l.WorktreeName)
	board, err := openHubBoard(l)
	if err != nil {
		return err
	}
	entry, found, err := board.GetTask(slug)
	if err != nil {
		return fmt.Errorf("read the run's board entry: %w", err)
	}
	if !found {
		return fmt.Errorf("the board holds no entry %q, whose settings the run takes", slug)
	}
	change.From, err = recordProfileSwitch(l, recipe, entry.Profile, change)
	if err != nil {
		return err
	}
	if err := returnToRunStart(l, runID, change); err != nil {
		return err
	}
	if entry.Profile != change.To {
		why := fmt.Sprintf("the writer under %s handed the task back: %s", change.From, change.Reason)
		if _, err := board.WithWhy(why).UpsertTask(map[string]any{"slug": slug, "profile": change.To}); err != nil {
			return fmt.Errorf("set the profile of the run's board entry: %w", err)
		}
	}
	return switchLocalConfig(l, recipe, entry, change)
}

// recordProfileSwitch writes change into the run's usage record and returns the profile the run leaves.
// A record that already holds a switch to change.To keeps what it says.
// entryProfile stands in for the profile of a run with no record.
func recordProfileSwitch(l *lymcwd.Location, recipe, entryProfile string, change loomshed.ProfileSwitch) (from string, err error) {
	dir := shedrun.UsageDir(l)
	record, found, err := shedrun.ReadRunUsageRecord(dir)
	if err != nil {
		return "", err
	}
	if record.SwitchedFrom != "" && record.Profile == change.To {
		return record.SwitchedFrom, nil
	}
	if !found {
		record.Recipe = recipe
	}
	record.SwitchedFrom = cmp.Or(record.Profile, entryProfile)
	record.Profile, record.SwitchReason = change.To, change.Reason
	return record.SwitchedFrom, shedrun.WriteRunUsage(dir, record)
}

// returnToRunStart puts the task branch of l back at the run's start commit, on origin too.
// The branch's old tip stays under a tag, and the run's usage record is committed.
func returnToRunStart(l *lymcwd.Location, runID string, change loomshed.ProfileSwitch) error {
	start, err := taskMergeBase(l)()
	if err != nil {
		return fmt.Errorf("read the run's start commit: %w", err)
	}
	origin, found, err := fabricengine.ReadOrigin(l)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("the pair has no fabric origin record, which `lym fabric reconcile` repairs")
	}
	fab, err := fabricengine.Open(l)
	if err != nil {
		return err
	}
	if _, err := fab.ResetPairCode(fabricengine.NewMutations(""), start, origin.ParentBranch, nil, fabricengine.EnvSyncOptions()); err != nil {
		return fmt.Errorf("put the task branch back at the run's start commit: %w", err)
	}
	// A resume waits for the code commit the newest transition names, and the reset took that commit off origin.
	transition := []fabriclayout.Trailer{{Key: fabriclayout.TransitionTrailerKey, Value: shedrun.ResolveRunID(l, runID)}}
	message := fmt.Sprintf("loom: switch %s from profile %s to %s", seedSlug(l.WorktreeName), change.From, change.To)
	_, _, err = fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(""), l, []string{shedrun.UsageDirRel()}, message, transition, fabricengine.EnvSyncOptions())
	return err
}

// switchLocalConfig gives the run at l, whose board entry is entry, the settings of change.To in place of change.From's.
// It refuses a result that would have the run switch its profile once more.
func switchLocalConfig(l *lymcwd.Location, recipe string, entry boardengine.Task, change loomshed.ProfileSwitch) error {
	dirs := fabricengine.ConfigDirs(l)
	run := battenshed.RunSettings{Recipe: recipe, Profile: change.From, Discussed: entry.Discussed, Settings: entry.RunSettings}
	if err := battencli.SwitchRunProfile(dirs, battencli.ProfileSwitch{Anchor: l.AnchorPath(), Run: run, To: change.To, LastModule: darnConfigModule}); err != nil {
		return err
	}
	cfg, err := darnengine.LoadConfig(dirs, darnConfigModule)
	if err != nil {
		return err
	}
	if cfg.SwitchProfileTo != "" {
		return fmt.Errorf("darn.switch_profile_to is still %q under the profile %s: only the profile a run leaves may set it, so clear it there, in the hub's darn.yaml and in the task's run settings", cfg.SwitchProfileTo, change.To)
	}
	return nil
}

// earlierProfileSwitch returns the reader of the profile switch the run at l has made.
func earlierProfileSwitch(l *lymcwd.Location) func() (loomshed.ProfileSwitch, bool, error) {
	return func() (loomshed.ProfileSwitch, bool, error) {
		record, _, err := shedrun.ReadRunUsageRecord(shedrun.UsageDir(l))
		if err != nil || record.SwitchedFrom == "" {
			return loomshed.ProfileSwitch{}, false, err
		}
		return loomshed.ProfileSwitch{From: record.SwitchedFrom, To: record.Profile, Reason: record.SwitchReason}, true, nil
	}
}
