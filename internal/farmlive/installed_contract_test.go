// installed_contract_test.go checks the installed-plugins recording against the record Claude Code writes.

package farmlive_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/testkit/netkit"
)

func TestTheInstalledPluginsRecordingMatchesClaudeCode(t *testing.T) {
	tiergate.Require(t, 3)
	t.Parallel()
	claude := llmkit.Claude(t, "LYM_SHUTTLE_CLAUDE")
	ref, _ := netkit.Plugin(t, "unused")

	marketplace := t.TempDir()
	for path, content := range map[string]string{
		".claude-plugin/marketplace.json": `{"name":"` + ref.Marketplace + `","owner":{"name":"test"},` +
			`"plugins":[{"name":"` + ref.Name + `","version":"` + ref.Version + `","source":"./plugins/` + ref.Name + `"}]}`,
		"plugins/" + ref.Name + "/.claude-plugin/plugin.json": `{"name":"` + ref.Name + `","version":"` + ref.Version + `"}`,
	} {
		file := filepath.Join(marketplace, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	home := t.TempDir()
	for _, args := range [][]string{
		{"plugin", "marketplace", "add", marketplace},
		{"plugin", "install", ref.Name + "@" + ref.Marketplace},
	} {
		cmd := execkit.Command(claude, args...)
		cmd.Env = append(os.Environ(), "HOME="+home, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"))
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("claude %v error = %v, output %s", args, err, output)
		}
	}
	recorded := t.TempDir()
	netkit.RecordPlugin(t, recorded)

	for name, dir := range map[string]string{"ClaudeCodesOwnRecord": home, "TheRecording": recorded} {
		if installed, err := lymrelease.PluginInstalled(dir, ref); err != nil || !installed {
			t.Errorf("PluginInstalled(%s, %+v) = %v, %v; want true", name, ref, installed, err)
		}
	}
}
