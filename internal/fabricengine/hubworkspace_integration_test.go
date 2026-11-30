// hubworkspace_integration_test.go drives RegenerateHubWorkspace and its layout read against hubforge hubs.
// It covers the folder list and order of each described file, the skip exits, the lock and the no-builder case.
// No test here installs a workspace builder.
// It shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// regenerateHub regenerates the workspace files of h and returns the hub file's path and the call's mutation record.
func regenerateHub(t *testing.T, h *hubforge.Hub) (string, *fabricengine.Mutations) {
	t.Helper()
	rec := fabricengine.NewMutations(h.Path)
	path, err := fabricengine.RegenerateHubWorkspace(rec, h.Location)
	if err != nil {
		t.Fatalf("RegenerateHubWorkspace: %v", err)
	}
	if want := fabricengine.HubWorkspacePath(h.Location); path != want {
		t.Fatalf("RegenerateHubWorkspace path = %q; want %q", path, want)
	}
	return path, rec
}

// filesByBeam keys the described workspace files by beam slug, the hub's own file under "".
func filesByBeam(files []fabriclayout.WorkspaceFile) map[string]fabriclayout.WorkspaceFile {
	byBeam := map[string]fabriclayout.WorkspaceFile{}
	for _, file := range files {
		byBeam[file.Beam] = file
	}
	return byBeam
}

// hubFiles returns the workspace files fabric describes for h, keyed by beam slug.
func hubFiles(t *testing.T, h *hubforge.Hub) map[string]fabriclayout.WorkspaceFile {
	t.Helper()
	files, err := fabricengine.HubWorkspaceFilesForTest(h.Location)
	if err != nil {
		t.Fatalf("HubWorkspaceFilesForTest: %v", err)
	}
	return filesByBeam(files)
}

// primeBranch returns the branch checked out in the hub's prime.
func primeBranch(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	return gitkit.Git(t, h.PrimeWorktree(), "branch", "--show-current")
}

// folderNames returns the names of the folders file lists, in order.
func folderNames(file fabriclayout.WorkspaceFile) []string {
	var names []string
	for _, folder := range file.Folders {
		names = append(names, folder.Name)
	}
	return names
}

// assertFolders fails the test unless file lists exactly names in order.
// Each folder must resolve to its anchor dir relative to the hub, with no backslash.
// The first name is the prime, whose dir is the prime's anchor; Bolt is the board; every other name is a pair slug.
func assertFolders(t *testing.T, h *hubforge.Hub, file fabriclayout.WorkspaceFile, names ...string) {
	t.Helper()
	if got := folderNames(file); !slices.Equal(got, names) {
		t.Fatalf("workspace folders = %v; want %v", got, names)
	}
	anchor := h.Location.AnchorRel
	for i, f := range file.Folders {
		if strings.Contains(f.Path, `\`) {
			t.Errorf("folder %q path %q contains a backslash", f.Name, f.Path)
		}
		var want string
		switch {
		case i == 0:
			want = filepath.Join(h.PrimeWorktree(), anchor)
		case f.Name == "Bolt":
			want = h.BoardDir()
		default:
			want = filepath.Join(h.PairCodeWorktree(f.Name), anchor)
		}
		if got := filepath.Join(h.Path, filepath.FromSlash(f.Path)); got != want {
			t.Errorf("folder %q resolves to %q; want %q", f.Name, got, want)
		}
	}
}

// requireFolderNames fails the test unless file lists exactly names in order.
func requireFolderNames(t *testing.T, file fabriclayout.WorkspaceFile, names ...string) {
	t.Helper()
	if got := folderNames(file); !slices.Equal(got, names) {
		t.Errorf("folders of the file of beam %q = %v; want %v", file.Beam, got, names)
	}
}

// beamAddOptions are the options of a beam pair added without pushing.
var beamAddOptions = fabricengine.AddOptions{SkipPush: true, Beam: true}

// addRawWorktree adds slug's warp worktree with a raw git call, so no fabric verb runs.
func addRawWorktree(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "-b", "raw-"+slug, h.PairCodeWorktree(slug))
}

// recordedFileWrite reports whether rec holds a file_written entry for path.
func recordedFileWrite(rec recordEntries, hubPath, path string) bool {
	rel, err := filepath.Rel(hubPath, path)
	if err != nil {
		return false
	}
	for _, m := range rec.Entries() {
		if m.Kind == fabriclayout.KindFileWritten && m.Target == filepath.ToSlash(rel) {
			return true
		}
	}
	return false
}

// TestRegenerateHubWorkspace covers the described files' folders, the skip exits, the lock and the no-builder case.
// The top level is not parallel.
// The lock-ordering and folder-naming cases touch process-global state: a test hook and the pair folder namer.
// They run before the parallel cases are released, so no regeneration runs beside them.
func TestRegenerateHubWorkspace(t *testing.T) {
	tiergate.Require(t, 1)
	t.Run("NamesHubFileFoldersByTheInstalledNamer", func(t *testing.T) {
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, "b", beamAddOptions)
		hubforge.AddPairWith(t, h, "m", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
		hubforge.AddPair(t, h, "plain")
		var namedHub string
		t.Cleanup(fabricengine.InstallPairFolderNamer(func(hubPath string) map[string]string {
			namedHub = hubPath
			return map[string]string{"m": "P1: m", "plain": "", "gone": "P2: gone"}
		}))

		files := hubFiles(t, h)

		if namedHub != h.Path {
			t.Errorf("namer hub path = %q; want %q", namedHub, h.Path)
		}
		prime := primeBranch(t, h)
		requireFolderNames(t, files[""], prime, "Bolt", "b", "P1: m", "plain")
		requireFolderNames(t, files["b"], "b", prime, "Bolt", "m")
	})

	t.Run("ListsFolderAddedWhileWaitingForTheLock", func(t *testing.T) {
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		l := *h.Location
		hubScratch := fabriclayout.HubScratchDir(h.Path)
		if err := os.MkdirAll(hubScratch, 0o755); err != nil {
			t.Fatalf("create scratch dir: %v", err)
		}
		held, err := lock.AcquireWriteLock(fabricengine.HubWorkspaceLockPath(h.Path))
		if err != nil {
			t.Fatalf("hold the hub workspace lock: %v", err)
		}
		released := false
		release := func() {
			if !released {
				released = true
				_ = held.Release()
			}
		}
		t.Cleanup(release)

		reached := make(chan struct{}, 1)
		fabricengine.SetHubWorkspaceBeforeLockHookForTest(t, func() { reached <- struct{}{} })
		type result struct {
			files []fabriclayout.WorkspaceFile
			err   error
		}
		done := make(chan result, 1)
		go func() {
			files, err := fabricengine.HubWorkspaceFilesForTest(&l)
			done <- result{files, err}
		}()

		select {
		case <-reached:
		case <-time.After(time.Minute):
			t.Fatalf("the layout read never reached the lock")
		}
		addRawWorktree(t, h, "b")
		release()

		var res result
		select {
		case res = <-done:
		case <-time.After(time.Minute):
			t.Fatalf("the layout read never finished after the lock was released")
		}
		if res.err != nil {
			t.Fatalf("layout read: %v", res.err)
		}
		assertFolders(t, h, filesByBeam(res.files)[""], primeBranch(t, h), "Bolt", "b")
	})

	for _, anchor := range []string{".", "backend"} {
		t.Run("ListsPrimeBoltAndPairsSortedAt_"+anchor, func(t *testing.T) {
			t.Parallel()
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: anchor})
			hubforge.AddPair(t, h, "b-task")
			hubforge.AddPair(t, h, "a-task")
			hubforge.AddPairWith(t, h, "c-skip-push", fabricengine.AddOptions{SkipPush: true})

			files := hubFiles(t, h)

			assertFolders(t, h, files[""], primeBranch(t, h), "Bolt", "a-task", "b-task", "c-skip-push")
		})
	}

	t.Run("ListsDetachedPrimeUnderItsDirectoryName", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		gitkit.Git(t, h.PrimeWorktree(), "switch", "--detach")

		files := hubFiles(t, h)

		assertFolders(t, h, files[""], filepath.Base(h.PrimeWorktree()), "Bolt")
	})

	skipRows := []struct {
		name    string
		anchor  string
		arrange func(t *testing.T, h *hubforge.Hub)
	}{
		{"PairWhoseAnchorSubdirWasDeleted", "backend", func(t *testing.T, h *hubforge.Hub) {
			hubforge.AddPair(t, h, "gone")
			if err := os.RemoveAll(filepath.Join(h.PairCodeWorktree("gone"), "backend")); err != nil {
				t.Fatalf("delete the pair's anchor subdir: %v", err)
			}
		}},
		{"WarpWorktreeOutsideTheHub", ".", func(t *testing.T, h *hubforge.Hub) {
			gitkit.Git(t, h.PrimeWorktree(), "worktree", "add", "-b", "outside", filepath.Join(t.TempDir(), "outside"))
		}},
	}
	for _, tt := range skipRows {
		t.Run("Skips"+tt.name, func(t *testing.T) {
			t.Parallel()
			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: tt.anchor})
			hubforge.AddPair(t, h, "keep")
			tt.arrange(t, h)

			files := hubFiles(t, h)

			assertFolders(t, h, files[""], primeBranch(t, h), "Bolt", "keep")
		})
	}

	t.Run("TitlesWorkspacesWithoutAShortnamePrefixWhenTheBoardRecordsNone", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, "b", beamAddOptions)
		if err := os.Remove(filepath.Join(h.BoardDir(), fabriclayout.ShortnameFileName)); err != nil {
			t.Fatalf("remove the shortname record: %v", err)
		}

		files := hubFiles(t, h)

		for beam, want := range map[string]string{"": h.Location.RepoName + " workspace", "b": "b workspace"} {
			if got := files[beam].Title; got != want {
				t.Errorf("title of the file of beam %q = %q; want %q", beam, got, want)
			}
		}
	})

	t.Run("PlacesAReanchoredBeamAtItsOwnAnchorFromAnyWorktree", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, "b", beamAddOptions)
		hubforge.ReanchorPair(t, h, "b", "sub")

		files := hubFiles(t, h)

		prime := primeBranch(t, h)
		wantDirs := map[string]string{prime: h.PrimeWorktree(), "b": filepath.Join(h.PairCodeWorktree("b"), "sub")}
		for _, beam := range []string{"", "b"} {
			for _, f := range files[beam].Folders {
				want, ok := wantDirs[f.Name]
				if !ok {
					continue
				}
				if got := filepath.Join(h.Path, filepath.FromSlash(f.Path)); got != want {
					t.Errorf("folder %q of the file of beam %q resolves to %q; want %q", f.Name, beam, got, want)
				}
			}
		}
		requireFolderNames(t, files["b"], "b", prime, "Bolt")
	})

	t.Run("RecreatesTheScratchDirAndRecordsTheLockFileOnce", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		if err := os.RemoveAll(fabriclayout.HubScratchDir(h.Path)); err != nil {
			t.Fatalf("remove the scratch dir: %v", err)
		}
		lockPath := fabricengine.HubWorkspaceLockPath(h.Path)

		_, first := regenerateHub(t, h)
		if !recordedFileWrite(first, h.Path, lockPath) {
			t.Errorf("first call recorded no file_written for the lock file: %+v", first.Entries())
		}
		if _, err := os.Stat(lockPath); err != nil {
			t.Errorf("lock file missing after the call: %v", err)
		}

		if _, second := regenerateHub(t, h); recordedFileWrite(second, h.Path, lockPath) {
			t.Errorf("second call recorded the lock file again: %+v", second.Entries())
		}
	})

	t.Run("WritesNoWorkspaceFileWithNoBuilderInstalled", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, "b", beamAddOptions)

		path, _ := regenerateHub(t, h)

		for _, file := range []string{path, fabricengine.BeamWorkspacePath(h.Location, "b")} {
			if _, err := os.Lstat(file); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s exists with no builder installed (stat err = %v)", filepath.Base(file), err)
			}
		}
	})

	t.Run("FailsWhenTheLockStaysHeld", func(t *testing.T) {
		t.Parallel()
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		if err := os.MkdirAll(fabriclayout.HubScratchDir(h.Path), 0o755); err != nil {
			t.Fatalf("create scratch dir: %v", err)
		}
		lockPath := fabricengine.HubWorkspaceLockPath(h.Path)
		held, err := lock.AcquireWriteLock(lockPath)
		if err != nil {
			t.Fatalf("hold the hub workspace lock: %v", err)
		}
		t.Cleanup(func() { _ = held.Release() })

		errs := make(chan error, 1)
		go func() {
			_, err := fabricengine.RegenerateHubWorkspaceWithinForTest(fabricengine.NewMutations(h.Path), h.Location, 50*time.Millisecond)
			errs <- err
		}()
		select {
		case err := <-errs:
			if err == nil || !strings.Contains(err.Error(), lockPath) {
				t.Fatalf("error = %v; want one naming the lock %s", err, lockPath)
			}
		case <-time.After(time.Minute):
			t.Fatalf("the regeneration did not give up on the held lock")
		}
	})
}
