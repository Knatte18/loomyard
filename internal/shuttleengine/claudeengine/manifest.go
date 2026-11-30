// manifest.go builds the launch manifest of a Claude launch.
// It reads the items back from the artifacts the launch wrote and from the user setup Claude Code loads itself.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/logger"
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
)

// localInstructionFileName is the instruction file of a directory that Claude Code reads beside its CLAUDE.md.
const localInstructionFileName = "CLAUDE.local.md"

// manifestArtifact names the artifact a candidate item must be found in.
type manifestArtifact int

const (
	// artifactResolved marks an item no artifact carries, listed from the engine's own resolution of it.
	artifactResolved manifestArtifact = iota
	artifactLaunchLine
	artifactSettings
	artifactAppendedPrompt
	artifactLocalFile
)

// manifestCandidate is an item a launch means to hand over, with the text its delivery puts into an artifact.
type manifestCandidate struct {
	item     shuttleengine.ManifestItem
	artifact manifestArtifact
	// text is what the artifact must hold; empty asks for the artifact alone.
	text string
}

// manifestInputs holds the candidate items of one launch and its artifacts as written.
type manifestInputs struct {
	role         string
	promptEngine string
	candidates   []manifestCandidate

	launchLine     string
	settings       string
	appendedPrompt string
	localFile      string
	// settingsArgument and appendedPromptArgument are the quoted paths by which the launch line hands each file over.
	settingsArgument       string
	appendedPromptArgument string
}

// claudeManifest returns the manifest of a launch: each candidate whose artifact holds its text.
// The settings and the appended prompt hold nothing unless the launch line hands them over,
// and the local instruction file holds nothing unless heddle rendered it.
func claudeManifest(in manifestInputs) shuttleengine.Manifest {
	contents := map[manifestArtifact]string{artifactLaunchLine: in.launchLine}
	if strings.Contains(in.launchLine, in.settingsArgument) {
		contents[artifactSettings] = in.settings
	}
	if strings.Contains(in.launchLine, in.appendedPromptArgument) {
		contents[artifactAppendedPrompt] = in.appendedPrompt
	}
	if strings.HasPrefix(in.localFile, heddleengine.Marker) {
		contents[artifactLocalFile] = in.localFile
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

// preparedLaunch is what a launch was composed from, with the paths of the files it wrote.
type preparedLaunch struct {
	spec shuttleengine.Spec
	// cfg carries the hub's refuse list.
	cfg    shuttleengine.Config
	claude Config

	sh               shell.Shell
	launchLine       string
	settingsPath     string
	appendPromptPath string
	// eventsPathForHook is the events file's path as the hook commands spell it.
	eventsPathForHook string

	standing        shuttleengine.Standing
	notice          string
	subagentPassage string
}

// manifestInputsFor lists the candidate items of launch and reads back the files it wrote.
// The user setup is resolved with no hook runner, so no plugin hook runs.
// A user setup that does not resolve is logged and lists none of its items.
func (c *Claude) manifestInputsFor(launch preparedLaunch) (manifestInputs, error) {
	settings, err := os.ReadFile(launch.settingsPath)
	if err != nil {
		return manifestInputs{}, fmt.Errorf("read back settings: %w", err)
	}
	appended, err := os.ReadFile(launch.appendPromptPath)
	if err != nil {
		return manifestInputs{}, fmt.Errorf("read back append system prompt: %w", err)
	}
	workDir, err := filepath.EvalSymlinks(c.dirs.Anchor)
	if err != nil {
		return manifestInputs{}, fmt.Errorf("claudeengine: resolve the working directory %s: %w", c.dirs.Anchor, err)
	}
	// FindRoot fails only for an anchor with no repository above it, which then stands as its own root.
	root, hasRoot := workDir, false
	if found, _, findErr := dotgit.FindRoot(c.dirs.Anchor); findErr == nil {
		root, err = filepath.EvalSymlinks(found)
		if err != nil {
			return manifestInputs{}, fmt.Errorf("claudeengine: resolve the worktree root %s: %w", found, err)
		}
		hasRoot = true
	}
	// An absent or unreadable local file holds no entry.
	localFile, _ := os.ReadFile(filepath.Join(workDir, localInstructionFileName))

	spec := launch.spec
	in := manifestInputs{
		role:                   spec.Role,
		promptEngine:           spec.PromptEngine,
		launchLine:             launch.launchLine,
		settings:               string(settings),
		appendedPrompt:         string(appended),
		localFile:              string(localFile),
		settingsArgument:       launch.sh.Quote(launch.settingsPath),
		appendedPromptArgument: launch.sh.Quote(launch.appendPromptPath),
	}
	add := func(channel shuttleengine.ManifestChannel, key, engine string, delivery shuttleengine.ManifestDelivery, artifact manifestArtifact, text string) {
		in.candidates = append(in.candidates, manifestCandidate{
			item:     shuttleengine.ManifestItem{Channel: channel, Key: key, Engine: engine, Delivery: delivery},
			artifact: artifact,
			text:     text,
		})
	}
	delivered := func(channel shuttleengine.ManifestChannel, key string, artifact manifestArtifact, text string) {
		add(channel, key, "", shuttleengine.DeliveryDelivered, artifact, text)
	}
	native := func(channel shuttleengine.ManifestChannel, key string) {
		add(channel, key, "", shuttleengine.DeliveryNative, artifactResolved, "")
	}

	promptKey := promptEngineKey
	if spec.HandWrittenPrompt {
		promptKey = handWrittenKey
	}
	delivered(shuttleengine.ChannelPromptEngine, promptKey, artifactResolved, "")
	for _, passage := range launch.standing.Passages {
		add(shuttleengine.ChannelStandingPassage, passage.Slug, passage.Engine, shuttleengine.DeliveryDelivered, artifactAppendedPrompt, passage.Text)
	}

	source := &UserSetupSource{dirs: c.dirs, claudeDir: c.claudeDir}
	setup, err := source.UserSetup(shuttleengine.UserSetupRequest{WorkDir: workDir, RepoRoot: root, Skills: spec.Skills, Role: spec.Role})
	if err != nil {
		logger.Warn("claudeengine: the launch manifest lists no item of the user's Claude setup", "error", err)
	}
	if hasRoot {
		for _, file := range setup.InstructionFiles {
			native(shuttleengine.ChannelInstructionSource, file.Name)
		}
	}
	for _, dir := range directoriesDownTo(root, workDir) {
		file := filepath.Join(dir, instructionFileName)
		if _, err := os.Stat(file); err != nil {
			continue
		}
		// file lies under root by construction, so it has a path relative to it.
		relative, _ := filepath.Rel(root, file)
		native(shuttleengine.ChannelInstructionSource, filepath.ToSlash(relative))
	}
	for _, entry := range launch.standing.FileEntries {
		add(shuttleengine.ChannelInstructionSource, heddleFilePrefix+entry.Slug, entry.Engine, shuttleengine.DeliveryNative, artifactLocalFile, entry.Text)
	}

	if len(spec.Skills) > 0 {
		loadArgument := launch.sh.Quote(c.SkillLoadMessage(spec.Skills))
		for _, skill := range spec.Skills {
			delivered(shuttleengine.ChannelSkillLoad, skill, artifactLaunchLine, loadArgument)
		}
	}
	for _, name := range setup.ListedSkills {
		native(shuttleengine.ChannelSkillListing, name)
	}
	// With no runner every hook is listed as omitted; one with no plugin is a hooks file that cannot be read.
	for _, hook := range setup.Omitted {
		if hook.Plugin != "" {
			native(shuttleengine.ChannelPluginContext, hook.Plugin+"/"+hook.Hook)
		}
	}

	claudeDenyKeys := map[string]string{
		steerWebsterForkDeny:     shuttleengine.WebsterForkDenyKey,
		steerAskUserQuestionDeny: questionDenyKey,
	}
	for _, deny := range claudeDenies() {
		delivered(shuttleengine.ChannelGuard, claudeDenyKeys[deny.steer], artifactSettings, jsonString(deny.command))
	}
	for _, row := range shellguard.Rows(bashForegroundPhrase, launch.cfg.RefuseRaw) {
		delivered(shuttleengine.ChannelGuard, row.Name, artifactSettings, jsonString(renderShellGuard(row).command))
	}
	statePath := path.Join(path.Dir(launch.eventsPathForHook), batchingNudgeStateFileName)
	delivered(shuttleengine.ChannelBatchingNudge, batchingNudgeItem, artifactSettings, jsonString(batchingNudgeHookCommand(shQuote(statePath))))

	if launch.notice != "" {
		delivered(shuttleengine.ChannelNotice, denyNoticeKey, artifactAppendedPrompt, launch.notice)
	}
	delivered(shuttleengine.ChannelNotice, creelTrustKey, artifactAppendedPrompt, shuttleengine.CreelTrustSentence)
	if launch.subagentPassage != "" {
		delivered(shuttleengine.ChannelNotice, subagentNoticeKey, artifactAppendedPrompt, launch.subagentPassage)
	}

	in.candidates = append(in.candidates, manifestCandidate{
		item: shuttleengine.ManifestItem{
			Channel:  shuttleengine.ChannelSettings,
			Key:      settingsFileName,
			Engine:   engineName,
			Delivery: shuttleengine.DeliveryDelivered,
			Detail:   fmt.Sprintf("%d bytes", len(settings)),
		},
		artifact: artifactSettings,
	})
	return in, nil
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

// jsonString returns s as the JSON string a settings document holds it as.
func jsonString(s string) string {
	// A string always marshals.
	data, _ := json.Marshal(s)
	return string(data)
}
