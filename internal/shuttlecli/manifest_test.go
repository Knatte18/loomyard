// manifest_test.go covers the `manifest` verb over a stubbed manifest report.

package shuttlecli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/claudeengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine/codexengine"
	"github.com/Knatte18/loomyard/internal/shuttleparity"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// TestManifestReportOf_RefusesAHubWithNoShortname checks the refusal of a hub that records no shortname.
// The refusal names the way forward.
func TestManifestReportOf_RefusesAHubWithNoShortname(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	layout := &lymcwd.Location{HubPath: t.TempDir(), WorktreeName: "wt", AnchorRel: "."}
	_, err := manifestReportOf(layout, shuttleengine.Config{}, configengine.Dirs{Anchor: t.TempDir()}, "darn")
	if err == nil || !strings.Contains(err.Error(), "lym fabric shortname") {
		t.Errorf("manifestReportOf() error = %v; want a refusal naming `lym fabric shortname`", err)
	}
}

// TestManifestEngines_CodexPrepareRunsNoHook prepares a launch on the Codex engine of the verb's engine set.
// The fixture machine has a plugin with a session-start hook and sets codex.sandbox_mode auto.
// The manifest lists the hook unrun, so the hook did not run, and the configured workspace-write sandbox.
// It sets CLAUDE_CONFIG_DIR and HOME, so it does not run in parallel.
func TestManifestEngines_CodexPrepareRunsNoHook(t *testing.T) {
	tiergate.Require(t, 0)

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	anchor := filepath.Join(base, "worktree")
	lymHome, operatorHome, configDir := filepath.Join(base, "lym-home"), filepath.Join(base, "operator-home"), filepath.Join(base, "claude-config")
	pluginRoot := filepath.Join(configDir, "plugins", "p")
	files := map[string]string{
		filepath.Join(anchor, ".git", "HEAD"):                         "ref: refs/heads/main\n",
		filepath.Join(anchor, ".git", "objects", ".placeholder"):      "",
		filepath.Join(anchor, ".git", "refs", ".placeholder"):         "",
		filepath.Join(operatorHome, "auth.json"):                      "{}",
		filepath.Join(operatorHome, "sessions", ".placeholder"):       "",
		filepath.Join(anchor, lymdirs.LymDirName, ".placeholder"):     "",
		filepath.Join(configDir, "plugins", "installed_plugins.json"): `{"plugins":{"p@m":[{"scope":"user","installPath":"` + pluginRoot + `"}]}}`,
		filepath.Join(pluginRoot, "hooks", "hooks.json"):              `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"emit"}]}]}}`,
	}
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	dirs := configengine.Dirs{Anchor: anchor}
	settings := []struct {
		spec  configengine.Spec
		layer configengine.Layer
		pairs []yamlengine.KV
	}{
		{codexengine.ConfigSpec(), configengine.LayerWorktree, []yamlengine.KV{{Key: "sandbox_mode", Value: "auto"}, {Key: "writable_roots", Value: "[]"}}},
		{codexengine.ConfigSpec(), configengine.LayerLocal, []yamlengine.KV{{Key: "home", Value: lymHome}, {Key: "operator_home", Value: operatorHome}}},
		{claudeengine.ConfigSpec(), configengine.LayerWorktree, []yamlengine.KV{{Key: "session_scope.enabled", Value: "false"}}},
	}
	for _, setting := range settings {
		if _, err := configengine.Set(dirs, setting.spec, setting.layer, setting.pairs); err != nil {
			t.Fatalf("set the %s %s layer: %v", setting.spec.Name, setting.layer, err)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	t.Setenv("HOME", base)

	set, err := manifestEngines(shuttleengine.Config{Engine: shuttleparity.ReferenceEngine}, configengine.Dirs{Anchor: anchor})
	if err != nil {
		t.Fatalf("manifestEngines() error: %v", err)
	}
	engine, err := set.Lookup(shuttleparity.ComparedEngine)
	if err != nil {
		t.Fatalf("Lookup(%s) error: %v", shuttleparity.ComparedEngine, err)
	}
	runDir := t.TempDir()
	if _, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "p", PromptEngine: shuttleparity.ComparedEngine}, shuttleengine.Config{}); err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	manifest, found, err := shuttleengine.ReadManifest(filepath.Join(runDir, shuttleengine.ManifestFileName))
	if err != nil || !found {
		t.Fatalf("ReadManifest() = found %v, error %v; want the manifest Prepare wrote", found, err)
	}

	want := []shuttleengine.ManifestItem{
		{Channel: shuttleengine.ChannelPluginContext, Key: "p@m/emit", Delivery: shuttleengine.DeliveryOmitted, Reason: shuttleengine.ErrHookUnrun.Error()},
		{Channel: shuttleengine.ChannelSettings, Key: "sandbox-mode", Engine: shuttleparity.ComparedEngine, Delivery: shuttleengine.DeliveryDelivered, Detail: "workspace-write"},
	}
	for _, wantItem := range want {
		if !slices.Contains(manifest.Items, wantItem) {
			t.Errorf("manifest items = %+v; want one %+v", manifest.Items, wantItem)
		}
	}
}

// TestManifestCmd runs the verb over a manifestReport stub that answers each seat name its own report or error.
// It builds shuttleCLI by hand, so the verb runs no resolution of its own.
func TestManifestCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	both := func() map[string]shuttleengine.Manifest {
		manifest := shuttleengine.Manifest{Items: []shuttleengine.ManifestItem{{Channel: shuttleengine.ChannelStandingPassage, Key: "agents-prompt", Delivery: shuttleengine.DeliveryDelivered}}}
		return map[string]shuttleengine.Manifest{shuttleparity.ReferenceEngine: manifest, shuttleparity.ComparedEngine: manifest}
	}
	lacking := shuttleengine.ManifestItem{Channel: shuttleengine.ChannelGuard, Key: "shell-deny", Delivery: shuttleengine.DeliveryDelivered}
	stubError := errors.New("no seat is named other")
	reports := map[string]func() (shuttleparity.ManifestReport, error){
		"matching": func() (shuttleparity.ManifestReport, error) {
			return shuttleparity.ManifestReport{Seat: "matching", Manifests: both()}, nil
		},
		"missing": func() (shuttleparity.ManifestReport, error) {
			return shuttleparity.ManifestReport{Seat: "missing", Manifests: both(), Missing: []shuttleengine.ManifestItem{lacking}}, nil
		},
		"unrun": func() (shuttleparity.ManifestReport, error) {
			omitted := shuttleengine.ManifestItem{Channel: shuttleengine.ChannelPluginContext, Key: "p@m/emit", Delivery: shuttleengine.DeliveryOmitted, Reason: "not run"}
			manifest := shuttleengine.Manifest{Items: []shuttleengine.ManifestItem{omitted}, Verdict: []shuttleengine.ManifestItem{omitted}}
			return shuttleparity.ManifestReport{
				Seat:      "unrun",
				Manifests: map[string]shuttleengine.Manifest{shuttleparity.ReferenceEngine: {}, shuttleparity.ComparedEngine: manifest},
			}, nil
		},
		"unmet": func() (shuttleparity.ManifestReport, error) {
			return shuttleparity.ManifestReport{
				Seat: "unmet", Manifests: both(),
				Unmet: map[string][]shuttleengine.Requirement{shuttleparity.ComparedEngine: {shuttleengine.RequirementForks}},
			}, nil
		},
		"broken": func() (shuttleparity.ManifestReport, error) { return shuttleparity.ManifestReport{}, stubError },
	}

	tests := []struct {
		name     string
		seat     string
		wantExit int
		// wantOutput are the parts the printed envelope holds.
		wantOutput []string
		// wantAbsent are the parts it does not hold.
		wantAbsent []string
	}{
		{name: "MatchingSeatPrintsOkWithBothManifests", seat: "matching", wantExit: 0, wantOutput: []string{`"ok":true`, `"` + shuttleparity.ReferenceEngine + `":`, `"` + shuttleparity.ComparedEngine + `":`, `"missing":[]`}},
		{name: "MissingCodexItemFailsNamingChannelAndKey", seat: "missing", wantExit: 1, wantOutput: []string{`"ok":false`, "guard shell-deny", "way forward", `"missing":["guard shell-deny"]`}},
		{
			name: "OmittedPluginContextIsListedUnrunWithNoVerdict", seat: "unrun", wantExit: 0,
			wantOutput: []string{`"ok":true`, `"unrun":{"` + shuttleparity.ComparedEngine + `":["plugin-context p@m/emit"]}`, `"verdict":null`},
			wantAbsent: []string{`"verdict":[`},
		},
		{name: "UnmetRequirementNamesTheEngineAndPasses", seat: "unmet", wantExit: 0, wantOutput: []string{`"ok":true`, `"unmet":{"` + shuttleparity.ComparedEngine + `":["` + string(shuttleengine.RequirementForks) + `"]}`}},
		{name: "ReportErrorIsPrintedAndFails", seat: "broken", wantExit: 1, wantOutput: []string{`"ok":false`, stubError.Error()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := &shuttleCLI{manifestReport: func(name string) (shuttleparity.ManifestReport, error) { return reports[name]() }}
			var out bytes.Buffer
			exit := clihelp.Execute(c.manifestCmd(), &out, []string{tt.seat})
			if exit != tt.wantExit {
				t.Errorf("Execute(manifest %s) = %d; want %d; output: %s", tt.seat, exit, tt.wantExit, out.String())
			}
			for _, want := range tt.wantOutput {
				if !strings.Contains(out.String(), want) {
					t.Errorf("Execute(manifest %s) output %q does not contain %q", tt.seat, out.String(), want)
				}
			}
			for _, absent := range tt.wantAbsent {
				if strings.Contains(out.String(), absent) {
					t.Errorf("Execute(manifest %s) output %q contains %q; want it absent", tt.seat, out.String(), absent)
				}
			}
		})
	}
}
