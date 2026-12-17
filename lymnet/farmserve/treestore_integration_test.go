// treestore_integration_test.go covers a hub's tree store against real git repositories:
// what it takes from a run's stream, what it checks out and lists as held, and its removal by a trim.

package farmserve

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/internal/gitstore"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// runGit runs git with args in dir, with stdin as its input, and returns what it printed.
func runGit(t *testing.T, dir string, stdin io.Reader, args ...string) string {
	t.Helper()
	out, err := gitstore.Run(t.Context(), dir, stdin, args...)
	mustDo(t, err)
	return out
}

// commitTree writes name with content into the repository at dir, commits it and returns the commit's tree.
func commitTree(t *testing.T, dir, name, content string) string {
	t.Helper()
	mustDo(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	runGit(t, dir, nil, "add", ".")
	runGit(t, dir, nil, "-c", "user.name=Test", "-c", "user.email=test@test.com", "commit", "-m", name)
	return strings.TrimSpace(runGit(t, dir, nil, "rev-parse", "HEAD^{tree}"))
}

// treePack returns a pack of the objects of tree in the repository at dir that none of held reaches.
func treePack(t *testing.T, dir, tree string, held []string) []byte {
	t.Helper()
	args := []string{"rev-list", "--objects", tree}
	if len(held) > 0 {
		args = append(append(args, "--not"), held...)
	}
	return []byte(runGit(t, dir, strings.NewReader(runGit(t, dir, nil, args...)), "pack-objects", "--stdout"))
}

// presentTrees returns the names among trees that the repository at dir holds as trees.
func presentTrees(t *testing.T, dir string, trees []string) []string {
	t.Helper()
	var present []string
	answers := runGit(t, dir, strings.NewReader(strings.Join(trees, "\n")+"\n"), "cat-file", "--batch-check")
	for line := range strings.Lines(answers) {
		if fields := strings.Fields(line); len(fields) == 3 && fields[1] == "tree" {
			present = append(present, fields[0])
		}
	}
	return present
}

// held returns the trees the store lists as held, newest first.
func (s *treeStore) held() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readHeld()
}

func TestTreeStoreIsMadeAnewAfterAFailedCheckoutOnceNoLeaseReliesOnIt(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	source := t.TempDir()
	runGit(t, source, nil, "init", "-b", "main")
	first := commitTree(t, source, "a.txt", "first\n")
	store := newTreeStore(t.TempDir(), "ab")
	index := filepath.Join(t.TempDir(), "index")
	pack := treePack(t, source, first, nil)
	mustDo(t, store.checkOut(bytes.NewReader(pack), int64(len(pack)), first, t.TempDir(), index))
	garbage := []byte("not a pack")

	// Two leases are told the store holds the first tree, and the one whose pack is broken fails first.
	for range 2 {
		if told := store.joinLease(); !slices.Equal(told, []string{first}) {
			t.Fatalf("joinLease() = %q; want %q", told, []string{first})
		}
	}
	if err := store.checkOut(bytes.NewReader(garbage), int64(len(garbage)), first, t.TempDir(), index); err == nil {
		t.Fatal("checkOut(garbage pack) error = nil; want the pack refused")
	}
	sibling := t.TempDir()
	if err := store.checkOut(bytes.NewReader(nil), 0, first, sibling, index); err != nil {
		t.Errorf("checkOut() of the tree the sibling lease was told of = %v; want it checked out with no pack", err)
	} else if content, err := os.ReadFile(filepath.Join(sibling, "a.txt")); err != nil || string(content) != "first\n" {
		t.Errorf("ReadFile(a.txt) of the sibling's checkout = %q, %v; want %q", content, err, "first\n")
	}
	store.leaveLease()
	store.leaveLease()
	if _, err := os.Stat(store.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(store) after the last lease ended error = %v; want the broken store removed", err)
	}

	dir := t.TempDir()
	mustDo(t, store.checkOut(bytes.NewReader(pack), int64(len(pack)), first, dir, index))
	if content, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(content) != "first\n" {
		t.Errorf("ReadFile(a.txt) after the store was made anew = %q, %v; want %q", content, err, "first\n")
	}
	// With no other lease relying on the store, a failed checkout removes it at once.
	if err := store.checkOut(bytes.NewReader(garbage), int64(len(garbage)), first, t.TempDir(), index); err == nil {
		t.Fatal("checkOut(garbage pack) error = nil; want the pack refused")
	}
	if _, err := os.Stat(store.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(store) error = %v; want the broken store removed", err)
	}
}

func TestTreeStoreChecksOutAndListsHeldTrees(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	source := t.TempDir()
	runGit(t, source, nil, "init", "-b", "main")
	first := commitTree(t, source, "a.txt", "first\n")
	root := t.TempDir()
	store := newTreeStore(root, "ab")
	index := filepath.Join(t.TempDir(), "index")

	if held := store.held(); held != nil {
		t.Errorf("held() of a new store = %q; want none", held)
	}
	pack := treePack(t, source, first, nil)
	stream := bytes.NewReader(append(slices.Clone(pack), "rest"...))
	dir := t.TempDir()
	mustDo(t, store.checkOut(stream, int64(len(pack)), first, dir, index))
	rest, err := io.ReadAll(stream)
	if err != nil || string(rest) != "rest" {
		t.Errorf("stream after the pack = %q, %v; want the bytes past the pack left unread", rest, err)
	}
	if content, err := os.ReadFile(filepath.Join(dir, "a.txt")); err != nil || string(content) != "first\n" {
		t.Errorf("ReadFile(a.txt) = %q, %v; want %q", content, err, "first\n")
	}

	second := commitTree(t, source, "a.txt", "second\n")
	pack = treePack(t, source, second, presentTrees(t, source, store.held()))
	mustDo(t, store.checkOut(bytes.NewReader(pack), int64(len(pack)), second, t.TempDir(), index))
	if held := store.held(); !slices.Equal(held, []string{second, first}) {
		t.Errorf("held() = %q; want %q", held, []string{second, first})
	}
	// A tree the store holds checks out with no pack.
	mustDo(t, store.checkOut(bytes.NewReader(nil), 0, first, t.TempDir(), index))
	if held := store.held(); !slices.Equal(held, []string{first, second}) {
		t.Errorf("held() after the first tree's second checkout = %q; want %q", held, []string{first, second})
	}
	for _, tree := range []string{"--help", "HEAD"} {
		if err := store.checkOut(bytes.NewReader(nil), 0, tree, t.TempDir(), index); err == nil {
			t.Errorf("checkOut(%q) error = nil; want a refusal of a name that is no object name", tree)
		}
	}

	items, err := treeStoreItems(filepath.Join(root, netdirs.FarmTreeStoreDirName))
	if err != nil || len(items) != 1 || items[0].path != store.dir || items[0].kind != itemTreeStore || items[0].bytes == 0 {
		t.Fatalf("treeStoreItems() = %+v, %v; want the one store as an item", items, err)
	}
	mustDo(t, removeItem(items[0]))
	if _, err := os.Stat(store.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Stat(store) error = %v; want the store removed whole", err)
	}
	if held := store.held(); held != nil {
		t.Errorf("held() of a removed store = %q; want none", held)
	}
}
