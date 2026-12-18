// tasksetting.go alone reads the per-task beam settings, the keys TaskSettingKeys returns.
// The value is read place by place up the chain the caller tells, nearest first.
// The first place that sets it decides.
// A board entry's place reads its worktree's own files, then the entry's own values.
// Its worktree's own files never decide the account keys or beam.window_placement.
// A beam's place reads only its worktree's own files.
// The prime's place reads the board dir's file, which is the prime's tracked config, and the prime's local file.
// Failing all of those, it is the template's.
// A task's account and an orch's account each have their own walk over the same chain.

package dobbyengine

import (
	"errors"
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
	// Places are the places the setting is read from, nearest first.
	// The last is the prime's.
	Places []TaskSettingPlace
	// Pin is the account the head task's worktree is pinned to on this machine, "" when it is not pinned.
	// A pin wins over every place of the chain for the task's account, and is no setting of the orch's.
	Pin string
	// AbsentParents are the slugs of the parents a ParentOf walk left out because their worktrees are not on this machine.
	// Only LookupAutonomyCells reads them, as unread places.
	AbsentParents []string
}

// TaskSettingPlace is one place of a TaskSettingChain: a board entry, a beam or the prime.
type TaskSettingPlace struct {
	// Name is the place's slug, "" for the prime.
	Name string
	// Anchor is the anchor directory of the place's worktree on this machine, "" when it has none here.
	Anchor string
	// Board is the hub's board dir on the prime's place, whose tracked file is the board dir's, "" on every other place.
	// A place with a Board reads that file in place of a worktree file.
	Board string
	// Entry marks the place of a task, note or plain project.
	// Its worktree's own files never set the account keys or beam.window_placement.
	// RunSettings and Account are its board entry's values.
	Entry bool
	// RunSettings is the entry's run_settings, module name to keys.
	RunSettings map[string]any
	// Account is the entry's account field, "" when unset.
	Account string
	// Absent marks a beam whose worktree is not on this machine.
	// The lookup passes it over for every key but the two account keys, which it refuses with an *AccountBeamAbsentError.
	Absent bool
	// MergeTask marks an entry whose slug names a merge task, the task that merges a beam's parent branch into the beam.
	// The caller judges the slug, since the merge task's naming belongs to the darn recipe.
	MergeTask bool
}

// AccountBeamAbsentError is the refusal of a beam.account or beam.task_account lookup that reaches an absent beam.
// An absent beam is one whose worktree is not on this machine.
// The value the beam's own files would give is not here to read.
type AccountBeamAbsentError struct {
	// Task is the slug of the chain's head.
	Task string
	// TaskIsBeam marks a head that is a beam, whose account only its own worktree's files set.
	TaskIsBeam bool
	// Beam is the slug of the absent beam.
	Beam string
}

// Error names the beam and the ways forward.
func (e *AccountBeamAbsentError) Error() string {
	setOnHead := fmt.Sprintf("set account on the board entry of %q with `lym board upsert`", e.Task)
	if e.TaskIsBeam {
		setOnHead = fmt.Sprintf("set it in the beam.yaml of %q with `lym config beam --set account=<value>` in that worktree", e.Task)
	}
	return fmt.Sprintf("%s of %q does not resolve: it reaches the beam %q, whose worktree is not on this machine; "+
		"way forward: %s, or make the worktree of %q on this machine",
		keyName(AccountKey), e.Task, e.Beam, setOnHead, e.Beam)
}

// TaskSettingKeys returns the keys of beam.yaml's per-task settings, which only the per-task lookup reads.
func TaskSettingKeys() []string {
	return beamsetting.TaskKeys()
}

// LookupPullRequest returns the beam.pull_request the task at the chain's head lands by: review, off or trail.
// A beam's merge task lands by merge-in, a true merge with no pull request, whatever any place sets.
// No place may set merge-in itself.
// A value the key does not take is refused, naming the place that set it.
func LookupPullRequest(chain TaskSettingChain) (string, error) {
	if isBeamMergeTask(chain) {
		return PullRequestMergeIn, nil
	}
	return lookupTaskSetting(chain, PullRequestKey)
}

// isBeamMergeTask reports whether the chain's head is a beam's merge task:
// an entry marked MergeTask, in a beam's project.
// A beam's place is the one place in a chain that is neither a board entry's nor the prime's.
func isBeamMergeTask(chain TaskSettingChain) bool {
	if len(chain.Places) < 2 {
		return false
	}
	head, project := chain.Places[0], chain.Places[1]
	return head.Entry && head.MergeTask && !project.Entry && project.Name != ""
}

// LookupLandNotice reports whether beam.land_notice is on for the task at the chain's head.
// A task with it on asks dobby for a line to the orch once its run lands or ends without landing.
// A value the key does not take is refused, naming the place that set it.
func LookupLandNotice(chain TaskSettingChain) (bool, error) {
	value, err := lookupTaskSetting(chain, LandNoticeKey)
	return value == LandNoticeOn, err
}

// LookupAutonomy returns the beam.autonomy level of the task at the chain's head: halts or full.
// It decides which steps about the task's work lym and the orch take without the operator.
// A value the key does not take is refused, naming the place that set it.
// A refused value reads as AutonomyHalts, whose cells a level that does not read answers.
func LookupAutonomy(chain TaskSettingChain) (AutonomyLevel, error) {
	value, err := lookupTaskSetting(chain, AutonomyKey)
	if err != nil {
		return AutonomyHalts, err
	}
	return AutonomyLevel(value), nil
}

// LookupRunWatch returns the beam.run_watch of the task at the chain's head: stops, rows or off.
// It is the only reader of the key.
// A value the key does not take is refused, naming the place that set it.
func LookupRunWatch(chain TaskSettingChain) (string, error) {
	return lookupTaskSetting(chain, RunWatchKey)
}

// LookupPlanAhead reports whether beam.plan_ahead is on for the task at the chain's head.
// A task with it on may start ahead of unlanded dependencies whose plans are approved.
// The setting is read before the task has a worktree, so its own board entry is the first place that can set it.
// A value the key does not take is refused, naming the place that set it.
func LookupPlanAhead(chain TaskSettingChain) (bool, error) {
	value, err := lookupTaskSetting(chain, PlanAheadKey)
	return value == strconv.FormatBool(true), err
}

// LookupGateHost returns the beam.gate_host of the task at the chain's head: auto, local, farm or farm-first.
// It decides where the gate's tier runs of the task's worktree go.
// A value the key does not take is refused, naming the place that set it.
func LookupGateHost(chain TaskSettingChain) (string, error) {
	return lookupTaskSetting(chain, GateHostKey)
}

// GateHostOverride is a beam or task whose own beam.gate_host overrides the prime's.
type GateHostOverride struct {
	// Name is the place's slug.
	Name string
	// Value is the beam.gate_host the place sets.
	Value string
}

// GateHostOverrides returns, in the order given, each of places whose own layer sets beam.gate_host.
// A board entry's own layer is its worktree's files and then its run_settings, and a beam's is its worktree's files.
// Each place is read alone, so a value set above it never counts.
// A value the key does not take is refused, naming the place that set it.
func GateHostOverrides(places []TaskSettingPlace) ([]GateHostOverride, error) {
	var overrides []GateHostOverride
	for _, at := range places {
		value, source, err := LookupWithSource(TaskSettingChain{Places: []TaskSettingPlace{at}}, GateHostKey)
		if err != nil {
			return nil, err
		}
		if source != TemplateSource {
			overrides = append(overrides, GateHostOverride{Name: at.Name, Value: value})
		}
	}
	return overrides, nil
}

// LookupAccount returns the account a Claude session in the worktree at the chain's head runs under.
// A head that is a board entry is a task, whose account LookupTaskAccount gives;
// the prime's or a beam's head is an orch, whose account LookupOrchAccount gives.
func LookupAccount(chain TaskSettingChain) (value, place string, err error) {
	if chain.Places[0].Entry {
		return LookupTaskAccount(chain)
	}
	return LookupOrchAccount(chain)
}

// LookupTaskAccount returns the account the tasks at the chain's head run under:
// auto, a letter, or an older build's account number from 1 to 26 in plain decimal, which reads as its letter.
// An older build's default is answered as auto.
// The chain's pin decides first.
// Then it reads each place, nearest first.
// A place gives a board entry's account field, or the prime's or a beam's beam.task_account.
// Absent that, a place gives its beam.account.
// Failing all of those, the template's beam.account decides.
// A head that is the prime or a beam answers the account of the tasks directly below it.
// It also returns the place that set the value: the pin, the path of a setting file, the board entry, or the template.
// A board entry's worktree files never set the value.
// A beam whose worktree is not on this machine stops the lookup with an *AccountBeamAbsentError.
// A value the key does not take is refused, naming the place that set it.
func LookupTaskAccount(chain TaskSettingChain) (value, place string, err error) {
	value, _, place, err = lookupAccountWithPlace(chain, true)
	return value, place, err
}

// LookupOrchAccount returns the account the orch of the prime or beam at the chain's head runs under:
// its own beam.account, else the nearest place above's beam.account, else the template's.
// beam.task_account and board entries' account fields never decide it.
// The forms, the place returned and the refusals are those of LookupTaskAccount.
func LookupOrchAccount(chain TaskSettingChain) (value, place string, err error) {
	value, _, place, err = lookupAccountWithPlace(chain, false)
	return value, place, err
}

// OwnTaskAccount returns the beam.task_account the own files of the prime or a beam set, checked.
// dirs names those files: a beam's tells its anchor alone,
// and the prime's tells its anchor, the board dir and Prime, since the board dir's file is the prime's tracked config.
// set is false when neither its tracked file nor its local file sets a non-empty value.
// The lookup reads an empty value as unset.
// A value the key does not take is refused, naming the file that set it.
func OwnTaskAccount(dirs configengine.Dirs) (value string, set bool, err error) {
	value, _, set, err = fileTaskSetting(dirs, TaskAccountKey)
	return value, set && value != "", err
}

// OwnAccountFile returns the own file of the prime or a beam that decides key.
// dirs names its own files as for OwnTaskAccount.
// The key is AccountKey or TaskAccountKey.
// The file is the local one when that holds the key, whatever the value, else the tracked file.
// It is "" when neither holds the key.
// A value the key does not take still names its file, and an error is a file that does not read.
func OwnAccountFile(dirs configengine.Dirs, key string) (string, error) {
	_, path, _, err := fileTaskSetting(dirs, key)
	if path != "" {
		return path, nil
	}
	return "", err
}

// pinPlace names a task worktree's pin as the place an account was read from.
const pinPlace = "the account pin of the task's worktree on this machine"

// lookupAccountWithPlace walks chain for a task's account when forTasks is set, and for an orch's otherwise.
// It returns what lookupWithPlace returns; a pin answers the head's index.
func lookupAccountWithPlace(chain TaskSettingChain, forTasks bool) (value string, source int, place string, err error) {
	if forTasks && chain.Pin != "" {
		value, err = checkTaskSetting(AccountKey, chain.Pin, pinPlace, false)
		return value, 0, pinPlace, err
	}
	keys := []string{AccountKey}
	if forTasks {
		keys = []string{TaskAccountKey, AccountKey}
	}
	for index, at := range chain.Places {
		if at.Absent {
			head := chain.Places[0]
			return "", 0, "", &AccountBeamAbsentError{Task: head.Name, TaskIsBeam: !head.Entry, Beam: at.Name}
		}
		if at.Entry {
			if !forTasks || at.Account == "" {
				continue
			}
			where := fmt.Sprintf("the account of the board entry %q", at.Name)
			value, err = checkTaskSetting(AccountKey, at.Account, where, false)
			return value, index, where, err
		}
		if at.Anchor == "" {
			continue
		}
		for _, key := range keys {
			value, path, set, err := fileTaskSetting(at.ownDirs(), key)
			if err != nil || (set && value != "") {
				return value, index, path, err
			}
		}
	}
	var template map[string]any
	if err := yaml.Unmarshal([]byte(ConfigTemplate()), &template); err != nil {
		return "", 0, "", fmt.Errorf("decode beam.yaml's template: %w", err)
	}
	value, err = checkTaskSetting(AccountKey, template[AccountKey], templatePlace, false)
	return value, TemplateSource, templatePlace, err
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

// TemplateSource is the place index LookupWithSource answers when no place of the chain sets the key,
// so the template decides.
const TemplateSource = -1

// templatePlace names beam.yaml's template as the place a value was read from.
const templatePlace = "beam.yaml's template"

// LookupWithSource returns the value of the per-task key for the task at the chain's head, as its run reads it.
// It also returns the index into the chain's Places of the place that set the value, or TemplateSource.
// The places are read in chain order, and the first that sets the key decides.
// A place reads its worktree's own files, its worktree file and its local file, where it has a worktree here;
// the prime's place reads the board dir's file in place of its worktree file.
// A board entry's place reads its entry's values after them, and only those for beam.window_placement.
// With none set, the template decides.
// beam.account answers the account LookupAccount gives, and beam.task_account the one LookupTaskAccount gives.
// An envsource marker in a file's winning value is expanded the way a load of beam.yaml expands it.
// beam.autonomy answers "off", "halts" or "full".
// A value the key does not take is refused, naming the place that set it.
func LookupWithSource(chain TaskSettingChain, key string) (value string, source int, err error) {
	value, source, _, err = lookupWithPlace(chain, key)
	return value, source, err
}

// lookupWithPlace returns what LookupWithSource returns, and the place that set the value.
// The place is the path of the setting file, the board entry's field, or templatePlace when the template decides.
func lookupWithPlace(chain TaskSettingChain, key string) (value string, source int, place string, err error) {
	switch key {
	case AccountKey:
		return lookupAccountWithPlace(chain, chain.Places[0].Entry)
	case TaskAccountKey:
		return lookupAccountWithPlace(chain, true)
	}
	for index, at := range chain.Places {
		if at.Absent {
			continue
		}
		if at.Anchor != "" && readsOwnFiles(at, key) {
			value, path, set, err := fileTaskSetting(at.ownDirs(), key)
			if err != nil || set {
				return value, index, path, err
			}
		}
		if !at.Entry {
			continue
		}
		raw, where, set := entryTaskSetting(at, key)
		if set {
			value, err = checkTaskSetting(key, raw, where, false)
			return value, index, where, err
		}
	}
	var template map[string]any
	if err := yaml.Unmarshal([]byte(ConfigTemplate()), &template); err != nil {
		return "", 0, "", fmt.Errorf("decode beam.yaml's template: %w", err)
	}
	value, err = checkTaskSetting(key, template[key], templatePlace, false)
	return value, TemplateSource, templatePlace, err
}

// readsOwnFiles reports whether the place reads key from its worktree's own files.
// A board entry's worktree forks its beam.yaml from its parent's records, so a value there is the parent's at the fork.
// beam.window_placement is therefore never read from an entry's own files,
// so a value changed above a running task reaches the task's next window.
func readsOwnFiles(at TaskSettingPlace, key string) bool {
	return !at.Entry || key != WindowPlacementKey
}

// ownDirs names the own files of the place.
// On the prime's place they are the board dir's file and the local file.
// On every other place they are the worktree file and the local file.
func (at TaskSettingPlace) ownDirs() configengine.Dirs {
	return configengine.Dirs{Anchor: at.Anchor, Board: at.Board, Prime: at.Board != ""}
}

// fileTaskSetting returns the checked value the own files dirs names set for key, and the file's path.
// set is false when neither its tracked file nor its local file sets the key.
func fileTaskSetting(dirs configengine.Dirs, key string) (value, path string, set bool, err error) {
	anchor := dirs.Anchor
	raw, path, set, err := ownTaskSetting(dirs, key)
	if err != nil {
		return "", "", false, fmt.Errorf("look up %s: %w", keyName(key), err)
	}
	if !set {
		return "", "", false, nil
	}
	expanded, err := expandEnvMarkers(anchor, key, raw)
	if err != nil {
		return "", path, true, fmt.Errorf("expand %s in %s: %w", keyName(key), path, err)
	}
	value, err = checkTaskSetting(key, expanded, path, path == configengine.LocalFile(anchor, beamsetting.Module))
	return value, path, true, err
}

// entryTaskSetting returns the unchecked value the board entry of place at sets for key in its run_settings' beam key.
// It also returns where the value is set.
// set is false when the entry sets none.
func entryTaskSetting(at TaskSettingPlace, key string) (value any, where string, set bool) {
	beam, isMap := at.RunSettings[beamsetting.Module].(map[string]any)
	if !isMap {
		return nil, "", false
	}
	value, set = beam[key]
	return value, fmt.Sprintf("the run_settings of the board entry %q", at.Name), set
}

// IsAccountBeamAbsent reports whether err is an account lookup's stop at an absent beam.
// An absent beam is one whose worktree is not on this machine.
// It also returns that beam's slug.
func IsAccountBeamAbsent(err error) (beam string, absent bool) {
	var stop *AccountBeamAbsentError
	if errors.As(err, &stop) {
		return stop.Beam, true
	}
	return "", false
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
