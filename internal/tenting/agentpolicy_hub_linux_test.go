// agentpolicy_hub_linux_test.go starts a check under lym's shipped agent policy from a task worktree of a real hub.
// It pins what that start reads and writes in the hub's other worktrees.

package tenting_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAgentPolicy_ATaskSessionReadsTheHubAndWritesNoOtherWorktree is not parallel:
// it sets HOME, XDG_STATE_HOME and PATH, which are process-wide.
// Claude Code started in a linked worktree reads the main checkout's .claude/settings.local.json,
// so a start that cannot read it stops at a settings error.
func TestAgentPolicy_ATaskSessionReadsTheHubAndWritesNoOtherWorktree(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const task, sibling = "task", "sibling"
	hubforge.AddPair(t, h, task)
	hubforge.AddPair(t, h, sibling)
	worktree, records, bolt := h.PairCodeWorktree(task), h.PairRecordsSibling(task), h.BoardDir()
	primeSettings := filepath.Join(h.PrimeWorktree(), ".claude", "settings.local.json")
	siblingFile := filepath.Join(h.PairCodeWorktree(sibling), "notes.txt")
	writeTestFile(t, primeSettings, "{}\n")
	writeTestFile(t, siblingFile, "notes\n")

	// The build of tenter needs the real HOME, so it comes before the test's own.
	tenterPath := lymbin.InstallTenter(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("LYM_STATE_HOME", "")
	t.Setenv(tenting.InsideEnv, "")
	t.Setenv(tenting.GitShimDirEnv, "")
	account := filepath.Join(home, ".claude-account1")
	writeTestFile(t, filepath.Join(account, ".credentials.json"), `{"claudeAiOauth": {"accessToken": "fixture"}}`)
	// The policy's read_only entries refuse a start where any of these is missing.
	gatePool := gateslot.Pool{Dir: gateslot.Dir(bolt)}
	for _, dir := range []string{
		configengine.ConfigDir(bolt), configengine.ScratchDir(bolt), gatePool.PrebuiltDir(),
		filepath.Join(bolt, lymdirs.DotLymDirName, lymdirs.FarmDirName),
		filepath.Join(home, ".local", "state", "tenter"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	shipped, err := os.ReadFile(agentPolicyPath)
	if err != nil {
		t.Fatalf("read %s: %v", agentPolicyPath, err)
	}
	configDir := tenting.ConfigDirOf(bolt)
	writeTestFile(t, filepath.Join(configDir, tenting.GrantsFileName), string(shipped))
	lymbin.ApproveTenter(t, tenterPath, configDir)

	accountDir := func() (string, error) { return account, nil }
	confinement, err := tenting.ForAgentUnder(tenterPath, bolt, worktree, records, worktree, accountDir, t.TempDir(), home)
	if err != nil {
		t.Fatalf("ForAgent() = %v", err)
	}
	if hub := confinement.Values[tenting.PlaceholderHubDir]; hub != h.Path {
		t.Fatalf("ForAgent() fills %s with %q; want the hub %q", tenting.PlaceholderHubDir, hub, h.Path)
	}

	paths := []string{primeSettings, siblingFile}
	got, err := confinement.Check(worktree, paths, paths)

	if err != nil {
		t.Fatalf("Check() = %v", err)
	}
	if strings.Contains(got.NotEnforced, "namespaces") || strings.Contains(got.NotEnforced, "landlock") {
		t.Skipf("tenter does not enforce here: %s", got.NotEnforced)
	}
	if !slices.Equal(got.Readable, paths) {
		t.Errorf("Check().Readable = %q; want %q", got.Readable, paths)
	}
	if len(got.Writable) > 0 {
		t.Errorf("Check().Writable = %q; want none", got.Writable)
	}
}

// writeTestFile writes content to path, creating its directory first.
func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
