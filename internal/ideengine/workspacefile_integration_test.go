// workspacefile_integration_test.go drives fabric's verbs over hubforge hubs with the real workspace builder installed.
// It asserts on the workspace files fabric then writes, removes and records.
// No test is parallel at its top level: each builds or copies its hubs, then installs the process-wide builder.

package ideengine

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriccli"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// anchorChangeTemplate is the "." hub whose prime code worktree tracks sub/ in an unpushed commit.
var anchorChangeTemplate = hubforge.Registration{
	Key:  "ideengine-anchor",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		gitkit.CommitFile(tb, h.PrimeWorktree(), "sub/.keep", "", "track sub")
	},
}

// workspaceFolders returns the folders of the workspace file at path.
func workspaceFolders(t *testing.T, path string) []fabriclayout.WorkspaceFolder {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read workspace file: %v", err)
	}
	var ws struct {
		Folders []fabriclayout.WorkspaceFolder `json:"folders"`
	}
	if err := json.Unmarshal(data, &ws); err != nil {
		t.Fatalf("workspace file is not valid JSON: %v\n%s", err, data)
	}
	return ws.Folders
}

// requireWorkspaceFolderNames fails the test unless the workspace file at path lists exactly names in order.
func requireWorkspaceFolderNames(t *testing.T, path string, names ...string) {
	t.Helper()
	var got []string
	for _, folder := range workspaceFolders(t, path) {
		got = append(got, folder.Name)
	}
	if !slices.Equal(got, names) {
		t.Errorf("%s folders = %v; want %v", filepath.Base(path), got, names)
	}
}

// assertFoldersAndNoPortals asserts the workspace file's folder names, that each folder resolves to its directory,
// and that the verb before it left no `_portals` entry in the hub.
// The first name is the prime; Bolt is the board; every other name is a pair slug.
func assertFoldersAndNoPortals(t *testing.T, h *hubforge.Hub, path string, names ...string) {
	t.Helper()
	requireWorkspaceFolderNames(t, path, names...)
	for i, folder := range workspaceFolders(t, path) {
		want := filepath.Join(h.PairCodeWorktree(folder.Name), h.Location.AnchorRel)
		switch {
		case i == 0:
			want = filepath.Join(h.PrimeWorktree(), h.Location.AnchorRel)
		case folder.Name == "Bolt":
			want = h.BoardDir()
		}
		if got := filepath.Join(filepath.Dir(path), filepath.FromSlash(folder.Path)); got != want {
			t.Errorf("folder %q resolves to %q; want %q", folder.Name, got, want)
		}
	}
	portals := filepath.Join(h.Path, "_portals")
	if _, err := os.Lstat(portals); !os.IsNotExist(err) {
		t.Errorf("%s exists after a verb (stat err = %v); want no _portals entry", portals, err)
	}
}

// recordsFileWrite reports whether entries hold a file_written entry for path.
func recordsFileWrite(entries []fabriclayout.Mutation, hubPath, path string) bool {
	rel, err := filepath.Rel(hubPath, path)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(entries, func(m fabriclayout.Mutation) bool {
		return m.Kind == fabriclayout.KindFileWritten && m.Target == filepath.ToSlash(rel)
	})
}

// regenerateWorkspace regenerates the workspace files of h and returns the hub file's path and the call's record.
func regenerateWorkspace(t *testing.T, h *hubforge.Hub) (string, []fabriclayout.Mutation) {
	t.Helper()
	rec := fabricengine.NewMutations(h.Path)
	path, err := fabricengine.RegenerateHubWorkspace(rec, h.Location)
	if err != nil {
		t.Fatalf("RegenerateHubWorkspace: %v", err)
	}
	return path, rec.Entries()
}

// removeHubWorkspace removes the hub workspace file when it exists.
func removeHubWorkspace(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	if err := os.Remove(fabricengine.HubWorkspacePath(h.Location)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("remove workspace file: %v", err)
	}
}

// assertNoHubWorkspace fails the test when the hub workspace file exists.
func assertNoHubWorkspace(t *testing.T, h *hubforge.Hub) {
	t.Helper()
	if _, err := os.Lstat(fabricengine.HubWorkspacePath(h.Location)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("workspace file exists; want none (stat err = %v)", err)
	}
}

// primeBranchOf returns the branch checked out in the hub's prime.
func primeBranchOf(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	return gitkit.Git(t, h.PrimeWorktree(), "branch", "--show-current")
}

// TestFabricVerbsRegenerateHubWorkspace reads the hub workspace file's folder names after each fabric verb.
// Each verb that creates, removes, switches or re-anchors a worktree regenerates the file,
// and a failed regeneration never changes a verb's result.
// The rows that set an environment variable or capture the logger run before the parallel rows are released.
func TestFabricVerbsRegenerateHubWorkspace(t *testing.T) {
	tiergate.Require(t, 1)
	// Each template is built before the builder is installed, so no copy starts with a workspace file.
	hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.CopyRegistered(t, &anchorChangeTemplate)
	installWorkspaceBuilder(t)

	t.Run("RemoveFailedAfterTakingTheTaskWorktreeDropsThePair", func(t *testing.T) {
		// Serial: t.Setenv sets a process-global variable, and a failed Remove respawns the pair's push.
		t.Setenv("FABRIC_SKIP_PUSH", "1")
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, "locked-pair", fabricengine.AddOptions{SkipPush: true})
		gitkit.MustRun(t, h.PrimeRecords(), "git", "worktree", "lock", fabricengine.RecordsWorktreePath(h.Location, "locked-pair"))

		if _, err := h.Topology.Remove(h.Location, "locked-pair", true, false, ""); err == nil {
			t.Fatal("Remove error = nil; want the failed records teardown")
		}

		assertFoldersAndNoPortals(t, h, fabricengine.HubWorkspacePath(h.Location), primeBranchOf(t, h), "Bolt")
	})

	t.Run("FailedRegenerationWarnsAndLeavesTheVerbResultAlone", func(t *testing.T) {
		// Serial: it captures the logger.
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		path := fabricengine.HubWorkspacePath(h.Location)
		settings := filepath.Join(h.PrimeWorktree(), ".vscode", "settings.json")
		if err := os.MkdirAll(settings, 0o755); err != nil {
			t.Fatalf("plant a directory at settings.json: %v", err)
		}
		logs := logcapture.Capture(t)

		res := hubforge.AddPair(t, h, "a-task")

		m := res.Mutated()
		if recordsFileWrite(m.Entries(), h.Path, path) {
			t.Errorf("Add recorded a file_written for the workspace file despite the failed regeneration: %+v", m.Entries())
		}
		if got := logs.String(); !strings.Contains(got, "lym fabric reconcile") {
			t.Errorf("log = %q; want a warning naming lym fabric reconcile", got)
		}

		if err := os.Remove(settings); err != nil {
			t.Fatalf("remove the planted directory: %v", err)
		}
		if _, err := h.Topology.Reconcile(h.Location); err != nil {
			t.Fatalf("Reconcile: %v", err)
		}
		assertFoldersAndNoPortals(t, h, path, primeBranchOf(t, h), "Bolt", "a-task")
	})

	t.Run("AddAndRemoveTrackThePairsAndRecordTheWrite", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		path := fabricengine.HubWorkspacePath(h.Location)
		prime := primeBranchOf(t, h)

		added := hubforge.AddPair(t, h, "a-task")
		addedRecord := added.Mutated()
		if !recordsFileWrite(addedRecord.Entries(), h.Path, path) {
			t.Errorf("Add recorded no file_written for the workspace file: %+v", addedRecord.Entries())
		}
		assertFoldersAndNoPortals(t, h, path, prime, "Bolt", "a-task")

		hubforge.AddPairWith(t, h, "b-task", fabricengine.AddOptions{SkipPush: true})
		assertFoldersAndNoPortals(t, h, path, prime, "Bolt", "a-task", "b-task")

		removed, err := h.Topology.Remove(h.Location, "a-task", true, false, "")
		if err != nil {
			t.Fatalf("Remove: %v", err)
		}
		removedRecord := removed.Mutated()
		if !recordsFileWrite(removedRecord.Entries(), h.Path, path) {
			t.Errorf("Remove recorded no file_written for the workspace file: %+v", removedRecord.Entries())
		}
		assertFoldersAndNoPortals(t, h, path, prime, "Bolt", "b-task")
	})

	t.Run("PruneRegeneratesOnlyWhenApplying", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		path := fabricengine.HubWorkspacePath(h.Location)
		hubforge.AddPair(t, h, "a-task")
		hubforge.AddPair(t, h, "gone")
		if err := os.RemoveAll(h.PairCodeWorktree("gone")); err != nil {
			t.Fatalf("delete the pair's worktree: %v", err)
		}
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read workspace file: %v", err)
		}

		if _, err := h.Topology.Prune(h.Location, false, false); err != nil {
			t.Fatalf("Prune dry run: %v", err)
		}
		if after, err := os.ReadFile(path); err != nil || string(after) != string(before) {
			t.Errorf("a dry-run Prune changed the workspace file: err %v, got %q, want %q", err, after, before)
		}

		if _, err := h.Topology.Prune(h.Location, true, false); err != nil {
			t.Fatalf("Prune apply: %v", err)
		}
		assertFoldersAndNoPortals(t, h, path, primeBranchOf(t, h), "Bolt", "a-task")
	})

	t.Run("CheckoutRenamesTheFirstFolderAndRegeneratesOnRollback", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		path := fabricengine.HubWorkspacePath(h.Location)
		l := h.Location
		original := primeBranchOf(t, h)

		// Free the pair's branches by removing its worktrees, so the prime can switch onto them.
		const target = "checkout-target"
		hubforge.AddPair(t, h, target)
		gitkit.MustRun(t, h.PrimeWorktree(), "git", "worktree", "remove", "--force", h.PairCodeWorktree(target))
		gitkit.MustRun(t, h.PrimeRecords(), "git", "worktree", "remove", "--force", h.PairRecordsSibling(target))

		if _, err := h.Topology.Checkout(l, target); err != nil {
			t.Fatalf("Checkout: %v", err)
		}
		assertFoldersAndNoPortals(t, h, path, target, "Bolt")

		// A junction-wiring failure after both sides switched rolls back, and the file still lists the original branch.
		removeHubWorkspace(t, h)
		slug := filepath.Base(l.WorktreePath())
		if err := fabricengine.WireJunctionsWith(nil, l, slug, []string{lymdirs.LymDirName, "_extra"}); err != nil {
			t.Fatalf("setup WireJunctionsWith: %v", err)
		}
		gitkit.MustRun(t, l.WorktreePath(), "git", "branch", original+"-rollback")
		lymLink := filepath.Join(l.AnchorPath(), lymdirs.LymDirName)
		if err := os.Remove(lymLink); err != nil {
			t.Fatalf("remove the junction to corrupt it: %v", err)
		}
		if err := os.MkdirAll(lymLink, 0o755); err != nil {
			t.Fatalf("create a real _lym dir: %v", err)
		}
		if _, err := h.Topology.Checkout(l, original+"-rollback"); err == nil {
			t.Fatal("Checkout error = nil; want a junction-wiring failure")
		}
		assertFoldersAndNoPortals(t, h, path, target, "Bolt")
	})

	t.Run("AnchorChangeListsThePairAtItsNewAnchor", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyRegistered(t, &anchorChangeTemplate)
		hubforge.AddPair(t, h, "mover")
		pair, err := lymcwd.NamedWorktree(h.Path, "mover")
		if err != nil {
			t.Fatalf("NamedWorktree: %v", err)
		}

		change, err := h.Topology.BeginAnchorChange(pair, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange: %v", err)
		}
		landed, err := change.Apply(fabricengine.NewMutations(""))
		change.Close()
		if err != nil || !landed {
			t.Fatalf("Apply() = (landed %v, %v); want it landed with no error", landed, err)
		}

		var paths []string
		for _, folder := range workspaceFolders(t, fabricengine.HubWorkspacePath(h.Location)) {
			paths = append(paths, folder.Path)
		}
		if !slices.Contains(paths, "mover/sub") {
			t.Errorf("hub workspace folder paths = %v; want mover/sub among them", paths)
		}
	})
}

// TestRegenerateHubWorkspace_WritesTheBuiltFiles covers what a regeneration writes, removes and records.
func TestRegenerateHubWorkspace_WritesTheBuiltFiles(t *testing.T) {
	tiergate.Require(t, 1)
	// The template is built before the builder is installed, so no copy starts with a workspace file.
	hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	installWorkspaceBuilder(t)
	beamOptions := fabricengine.AddOptions{SkipPush: true, Beam: true}

	t.Run("RemovesOnlyAMarkedBeamFileOfAGoneBeam", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, "b", beamOptions)
		beamPath := fabricengine.BeamWorkspacePath(h.Location, "b")
		if _, err := os.Stat(beamPath); err != nil {
			t.Fatalf("beam file missing after adding the beam: %v", err)
		}

		if _, err := h.Topology.RemoveLocal(h.Location, "b", false); err != nil {
			t.Fatalf("RemoveLocal: %v", err)
		}
		if _, err := os.Lstat(beamPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("beam file of a removed beam: stat err = %v; want it gone", err)
		}

		if err := os.WriteFile(beamPath, []byte("{\"folders\": []}\n"), 0o644); err != nil {
			t.Fatalf("write an operator's file: %v", err)
		}
		regenerateWorkspace(t, h)
		if _, err := os.Stat(beamPath); err != nil {
			t.Errorf("an unmarked file of a gone beam: stat err = %v; want it kept", err)
		}
	})

	t.Run("RecordsAWriteOnlyWhenTheBytesChange", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		path, first := regenerateWorkspace(t, h)
		if !recordsFileWrite(first, h.Path, path) {
			t.Fatalf("first call recorded no file_written for %s: %+v", path, first)
		}

		if _, entries := regenerateWorkspace(t, h); recordsFileWrite(entries, h.Path, path) {
			t.Errorf("an unchanged hub recorded a file_written: %+v", entries)
		}

		gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "-b", "raw-b", h.PairCodeWorktree("b"))
		if _, entries := regenerateWorkspace(t, h); !recordsFileWrite(entries, h.Path, path) {
			t.Errorf("a changed folder list recorded no file_written: %+v", entries)
		}

		settingsPath := filepath.Join(h.PrimeWorktree(), ".vscode", "settings.json")
		if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
			t.Fatalf("create .vscode: %v", err)
		}
		if err := os.WriteFile(settingsPath, []byte(`{"editor.tabSize": 2}`), 0o644); err != nil {
			t.Fatalf("write settings: %v", err)
		}
		if _, entries := regenerateWorkspace(t, h); !recordsFileWrite(entries, h.Path, path) {
			t.Errorf("a changed prime settings.json recorded no file_written: %+v", entries)
		}
	})

	t.Run("FailsOnUnreadablePrimeSettingsAndWritesNoFile", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		removeHubWorkspace(t, h)
		lockPath := fabricengine.HubWorkspaceLockPath(h.Path)
		if err := os.Remove(lockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("remove the lock file: %v", err)
		}
		if err := os.MkdirAll(filepath.Join(h.PrimeWorktree(), ".vscode", "settings.json"), 0o755); err != nil {
			t.Fatalf("plant a directory at settings.json: %v", err)
		}
		rec := fabricengine.NewMutations(h.Path)

		_, err := fabricengine.RegenerateHubWorkspace(rec, h.Location)

		if err == nil || !strings.HasPrefix(err.Error(), "read prime settings: ") {
			t.Fatalf("error = %v; want one starting %q", err, "read prime settings: ")
		}
		if entries := rec.Entries(); len(entries) != 0 {
			t.Errorf("Mutations = %+v; want none, since the check runs before the lock file is made", entries)
		}
		if _, err := os.Lstat(lockPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("lock file after the failed check: stat err = %v; want none", err)
		}
		assertNoHubWorkspace(t, h)
	})
}

// TestCloneReset_CountsTheEditorFilesAsLyms covers which ignored files of the prime a --reset clone counts as work:
// with no workspace builder the editor config counts, and with one installed only a file it does not name does.
// It is not parallel: it sets the process-wide workspace builder.
func TestCloneReset_CountsTheEditorFilesAsLyms(t *testing.T) {
	tiergate.Require(t, 1)
	h := hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{})
	gitkit.Git(t, h.PrimeRecords(), "push", "origin")
	exclude := filepath.Join(h.PrimeWorktree(), ".git", "info", "exclude")
	content, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatalf("read %s: %v", exclude, err)
	}
	if err := os.WriteFile(exclude, append(content, "\n/.vscode/\n"...), 0o644); err != nil {
		t.Fatalf("write %s: %v", exclude, err)
	}
	editorDir := filepath.Join(h.PrimeWorktree(), ".vscode")
	if err := os.MkdirAll(editorDir, 0o755); err != nil {
		t.Fatalf("create .vscode: %v", err)
	}
	writeEditorFile := func(name string) {
		if err := os.WriteFile(filepath.Join(editorDir, name), []byte("{}\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	writeEditorFile("settings.json")
	writeEditorFile("tasks.json")
	resetClone := func() error {
		var out bytes.Buffer
		args := []string{"clone", filepath.ToSlash(h.CodeBare), "--reset", "--shortname", hubforge.TestShortname}
		if code := clihelp.ExecuteIn(fabriccli.Command(), h.Container, &out, args); code != 0 {
			return errors.New(out.String())
		}
		return nil
	}
	ignored := "ignored files in " + h.PrimeWorktree() + ": "

	t.Cleanup(fabricengine.SetWorkspaceBuilder(nil))
	if err := resetClone(); err == nil || !strings.Contains(err.Error(), ignored+".vscode/") {
		t.Fatalf("CloneHub --reset with no builder error = %v; want a refusal naming %q", err, ignored+".vscode/")
	}
	if _, err := os.Stat(filepath.Join(h.PrimeRecords(), lymcwd.AnchorFileName)); err != nil {
		t.Fatalf("the refused hub lost its anchor marker: %v", err)
	}

	installWorkspaceBuilder(t)
	writeEditorFile("launch.json")
	err = resetClone()
	if err == nil || !strings.Contains(err.Error(), ignored+".vscode/launch.json") {
		t.Fatalf("CloneHub --reset with the builder error = %v; want a refusal naming %q", err, ignored+".vscode/launch.json")
	}
	for _, written := range []string{".vscode/settings.json", ".vscode/tasks.json"} {
		if strings.Contains(err.Error(), written) {
			t.Errorf("CloneHub --reset error = %q; want it not to name %s", err, written)
		}
	}

	if err := os.Remove(filepath.Join(editorDir, "launch.json")); err != nil {
		t.Fatalf("remove launch.json: %v", err)
	}
	if err := resetClone(); err != nil {
		t.Errorf("CloneHub --reset over the builder's files alone = %v; want the hub replaced", err)
	}
}
