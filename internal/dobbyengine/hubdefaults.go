// hubdefaults.go reads the per-task beam settings the hub's default beam.yaml still holds.
// It moves them into the prime's own beam.yaml, whose value is the hub's.
// It drops them from the default file once the prime's upstream branch holds them.
// A value its key does not take stays in the default file.

package dobbyengine

import (
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// HubDefaultSetting is one per-task beam setting the hub's default beam.yaml holds.
type HubDefaultSetting struct {
	// Key is the per-task key.
	Key string
	// Value is what the hub's default file sets, as YAML decodes it; nil for a key that holds no value.
	Value any
	// PrimeSets reports that the prime's own beam.yaml sets the key too.
	// The prime's value then decided every task, so the default file's value is dropped, never moved.
	PrimeSets bool
	// Refused reports a value the prime leaves unset and the key does not take, an envsource marker included.
	// It stays in the default file.
	Refused bool
	// Published reports that every machine of the hub can read the prime's value of the key:
	// the prime's beam.yaml at the upstream tip of its records branch sets it.
	// With no upstream, a key the prime's own file sets, or that the move writes there, is published.
	// A setting leaves the default file only once published, so a build that still reads that file keeps its value.
	Published bool
}

// MoveLine returns the line a reconcile notice carries for the setting, saying whether it moved, was dropped or stays.
// primeFile is the prime's own beam.yaml, which a moved value went into and a value that stays is to be moved to.
// It is meant for a setting that Reported reports.
func (s HubDefaultSetting) MoveLine(primeFile string) string {
	switch {
	case s.Value == nil:
		return fmt.Sprintf("%s held no value and is dropped from the hub's default file", keyName(s.Key))
	case s.Moves() && !s.Published:
		return fmt.Sprintf("%s: %v moved from the hub's default file into the prime's own beam.yaml %s, whose value is the hub's; the default file keeps it, for a build that still reads that file, until the prime's upstream branch holds the move, and a later walk then drops it",
			keyName(s.Key), s.Value, primeFile)
	case s.PrimeSets:
		return fmt.Sprintf("%s: %v is dropped from the hub's default file, since the prime's own beam.yaml sets the key, from an earlier move or by the operator, and decides every task that inherits it",
			keyName(s.Key), s.Value)
	case s.Refused:
		reason := "is not a value the key takes"
		if text, isText := s.Value.(string); isText && strings.Contains(text, "${") {
			reason = "holds an envsource marker, whose expansion is one machine's and never goes into the prime's shared file"
		}
		// The unset comes first and takes every kept key at once.
		// A config write is refused while it only changes which refused value the load fails on.
		return fmt.Sprintf("%s: %v %s, so it stays in the hub's default file, decides no task and fails no load; way forward: from the hub's prime worktree run \"lym config beam --layer default --unset %s\", with an --unset in the same call for each other key kept this way, then \"lym config beam --set %s=<value>\", which sets it in %s",
			keyName(s.Key), s.Value, reason, s.Key, s.Key, primeFile)
	}
	return fmt.Sprintf("%s: %v moved from the hub's default file into the prime's own beam.yaml %s, whose value is the hub's", keyName(s.Key), s.Value, primeFile)
}

// Moves reports whether the setting's value goes into the prime's own beam.yaml.
func (s HubDefaultSetting) Moves() bool {
	return !s.PrimeSets && !s.Refused && s.Value != nil
}

// Leaves reports whether the setting leaves the hub's default file.
func (s HubDefaultSetting) Leaves() bool {
	return !s.Refused && (s.Value == nil || s.Published)
}

// Waits reports whether the setting stays in the hub's default file only until the prime's upstream branch holds it.
func (s HubDefaultSetting) Waits() bool {
	return !s.Refused && s.Value != nil && !s.Published
}

// Reported reports whether a reconcile notice carries the setting's line.
// A setting the prime already sets that still waits gets none, since every walk until it leaves finds it again.
func (s HubDefaultSetting) Reported() bool {
	return s.Moves() || !s.Waits()
}

// MarkPublished returns settings with Published set on each.
// upstream is the prime's beam.yaml at the upstream tip of its records branch, nil when that tip lacks the file.
// hasUpstream is false when the branch has no upstream, so no other machine reads the prime through one.
// A file that does not parse is refused, marked [configengine.ErrInvalid].
func MarkPublished(settings []HubDefaultSetting, upstream []byte, hasUpstream bool) ([]HubDefaultSetting, error) {
	var values map[string]any
	if err := yaml.Unmarshal(upstream, &values); err != nil {
		return nil, configengine.MarkInvalid(fmt.Errorf("the prime's beam.yaml at its upstream branch: %w", err))
	}
	marked := slices.Clone(settings)
	for i := range marked {
		_, upstreamSets := values[marked[i].Key]
		marked[i].Published = upstreamSets || !hasUpstream && (marked[i].PrimeSets || marked[i].Moves())
	}
	return marked, nil
}

// HubDefaultSettings returns the per-task beam settings the hub's default beam.yaml at boardDir holds, in key order.
// Each says whether the prime's worktree file under primeAnchor sets the key too.
// For a key that file leaves unset, it says whether the key refuses the value.
// The prime's local file is one machine's alone, so it counts for nothing.
func HubDefaultSettings(boardDir, primeAnchor string) ([]HubDefaultSetting, error) {
	hub, err := layerValues(configengine.Dirs{Board: boardDir}, configengine.LayerDefault)
	if err != nil {
		return nil, err
	}
	prime, err := layerValues(configengine.Dirs{Anchor: primeAnchor}, configengine.LayerWorktree)
	if err != nil {
		return nil, err
	}
	var settings []HubDefaultSetting
	for _, key := range TaskSettingKeys() {
		value, held := hub[key]
		if !held {
			continue
		}
		_, primeSets := prime[key]
		setting := HubDefaultSetting{Key: key, Value: value, PrimeSets: primeSets}
		if !primeSets && value != nil {
			// The move writes a value under the template's type, which would turn a refused value into another one.
			// An envsource marker is refused unexpanded: its expansion is one machine's, and the prime's file is shared.
			_, refusal := checkTaskSetting(key, value, configengine.ConfigFile(boardDir, ConfigSpec().Name), false)
			setting.Refused = refusal != nil
		}
		settings = append(settings, setting)
	}
	return settings, nil
}

// MoveHubDefaultsToPrime writes values of settings into the prime's worktree file, under primeAnchor.
// It writes only a value its key takes, for a key that file leaves unset.
// It leaves the hub's default file at boardDir as it is, and reports whether it wrote the prime's file.
func MoveHubDefaultsToPrime(boardDir, primeAnchor string, settings []HubDefaultSetting) (bool, error) {
	var pairs []yamlengine.KV
	for _, setting := range settings {
		if setting.Moves() {
			pairs = append(pairs, yamlengine.KV{Key: setting.Key, Value: fmt.Sprint(setting.Value)})
		}
	}
	if len(pairs) == 0 {
		return false, nil
	}
	if _, err := configengine.Set(configengine.Dirs{Anchor: primeAnchor, Board: boardDir}, ConfigSpec(), configengine.LayerWorktree, pairs); err != nil {
		return false, fmt.Errorf("write the hub's beam settings into %s: %w", configengine.ConfigFile(primeAnchor, ConfigSpec().Name), err)
	}
	return true, nil
}

// DropHubDefaults removes from the hub's default beam.yaml at boardDir the key of each of settings that leaves it.
func DropHubDefaults(boardDir string, settings []HubDefaultSetting) error {
	keys := make([]string, 0, len(settings))
	for _, setting := range settings {
		if setting.Leaves() {
			keys = append(keys, setting.Key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	return configengine.Unset(configengine.Dirs{Board: boardDir}, ConfigSpec(), configengine.LayerDefault, keys)
}

// layerValues returns the top-level values of beam.yaml's one layer file under dirs, nil when that file is absent.
func layerValues(dirs configengine.Dirs, layer configengine.Layer) (map[string]any, error) {
	layers, err := configengine.Layers(dirs, ConfigSpec())
	if err != nil {
		return nil, err
	}
	for _, doc := range layers {
		if doc.Layer != layer {
			continue
		}
		var values map[string]any
		if err := yaml.Unmarshal(doc.Bytes, &values); err != nil {
			return nil, configengine.MarkInvalid(fmt.Errorf("config file %s: %w", doc.Path, err))
		}
		return values, nil
	}
	return nil, nil
}
