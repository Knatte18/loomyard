// legacybeam.go reads the retired pull_request and notify_on_land entry keys of board.json.
// It folds them into a task's beam run settings.

package boardengine

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/state"
)

// Retired board.json entry keys, written by an older binary.
const (
	legacyPullRequestKey  = "pull_request"
	legacyNotifyOnLandKey = "notify_on_land"
)

// legacyBeamSettings returns the beam settings that the retired entry keys in unknown carry, by beam key.
// A non-empty pull_request other than off becomes beam.pull_request.
// A true notify_on_land becomes beam.land_notice on.
// A pull_request of off carries nothing:
// an older binary still opened a pull request for it under a required or merge parent,
// and carrying it over would land such a task with none.
func legacyBeamSettings(unknown map[string]json.RawMessage) map[string]string {
	settings := map[string]string{}
	if pullRequest := legacyPullRequest(unknown); pullRequest != "" && pullRequest != beamsetting.PullRequestOff {
		settings[beamsetting.PullRequestKey] = pullRequest
	}
	var notify bool
	if json.Unmarshal(unknown[legacyNotifyOnLandKey], &notify) == nil && notify {
		settings[beamsetting.LandNoticeKey] = beamsetting.LandNoticeOn
	}
	return settings
}

// legacyPullRequest returns the retired pull_request entry key in unknown, empty when it is absent or not text.
func legacyPullRequest(unknown map[string]json.RawMessage) string {
	var pullRequest string
	if json.Unmarshal(unknown[legacyPullRequestKey], &pullRequest) != nil {
		return ""
	}
	return pullRequest
}

// foldLegacyBeamFields moves the retired pull_request and notify_on_land keys of t onto its beam run settings.
// The keys are removed from Unknown, which becomes nil when no other field is left.
// A beam setting that t's run settings already set keeps its value.
// A project has no run settings, so it is left as it is, its keys included.
func foldLegacyBeamFields(t *Task) {
	if t.Kind == KindProject {
		return
	}
	_, hasPullRequest := t.Unknown[legacyPullRequestKey]
	_, hasNotify := t.Unknown[legacyNotifyOnLandKey]
	if !hasPullRequest && !hasNotify {
		return
	}
	settings := legacyBeamSettings(t.Unknown)
	delete(t.Unknown, legacyPullRequestKey)
	delete(t.Unknown, legacyNotifyOnLandKey)
	if len(t.Unknown) == 0 {
		t.Unknown = nil
	}
	for _, key := range slices.Sorted(maps.Keys(settings)) {
		setBeamSettingIfAbsent(t, key, settings[key])
	}
}

// setBeamSettingIfAbsent sets key under the beam module of t's run settings unless it is already set there.
// A beam entry that is not a mapping is left untouched.
func setBeamSettingIfAbsent(t *Task, key, value string) {
	beam, isMapping := t.RunSettings[beamsetting.Module].(map[string]any)
	if t.RunSettings[beamsetting.Module] != nil && !isMapping {
		return
	}
	if _, set := beam[key]; set {
		return
	}
	if beam == nil {
		beam = map[string]any{}
		if t.RunSettings == nil {
			t.RunSettings = map[string]any{}
		}
		t.RunSettings[beamsetting.Module] = beam
	}
	beam[key] = value
}

// EntryBeamSettings is the beam settings one board entry holds.
type EntryBeamSettings struct {
	// Set holds the entry's beam.pull_request and beam.land_notice by beam key.
	Set map[string]string
	// RetiredOff reports that the entry's retired pull_request is off, which carries no setting.
	// It is false when the entry's run settings set a beam.pull_request.
	RetiredOff bool
}

// BeamSettingsByEntry returns the beam settings that each board entry of boardDir's board.json holds, by entry slug.
// An entry's settings are the beam.pull_request and beam.land_notice of its beam run settings,
// and its retired pull_request and notify_on_land keys while they remain;
// a run setting wins.
// An entry with no setting and no retired off is left out, and an absent board.json gives no settings.
// It reads the file as it is on disk, with nothing folded.
func BeamSettingsByEntry(boardDir string) (map[string]EntryBeamSettings, error) {
	path := filepath.Join(boardDir, boardFile)
	if !fileExists(path) {
		return nil, nil
	}
	raw, found, err := state.ReadJSON[json.RawMessage](path, swapLockPath(path))
	if err != nil {
		return nil, fmt.Errorf("read legacy beam settings: %w", err)
	}
	if !found {
		return nil, nil
	}
	entries, err := decodeBoardEntries(raw)
	if err != nil {
		return nil, err
	}
	settings := map[string]EntryBeamSettings{}
	for _, entry := range entries {
		held := EntryBeamSettings{Set: legacyBeamSettings(entry.Unknown)}
		if beam, isMapping := entry.RunSettings[beamsetting.Module].(map[string]any); isMapping {
			for _, key := range []string{beamsetting.PullRequestKey, beamsetting.LandNoticeKey} {
				if value, isText := beam[key].(string); isText && value != "" {
					held.Set[key] = value
				}
			}
		}
		_, setPullRequest := held.Set[beamsetting.PullRequestKey]
		held.RetiredOff = !setPullRequest && legacyPullRequest(entry.Unknown) == beamsetting.PullRequestOff
		if len(held.Set) > 0 || held.RetiredOff {
			settings[entry.Slug] = held
		}
	}
	return settings, nil
}
