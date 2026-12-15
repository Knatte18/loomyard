// agentpolicy_hub_linux_test.go starts a tented process under lym's shipped agent policy in a real hub's task worktree.
// It pins what that start reads and writes in the hub's other worktrees, and in the code store and the records store.

package tenting_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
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
	worktree := h.PairCodeWorktree(task)
	primeSettings := filepath.Join(h.PrimeWorktree(), ".claude", "settings.local.json")
	siblingFile := filepath.Join(h.PairCodeWorktree(sibling), "notes.txt")
	writeTestFile(t, primeSettings, "{}\n")
	writeTestFile(t, siblingFile, "notes\n")
	confinement := confineTaskStart(t, h, task)
	if hub := confinement.Values[tenting.PlaceholderHubDir]; hub != h.Path {
		t.Fatalf("ForAgent() fills %s with %q; want the hub %q", tenting.PlaceholderHubDir, hub, h.Path)
	}

	paths := []string{primeSettings, siblingFile}
	got, err := confinement.Check(worktree, paths, paths)

	if err != nil {
		t.Fatalf("Check() = %v", err)
	}
	skipUnenforced(t, got)
	if !slices.Equal(got.Readable, paths) {
		t.Errorf("Check().Readable = %q; want %q", got.Readable, paths)
	}
	if len(got.Writable) > 0 {
		t.Errorf("Check().Writable = %q; want none", got.Writable)
	}
}

// TestAgentPolicy_ATaskSessionWritesItsIndexAndNoRefOfEitherStore is not parallel:
// it sets HOME, XDG_STATE_HOME and PATH, which are process-wide.
// It runs the real git by its full path, past any shim, so the grants alone decide what that git writes.
func TestAgentPolicy_ATaskSessionWritesItsIndexAndNoRefOfEitherStore(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	const task, tracked, branch = "task", "tracked.txt", "tent-probe"
	hubforge.AddPair(t, h, task)
	worktree, records := h.PairCodeWorktree(task), h.PairRecordsSibling(task)
	gitkit.CommitFile(t, worktree, tracked, "tracked\n", "add a tracked file")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("LookPath(git) = %v", err)
	}
	confinement := confineTaskStart(t, h, task)
	started, err := confinement.CheckLine(worktree, "true")
	if err != nil {
		t.Fatalf("CheckLine(true) = %v", err)
	}
	skipUnenforced(t, started)

	for store, checkout := range map[string]string{"code store": worktree, "records store": records} {
		_, err = confinement.CheckLine(worktree, git+" -C "+checkout+" update-ref refs/heads/"+branch+" HEAD")

		if !errors.Is(err, tenting.ErrRefused) || !strings.Contains(err.Error(), "refs/heads/"+branch) {
			t.Errorf("CheckLine(git update-ref) in the %s = %v; want git's failure to write refs/heads/%s", store, err, branch)
		}
		if gitkit.BranchExists(t, checkout, branch) {
			t.Errorf("the %s holds the branch %s after a tented update-ref; want none", store, branch)
		}
	}

	if _, err := confinement.CheckLine(worktree, git+" rm --cached --quiet "+tracked); err != nil {
		t.Fatalf("CheckLine(git rm --cached) = %v; want the worktree's own index written", err)
	}
	if staged := gitkit.Git(t, worktree, "diff", "--cached", "--name-status"); !strings.Contains(staged, tracked) {
		t.Errorf("the staged changes after a tented git rm --cached = %q; want %s among them", staged, tracked)
	}
}

// skipUnenforced skips the test where check says tenter enforces no confinement of file access.
func skipUnenforced(t *testing.T, check tenting.Check) {
	t.Helper()
	if strings.Contains(check.NotEnforced, "namespaces") || strings.Contains(check.NotEnforced, "landlock") {
		t.Skipf("tenter does not enforce here: %s", check.NotEnforced)
	}
}

// confineTaskStart installs tenter and approves the shipped agent policy in h's Bolt checkout, under a test home.
// It answers the confinement of a start in the code worktree of the pair task.
func confineTaskStart(t *testing.T, h *hubforge.Hub, task string) tenting.Confinement {
	t.Helper()
	worktree, records, bolt := h.PairCodeWorktree(task), h.PairRecordsSibling(task), h.BoardDir()
	// The build of tenter needs the real HOME, so it comes before the test's own.
	tenterPath := lymbin.InstallTenter(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("LYM_STATE_HOME", "")
	t.Setenv(tenting.InsideEnv, "")
	t.Setenv(tenting.GitShimDirEnv, "")
	// The session's config directory holds a stand-in login, and the real one lies outside every grant.
	account := tenting.Account{
		ConfigDir: filepath.Join(home, ".local", "state", "lym", "claude-tent", "1"),
		LoginFile: filepath.Join(home, ".claude-account1", ".credentials.json"),
	}
	writeTestFile(t, filepath.Join(account.ConfigDir, ".credentials.json"), `{"claudeAiOauth": {"accessToken": "stand-in"}}`)
	writeTestFile(t, account.LoginFile, `{"claudeAiOauth": {"accessToken": "fixture"}}`)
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

	confinement, err := tenting.ForAgentUnder(tenterPath, bolt, worktree, records, worktree, func() (tenting.Account, error) { return account, nil }, t.TempDir(), home)
	if err != nil {
		t.Fatalf("ForAgent() = %v", err)
	}
	return confinement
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
