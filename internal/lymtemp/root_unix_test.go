// root_unix_test.go — tests for MkdirPrivate and SessionDir, whose 0700 mode and owner check Windows does not carry.

//go:build !windows

package lymtemp

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMkdirPrivate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("creates a 0700 directory", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "private")
		if err := MkdirPrivate(path); err != nil {
			t.Fatalf("MkdirPrivate(%q) = %v; want nil", path, err)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("Lstat(%q) = (%v, %v); want a directory of mode 0700", path, info, err)
		}
	})

	t.Run("accepts an existing 0700 directory", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "private")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := MkdirPrivate(path); err != nil {
			t.Errorf("MkdirPrivate(%q) = %v; want nil", path, err)
		}
	})

	t.Run("refuses an existing 0755 directory", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "open")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := MkdirPrivate(path); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("MkdirPrivate(%q) = %v; want an error naming the path", path, err)
		}
	})

	t.Run("refuses a link to a directory", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		target := filepath.Join(base, "target")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(base, "link")
		if err := fslink.CreateDirLink(path, target); err != nil {
			t.Fatalf("create link: %v", err)
		}
		if err := MkdirPrivate(path); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("MkdirPrivate(%q) = %v; want an error naming the path", path, err)
		}
	})
}

func TestSessionDir(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := newTestRoot(t)
	// The owner exists while SessionDir runs and is removed before the sweep.
	goneOwner := filepath.Join(t.TempDir(), "task")
	if err := os.Mkdir(goneOwner, 0o700); err != nil {
		t.Fatal(err)
	}
	gone, err := SessionDir(root.Path(), goneOwner)
	if err != nil || filepath.Dir(gone) != root.Path() || !strings.HasPrefix(filepath.Base(gone), "s") {
		t.Fatalf("SessionDir(%q) = %q, %v; want a directory named s... under %s", goneOwner, gone, err, root.Path())
	}
	if again, err := SessionDir(root.Path(), goneOwner); err != nil || again != gone {
		t.Fatalf("SessionDir(%q) again = %q, %v; want %q", goneOwner, again, err, gone)
	}
	info, err := os.Lstat(gone)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("Lstat(%q) = (%v, %v); want a directory of mode 0700", gone, info, err)
	}
	if owner, err := os.ReadFile(gone + ".owner"); err != nil || string(owner) != goneOwner {
		t.Errorf("owner file of %s = %q, %v; want %q", gone, owner, err, goneOwner)
	}
	liveOwner := t.TempDir()
	live, err := SessionDir(root.Path(), liveOwner)
	if err != nil || live == gone || filepath.Dir(live) != root.Path() {
		t.Errorf("SessionDir(%q) = %q, %v; want another directory under %s", liveOwner, live, err, root.Path())
	}
	if _, err := SessionDir(root.Path(), "relative/owner"); err == nil {
		t.Errorf("SessionDir(%q) error = nil; want a refusal of a relative owner", "relative/owner")
	}
	missingOwner := filepath.Join(t.TempDir(), "missing")
	if _, err := SessionDir(root.Path(), missingOwner); err == nil || !strings.Contains(err.Error(), missingOwner) {
		t.Errorf("SessionDir(%q) = %v; want an error naming the missing owner", missingOwner, err)
	}
	// An owner file naming another owner stands for a hash collision, which must not share the directory.
	if err := os.WriteFile(live+".owner", []byte("/another/owner"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SessionDir(root.Path(), liveOwner); err == nil || !strings.Contains(err.Error(), "/another/owner") {
		t.Errorf("SessionDir(%q) = %v; want an error naming the other owner", liveOwner, err)
	}
	if err := os.WriteFile(live+".owner", []byte(liveOwner), 0o600); err != nil {
		t.Fatal(err)
	}
	// A session directory with no owner file names nothing that bounds its life.
	unowned := filepath.Join(root.Path(), "s00000000")
	if err := os.Mkdir(unowned, 0o700); err != nil {
		t.Fatal(err)
	}
	// An owner file whose directory is gone, and a temporary one a crash left, belong to no directory.
	orphans := []string{
		filepath.Join(root.Path(), "s0orphan.owner"),
		filepath.Join(root.Path(), "s0crashed.owner.123456"),
	}
	for _, orphan := range orphans {
		if err := os.WriteFile(orphan, []byte("/some/owner"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.RemoveAll(goneOwner); err != nil {
		t.Fatal(err)
	}

	want := append([]string{gone}, orphans...)
	slices.Sort(want)
	dry := root.Sweep(false)
	slices.Sort(dry.Candidates)
	if !slices.Equal(dry.Candidates, want) || len(dry.Failures) != 0 {
		t.Errorf("Sweep(false) = %+v; want candidates %v", dry, want)
	}
	if _, err := os.Lstat(gone); err != nil {
		t.Errorf("Lstat(%q) after the dry run = %v; want it kept", gone, err)
	}
	report := root.Sweep(true)
	slices.Sort(report.Candidates)
	if !slices.Equal(report.Candidates, want) || len(report.Failures) != 0 {
		t.Errorf("Sweep(true) = %+v; want candidates %v removed", report, want)
	}
	for _, orphan := range orphans {
		if _, err := os.Lstat(orphan); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lstat(%q) after the sweep = %v; want it removed", orphan, err)
		}
	}
	for _, removed := range []string{gone, gone + ".owner"} {
		if _, err := os.Lstat(removed); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lstat(%q) after the sweep = %v; want it removed", removed, err)
		}
	}
	for _, kept := range []string{live, live + ".owner", unowned} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("Lstat(%q) after the sweep = %v; want it kept", kept, err)
		}
	}
}

func TestSessionDir_OwnedByADeadRunDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := newTestRoot(t)
	deadRun := filepath.Join(root.Path(), "rdead")
	makeRunDirectory(t, deadRun, true, creationGrace+time.Minute)
	session, err := SessionDir(root.Path(), deadRun)
	if err != nil {
		t.Fatalf("SessionDir(%q) = %v", deadRun, err)
	}

	want := []string{deadRun, session}
	slices.Sort(want)
	for _, apply := range []bool{false, true} {
		report := root.Sweep(apply)
		slices.Sort(report.Candidates)
		if !slices.Equal(report.Candidates, want) || len(report.Failures) != 0 {
			t.Errorf("Sweep(%t) = %+v; want candidates %v", apply, report, want)
		}
	}
	for _, removed := range []string{deadRun, session, session + ".owner"} {
		if _, err := os.Lstat(removed); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Lstat(%q) after the applied sweep = %v; want it removed", removed, err)
		}
	}
}
