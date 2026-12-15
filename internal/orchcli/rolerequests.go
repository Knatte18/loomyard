// rolerequests.go reads which request mails can reach the orch:
// from the orch worktree's config, and from the run settings of each released task the orch's worktree drives.
// The role render reads the answer to point only to the on-demand files of those mails.

package orchcli

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
)

// requestKey is the config key that turns a request mail on: its module and its dotted path in that module.
type requestKey struct {
	module, path string
}

// roleRequestKeys maps each request mail to the key that turns it on.
var roleRequestKeys = map[orchengine.RoleRequest]requestKey{
	orchengine.RequestDiscussionReview: {module: loomengine.MotifModule, path: loomengine.DiscussionReviewAskParentKey},
	orchengine.RequestCodeReview:       {module: loomengine.LoomModule, path: loomengine.CodeReviewAskParentKey},
	orchengine.RequestDriftJudge:       {module: driftengine.ConfigModule, path: driftengine.KeyJudgeAskParent},
	orchengine.RequestRowReached:       {module: loomengine.LoomModule, path: loomengine.NotifyParentOnKey},
}

// runSettings is the settings a task's run lays over its worktree's config.
// Each maps a module name to that module's keys.
// own is the task's own run settings, and profile those of the run profile they are laid over.
// profile is nil when the run takes no profile.
// A key the task's own settings hold wins over the profile's.
type runSettings struct {
	own, profile map[string]any
}

// roleRequests reports, per request mail, whether it can reach the orch of the worktree at location.
// A mail can when its key is on in the worktree's resolved config.
// It can too when the run settings of a released task this worktree's orch drives turn it on.
// A key that does not read counts as on, and so does every key when the board or the run profiles do not read,
// so a failed read never drops a pointer the orch may need.
func roleRequests(location *lymcwd.Location) map[orchengine.RoleRequest]bool {
	dirs := fabricengine.ConfigDirs(location)
	// A task's pair never inherits this worktree's local override layer, so the keys read without it.
	dirs.Local = &configengine.LocalDocuments{}
	lookup := configreg.SettingLookup(dirs)
	released, err := releasedRunSettingsAt(location, lookup)
	if err != nil {
		logger.Debug("orch: the released tasks' run settings did not read; the role points to every request mail's file", "error", err)
	}
	requests := make(map[orchengine.RoleRequest]bool, len(roleRequestKeys))
	for request, key := range roleRequestKeys {
		requests[request] = err != nil || keyOn(lookup, key) || releasedRunTurnsOn(released, key)
	}
	return requests
}

// releasedRunSettingsAt returns the run settings of each released task the orch of the worktree at location drives.
// It reads them from the board and the hub's run profiles.
// A recipe-less task takes the recipe board.default_recipe names, read through lookup.
func releasedRunSettingsAt(location *lymcwd.Location, lookup func(module, key string) (any, error)) ([]runSettings, error) {
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return nil, err
	}
	beam := location.WorktreeName
	if beam == prime.WorktreeName {
		beam = ""
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return nil, err
	}
	profiles, err := runprofile.Load(configengine.Dirs{Board: fabriclayout.BoltDir(location.HubPath)})
	if err != nil {
		return nil, err
	}
	value, err := lookup(boardengine.ConfigSpec().Name, boardengine.DefaultRecipeKey)
	if err != nil {
		return nil, err
	}
	defaultRecipe, _ := value.(string)
	driverOf := func(slug string) (string, error) { return hubgeom.DriverOf(prime, slug) }
	return releasedRunSettings(tasks, beam, defaultRecipe, profiles, driverOf)
}

// releasedRunSettings returns the run settings of each task in tasks that is released and whose orch is beam's.
// A task's orch is that of the beam or prime that drives it, past each root-driven beam above it.
// The empty beam names the prime.
// A released task is one past draft that is neither done nor abandoned, so its run may still send mail.
// Its profile is the one it names.
// Naming none, a discussed task whose recipe holds no Discussion of its own takes light.
// Any other task takes the one profiles name as its recipe's default.
// A recipe-less task runs defaultRecipe.
// The old key names of both settings are moved to their current names.
// A task's driver is driverOf's answer, "" for the prime, for a task with a status, since its run has a pair.
// A task with no status has no pair yet, so the board's project links give its driver.
// A profile that does not resolve, settings whose names do not move,
// or a driver that does not read is an error naming the task.
func releasedRunSettings(tasks []boardengine.Task, beam, defaultRecipe string, profiles runprofile.Profiles, driverOf func(slug string) (string, error)) ([]runSettings, error) {
	var released []runSettings
	for _, task := range tasks {
		if !mayStillSendMail(task) {
			continue
		}
		driver := boardengine.DrivingBeam(tasks, task.Slug)
		if task.Status != nil {
			var err error
			if driver, err = driverOf(task.Slug); err != nil {
				return nil, fmt.Errorf("task %q: %w", task.Slug, err)
			}
		}
		if driver != beam {
			continue
		}
		own, _, err := configreg.MoveRunSettings(task.RunSettings)
		if err != nil {
			return nil, fmt.Errorf("task %q: %w", task.Slug, err)
		}
		profile, err := profileRunSettings(task, defaultRecipe, profiles)
		if err != nil {
			return nil, fmt.Errorf("task %q: %w", task.Slug, err)
		}
		released = append(released, runSettings{own: own, profile: profile})
	}
	return released, nil
}

// mayStillSendMail reports whether task is a released task whose run may still send its parent mail:
// a task past draft that is neither done nor abandoned.
func mayStillSendMail(task boardengine.Task) bool {
	if task.Kind != boardengine.KindTask || boardengine.IsDoneStatus(task.Status) {
		return false
	}
	return task.Status == nil || (*task.Status != boardengine.StatusDraft && *task.Status != boardengine.StatusAbandoned)
}

// profileRunSettings returns the settings of the run profile task's run lays its own settings over, nil for none.
func profileRunSettings(task boardengine.Task, defaultRecipe string, profiles runprofile.Profiles) (map[string]any, error) {
	recipe := task.Recipe
	if recipe == "" {
		recipe = defaultRecipe
	}
	discussed := task.Discussed
	if discussed {
		// A recipe with a Discussion of its own sets the flag mid-run, after the run was seeded with its default.
		_, hasOwnDiscussion, err := loomrecipe.DiscussionApprovalRow(recipe)
		if err != nil {
			return nil, err
		}
		discussed = !hasOwnDiscussion
	}
	name, err := profiles.TaskProfile(task.Profile, recipe, discussed)
	if err != nil || name == "" {
		return nil, err
	}
	settings, err := profiles.Settings(name, recipe)
	if err != nil {
		return nil, err
	}
	moved, _, err := configreg.MoveRunSettings(settings)
	return moved, err
}

// releasedRunTurnsOn reports whether the run settings of any released task turn key on.
func releasedRunTurnsOn(released []runSettings, key requestKey) bool {
	for _, settings := range released {
		value, set := settingAt(settings.own, key)
		if !set {
			value, set = settingAt(settings.profile, key)
		}
		if set && valueOn(value) {
			return true
		}
	}
	return false
}

// settingAt returns the value settings holds at key, and whether it holds one.
// settings maps a module name to that module's keys.
func settingAt(settings map[string]any, key requestKey) (any, bool) {
	var value any = settings[key.module]
	for part := range strings.SplitSeq(key.path, ".") {
		keys, ok := value.(map[string]any)
		if !ok {
			return nil, false
		}
		if value, ok = keys[part]; !ok {
			return nil, false
		}
	}
	return value, true
}

// keyOn reports whether key reads on through lookup.
// A failed read is logged at Debug and reads on.
func keyOn(lookup func(module, key string) (any, error), key requestKey) bool {
	value, err := lookup(key.module, key.path)
	if err != nil {
		logger.Debug("orch: a request mail's key did not read; the role points to its file", "key", configengine.KeyName(key.module, key.path), "error", err)
		return true
	}
	return valueOn(value)
}

// valueOn reports whether a request key's value turns its mail on: a true boolean or a list naming anything.
func valueOn(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case []any:
		return len(v) > 0
	}
	return false
}
