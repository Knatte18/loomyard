// manifest.go declares the launch manifest, the record of what one session receives at launch.
// It writes and reads the record, compares two of them and keeps a copy at the run-directory root.

package shuttleengine

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// ManifestFileName is the file name of the launch manifest inside a per-run directory.
const ManifestFileName = "manifest.json"

// manifestsDirName names the directory at the run-directory root that holds the manifest copies.
// It is no run directory: it holds no run.json.
const manifestsDirName = "manifests"

// WebsterForkDenyKey is the guard item key of the `lym webster` fork deny.
const WebsterForkDenyKey = "webster-fork-deny"

// The item keys that name no guard row, skill, passage or file, which every engine spells the same way.
const (
	// PromptEngineKey is the prompt-engine item of a prompt rendered for the engine.
	PromptEngineKey = "prompt-engine"
	// HandWrittenPromptKey is the prompt-engine item of a prompt marked hand-written.
	HandWrittenPromptKey = "hand-written"
	// QuestionDenyKey is the guard item of the question-tool deny.
	QuestionDenyKey = "question-deny"
	// BatchingNudgeKey is the item of the batching nudge hook.
	BatchingNudgeKey = "batching-nudge"
	// DenyNoticeKey is the notice item that announces the denies.
	DenyNoticeKey = "deny-notice"
	// CreelTrustKey is the notice item of the creel trust sentence.
	CreelTrustKey = "creel-trust"
	// SubagentPassageKey is the notice item of the subagent passage.
	SubagentPassageKey = "subagent-passage"
	// HeddleFileKeyPrefix opens the key of an instruction file entry, followed by the entry's slug.
	HeddleFileKeyPrefix = "heddle-file/"
)

// ErrHookUnrun is the error a hook runner returns for a hook it lists without running.
var ErrHookUnrun = errors.New("shuttle: plugin hook not run")

// ManifestChannel is the way a session receives a manifest item.
type ManifestChannel string

// The channels of a launch manifest.
// Every channel but ChannelSettings is compared between engines.
const (
	ChannelPromptEngine      ManifestChannel = "prompt-engine"
	ChannelEditDirective     ManifestChannel = "edit-directive"
	ChannelStandingPassage   ManifestChannel = "standing-passage"
	ChannelInstructionSource ManifestChannel = "instruction-source"
	ChannelSkillLoad         ManifestChannel = "skill-load"
	ChannelSkillListing      ManifestChannel = "skill-listing"
	ChannelPluginContext     ManifestChannel = "plugin-context"
	ChannelGuard             ManifestChannel = "guard"
	ChannelBatchingNudge     ManifestChannel = "batching-nudge"
	ChannelNotice            ManifestChannel = "notice"
	ChannelSettings          ManifestChannel = "settings"
)

// ManifestDelivery says how a manifest item reaches its session, or that it does not.
type ManifestDelivery string

// The deliveries of a manifest item.
const (
	// DeliveryDelivered marks an item the launch hands to the session.
	DeliveryDelivered ManifestDelivery = "delivered"
	// DeliveryNative marks an item the provider loads itself, listed from the engine's resolution of it.
	DeliveryNative ManifestDelivery = "native"
	// DeliveryOmitted marks an item the session goes without.
	DeliveryOmitted ManifestDelivery = "omitted"
)

// ManifestItem is one thing a session receives at launch.
type ManifestItem struct {
	Channel ManifestChannel `json:"channel"`
	// Key names the item the same way for every engine.
	// A passage is keyed by its slug, a guard by its row name and a skill by its name.
	// Other keys are `<plugin>/<hook command>`, an instruction file's path or a fixed notice key.
	Key string `json:"key"`
	// Engine is empty for an item compared between engines.
	// It names the engine of an item keyed to that engine alone, which is never compared:
	// an item from an instruction target aimed at one engine, or a settings item.
	Engine   string           `json:"engine,omitempty"`
	Delivery ManifestDelivery `json:"delivery"`
	// Reason says why an item was omitted.
	Reason string `json:"reason,omitempty"`
	// Detail is free text, such as a byte size or a sandbox mode.
	Detail string `json:"detail,omitempty"`
}

// Manifest is the record of what one launch hands its session.
type Manifest struct {
	Engine       string         `json:"engine"`
	Role         string         `json:"role"`
	PromptEngine string         `json:"promptEngine"`
	Items        []ManifestItem `json:"items"`
	// Verdict holds the items the session goes without, as the written record states them.
	Verdict []ManifestItem `json:"verdict"`
}

// Omitted returns the items the session goes without.
func (m Manifest) Omitted() []ManifestItem {
	var omitted []ManifestItem
	for _, item := range m.Items {
		if item.Delivery == DeliveryOmitted {
			omitted = append(omitted, item)
		}
	}
	return omitted
}

// WriteManifest writes m as the launch manifest of runDir, with its verdict set to the omitted items.
func WriteManifest(runDir string, m Manifest) error {
	m.Verdict = m.Omitted()
	path := filepath.Join(runDir, ManifestFileName)
	return state.WriteJSON(path, path+".lock", m)
}

// ReadManifest reads the launch manifest of runDir, accepting keys it does not know.
// found is false for an absent record; a file that cannot be read or decoded is an error.
func ReadManifest(runDir string) (m Manifest, found bool, err error) {
	path := filepath.Join(runDir, ManifestFileName)
	return state.ReadJSON[Manifest](path, path+".lock")
}

// MissingItems returns each compared item of from whose channel and key no item of in has.
// The delivery of the matching item does not matter, and neither does its text,
// so each engine may word its copy its own way.
// An item keyed to one engine and a settings item are not compared.
func MissingItems(from, in Manifest) []ManifestItem {
	type identity struct {
		channel ManifestChannel
		key     string
	}
	held := make(map[identity]bool, len(in.Items))
	for _, item := range in.Items {
		held[identity{item.Channel, item.Key}] = true
	}
	var missing []ManifestItem
	for _, item := range from.Items {
		if item.Engine != "" || item.Channel == ChannelSettings {
			continue
		}
		if !held[identity{item.Channel, item.Key}] {
			missing = append(missing, item)
		}
	}
	return missing
}

// DirectoriesDownTo returns root, each directory below it on the way to dir, and dir, outermost first.
// dir must be root or lie below it.
func DirectoriesDownTo(root, dir string) []string {
	directories := []string{dir}
	for dir != root && filepath.Dir(dir) != dir {
		dir = filepath.Dir(dir)
		directories = append(directories, dir)
	}
	slices.Reverse(directories)
	return directories
}

// copyManifest copies the launch manifest of runDir to `<root>/manifests/<runID>.json`.
// The copy outlives the run directory.
// An absent record copies nothing.
// A failure is logged and never returned, since the record in the run directory stands.
func copyManifest(root, runID, runDir string) {
	m, found, err := ReadManifest(runDir)
	if err != nil {
		logger.Warn("shuttle: launch manifest unreadable, no copy kept (non-fatal); if the file does not decode, fix the engine's shuttleengine.WriteManifest call in its Prepare; if it cannot be read, fix the permissions of the run directory's manifest.json",
			"path", filepath.Join(runDir, ManifestFileName), "error", err)
		return
	}
	if !found {
		return
	}
	path := filepath.Join(root, manifestsDirName, runID+".json")
	if err := state.WriteJSON(path, path+".lock", m); err != nil {
		logger.Warn("shuttle: launch manifest copy not written (non-fatal); remove whatever blocks the manifests directory, or make it a writable directory with free space, so the next launch keeps its copy",
			"path", path, "error", err)
	}
}
