// manifest_test.go covers the launch manifest Prepare writes: its items by channel and key.

package codexengine

import (
	"path/filepath"
	"reflect"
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
// The engine is anchored in a folder of the worktree.
// The root's CLAUDE.md sits beside an AGENTS.md, so only a pointer names it, and the folder's own is one Codex reads.
// It installs the process-wide passage reader, so it does not run in parallel.
func TestPrepare_WritesTheManifest(t *testing.T) {
	tiergate.Require(t, 0)

	guard := func(key string) manifestID { return manifestID{shuttleengine.ChannelGuard, key} }
	var unswitched, switched []manifestID
	for _, row := range shellguard.Rows(foregroundPhrase, nil) {
		if row.Switch == shellguard.SwitchNone {
			unswitched = append(unswitched, guard(row.Name))
		} else {
			switched = append(switched, guard(row.Name))
		}
	}
	const instructionFile = "/home/user/.claude/CLAUDE.md"
	questionDeny := guard("question-deny")
	nudge := manifestID{shuttleengine.ChannelBatchingNudge, "batching-nudge"}
	passage := manifestID{shuttleengine.ChannelStandingPassage, "one"}
	fileEntry := manifestID{shuttleengine.ChannelInstructionSource, "heddle-file/entry"}
	deliveredContext := manifestID{shuttleengine.ChannelPluginContext, "p@m/start.sh"}
	omittedContext := manifestID{shuttleengine.ChannelPluginContext, "p@m/broken.sh"}

	tests := []struct {
		name string
		spec shuttleengine.Spec
		cfg  shuttleengine.Config
		// codexExtra is appended to the hub's codex.yaml.
		codexExtra string
		// unmarked writes the AGENTS.override.md without heddle's marker.
		unmarked bool
		// blocked puts a directory where the manifest belongs, so Prepare refuses the launch.
		blocked bool
		want    []manifestID
		absent  []manifestID
	}{
		{
			name: "AutonomousWithSkills",
			spec: shuttleengine.Spec{ConfigRole: agentconfig.RoleDarn, Skills: []string{"scribe:prose", "scribe:absent"}},
			want: append([]manifestID{
				{shuttleengine.ChannelPromptEngine, "prompt-engine"},
				questionDeny,
				{shuttleengine.ChannelSkillLoad, "scribe:prose"},
				{shuttleengine.ChannelNotice, "deny-notice"},
				{shuttleengine.ChannelNotice, "creel-trust"},
				{shuttleengine.ChannelNotice, "subagent-passage"},
				{shuttleengine.ChannelInstructionSource, instructionFile},
				{shuttleengine.ChannelInstructionSource, "CLAUDE.md"},
				{shuttleengine.ChannelInstructionSource, "sub/CLAUDE.md"},
				{shuttleengine.ChannelSkillListing, "scribe:prose"},
				{shuttleengine.ChannelSkillListing, "mine"},
				passage,
				fileEntry,
				deliveredContext,
				omittedContext,
			}, unswitched...),
			absent: append([]manifestID{{shuttleengine.ChannelSkillLoad, "scribe:absent"}}, switched...),
		},
		{name: "Interactive", spec: shuttleengine.Spec{Interactive: true}, absent: []manifestID{questionDeny}},
		{
			name: "SwitchedGuards",
			spec: shuttleengine.Spec{DenyPublish: true},
			cfg:  shuttleengine.Config{DenyPython: true},
			want: switched,
		},
		{name: "BatchingNudgeOn", codexExtra: "batching_nudge:\n  enabled: true\n", want: []manifestID{nudge}},
		{name: "BatchingNudgeOff", codexExtra: "batching_nudge:\n  enabled: false\n", absent: []manifestID{nudge}},
		{name: "UnmarkedOverride", unmarked: true, absent: []manifestID{fileEntry}},
		{name: "UnwritableManifest", blocked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(shuttleengine.InstallPassageReader(func(string, string, string) (shuttleengine.Standing, error) {
				return shuttleengine.Standing{
					Passages:    []shuttleengine.Passage{{Slug: "one", Text: "passage 'one' with \"quotes\"", Engine: engineName}},
					FileEntries: []shuttleengine.Passage{{Slug: "entry", Text: "file entry text"}},
				}, nil
			}))
			repo := newRepoFixture(t)
			root, _ := repo.addWorktree(t, "wt")
			anchor := filepath.Join(root, "sub")
			mkdirAll(t, anchor)
			writeWritableRoots(t, anchor, "")
			writeFile(t, filepath.Join(root, agentsFile), "agents rules")
			writeFile(t, filepath.Join(root, instructionFallbackFile), "root rules")
			writeFile(t, filepath.Join(anchor, instructionFallbackFile), "folder rules")
			override := heddleengine.Marker + "\nfile entry text\n"
			if tt.unmarked {
				override = "file entry text\n"
			}
			writeFile(t, filepath.Join(anchor, agentsOverrideFile), override)

			skillRoot := t.TempDir()
			skillFile := filepath.Join(skillRoot, "market", "scribe", "1.0", skillsDirName, "prose", skillFileName)
			mkdirAll(t, filepath.Dir(skillFile))
			writeFile(t, skillFile, "write tersely")
			engine, _ := newEngine(anchor)
			engine.dirs.Board = t.TempDir()
			repo.writeCodexConfig(t, configengine.ConfigFile(engine.dirs.Board, "codex"), "skill_roots: ["+skillRoot+"]\n"+tt.codexExtra)
			engine.userSetup = &fakeUserSetupSource{setup: shuttleengine.UserSetup{
				InstructionFiles: []shuttleengine.InstructionItem{{Name: instructionFile, Text: "global rules"}},
				SkillListing:     "listing\n- scribe:prose: Write tersely.\n- mine: The user's own.",
				ListedSkills:     []string{"scribe:prose", "mine"},
				PluginContexts:   []shuttleengine.InstructionItem{{Name: "plugin p@m hook", Text: "plugin context", Plugin: "p@m", Hook: "start.sh"}},
				Omitted:          []shuttleengine.OmittedHook{{Name: "plugin p@m hook broken.sh", Reason: "exit status 3", Plugin: "p@m", Hook: "broken.sh"}},
			}}
			writeFile(t, configengine.ConfigFile(anchor, "agents"), "efforts:\n  default: high\n")
			agents, err := agentconfig.Load(configengine.Dirs{Anchor: anchor})
			if err != nil {
				t.Fatalf("agentconfig.Load() error: %v", err)
			}
			cfg := tt.cfg
			cfg.Agents = agents
			spec := tt.spec
			spec.Prompt, spec.PromptEngine = "p", engineName
			runDir := t.TempDir()
			manifestPath := filepath.Join(runDir, shuttleengine.ManifestFileName)
			if tt.blocked {
				mkdirAll(t, manifestPath)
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
			for key, detail := range map[string]string{"sandbox": sandboxWorkspaceWrite, "developer_instructions": ""} {
				item := items[manifestID{shuttleengine.ChannelSettings, key}]
				if item.Engine != "codex" || detail != "" && item.Detail != detail {
					t.Errorf("settings item %s = %+v; want engine codex and detail %q", key, item, detail)
				}
			}
			wantVerdict := []shuttleengine.ManifestItem{{
				Channel: shuttleengine.ChannelPluginContext, Key: "p@m/broken.sh", Delivery: shuttleengine.DeliveryOmitted, Reason: "exit status 3",
			}}
			if !reflect.DeepEqual(manifest.Verdict, wantVerdict) {
				t.Errorf("Verdict = %+v; want %+v", manifest.Verdict, wantVerdict)
			}
			if tt.name != "AutonomousWithSkills" {
				return
			}
			if got := items[passage].Engine; got != "codex" {
				t.Errorf("passage engine = %q; want codex", got)
			}
			for _, id := range []manifestID{
				{shuttleengine.ChannelInstructionSource, "CLAUDE.md"},
				{shuttleengine.ChannelInstructionSource, "sub/CLAUDE.md"},
				deliveredContext,
			} {
				if got := items[id].Delivery; got != shuttleengine.DeliveryDelivered {
					t.Errorf("item %v delivery = %q; want delivered", id, got)
				}
			}
		})
	}
}
