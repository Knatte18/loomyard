// manifest_test.go covers the launch manifest Prepare writes: its items by channel and key.

package claudeengine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/shellguard"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// manifestID names one manifest item by its channel and key.
type manifestID struct {
	channel shuttleengine.ManifestChannel
	key     string
}

// TestPrepare_WritesTheManifest pins the items of the launch manifest for each kind of spec and config.
// It installs the process-wide passage reader, so it does not run in parallel.
func TestPrepare_WritesTheManifest(t *testing.T) {
	tiergate.Require(t, 0)

	guard := func(key string) manifestID { return manifestID{shuttleengine.ChannelGuard, key} }
	var unswitched, switched []manifestID
	for _, row := range shellguard.Rows(bashForegroundPhrase, nil) {
		if row.Switch == shellguard.SwitchNone {
			unswitched = append(unswitched, guard(row.Name))
		} else {
			switched = append(switched, guard(row.Name))
		}
	}
	questionDeny := guard("question-deny")
	forkDeny := guard("webster-fork-deny")
	nudge := manifestID{shuttleengine.ChannelBatchingNudge, "batching-nudge"}
	promptEngine := manifestID{shuttleengine.ChannelPromptEngine, "prompt-engine"}
	passage := manifestID{shuttleengine.ChannelStandingPassage, "one"}
	fileEntry := manifestID{shuttleengine.ChannelInstructionSource, "heddle-file/entry"}

	tests := []struct {
		name string
		spec shuttleengine.Spec
		cfg  shuttleengine.Config
		// claude is the worktree layer of claude.yaml.
		claude string
		// unmarked writes the CLAUDE.local.md without heddle's marker.
		unmarked bool
		// subFolder anchors the engine in the repository's folder sub, with a CLAUDE.md at the root too.
		subFolder bool
		// noRepository leaves the anchor with no repository at or above it.
		noRepository bool
		// blocked puts a directory where the manifest belongs, so Prepare refuses the launch.
		blocked bool
		want    []manifestID
		absent  []manifestID
		// sources, when set, are all the instruction-source keys the manifest holds, sorted.
		sources []string
	}{
		{
			name: "AutonomousWithSkills",
			spec: shuttleengine.Spec{PromptEngine: engineName, ConfigRole: agentconfig.RoleDarn, Skills: []string{"scribe:prose"}},
			want: append([]manifestID{
				promptEngine,
				questionDeny,
				{shuttleengine.ChannelSkillLoad, "scribe:prose"},
				{shuttleengine.ChannelNotice, "deny-notice"},
				{shuttleengine.ChannelNotice, "creel-trust"},
				{shuttleengine.ChannelNotice, "subagent-passage"},
				{shuttleengine.ChannelInstructionSource, "CLAUDE.md"},
				{shuttleengine.ChannelSkillListing, "mine"},
				{shuttleengine.ChannelSkillListing, "scribe:prose"},
				{shuttleengine.ChannelPluginContext, "scribe@market/emit"},
				passage,
				fileEntry,
			}, unswitched...),
			absent: append([]manifestID{forkDeny}, switched...),
		},
		{
			name:   "HandWrittenPrompt",
			spec:   shuttleengine.Spec{HandWrittenPrompt: true},
			want:   []manifestID{{shuttleengine.ChannelPromptEngine, "hand-written"}},
			absent: []manifestID{promptEngine},
		},
		{name: "Interactive", spec: shuttleengine.Spec{PromptEngine: engineName, Interactive: true}, absent: []manifestID{questionDeny}},
		{name: "ForkSubagents", spec: shuttleengine.Spec{PromptEngine: engineName, ForkSubagents: true}, want: []manifestID{forkDeny}},
		{
			name: "SwitchedGuards",
			spec: shuttleengine.Spec{PromptEngine: engineName, DenyPublish: true},
			cfg:  shuttleengine.Config{DenyPython: true},
			want: switched,
		},
		{name: "BatchingNudgeOn", spec: shuttleengine.Spec{PromptEngine: engineName}, claude: "batching_nudge:\n  enabled: true\n", want: []manifestID{nudge}},
		{name: "BatchingNudgeOff", spec: shuttleengine.Spec{PromptEngine: engineName}, claude: "batching_nudge:\n  enabled: false\n", absent: []manifestID{nudge}},
		{name: "UnmarkedLocalFile", spec: shuttleengine.Spec{PromptEngine: engineName}, unmarked: true, absent: []manifestID{fileEntry}},
		{
			name:      "SubFolderAnchor",
			spec:      shuttleengine.Spec{PromptEngine: engineName},
			subFolder: true,
			want: []manifestID{
				{shuttleengine.ChannelInstructionSource, "CLAUDE.md"},
				{shuttleengine.ChannelInstructionSource, "sub/CLAUDE.md"},
			},
		},
		{
			name:         "NoRepository",
			spec:         shuttleengine.Spec{PromptEngine: engineName},
			noRepository: true,
			sources:      []string{"CLAUDE.md", "heddle-file/entry"},
		},
		{name: "UnwritableManifest", spec: shuttleengine.Spec{PromptEngine: engineName}, blocked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(shuttleengine.InstallPassageReader(func(string, string, string) (shuttleengine.Standing, error) {
				return shuttleengine.Standing{
					Passages:    []shuttleengine.Passage{{Slug: "one", Text: "first passage", Engine: engineName}},
					FileEntries: []shuttleengine.Passage{{Slug: "entry", Text: "file entry text"}},
				}, nil
			}))
			engine, root := engineWithAnchor(t)
			anchor := root
			if tt.subFolder {
				anchor = filepath.Join(root, "sub")
				engine.dirs.Anchor = anchor
				writeUserSetupFile(t, filepath.Join(root, instructionFileName), "root rules")
			}
			engine.dirs.Board = t.TempDir()
			if tt.claude != "" {
				writeClaudeLayer(t, configengine.ConfigFile(anchor, "claude"), tt.claude)
			}
			plugin := filepath.Join(t.TempDir(), "scribe")
			globalFile := filepath.Join(engine.claudeDir, instructionFileName)
			writeUserSetupFile(t, globalFile, "global rules")
			writePluginInstalls(t, engine.claudeDir, []pluginInstall{{ID: "scribe@market", Scope: "user", Root: plugin}})
			writeUserSetupFile(t, filepath.Join(plugin, "hooks", "hooks.json"), sessionStartHooksJSON("", 0, "emit"))
			writeSkillFile(t, plugin, "prose", "Write tersely.")
			writeSkillFile(t, engine.claudeDir, "mine", "The user's own.")
			if !tt.noRepository {
				writeUserSetupFile(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main\n")
				for _, dir := range []string{"objects", "refs"} {
					if err := os.MkdirAll(filepath.Join(root, ".git", dir), 0o755); err != nil {
						t.Fatalf("MkdirAll: %v", err)
					}
				}
			}
			writeUserSetupFile(t, filepath.Join(anchor, instructionFileName), "repository rules")
			local := heddleengine.Marker + "\nfile entry text\n"
			if tt.unmarked {
				local = "file entry text\n"
			}
			writeUserSetupFile(t, filepath.Join(anchor, "CLAUDE.local.md"), local)
			writeUserSetupFile(t, configengine.ConfigFile(anchor, "agents"), "efforts:\n  default: high\n")
			agents, err := agentconfig.Load(configengine.Dirs{Anchor: anchor})
			if err != nil {
				t.Fatalf("agentconfig.Load() error: %v", err)
			}
			cfg := tt.cfg
			cfg.Agents = agents
			spec := tt.spec
			spec.Prompt = "p"
			runDir := t.TempDir()
			manifestPath := filepath.Join(runDir, shuttleengine.ManifestFileName)
			if tt.blocked {
				if err := os.Mkdir(manifestPath, 0o755); err != nil {
					t.Fatalf("Mkdir: %v", err)
				}
			}

			_, err = engine.Prepare(runDir, spec, cfg)
			if tt.blocked {
				if err == nil || !strings.Contains(err.Error(), manifestPath) {
					t.Errorf("Prepare() error = %v; want one naming %s", err, manifestPath)
				}
				return
			}
			if err != nil {
				t.Fatalf("Prepare() error: %v", err)
			}

			manifest, found, err := shuttleengine.ReadManifest(runDir)
			if err != nil || !found {
				t.Fatalf("ReadManifest() = found %v, %v; want the record", found, err)
			}
			items := map[manifestID]shuttleengine.ManifestItem{}
			for _, item := range manifest.Items {
				items[manifestID{item.Channel, item.Key}] = item
			}
			for _, id := range tt.want {
				if _, ok := items[id]; !ok {
					t.Errorf("manifest has no item %v; items %+v", id, manifest.Items)
				}
			}
			for _, id := range tt.absent {
				if item, ok := items[id]; ok {
					t.Errorf("manifest holds %+v; want no item %v", item, id)
				}
			}
			if tt.sources != nil {
				var sources []string
				for id := range items {
					if id.channel == shuttleengine.ChannelInstructionSource {
						sources = append(sources, id.key)
					}
				}
				slices.Sort(sources)
				if !slices.Equal(sources, tt.sources) {
					t.Errorf("instruction sources = %q; want %q", sources, tt.sources)
				}
			}
			if got := items[manifestID{shuttleengine.ChannelSettings, "settings.json"}].Engine; got != "claude" {
				t.Errorf("settings item engine = %q; want claude", got)
			}
			if len(manifest.Verdict) != 0 {
				t.Errorf("Verdict = %+v; want none", manifest.Verdict)
			}
			if got := items[forkDeny].Engine; got != "" {
				t.Errorf("fork deny engine = %q; want it compared", got)
			}
			if tt.name != "AutonomousWithSkills" {
				return
			}
			if got := items[passage].Engine; got != "claude" {
				t.Errorf("passage engine = %q; want claude", got)
			}
			for _, id := range []manifestID{
				{shuttleengine.ChannelInstructionSource, globalFile},
				{shuttleengine.ChannelInstructionSource, "CLAUDE.md"},
				{shuttleengine.ChannelPluginContext, "scribe@market/emit"},
			} {
				if got := items[id].Delivery; got != shuttleengine.DeliveryNative {
					t.Errorf("item %v delivery = %q; want native", id, got)
				}
			}
		})
	}
}
