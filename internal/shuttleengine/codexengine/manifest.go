// manifest.go builds the launch manifest of a Codex launch, reading its items back from the launch line.

package codexengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// The manifest keys that name no row, skill, passage or file.
const (
	promptEngineKey   = "prompt-engine"
	handWrittenKey    = "hand-written"
	questionDenyKey   = "question-deny"
	batchingNudgeItem = "batching-nudge"
	denyNoticeKey     = "deny-notice"
	creelTrustKey     = "creel-trust"
	subagentNoticeKey = "subagent-passage"
	heddleFilePrefix  = "heddle-file/"
	sandboxKey        = "sandbox"
)

// manifestArtifact names the artifact a candidate item must be found in.
type manifestArtifact int

const (
	// artifactResolved marks an item no artifact carries, listed from the engine's own resolution of it.
	artifactResolved manifestArtifact = iota
	artifactLaunchLine
	artifactOverrideFile
)

// manifestCandidate is an item a launch means to hand over, with the text its delivery puts into an artifact.
type manifestCandidate struct {
	item     shuttleengine.ManifestItem
	artifact manifestArtifact
	// text is what the artifact must hold, in the form the artifact spells it.
	text string
}

// manifestInputs holds the candidate items of one launch and its artifacts as written.
type manifestInputs struct {
	role         string
	promptEngine string
	candidates   []manifestCandidate

	launchLine   string
	overrideFile string
}

// codexManifest returns the manifest of a launch: each candidate whose artifact holds its text.
// The override instruction file holds nothing unless heddle rendered it.
func codexManifest(in manifestInputs) shuttleengine.Manifest {
	contents := map[manifestArtifact]string{artifactLaunchLine: in.launchLine}
	if strings.HasPrefix(in.overrideFile, heddleengine.Marker) {
		contents[artifactOverrideFile] = in.overrideFile
	}

	manifest := shuttleengine.Manifest{Engine: engineName, Role: in.role, PromptEngine: in.promptEngine}
	for _, candidate := range in.candidates {
		content := contents[candidate.artifact]
		if candidate.artifact == artifactResolved || content != "" && strings.Contains(content, candidate.text) {
			manifest.Items = append(manifest.Items, candidate.item)
		}
	}
	return manifest
}

// preparedLaunch is what a launch was composed from.
type preparedLaunch struct {
	spec shuttleengine.Spec
	sh   shell.Shell

	launchLine  string
	sandboxMode string
	found       checkout
	workDir     string

	standing        shuttleengine.Standing
	tools           toolHooks
	refuseRaw       []string
	subagentPassage string
	setup           shuttleengine.UserSetup
	instructions    string
	skillRoots      []string
	// batchingStatePath is where the run's batching nudge state file lies, whether or not the launch seeded it.
	batchingStatePath string
}

// manifestInputsFor lists the candidate items of launch, each with the text its delivery puts on the launch line.
func manifestInputsFor(launch preparedLaunch) manifestInputs {
	sh, spec := launch.sh, launch.spec
	// An absent or unreadable override file holds no entry.
	override, _ := os.ReadFile(filepath.Join(launch.workDir, agentsOverrideFile))
	in := manifestInputs{role: spec.Role, promptEngine: spec.PromptEngine, launchLine: launch.launchLine, overrideFile: string(override)}

	// onLine is fragment as it reads inside a quoted argument of the launch line.
	onLine := func(fragment string) string {
		quoted := sh.Quote(fragment)
		return quoted[1 : len(quoted)-1]
	}
	// inSetting is text as it reads inside a TOML string on the launch line.
	inSetting := func(text string) string {
		quoted := tomlString(text)
		return onLine(quoted[1 : len(quoted)-1])
	}
	hookCommand := func(command string) string { return onLine("command=" + tomlString(command)) }
	add := func(item shuttleengine.ManifestItem, artifact manifestArtifact, text string) {
		in.candidates = append(in.candidates, manifestCandidate{item: item, artifact: artifact, text: text})
	}
	delivered := func(channel shuttleengine.ManifestChannel, key, text string) {
		add(shuttleengine.ManifestItem{Channel: channel, Key: key, Delivery: shuttleengine.DeliveryDelivered}, artifactLaunchLine, text)
	}

	promptKey := promptEngineKey
	if spec.HandWrittenPrompt {
		promptKey = handWrittenKey
	}
	add(shuttleengine.ManifestItem{Channel: shuttleengine.ChannelPromptEngine, Key: promptKey, Delivery: shuttleengine.DeliveryDelivered}, artifactResolved, "")
	for _, passage := range launch.standing.Passages {
		add(shuttleengine.ManifestItem{Channel: shuttleengine.ChannelStandingPassage, Key: passage.Slug, Engine: passage.Engine, Delivery: shuttleengine.DeliveryDelivered},
			artifactLaunchLine, inSetting(passage.Text))
	}

	for _, file := range launch.setup.InstructionFiles {
		delivered(shuttleengine.ChannelInstructionSource, file.Name, inSetting(file.Text))
	}
	// A CLAUDE.md Codex reads itself is delivered by the fallback filename, and any other by the pointer naming it.
	fallback := onLine("project_doc_fallback_filenames=" + tomlArray([]string{instructionFallbackFile}))
	for _, directory := range directoriesDownTo(launch.found.root, launch.workDir) {
		file := filepath.Join(directory, instructionFallbackFile)
		if !fileExists(file) {
			continue
		}
		text := fallback
		if claudeFileIsUnread(file, launch.workDir) {
			text = inSetting("\n- " + file)
		}
		// file lies under the root by construction, so it has a path relative to it.
		relative, _ := filepath.Rel(launch.found.root, file)
		delivered(shuttleengine.ChannelInstructionSource, filepath.ToSlash(relative), text)
	}
	for _, entry := range launch.standing.FileEntries {
		add(shuttleengine.ManifestItem{Channel: shuttleengine.ChannelInstructionSource, Key: heddleFilePrefix + entry.Slug, Engine: entry.Engine, Delivery: shuttleengine.DeliveryDelivered},
			artifactOverrideFile, entry.Text)
	}

	if len(spec.Skills) > 0 {
		loadArgument := sh.Quote(skillLoadOver(spec.Skills, launch.skillRoots))
		for _, skill := range spec.Skills {
			if skillPath(skill, launch.skillRoots) != "" {
				delivered(shuttleengine.ChannelSkillLoad, skill, loadArgument)
			}
		}
	}
	for _, name := range launch.setup.ListedSkills {
		delivered(shuttleengine.ChannelSkillListing, name, inSetting(launch.setup.SkillListing))
	}
	for _, context := range launch.setup.PluginContexts {
		if context.Plugin != "" {
			delivered(shuttleengine.ChannelPluginContext, context.Plugin+"/"+context.Hook, inSetting(context.Text))
		}
	}
	for _, hook := range launch.setup.Omitted {
		if hook.Plugin != "" {
			add(shuttleengine.ManifestItem{Channel: shuttleengine.ChannelPluginContext, Key: hook.Plugin + "/" + hook.Hook, Delivery: shuttleengine.DeliveryOmitted, Reason: hook.Reason},
				artifactResolved, "")
		}
	}

	delivered(shuttleengine.ChannelGuard, questionDenyKey, hookCommand(questionDenyCommand()))
	for _, row := range shellguard.Rows(foregroundPhrase, launch.refuseRaw) {
		delivered(shuttleengine.ChannelGuard, row.Name, hookCommand(guardCommand(row)))
	}
	delivered(shuttleengine.ChannelBatchingNudge, batchingNudgeItem, hookCommand(batchingNudgeHookCommand(launch.batchingStatePath)))

	if notice := denyNotice(launch.tools.questionDeny, launch.tools.guards); notice != "" {
		delivered(shuttleengine.ChannelNotice, denyNoticeKey, inSetting(notice))
	}
	delivered(shuttleengine.ChannelNotice, creelTrustKey, inSetting(shuttleengine.CreelTrustSentence))
	if launch.subagentPassage != "" {
		delivered(shuttleengine.ChannelNotice, subagentNoticeKey, inSetting(launch.subagentPassage))
	}

	setting := func(key, detail, text string) {
		add(shuttleengine.ManifestItem{Channel: shuttleengine.ChannelSettings, Key: key, Engine: engineName, Delivery: shuttleengine.DeliveryDelivered, Detail: detail},
			artifactLaunchLine, text)
	}
	setting(sandboxKey, launch.sandboxMode, " -s "+launch.sandboxMode)
	setting(developerInstructionsKey, fmt.Sprintf("%d bytes", len(developerInstructionsSetting(launch.instructions))), developerInstructionsKey+"=")
	return in
}

// directoriesDownTo returns root, each directory below it on the way to dir, and dir, outermost first.
// dir must be root or lie below it.
func directoriesDownTo(root, dir string) []string {
	directories := []string{dir}
	for dir != root && filepath.Dir(dir) != dir {
		dir = filepath.Dir(dir)
		directories = append(directories, dir)
	}
	slices.Reverse(directories)
	return directories
}
