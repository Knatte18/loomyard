// manifest_test.go pins what `lym shuttle manifest` prints and exits with for each kind of report,
// and how its engines prepare a launch.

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
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleparity"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReportEngines_RunNoHookAndNoProbe pins that a report's Codex launch lists a plugin hook as not run
// and takes the configured sandbox mode unprobed.
// It sets CLAUDE_CONFIG_DIR and HOME, so it does not run in parallel.
func TestReportEngines_RunNoHookAndNoProbe(t *testing.T) {
	tiergate.Require(t, 0)

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	anchor, configDir := filepath.Join(base, "worktree"), filepath.Join(base, "claude-config")
	lymHome, operatorHome := filepath.Join(base, "lym-home"), filepath.Join(base, "operator-home")
	pluginRoot := filepath.Join(configDir, "plugins", "p")
	for path, content := range map[string]string{
		filepath.Join(anchor, ".git", "HEAD"):                         "ref: refs/heads/main\n",
		filepath.Join(anchor, ".git", "objects", ".placeholder"):      "",
		filepath.Join(anchor, ".git", "refs", ".placeholder"):         "",
		filepath.Join(operatorHome, "auth.json"):                      "{}",
		filepath.Join(operatorHome, "sessions", ".placeholder"):       "",
		configengine.ConfigFile(anchor, "codex"):                      "sandbox_mode: auto\nwritable_roots: []\n",
		configengine.LocalFile(anchor, "codex"):                       "home: " + lymHome + "\noperator_home: " + operatorHome + "\n",
		configengine.ConfigFile(anchor, "claude"):                     "session_scope:\n  enabled: false\n",
		filepath.Join(configDir, "plugins", "installed_plugins.json"): `{"plugins":{"p@m":[{"scope":"user","installPath":"` + pluginRoot + `"}]}}`,
		filepath.Join(pluginRoot, "hooks", "hooks.json"):              `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"the-plugin-hook"}]}]}}`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", configDir)
	t.Setenv("HOME", base)

	engines, err := reportEngines(shuttleengine.Config{Engine: "claude"}, configengine.Dirs{Anchor: anchor})
	if err != nil {
		t.Fatalf("reportEngines() error: %v", err)
	}
	engine, err := engines.Lookup("codex")
	if err != nil {
		t.Fatalf("Lookup(codex) error: %v", err)
	}
	runDir := t.TempDir()
	if _, err := engine.Prepare(runDir, shuttleengine.Spec{Prompt: "p", PromptEngine: "codex"}, shuttleengine.Config{}); err != nil {
		t.Fatalf("Prepare() error: %v", err)
	}
	manifest, found, err := shuttleengine.ReadManifest(runDir)
	if err != nil || !found {
		t.Fatalf("ReadManifest() = found %v, %v; want the record", found, err)
	}

	unrun := shuttleengine.ManifestItem{
		Channel:  shuttleengine.ChannelPluginContext,
		Key:      "p@m/the-plugin-hook",
		Delivery: shuttleengine.DeliveryOmitted,
		Reason:   shuttleengine.ErrHookUnrun.Error(),
	}
	if !slices.Contains(manifest.Verdict, unrun) {
		t.Errorf("Verdict = %+v; want it to hold %+v", manifest.Verdict, unrun)
	}
	sandboxed := slices.ContainsFunc(manifest.Items, func(item shuttleengine.ManifestItem) bool {
		return item.Channel == shuttleengine.ChannelSettings && item.Detail == "workspace-write"
	})
	if !sandboxed {
		t.Errorf("manifest items = %+v; want a workspace-write sandbox setting", manifest.Items)
	}
}

func TestManifestCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	manifests := map[string]shuttleengine.Manifest{
		shuttleparity.ReferenceEngine: {Engine: shuttleparity.ReferenceEngine},
		shuttleparity.ComparedEngine:  {Engine: shuttleparity.ComparedEngine},
	}
	reports := map[string]shuttleparity.ManifestReport{
		"matching": {Seat: "matching", Manifests: manifests},
		"lacking": {
			Seat:      "lacking",
			Manifests: manifests,
			Missing:   []shuttleengine.ManifestItem{{Channel: shuttleengine.ChannelStandingPassage, Key: "shared"}},
		},
		"forking": {
			Seat:      "forking",
			Manifests: manifests,
			Unmet:     map[string][]shuttleengine.Requirement{shuttleparity.ComparedEngine: {shuttleengine.RequirementForks}},
		},
	}

	tests := []struct {
		name     string
		seat     string
		wantExit int
		want     []string
	}{
		{"Matching", "matching", 0, []string{`"ok":true`, `"engine":"` + shuttleparity.ReferenceEngine + `"`, `"engine":"` + shuttleparity.ComparedEngine + `"`}},
		{"MissingItem", "lacking", 1, []string{`"ok":false`, string(shuttleengine.ChannelStandingPassage) + " shared"}},
		{"UnmetRequirement", "forking", 0, []string{`"ok":true`, "engine " + shuttleparity.ComparedEngine + " cannot start this seat, unmet: " + string(shuttleengine.RequirementForks)}},
		{"ReportError", "nobody", 1, []string{`"ok":false`, "no such seat"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := &shuttleCLI{manifestReport: func(name string) (shuttleparity.ManifestReport, error) {
				report, found := reports[name]
				if !found {
					return shuttleparity.ManifestReport{}, errors.New("no such seat")
				}
				return report, nil
			}}
			var out bytes.Buffer

			exit := clihelp.Execute(c.manifestCmd(), &out, []string{tt.seat})

			if exit != tt.wantExit {
				t.Errorf("manifest %s exit = %d; want %d; output: %s", tt.seat, exit, tt.wantExit, out.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("manifest %s output = %q; want it to hold %q", tt.seat, out.String(), want)
				}
			}
		})
	}
}
