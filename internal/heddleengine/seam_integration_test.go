// seam_integration_test.go proves what a render and the worktree seam, installed in fabric, do in a real hub.
// One flow renders an anchored prime by hand and then clones the hub, the seam rendering the new prime.
// The other renders what a pull takes in, ignores a Bolt pull and renders an unanchored prime by hand.
// Both install the process-wide seam, so they run without t.Parallel.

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

// renderedFiles are the files a render with every target writes at a prime's anchor.
var renderedFiles = []string{"CLAUDE.local.md", "AGENTS.override.md", heddleengine.ClaudeSettingsFile, heddleengine.BoardPolicySkillFile}

// pushHeddleFile commits a heddle.json holding store to the branch of the hub's Bolt checkout on the records remote.
// It commits through a clone of its own, as a heddle write on another machine does.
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

// requireRenderAtPrime renders every file target into the hub's prime with the event fabricengine builds.
// It fails unless every file lands at the prime's anchor with no warning.
// It also fails when a file lands at the worktree's root while the two differ, or git sees an untracked file.
func requireRenderAtPrime(t *testing.T, hub *hubforge.Hub) {
	t.Helper()
	event, err := fabricengine.EventFor(hub.Location, nil)
	if err != nil {
		t.Fatalf("EventFor() = %v", err)
	}
	report, err := heddleengine.Renderer{}.Render(heddleengine.RenderRequest{
		Anchor: event.Anchor, ScratchDir: event.ScratchDir, BoltDir: event.BoltDir, Excluded: event.Excluded,
	})
	if err != nil {
		t.Fatalf("Render() = %v", err)
	}
	if !slices.Equal(report.Written, renderedFiles) || len(report.Warnings) != 0 {
		t.Errorf("Render() report = %+v; want %v written and no warnings", report, renderedFiles)
	}
	for _, name := range renderedFiles {
		if _, err := os.Stat(filepath.Join(hub.Location.AnchorPath(), filepath.FromSlash(name))); err != nil {
			t.Errorf("%s was not rendered at the anchor: %v", name, err)
		}
		if hub.Anchor != "." {
			if _, err := os.Stat(filepath.Join(hub.PrimeWorktree(), filepath.FromSlash(name))); err == nil {
				t.Errorf("%s was rendered at the worktree's root", name)
			}
		}
	}
	if status := gitkit.Git(t, hub.PrimeWorktree(), "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("git status in the prime = %q; want it empty", status)
	}
}

// TestAnchoredHub_RenderAndClone drives one anchored hub through a render by hand and a clone of its remotes.
// The render writes every file target at the prime's anchor.
// The clone, with the heddle seam installed, renders the new prime's CLAUDE.local.md with no seam warning.
func TestAnchoredHub_RenderAndClone(t *testing.T) {
	tiergate.Require(t, 1)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "backend"})

	if !t.Run("RenderWritesAtTheAnchorAndLeavesNoUntrackedFile", func(t *testing.T) {
		store := heddleengine.Store{Entries: []heddleengine.Entry{
			{Slug: "claude", Text: "claude text", Order: 1, Targets: []string{"claude-file"}},
			{Slug: "codex", Text: "codex text", Order: 2, Targets: []string{"codex-file"}},
		}}
		if err := heddleengine.Save(hub.BoardDir(), store); err != nil {
			t.Fatal(err)
		}
		requireRenderAtPrime(t, hub)
	}) {
		return
	}

	t.Run("CloneRendersThePrimeThroughTheHeddleSeam", func(t *testing.T) {
		t.Cleanup(fabricengine.InstallWorktreeSeam(heddleengine.Seam{}))
		container := t.TempDir()
		var out bytes.Buffer
		args := []string{"clone", "--shortname", hubforge.TestShortname, filepath.ToSlash(hub.RecordsBare), filepath.ToSlash(hub.CodeBare)}
		if code := clihelp.ExecuteIn(fabriccli.Command(), container, &out, args); code != 0 {
			t.Fatalf("fabric clone exit code = %d; output: %s", code, out.String())
		}
		var envelope struct {
			Hub         string `json:"hub"`
			Anchor      string `json:"anchor"`
			SeamWarning string `json:"seam_warning"`
		}
		if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
			t.Fatalf("fabric clone output = %s; want a JSON envelope: %v", out.String(), err)
		}
		hubforge.RegisterTeardown(t, envelope.Hub)
		if envelope.SeamWarning != "" {
			t.Errorf("seam_warning = %q; want none", envelope.SeamWarning)
		}
		rendered, err := os.ReadFile(filepath.Join(envelope.Hub, hub.Location.WorktreeName, filepath.FromSlash(envelope.Anchor), "CLAUDE.local.md"))
		if err != nil || !strings.HasPrefix(string(rendered), heddleengine.Marker) {
			t.Errorf("prime CLAUDE.local.md = %q, %v; want a file rendered by heddle", rendered, err)
		}
	})
}

// TestSeam_PullTakeIn pulls a commit that changes AGENTS.md into a hub whose Bolt checkout holds a codex-file entry.
// It expects the render to follow the take-in and a Bolt pull to render nothing.
// A render by hand then writes every file target at the unanchored prime.
func TestSeam_PullTakeIn(t *testing.T) {
	tiergate.Require(t, 1)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	entry := func(text string) heddleengine.Store {
		return heddleengine.Store{Entries: []heddleengine.Entry{{Slug: "codex", Text: text, Order: 1, Targets: []string{"codex-file"}}}}
	}
	pushHeddleFile(t, hub, entry("codex text"))
	pullBolt(t, hub)
	t.Cleanup(fabricengine.InstallWorktreeSeam(heddleengine.Seam{}))

	excluded := []string{"CLAUDE.local.md", "AGENTS.override.md", ".heddle", heddleengine.ClaudeSettingsFile}
	stripExcludeLines(t, hub.PrimeWorktree(), excluded)
	// A plain clone of the code remote stands for another machine's push.
	other := filepath.Join(t.TempDir(), "code-clone")
	gitkit.Git(t, filepath.Dir(other), "clone", "--branch", gitkit.CurrentBranch(t, hub.PrimeWorktree()), hub.CodeBare, other)
	gitkit.CommitFile(t, other, "AGENTS.md", "new rules\n", "change AGENTS.md")
	gitkit.Git(t, other, "push", "origin", "HEAD")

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

	pushHeddleFile(t, hub, entry("changed text"))
	pullBolt(t, hub)
	after, err := os.ReadFile(overridePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(rendered) {
		t.Errorf("AGENTS.override.md after a Bolt pull = %q; want it unchanged", after)
	}

	requireRenderAtPrime(t, hub)
}
