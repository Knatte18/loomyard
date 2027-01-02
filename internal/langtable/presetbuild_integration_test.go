// presetbuild_integration_test.go runs the install step of the typescript preset's build with the real npm, offline.

package langtable_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// typescriptInstallStep returns the typescript preset's build command up to its type check.
func typescriptInstallStep(t *testing.T) string {
	t.Helper()
	row, _ := langtable.Shipped().Lookup("typescript")
	for _, module := range row.Preset {
		for _, setting := range module.Settings {
			if module.Module != "gate" || setting.Key != "languages.typescript.build" {
				continue
			}
			var build struct {
				Command string `yaml:"command"`
			}
			if err := yaml.Unmarshal([]byte(setting.Value), &build); err != nil {
				t.Fatalf("read the preset's build: %v", err)
			}
			install, _, found := strings.Cut(build.Command, " && if npx tsc")
			if !found {
				t.Fatalf("the preset's build %q holds no type check after the install", build.Command)
			}
			return install
		}
	}
	t.Fatal("the typescript preset names no build")
	return ""
}

//lym:watch internal/langtable/*
func TestTypeScriptPresetInstallsAgainOnlyWhenAManifestChanged(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm is not on PATH")
	}
	root := t.TempDir()
	env := append(os.Environ(), "npm_config_cache="+t.TempDir(), "npm_config_offline=true",
		"npm_config_audit=false", "npm_config_fund=false", "npm_config_update_notifier=false")
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(command string) (string, error) {
		cmd := execkit.Command("sh", "-c", command)
		cmd.Dir, cmd.Env = root, env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	install := typescriptInstallStep(t)
	write("package.json", `{"name": "app", "version": "1.0.0", "private": true, "workspaces": ["packages/*"]}`)
	write("packages/a/package.json", `{"name": "a", "version": "1.0.0"}`)
	for _, command := range []string{"npm install --package-lock-only", install} {
		if out, err := run(command); err != nil {
			t.Fatalf("%s: %v\n%s", command, err, out)
		}
	}

	// npm ci removes node_modules, and this file with it.
	write("node_modules/kept", "")
	if out, err := run(install); err != nil {
		t.Fatalf("the install step over an unchanged workspace: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules", "kept")); err != nil {
		t.Errorf("the install step replaced the node_modules of an unchanged workspace: %v", err)
	}

	write("packages/a/package.json", `{"name": "a", "version": "1.0.0", "dependencies": {"is-number": "7.0.0"}}`)
	if out, err := run(install); err == nil {
		t.Errorf("the install step passed with packages/a/package.json out of step with the lock; want npm ci to refuse it\n%s", out)
	}
}
