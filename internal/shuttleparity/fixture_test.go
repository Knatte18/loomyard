// fixture_test.go builds the worktree, hub config and Claude setup the per-seat comparison launches over.

package shuttleparity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
)

// The names of the fixture's plugin cache and its entries.
const (
	fixtureMarketplace = "market"
	fixtureVersion     = "1.0.0"
	fixtureHookPlugin  = "hooked"
	fileEntryText      = "the rules of the shared instruction file entry"
)

// parityFixture is a hub worktree with a Claude setup, over which a seat is launched on each engine.
type parityFixture struct {
	env SeatEnv
	cfg shuttleengine.Config

	claudeDir string
	skillRoot string
	// plugins maps each installed plugin id to its install directory.
	plugins map[string]string
}

// writeFiles writes each path of files with its content, making the directories.
func writeFiles(t *testing.T, files map[string]string) {
	t.Helper()
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
}

// newParityFixture writes the fixture and installs its passage reader.
// The anchor is a folder of the worktree, whose own CLAUDE.md Codex reads itself.
// The root's CLAUDE.md sits beside an AGENTS.md, so only a pointer delivers it to Codex.
// The hub's gate config refuses one raw command, so both engines install the guard of the refuse list.
// It sets CLAUDE_CONFIG_DIR and HOME and the process passage reader, so a test that calls it does not run in parallel.
func newParityFixture(t *testing.T) *parityFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	location := &lymcwd.Location{HubPath: filepath.Join(base, "hub"), WorktreeName: "worktree", AnchorRel: "sub"}
	root, anchor := location.WorktreePath(), location.AnchorPath()
	board := filepath.Join(location.HubPath, "bolt")
	dirs := configengine.Dirs{Anchor: anchor, Board: board}
	lymHome, operatorHome := filepath.Join(base, "lym-home"), filepath.Join(base, "operator-home")
	fx := &parityFixture{
		claudeDir: filepath.Join(base, "claude-config"),
		skillRoot: filepath.Join(base, "skill-cache"),
	}
	hookPluginDir := filepath.Join(fx.claudeDir, "installs", fixtureHookPlugin)
	fx.plugins = map[string]string{fixtureHookPlugin + "@" + fixtureMarketplace: hookPluginDir}

	instructionFile := heddleengine.Marker + "\n" + fileEntryText + "\n"
	files := map[string]string{
		filepath.Join(root, ".git", "HEAD"):                     "ref: refs/heads/stand-in\n",
		filepath.Join(root, ".git", "objects", ".placeholder"):  "",
		filepath.Join(root, ".git", "refs", ".placeholder"):     "",
		filepath.Join(root, "AGENTS.md"):                        "the agent rules of the repository",
		filepath.Join(root, "CLAUDE.md"):                        "the root rules of the repository",
		filepath.Join(anchor, "CLAUDE.md"):                      "the folder rules of the repository",
		configengine.ConfigFile(board, "gate"):                  configengine.SparseBaseHeader + "refuse_raw: [go test]\n",
		filepath.Join(anchor, "CLAUDE.local.md"):                instructionFile,
		filepath.Join(anchor, "AGENTS.override.md"):             instructionFile,
		filepath.Join(operatorHome, "auth.json"):                "{}",
		filepath.Join(operatorHome, "sessions", ".placeholder"): "",
		filepath.Join(fx.claudeDir, "CLAUDE.md"):                "the global rules of the operator",
		filepath.Join(hookPluginDir, "hooks", "hooks.json"):     `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"the-plugin-hook"}]}]}}`,
		configengine.ConfigFile(anchor, "codex"):                "sandbox_mode: auto\nwritable_roots: []\nskill_roots: [" + fx.skillRoot + "]\n",
		configengine.LocalFile(anchor, "codex"):                 "home: " + lymHome + "\noperator_home: " + operatorHome + "\n",
		configengine.ConfigFile(anchor, "claude"):               "session_scope:\n  enabled: false\n",
		configengine.ConfigFile(board, "language"):              "skills: [lang:coding]\n",
	}
	for _, module := range []string{"darn", "drift", "landing", "loom", "tapestry"} {
		files[configengine.ConfigFile(board, module)] = configengine.SparseBaseHeader
	}
	writeFiles(t, files)
	fx.writePlugins(t)
	t.Setenv("CLAUDE_CONFIG_DIR", fx.claudeDir)
	t.Setenv("HOME", base)

	t.Cleanup(shuttleengine.InstallPassageReader(func(_, engine, _ string) (shuttleengine.Standing, error) {
		return shuttleengine.Standing{
			Passages: []shuttleengine.Passage{
				{Slug: "shared-passage", Text: "the shared standing passage"},
				{Slug: engine + "-passage", Text: "the standing passage of one engine", Engine: engine},
			},
			FileEntries: []shuttleengine.Passage{{Slug: "shared-entry", Text: fileEntryText}},
		}, nil
	}))

	fx.cfg, err = shuttleengine.LoadConfig(dirs, "shuttle")
	if err != nil {
		t.Fatalf("LoadConfig() error: %v", err)
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		t.Fatalf("LoadRegistry() error: %v", err)
	}
	stencilsDir := stencilkit.Seed(t)
	fx.env = SeatEnv{
		StencilsDir: stencilsDir,
		SpecsDir:    filepath.Join(base, "specs"),
		Dir:         filepath.Join(base, "stand-ins"),
		Registry:    registry,
		Location:    location,
		Dirs:        dirs,
		Shortname:   "ly",
		Slug:        "stand-in",
		ParentName:  "ly:orch",
	}
	return fx
}

// writePlugins writes the Claude config directory's list of installed plugins.
func (fx *parityFixture) writePlugins(t *testing.T) {
	t.Helper()
	installed := map[string]any{}
	for id, dir := range fx.plugins {
		installed[id] = []map[string]string{{"scope": "user", "installPath": dir}}
	}
	data, err := json.Marshal(map[string]any{"plugins": installed})
	if err != nil {
		t.Fatalf("marshal the installed plugins: %v", err)
	}
	writeFiles(t, map[string]string{filepath.Join(fx.claudeDir, "plugins", "installed_plugins.json"): string(data)})
}

// addSpecSkills adds every skill the launches of specs load, a config role's own skills included.
func (fx *parityFixture) addSpecSkills(t *testing.T, specs []map[string]shuttleengine.Spec) {
	t.Helper()
	var skills []string
	for _, byEngine := range specs {
		for _, spec := range byEngine {
			named := spec.Skills
			if spec.ConfigRole != "" {
				var err error
				if named, err = fx.cfg.Agents.Skills(spec.ConfigRole, spec.Skills); err != nil {
					t.Fatalf("Skills(%q) error: %v", spec.ConfigRole, err)
				}
			}
			skills = append(skills, named...)
		}
	}
	slices.Sort(skills)
	fx.addSkills(t, slices.Compact(skills))
}

// addSkills writes each skill, named `<plugin>:<name>`, where each engine looks one up.
// Codex reads the plugin cache under its skill root, and Claude the installed plugins of its config directory.
func (fx *parityFixture) addSkills(t *testing.T, skills []string) {
	t.Helper()
	files := map[string]string{}
	for _, skill := range skills {
		plugin, name, ok := strings.Cut(skill, ":")
		if !ok {
			t.Fatalf("skill %q names no plugin, so Codex would list no skill load for it", skill)
		}
		id := plugin + "@" + fixtureMarketplace
		if _, installed := fx.plugins[id]; !installed {
			fx.plugins[id] = filepath.Join(fx.claudeDir, "installs", plugin)
		}
		files[filepath.Join(fx.skillRoot, fixtureMarketplace, plugin, fixtureVersion, "skills", name, "SKILL.md")] = "the skill " + skill
		files[filepath.Join(fx.plugins[id], "skills", name, "SKILL.md")] = "the skill " + skill
	}
	writeFiles(t, files)
	fx.writePlugins(t)
}
