// gogit_test.go tests the go-git backed reads of Repo from inside package gitrepo.
// The gitrepo_test package is separate, so this file cannot reach its types even though both share the directory.

package gitrepo

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newStandaloneRepo creates a fresh git repository on main with one commit.
func newStandaloneRepo(t *testing.T) (dir string, repo *Repo) {
	t.Helper()

	dir = t.TempDir()
	gitkit.MustRun(t, dir, "git", "init", "-b", "main")
	gitkit.CommitFile(t, dir, "a.txt", "hello", "init")
	return dir, New(dir)
}

// TestGoGit_StandaloneRepo covers object reads over a pack set that changes on disk.
// A pack deleted or written since the index was built, also while a read runs, hides no object,
// and a broken index is an error instead of a missing object.
func TestGoGit_StandaloneRepo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The shared index was built over a pack that `git repack -a -d` then deleted,
	// so a read through it fails unless the index is rebuilt from the packs on disk.
	if !t.Run("a fresh handle reads after a repack deleted the indexed pack", func(t *testing.T) {
		dir, first := newStandaloneRepo(t)
		gitkit.MustRun(t, dir, "git", "repack", "-d")
		initSHA := gitkit.RevParse(t, dir, "HEAD")
		if !first.SHAExists(initSHA) {
			t.Fatalf("SHAExists(%s) = false; want true", initSHA)
		}
		gitkit.CommitFile(t, dir, "b.txt", "second", "second commit")
		gitkit.MustRun(t, dir, "git", "repack", "-a", "-d")
		gitkit.MustRun(t, dir, "git", "prune-packed")

		parents, err := New(dir).CommitParents(initSHA)
		if err != nil || len(parents) != 0 {
			t.Errorf("CommitParents(%s) = (%v, %v); want ([], nil)", initSHA, parents, err)
		}
	}) {
		return
	}

	if !t.Run("a read is retried when its object was packed while it ran", func(t *testing.T) {
		dir, midReadRepo := newStandaloneRepo(t)
		initSHA := gitkit.RevParse(t, dir, "HEAD")
		if !midReadRepo.SHAExists(initSHA) {
			t.Fatal("SHAExists(HEAD) = false; want true")
		}

		var sha string
		_, err := readGoGit(midReadRepo, func(handle *git.Repository) (*object.Commit, error) {
			if sha == "" {
				// This lookup levels the index before the commit below is packed.
				if _, err := handle.CommitObject(plumbing.NewHash(initSHA)); err != nil {
					return nil, err
				}
				gitkit.CommitFile(t, dir, "b.txt", "second", "second commit")
				sha = gitkit.RevParse(t, dir, "HEAD")
				gitkit.MustRun(t, dir, "git", "repack", "-d")
				gitkit.MustRun(t, dir, "git", "prune-packed")
			}
			return handle.CommitObject(plumbing.NewHash(sha))
		})
		if err != nil {
			t.Errorf("readGoGit() error = %v; want nil (the retry must recover the commit packed mid-read)", err)
		}
	}) {
		return
	}

	t.Run("a broken pack index fails object reads and is not kept", func(t *testing.T) {
		dir, brokenRepo := newStandaloneRepo(t)
		gitkit.MustRun(t, dir, "git", "tag", "v1")
		gitkit.MustRun(t, dir, "git", "repack", "-a", "-d")
		gitkit.MustRun(t, dir, "git", "prune-packed")
		indexes, err := filepath.Glob(filepath.Join(dir, ".git", "objects", "pack", "*.idx"))
		if err != nil || len(indexes) != 1 {
			t.Fatalf("Glob(*.idx) = (%v, %v); want one index", indexes, err)
		}
		sound, err := os.ReadFile(indexes[0])
		if err != nil {
			t.Fatalf("ReadFile(idx) error = %v", err)
		}
		// git writes an index read-only.
		if err := os.Chmod(indexes[0], 0o644); err != nil {
			t.Fatalf("Chmod(idx) error = %v", err)
		}
		if err := os.WriteFile(indexes[0], []byte("broken"), 0o644); err != nil {
			t.Fatalf("WriteFile(broken idx) error = %v", err)
		}

		if tags, err := brokenRepo.TagRefs(""); err == nil {
			t.Errorf("TagRefs() over a broken index = (%v, nil); want an error", tags)
		}
		if _, err := brokenRepo.HeadDetached(); err != nil {
			t.Errorf("HeadDetached() over a broken index error = %v; want nil", err)
		}

		if err := os.WriteFile(indexes[0], sound, 0o644); err != nil {
			t.Fatalf("WriteFile(sound idx) error = %v", err)
		}
		if tags, err := brokenRepo.TagRefs(""); err != nil || len(tags) != 1 {
			t.Errorf("TagRefs() over the restored index = (%v, %v); want one tag", tags, err)
		}
	})
}

// packIndexFixtureBlobs is how many blobs the pack of the heap test's repository holds.
const packIndexFixtureBlobs = 100_000

// packIndexMinBytesPerObject is the least a pack index holds per object once a packed object was read:
// the decoded index and go-git's map from each offset back to its object's name.
const packIndexMinBytesPerObject = 64

// releasedHeapSlack is how far above the heap before the read the live heap may stay once the store released its memory.
const releasedHeapSlack = 1 << 20

// TestObjectStore_ReleaseReturnsPackIndexMemory reads a packed commit of a repository with a large pack.
// The pack holds packIndexFixtureBlobs blobs and the commit.
// The read decodes the index of every pack, so a waiting process's reads of a large repository leave the same index live.
// It checks that the read keeps the pack index live and that each way a store releases its memory drops it:
// a store left idle on a fake clock, with a ref polled during the idle period and after it, and ReleaseObjectMemory.
// It logs the live heap the index held and, on the real clock, how long the index took to decode.
// It measures the whole process's heap, so it calls no t.Parallel and its steps run one after another.
func TestObjectStore_ReleaseReturnsPackIndexMemory(t *testing.T) {
	tiergate.Require(t, 1)
	tests := []struct {
		name string
		// fakeClock runs the step in a synctest bubble, where release can wait out the idle period.
		fakeClock bool
		release   func(t *testing.T, repo *Repo)
	}{
		{"IdleStore", true, func(t *testing.T, repo *Repo) {
			// A waiter's polls of a ref must neither postpone the release nor bring the index back.
			time.Sleep(objectCacheIdle / 2)
			if _, err := repo.HeadDetached(); err != nil {
				t.Fatalf("HeadDetached() error = %v; want nil", err)
			}
			time.Sleep(objectCacheIdle / 2)
			synctest.Wait()
			if _, err := repo.HeadDetached(); err != nil {
				t.Fatalf("HeadDetached() error = %v; want nil", err)
			}
		}},
		{"ReleaseObjectMemory", false, func(*testing.T, *Repo) { ReleaseObjectMemory() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			step := func(t *testing.T) {
				dir, repo := newStandaloneRepo(t)
				writePackedBlobs(t, dir, packIndexFixtureBlobs)
				head := gitkit.RevParse(t, dir, "HEAD")
				// An earlier step's last read leaves its index live.
				ReleaseObjectMemory()
				before := liveHeapBytes()

				started := time.Now()
				if _, err := repo.CommitParents(head); err != nil {
					t.Fatalf("CommitParents(%s) error = %v; want nil", head, err)
				}
				decoded := time.Since(started)
				held := liveHeapBytes()
				if want := before + packIndexFixtureBlobs*packIndexMinBytesPerObject; held < want {
					t.Fatalf("live heap after a read = %d bytes; want at least %d (the read keeps the pack index of %d objects)", held, want, packIndexFixtureBlobs)
				}

				tt.release(t, repo)
				released := liveHeapBytes()
				t.Logf("pack index of %d objects: the first read took %v and left %d KiB live, %d bytes per object; live heap %d KiB before the read, %d KiB after the release",
					packIndexFixtureBlobs, decoded, (held-before)>>10, (held-before)/packIndexFixtureBlobs, before>>10, released>>10)
				if released > before+releasedHeapSlack {
					t.Errorf("live heap after the release = %d bytes; want at most %d (the store drops its pack index)", released, before+releasedHeapSlack)
				}
				if parents, err := repo.CommitParents(head); err != nil || len(parents) != 1 {
					t.Errorf("CommitParents(%s) after the release = (%v, %v); want one parent", head, parents, err)
				}
			}
			if tt.fakeClock {
				synctest.Test(t, step)
				return
			}
			step(t)
		})
	}
}

// writePackedBlobs writes count distinct blobs into one new pack of the repository at dir, through git fast-import.
// The pack also holds a new commit on main over the tree of the one before.
func writePackedBlobs(t *testing.T, dir string, count int) {
	t.Helper()
	var stream strings.Builder
	for i := range count {
		content := fmt.Sprintf("blob %d\n", i)
		fmt.Fprintf(&stream, "blob\ndata %d\n%s\n", len(content), content)
	}
	stream.WriteString("commit refs/heads/main\ncommitter t <t@example.com> 0 +0000\ndata 7\npacked\n\nfrom refs/heads/main^0\n\n")
	if _, err := gitexec.RunStdin([]string{"fast-import", "--quiet"}, dir, stream.String()); err != nil {
		t.Fatalf("git fast-import of %d blobs error = %v", count, err)
	}
}

// liveHeapBytes collects twice and returns the bytes of the heap objects still reachable.
func liveHeapBytes() uint64 {
	runtime.GC()
	runtime.GC()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	return stats.HeapAlloc
}
