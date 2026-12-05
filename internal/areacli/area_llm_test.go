//go:build linux

// area_llm_test.go runs real Claude Code and Codex sessions in an area and checks where each engine keeps its files.
// It is run by hand, with a login of each engine named by an environment variable.

package areacli_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/llmkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The variables that name the logins the sessions run under.
const (
	// claudeCredentialsEnv names the `.credentials.json` of a logged-in Claude Code config directory.
	claudeCredentialsEnv = "AREACLI_CLAUDE_CREDENTIALS"
	// codexAuthEnv names the `auth.json` of a logged-in Codex home.
	codexAuthEnv = "AREACLI_CODEX_AUTH"
)

// loginFile reads the login file the variable name names, and skips the test when the variable is unset.
func loginFile(t *testing.T, name string) string {
	t.Helper()
	path := os.Getenv(name)
	if path == "" {
		t.Skipf("%s is unset; it names the login file the area's sessions run under", name)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// agentRun runs one autonomous agent on model from a pane, and answers its session id once the run is done.
func (r *areaRig) agentRun(t *testing.T, model, outputFile string) string {
	t.Helper()
	output, code := r.pane(t, "'"+r.lym+"' shuttle run --model "+model+" --timeout 80s --output-file "+outputFile+
		" --prompt 'Write the word ok to the file "+outputFile+" in the working directory, then stop.'")
	var answer struct {
		Outcome   string `json:"outcome"`
		SessionID string `json:"sessionId"`
	}
	lines := strings.Split(output, "\n")
	if code != 0 || json.Unmarshal([]byte(lines[len(lines)-1]), &answer) != nil || answer.Outcome != "done" {
		t.Fatalf("lym shuttle run --model %s exited %d: %s; want the outcome done", model, code, output)
	}
	return answer.SessionID
}

func TestAreaEngineSessions(t *testing.T) {
	tiergate.Require(t, 3)
	if abi, err := areaengine.LandlockABI(); areaengine.CheckKernel(abi, err) != nil {
		t.Skipf("an area needs Landlock ABI 9, and this kernel answers ABI %d (%v)", abi, err)
	}
	if out, err := exec.Command("busctl", "--user", "status").CombinedOutput(); err != nil {
		t.Skipf("an area needs the user bus, which busctl --user cannot reach: %v: %.200s", err, out)
	}
	claude := llmkit.Claude(t, "LYM_REED_CLAUDE")
	claudeLogin, codexLogin := loginFile(t, claudeCredentialsEnv), loginFile(t, codexAuthEnv)
	rig := newAreaRig(t)
	hub, prime := rig.hub.Path, rig.hub.PrimeWorktree()
	base := filepath.Dir(filepath.Dir(rig.lym))
	hostSetup := filepath.Join(rig.home, ".claude")
	operatorCodex := filepath.Join(rig.home, ".codex")
	mkdirAll(t, operatorCodex)
	market := filepath.Join(base, "market")
	writeFile(t, filepath.Join(market, ".claude-plugin", "marketplace.json"),
		`{"name":"areamarket","owner":{"name":"test"},"plugins":[{"name":"demo","source":"./demo"}]}`)
	writeFile(t, filepath.Join(market, "demo", ".claude-plugin", "plugin.json"), `{"name":"demo","version":"1.0.0"}`)
	rig.nameMarketplaces(t, market)
	// The host directories hold placeholder logins, which count each account as logged in and which no session reads.
	writeFile(t, filepath.Join(hostSetup, ".credentials.json"), "{}")
	for _, number := range []string{"1", "2"} {
		rig.mustRun(t, prime, "claude", "account", "register", number)
	}
	// Account 1 becomes the default account once its directory resolves to the default one.
	first := filepath.Join(rig.home, ".claude-account1")
	if err := os.RemoveAll(first); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(hostSetup, first); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(rig.home, ".claude-account2", ".credentials.json"), "{}")

	rig.mustRun(t, prime, "area", "init")
	file := rig.areaFile(t)
	registry := filepath.Join(rig.userStateDir(), lymdirs.ClaudeRegistryDirName)
	file.Write = append(file.Write, registry)
	rig.writeAreaFile(t, file)
	rig.enableArea(t)
	t.Cleanup(func() { rig.run(t, prime, "area", "stop") })
	areaDir := areaengine.HubAreaDir(hub)
	for _, name := range []string{"claude", "claude-2"} {
		writeFile(t, filepath.Join(areaDir, name, ".credentials.json"), claudeLogin)
		writeFile(t, filepath.Join(areaDir, name, ".claude.json"), `{"hasCompletedOnboarding":true}`)
	}
	writeFile(t, filepath.Join(areaDir, "codex", "auth.json"), codexLogin)
	rig.mustRun(t, prime, "area", "start")
	client, err := areaengine.Dial(rig.areaStateDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbBoot, Worktree: prime, Timeout: areaWait}); err != nil || !answer.OK {
		t.Fatalf("boot of the prime = %+v, %v", answer, err)
	}

	for _, account := range []struct{ setting, dir string }{{"A", "claude"}, {"B", "claude-2"}} {
		if output, code := rig.pane(t, "'"+rig.lym+"' config beam --set account="+account.setting); code != 0 {
			t.Fatalf("set the account %s: %d, %s", account.setting, code, output)
		}
		session := rig.agentRun(t, "sonnet", "claude-"+account.setting+".txt")
		transcripts, err := filepath.Glob(filepath.Join(areaDir, account.dir, "projects", "*", session+".jsonl"))
		if err != nil || len(transcripts) != 1 {
			t.Fatalf("transcripts of session %s under %s = %v, %v; want one", session, account.dir, transcripts, err)
		}
		if read := rig.probes(t, "sessions", "claude", prime); !strings.Contains(read, transcripts[0]) {
			t.Errorf("the transcript reader finds %s; want %s", read, transcripts[0])
		}
	}
	rig.wantProbe(t, "EACCES", "write", filepath.Join(hostSetup, "probe"))

	configured := "CLAUDE_CONFIG_DIR='" + filepath.Join(areaDir, "claude") + "' '" + claude + "' plugin "
	if output, code := rig.pane(t, configured+"marketplace add '"+market+"' && "+configured+"install demo@areamarket"); code != 0 {
		t.Fatalf("install the plugin: %d, %s", code, output)
	}
	installed, err := os.ReadFile(filepath.Join(areaDir, "claude", "plugins", "installed_plugins.json"))
	if err != nil || !strings.Contains(string(installed), "demo@areamarket") {
		t.Errorf("the area's installed plugins = %s, %v; want demo@areamarket", installed, err)
	}

	rig.agentRun(t, "luna", "codex.txt")
	rollouts, err := filepath.Glob(filepath.Join(areaDir, "codex", "sessions", "*", "*", "*", "rollout-*.jsonl"))
	if err != nil || len(rollouts) == 0 {
		t.Errorf("rollouts under the area's Codex home = %v, %v; want the session's", rollouts, err)
	}
	if info, err := os.Lstat(filepath.Join(areaDir, "codex", "auth.json")); err != nil || !info.Mode().IsRegular() {
		t.Errorf("the area's Codex login = %v, %v; want a file of its own", info, err)
	}
	if entries, err := os.ReadDir(operatorCodex); err != nil || len(entries) != 0 {
		t.Errorf("the operator's Codex home holds %v, %v; want nothing", entries, err)
	}
}
