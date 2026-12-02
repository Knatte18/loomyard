// riskbudget.go lays a risk level's Code-Review settings, its budget among them, over the run's loom config.
// The settings are the loom.code keys of the run profile gate.risk names for the level of the task's change.

package loomcli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"github.com/Knatte18/loomyard/internal/runprofile"
)

// withHubRiskBudget returns cfg with the Code-Review settings of the task's risk level.
// The level is ranked under the gate config the hub holds at the time of the call.
// hardCapRaise is the way forward that raises a hard cap the level's run profile sets, and empty otherwise.
// A hub with no gate.yaml names no risk profile, and any other load error is returned as is.
func withHubRiskBudget(location *lymcwd.Location, recipe string, cfg loomengine.Config) (loomengine.Config, string, error) {
	gate, err := gateslot.LoadConfig(fabricengine.ConfigDirs(location))
	if err != nil && !errors.Is(err, gateslot.ErrConfigAbsent) {
		return cfg, "", err
	}
	return withRiskBudget(location, recipe, gate, cfg)
}

// withRiskBudget returns cfg with the Code-Review settings of the run profile gate names for the task's risk level.
// The level ranks the task's committed change, its diff from the task's merge base to HEAD,
// so a call made after a commit ranks that commit too.
// The settings are every loom.code key of the profile's block for recipe, the bounce budget among them.
// When that block sets the hard cap, hardCapRaise is the way forward that raises it, and it is empty otherwise.
// cfg comes back unchanged in each of these cases:
// a hub naming no risk profile;
// a standalone run;
// a change that cannot be read, which is logged at Warn;
// an unranked change;
// a level naming no profile;
// a profile holding no block for recipe.
// Each of these is an error naming the way forward:
// an unknown profile;
// a block under recipe's former name;
// a loom.code value the loom config load would refuse;
// a block that leaves the hard cap below the soft one.
func withRiskBudget(location *lymcwd.Location, recipe string, gate gateslot.Config, cfg loomengine.Config) (layered loomengine.Config, hardCapRaise string, err error) {
	if gate.Risk.HighProfile == "" && gate.Risk.LowProfile == "" {
		return cfg, "", nil
	}
	paths, err := committedTaskPaths(location)
	if err != nil {
		// The budget guards no correctness, so a failed read keeps the run's own one and halts no verb.
		logger.Warn("loom: could not read the task's change to rank it under "+gateslot.RiskKeyName()+"; the run keeps its own Code-Review settings", "cause", err)
		return cfg, "", nil
	}
	level := gate.RiskOf(paths)
	name := gate.RiskProfile(level)
	if name == "" {
		return cfg, "", nil
	}
	dirs := fabricengine.ConfigDirs(location)
	profiles, err := runprofile.Load(dirs)
	if err != nil {
		return cfg, "", err
	}
	key := gateslot.RiskProfileKeyName(level)
	if _, known := profiles.ByName[name]; !known {
		return cfg, "", fmt.Errorf("config key %q names unknown run profile %q (known: %s); way forward: name a known profile in it, or set it to \"\", with \"lym config gate\" from the hub's prime worktree", key, name, strings.Join(profiles.Names(), ", "))
	}
	settings, held, err := profiles.Block(name, recipe)
	if err != nil {
		return cfg, "", fmt.Errorf("config key %q: %w", key, err)
	}
	if !held {
		logger.Info("loom: the risk level's run profile holds no block for the run's recipe, so the run keeps its own Code-Review settings", "risk", level, "profile", name, "recipe", recipe)
		return cfg, "", nil
	}
	block := configengine.KeyName(runprofile.ModuleName, name+"."+recipe)
	invalid := func(err error) error {
		return fmt.Errorf("config key %s.%w; way forward: fix it with \"lym config profiles\" from the hub's prime worktree, then re-run the verb", block, err)
	}
	layered, err = loomengine.ApplyCodeProfile(dirs, cfg, settings)
	if err != nil {
		return cfg, "", invalid(err)
	}
	if caps := layered.Caps(loomengine.PerchCode); caps.Hard < caps.Soft {
		return cfg, "", fmt.Errorf("config key %s: leaves the Code-Review hard cap %d below its budget %d; way forward: set both caps in that block with \"lym config profiles\" from the hub's prime worktree, then re-run the verb", block, caps.Hard, caps.Soft)
	}
	// Laid over an empty config, the block shows the hard cap it sets itself.
	own, err := loomengine.ApplyCodeProfile(dirs, loomengine.Config{}, settings)
	if err != nil {
		return cfg, "", invalid(err)
	}
	if own.Code.HardMaxBounces > 0 {
		hardKey := loomengine.FullKeyName(reviewbudget.HardKey(string(loomengine.PerchCode)))
		hardCapRaise = fmt.Sprintf(`run "lym config profiles --set %s.%s.%s=<n>" from the hub's prime worktree, since the run profile %s names sets the cap`, name, recipe, hardKey, key)
	}
	logger.Info("loom: the run takes the Code-Review settings of its risk level's run profile", "risk", level, "profile", name, "recipe", recipe)
	return layered, hardCapRaise, nil
}

// committedTaskPaths returns the paths of the task's committed change, from its merge base to HEAD.
// A moved file is listed under both its old and its new path.
// A standalone run, which records no parent branch, has none.
func committedTaskPaths(location *lymcwd.Location) ([]string, error) {
	base, found, err := recordedTaskBase(location)
	if err != nil || !found {
		return nil, err
	}
	handle, err := fabricengine.Open(location)
	if err != nil {
		return nil, err
	}
	return handle.ChangedPathsBothSides(base, "HEAD")
}
