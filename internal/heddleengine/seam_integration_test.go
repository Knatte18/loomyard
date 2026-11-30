// seam_integration_test.go proves what the worktree seam, installed in fabric, does for a pull and a clone.
// It renders what a pull takes in and the prime a clone makes, and it ignores a Bolt pull.
// It installs the process-wide seam, so it runs without t.Parallel.

package heddleengine_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// pushHeddleFile commits a heddle.json holding store to the branch of the hub's Bolt checkout on the records remote.
// It commits through a clone of its own.
func pushHeddleFile(t *testing.T, hub *hubforge.Hub, store heddleengine.Store) {
	t.Helper()
	branch := gitkit.CurrentBranch(t, hub.BoardDir())
	clone := filepath.Join(t.TempDir(), "bolt-clone")
	gitkit.Git(t, filepath.Dir(clone), "clone", "--branch", branch, hub.RecordsBare, clone)
	if err := heddleengine.Save(clone, store); err != nil {
		t.Fatal(err)
	}
	gitkit.Git(t, clone, "add", "--", heddleengine.FileName)
	gitkit.Git(t, clone, "commit", "-m", "heddle store", "--", heddleengine.FileName)
	gitkit.Git(t, clone, "push", "origin", branch)
}

// pullBolt pulls the hub's Bolt checkout from its remote.
func pullBolt(t *testing.T, hub *hubforge.Hub) {
	t.Helper()
	if _, _, err := fabricengine.NewBolt(hub.BoardDir()).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(hub.Path)); err != nil {
		t.Fatalf("Bolt Pull() = %v", err)
	}
}

// stripExcludeLines removes the lines a seeded exclude list left in the exclude file of the repository at worktree.
func stripExcludeLines(t *testing.T, worktree string, paths []string) {
	t.Helper()
	commonDir := gitkit.Git(t, worktree, "rev-parse", "--git-common-dir")
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(worktree, commonDir)
	}
	excludePath := filepath.Join(commonDir, "info", "exclude")
	content, err := os.ReadFile(excludePath)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(content), "\n") {
		if !slices.Contains(paths, strings.TrimPrefix(line, "/")) {
			kept = append(kept, line)
		}
	}
	if err := os.WriteFile(excludePath, []byte(strings.Join(kept, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestCloneAndWire_RendersThePrimeThroughTheHeddleSeam clones a hub with the heddle seam installed.
// It expects the new prime's CLAUDE.local.md rendered, with no seam warning.
func TestCloneAndWire_RendersThePrimeThroughTheHeddleSeam(t *testing.T) {
	tiergate.Require(t, 1)
	hub := hubforge.NewHub(t, ".")
	t.Cleanup(fabricengine.InstallWorktreeSeam(heddleengine.Seam{}))
	container := t.TempDir()

	var out bytes.Buffer
	args := []string{"clone", "--shortname", hubforge.TestShortname, filepath.ToSlash(hub.RecordsBare), filepath.ToSlash(hub.CodeBare)}
	if code := clihelp.ExecuteIn(fabriccli.Command(), container, &out, args); code != 0 {
		t.Fatalf("fabric clone exit code = %d; output: %s", code, out.String())
	}
	var envelope struct {
		Hub         string `json:"hub"`
		SeamWarning string `json:"seam_warning"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("fabric clone output = %s; want a JSON envelope: %v", out.String(), err)
	}
	hubforge.RegisterTeardown(t, envelope.Hub)
	if envelope.SeamWarning != "" {
		t.Errorf("seam_warning = %q; want none", envelope.SeamWarning)
	}
	rendered, err := os.ReadFile(filepath.Join(envelope.Hub, hub.Location.WorktreeName, "CLAUDE.local.md"))
	if err != nil || !strings.HasPrefix(string(rendered), heddleengine.Marker) {
		t.Errorf("prime CLAUDE.local.md = %q, %v; want a file rendered by heddle", rendered, err)
	}
}

// TestSeam_PullTakeIn pulls a commit that changes AGENTS.md into a hub whose Bolt checkout holds a codex-file entry.
// It expects the render to follow the take-in and a Bolt pull to render nothing.
func TestSeam_PullTakeIn(t *testing.T) {
	tiergate.Require(t, 1)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	second := hubforge.CloneSecond(t, hub)
	entry := func(text string) heddleengine.Store {
		return heddleengine.Store{Entries: []heddleengine.Entry{{Slug: "codex", Text: text, Order: 1, Targets: []string{"codex-file"}}}}
	}
	pushHeddleFile(t, hub, entry("codex text"))
	pullBolt(t, hub)
	t.Cleanup(fabricengine.InstallWorktreeSeam(heddleengine.Seam{}))

	excluded := []string{"CLAUDE.local.md", "AGENTS.override.md", ".heddle", heddleengine.ClaudeSettingsFile}
	stripExcludeLines(t, hub.PrimeWorktree(), excluded)
	gitkit.CommitFile(t, second.PrimeWorktree(), "AGENTS.md", "new rules\n", "change AGENTS.md")
	gitkit.Git(t, second.PrimeWorktree(), "push", "origin", "HEAD")

	if _, err := hubforge.OpenFabric(t, hub).Pull(fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("Pull() = %v", err)
	}
	overridePath := filepath.Join(hub.PrimeWorktree(), "AGENTS.override.md")
	rendered, err := os.ReadFile(overridePath)
	if err != nil {
		t.Fatalf("AGENTS.override.md was not rendered by the pull: %v", err)
	}
	// The shipped layer's section sits between the anchor's AGENTS.md and the store's entry.
	wantPrefix, wantSuffix := heddleengine.Marker+"\n\nnew rules\n\n", "\n\ncodex text\n"
	if !strings.HasPrefix(string(rendered), wantPrefix) || !strings.HasSuffix(string(rendered), wantSuffix) {
		t.Errorf("AGENTS.override.md = %q; want it to open with %q and end with %q", rendered, wantPrefix, wantSuffix)
	}
	exclude := gitkit.Git(t, hub.PrimeWorktree(), "rev-parse", "--git-path", "info/exclude")
	if !filepath.IsAbs(exclude) {
		exclude = filepath.Join(hub.PrimeWorktree(), exclude)
	}
	lines, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range excluded {
		if !slices.Contains(strings.Split(string(lines), "\n"), "/"+path) {
			t.Errorf("exclude line for %s is missing after the pull", path)
		}
	}
	if status := gitkit.Git(t, hub.PrimeWorktree(), "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("git status in the prime = %q; want it empty", status)
	}

	pushHeddleFile(t, second, entry("changed text"))
	pullBolt(t, hub)
	after, err := os.ReadFile(overridePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(rendered) {
		t.Errorf("AGENTS.override.md after a Bolt pull = %q; want it unchanged", after)
	}
}
