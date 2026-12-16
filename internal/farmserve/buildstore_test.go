// buildstore_test.go covers how a hub's build store keeps a build's tree, lays it out and counts it for a trim.

package farmserve

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBuildStoreKeepsALaterRunsTree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	runDir := filepath.Join(root, "run")
	tree := filepath.Join(runDir, lymdirs.FarmRunTreeName)
	built := time.Unix(1000, 0)
	writeAged(t, filepath.Join(tree, "bin", "app"), 10, built)
	if err := os.Chmod(filepath.Join(tree, "bin", "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("bin/app", filepath.Join(tree, "app")); err != nil {
		t.Fatal(err)
	}
	// The run's repository, whose exclude file the run made a link out of its tree.
	mustDo(t, os.MkdirAll(filepath.Join(tree, ".git", "info"), 0o755))
	mustDo(t, os.Symlink(filepath.Join(root, "outside"), filepath.Join(tree, ".git", "info", "exclude")))
	store := newBuildStore(root, "ab")

	keepBuiltTree(tree, runDir)
	store.keep("call-1", filepath.Join(runDir, lymdirs.FarmRunBuildName))
	// A second keep of the key, from a tree that built something else, leaves the first build.
	writeAged(t, filepath.Join(runDir, lymdirs.FarmRunBuildName, "other"), 1, built)
	store.keep("call-1", filepath.Join(runDir, lymdirs.FarmRunBuildName))

	if _, err := os.Stat(filepath.Join(runDir, lymdirs.FarmRunBuildIncomingName)); !os.IsNotExist(err) {
		t.Errorf("stat of the incoming copy = %v; want it gone once the copy took its kept name", err)
	}
	kept := filepath.Join(root, lymdirs.FarmBuildStoreDirName, "ab", "call-1")
	if _, err := os.Lstat(filepath.Join(kept, ".git")); !os.IsNotExist(err) {
		t.Errorf("stat of the kept build's .git = %v; want the kept build to hold none", err)
	}
	// A repository a run put in the kept build later reaches no tree either.
	mustDo(t, os.MkdirAll(filepath.Join(kept, ".git"), 0o755))
	laidOut := t.TempDir()
	reused, err := store.layOut("call-1", laidOut)
	if err != nil || !reused {
		t.Fatalf("layOut(call-1) = %v, %v; want the kept build", reused, err)
	}
	if _, err := os.Lstat(filepath.Join(laidOut, ".git")); !os.IsNotExist(err) {
		t.Errorf("stat of the laid-out .git = %v; want none", err)
	}
	// A link that took the built tree's place is not kept, and what it names keeps its time.
	outside := t.TempDir()
	mustDo(t, os.Chtimes(outside, built, built))
	link := filepath.Join(runDir, "link")
	mustDo(t, os.Symlink(outside, link))
	store.keep("call-3", link)
	if info, err := os.Stat(outside); err != nil || !info.ModTime().Equal(built) {
		t.Errorf("stat of the directory a link in the build's place names = %v, %v; want its time kept", info, err)
	}
	info, err := os.Stat(filepath.Join(laidOut, "bin", "app"))
	if err != nil || info.Size() != 10 || info.Mode().Perm() != 0o755 || !info.ModTime().Equal(built) {
		t.Errorf("stat of the laid-out bin/app = %v, %v; want 10 bytes, mode 0755 and the build's modification time", info, err)
	}
	if link, err := os.Readlink(filepath.Join(laidOut, "app")); err != nil || link != "bin/app" {
		t.Errorf("Readlink(app) = %q, %v; want bin/app", link, err)
	}
	if _, err := os.Stat(filepath.Join(laidOut, "other")); !os.IsNotExist(err) {
		t.Errorf("stat of the second build's file = %v; want the first build kept", err)
	}

	empty := t.TempDir()
	if reused, err := store.layOut("call-2", empty); err != nil || reused {
		t.Errorf("layOut(call-2) = %v, %v; want no build of a key never kept", reused, err)
	}
	items, err := buildStoreItems(filepath.Join(root, lymdirs.FarmBuildStoreDirName))
	want := filepath.Join(root, lymdirs.FarmBuildStoreDirName, "ab", "call-1")
	if err != nil || len(items) != 1 || items[0].path != want || items[0].kind != itemKeptBuild || items[0].bytes != 10 {
		t.Errorf("buildStoreItems() = %+v, %v; want one kept build of 10 bytes at %s", items, err, want)
	}
}

func TestBuildKeyPattern(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		key  string
		want bool
	}{
		{"1733312345000000000-4242", true},
		{"farm.call_2", true},
		{"..", false},
		{".hidden", false},
		{"a/b", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := buildKeyPattern.MatchString(tt.key); got != tt.want {
			t.Errorf("buildKeyPattern.MatchString(%q) = %v; want %v", tt.key, got, tt.want)
		}
	}
}
