// tasksetting.go alone reads the per-task beam settings, the keys TaskSettingKeys returns.
// A task's value is the one its own worktree's files set, but for beam.account, which they never set.
// Failing that, it is the value of the nearest worktree above it that sets one, up to the prime.
// Failing all of those, it is the template's: the prime's value is the hub's, and the hub's default layer takes no part.

package dobbyengine

import (
	"fmt"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/envsource"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TaskSettingChain is the geometry a per-task beam setting is looked up through, told by the caller.
type TaskSettingChain struct {
	// Anchors are the anchor directories of the task's worktree and of each worktree above it, nearest first.
	// The last is the prime's.
	// A worktree absent on this machine is left out, so its parent's value applies.
	Anchors []string
	// Names are the worktree names of Anchors in the same order, "" for the prime's.
	// Only a caller that reads where a value was set needs them.
	Names []string
}

// TaskSettingKeys returns the keys of beam.yaml's per-task settings, which only the per-task lookup reads.
func TaskSettingKeys() []string {
	return beamsetting.TaskKeys()
}

// LookupPullRequest returns the beam.pull_request the task at the chain's head lands by:
// on, off, merge or merge-in.
// A value the key does not take is refused, naming the file that set it.
func LookupPullRequest(chain TaskSettingChain) (string, error) {
	return lookupTaskSetting(chain, PullRequestKey)
}

// LookupLandNotice reports whether beam.land_notice is on for the task at the chain's head.
// A task with it on asks dobby for a line to the orch once its run lands or ends without landing.
// A value the key does not take is refused, naming the file that set it.
func LookupLandNotice(chain TaskSettingChain) (bool, error) {
	value, err := lookupTaskSetting(chain, LandNoticeKey)
	return value == LandNoticeOn, err
}

// LookupAutonomy returns the beam.autonomy level of the task at the chain's head: false, true or full.
// It decides how far the orch settles the halts of the task's runs without the operator.
// A value the key does not take is refused, naming the file that set it.
// A refused value reads as AutonomyOff, the level at which the orch asks the operator.
func LookupAutonomy(chain TaskSettingChain) (AutonomyLevel, error) {
	value, err := lookupTaskSetting(chain, AutonomyKey)
	if err != nil {
		return AutonomyOff, err
	}
	return AutonomyLevel(value), nil
}

// LookupRunWatch returns the beam.run_watch of the task at the chain's head: stops, rows or off.
// It is the only reader of the key.
// A value the key does not take is refused, naming the file that set it.
func LookupRunWatch(chain TaskSettingChain) (string, error) {
	return lookupTaskSetting(chain, RunWatchKey)
}

// LookupWindowPlacement returns the beam.window_placement of the task at the chain's head: "", off, same or next.
// It is the only reader of the key, and "" hands the decision over to the machine's desktop.window_placement.
// A value the key does not take is refused, naming the file that set it.
func LookupWindowPlacement(chain TaskSettingChain) (string, error) {
	return lookupTaskSetting(chain, WindowPlacementKey)
}

// LookupPlanAhead reports whether beam.plan_ahead is on for the task at the chain's head.
// A task with it on may start ahead of unlanded dependencies whose plans are approved.
// runSettings is the task's board entry's run_settings.
// A beam.plan_ahead set there decides ahead of the chain, since the setting is read before the task has a worktree.
// A value the key does not take is refused, naming where it was set.
func LookupPlanAhead(chain TaskSettingChain, runSettings map[string]any) (bool, error) {
	if beam, isMap := runSettings[beamsetting.Module].(map[string]any); isMap {
		if raw, set := beam[PlanAheadKey]; set {
			value, err := checkTaskSetting(PlanAheadKey, raw, "the task's run_settings", false)
			return value == strconv.FormatBool(true), err
		}
	}
	value, err := lookupTaskSetting(chain, PlanAheadKey)
	return value == strconv.FormatBool(true), err
}

// ownTaskSetting returns the value the files of the one place dirs names set for the per-task key.
// It returns the setting file's path with it.
// It never checks the value, and set is false when none of that place's own files sets the key.
// A merged value from a place below never counts as this place's own.
func ownTaskSetting(dirs configengine.Dirs, key string) (value any, path string, set bool, err error) {
	return configengine.TopLevelValue(dirs, ConfigSpec(), key)
}

// lookupTaskSetting returns the value of the per-task key for the task at the chain's head.
func lookupTaskSetting(chain TaskSettingChain, key string) (string, error) {
	value, _, err := LookupWithSource(chain, key)
	return value, err
}

// TemplateSource is the anchor index LookupWithSource answers when no worktree of the chain sets the key,
// so the template decides.
const TemplateSource = -1

// templatePlace names beam.yaml's template as the place a value was read from.
const templatePlace = "beam.yaml's template"

// LookupWithSource returns the value of the per-task key for the task at the chain's head, as its run reads it.
// It also returns the index into the chain's Anchors of the worktree whose own files set the value, or TemplateSource.
// Each anchor's own files, its worktree file and its local file, are read in chain order,
// and the first that sets the key decides.
// With none set, the template decides.
// An envsource marker in the winning value is expanded the way a load of beam.yaml expands it.
// beam.autonomy answers "false", "true" or "full".
// A value the key does not take is refused, naming the file that set it.
func LookupWithSource(chain TaskSettingChain, key string) (value string, anchor int, err error) {
	value, anchor, _, err = lookupWithPlace(chain, key)
	return value, anchor, err
}

// LookupAccount returns the beam.account a Claude session in the worktree at the chain's head runs under:
// default, auto or an account number in decimal.
// It also returns the place that set the value: the path of the setting file, or beam.yaml's template.
// task names the task worktree at the chain's head, "" for the prime or a beam.
// A task's own worktree files never set the value.
// Its anchors are skipped, and the beams above it and the prime decide.
// A value the key does not take is refused, naming the file that set it.
func LookupAccount(chain TaskSettingChain, task string) (value, place string, err error) {
	if task != "" {
		var above TaskSettingChain
		for index, name := range chain.Names {
			if name != task {
				above.Anchors = append(above.Anchors, chain.Anchors[index])
				above.Names = append(above.Names, name)
			}
		}
		chain = above
	}
	value, _, place, err = lookupWithPlace(chain, AccountKey)
	return value, place, err
}

// lookupWithPlace returns what LookupWithSource returns, and the place that set the value.
// The place is the path of the setting file, or templatePlace when the template decides.
func lookupWithPlace(chain TaskSettingChain, key string) (value string, anchor int, place string, err error) {
	for index, dir := range chain.Anchors {
		dirs := configengine.Dirs{Anchor: dir}
		raw, path, set, err := ownTaskSetting(dirs, key)
		if err != nil {
			return "", 0, "", fmt.Errorf("look up %s: %w", keyName(key), err)
		}
		if !set {
			continue
		}
		expanded, err := expandEnvMarkers(dir, key, raw)
		if err != nil {
			return "", 0, "", fmt.Errorf("expand %s in %s: %w", keyName(key), path, err)
		}
		value, err = checkTaskSetting(key, expanded, path, path == configengine.LocalFile(dir, beamsetting.Module))
		return value, index, path, err
	}
	var template map[string]any
	if err := yaml.Unmarshal([]byte(ConfigTemplate()), &template); err != nil {
		return "", 0, "", fmt.Errorf("decode beam.yaml's template: %w", err)
	}
	value, err = checkTaskSetting(key, template[key], templatePlace, false)
	return value, TemplateSource, templatePlace, err
}

// expandEnvMarkers expands the envsource markers of a text value, with the environment of the worktree at anchor.
// A value that is no text, or holds no marker, comes back as it is.
func expandEnvMarkers(anchor, key string, value any) (any, error) {
	text, isText := value.(string)
	if !isText || !strings.Contains(text, "${") {
		return value, nil
	}
	env, err := envsource.Build(anchor)
	if err != nil {
		return nil, fmt.Errorf("build environment: %w", err)
	}
	document, err := yaml.Marshal(map[string]any{key: text})
	if err != nil {
		return nil, fmt.Errorf("encode value: %w", err)
	}
	resolved, err := yamlengine.Resolve(document, env)
	if err != nil {
		return nil, err
	}
	var expanded map[string]any
	if err := yaml.Unmarshal(resolved, &expanded); err != nil {
		return nil, fmt.Errorf("decode expanded value: %w", err)
	}
	return expanded[key], nil
}
