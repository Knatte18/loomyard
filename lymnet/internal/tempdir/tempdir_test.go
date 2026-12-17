package tempdir

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// Not parallel: it sets `TMPDIR`.
func TestRunDirectories(t *testing.T) {
	tiercheck.Require(t, 0)
	base := t.TempDir()
	root, err := openRoot(base)
	if err != nil {
		t.Fatalf("openRoot: %v", err)
	}

	old := time.Now().Add(-time.Hour)
	entries := []struct {
		name       string
		held, aged bool
		wantSwept  bool
	}{
		{name: "rdead", aged: true, wantSwept: true},
		{name: "rheld", held: true, aged: true},
		{name: "rfresh"},
		{name: "other", aged: true},
	}
	for _, entry := range entries {
		dir := filepath.Join(root, entry.name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		lock, err := filelock.Acquire(filepath.Join(dir, lockFileName))
		if err != nil {
			t.Fatal(err)
		}
		if entry.held {
			t.Cleanup(func() { _ = lock.Release() })
		} else if err := lock.Release(); err != nil {
			t.Fatal(err)
		}
		if entry.aged {
			if err := os.Chtimes(dir, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	sweep(root, time.Now())
	for _, entry := range entries {
		_, err := os.Lstat(filepath.Join(root, entry.name))
		if swept := errors.Is(err, fs.ErrNotExist); swept != entry.wantSwept {
			t.Errorf("sweep removed %s = %v; want %v", entry.name, swept, entry.wantSwept)
		}
	}

	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := openRoot(base); err == nil {
		t.Error("openRoot accepted a root of mode 0755")
	}

	t.Setenv("TMPDIR", t.TempDir())
	outer, removeOuter, err := NewRun()
	if err != nil {
		t.Fatalf("NewRun: %v", err)
	}
	t.Setenv("TMPDIR", outer)
	inner, removeInner, err := NewRun()
	if err != nil {
		t.Fatalf("NewRun inside a run directory: %v", err)
	}
	if filepath.Dir(inner) != filepath.Dir(outer) {
		t.Errorf("NewRun inside %s = %s; want a directory beside it", outer, inner)
	}
	if err := removeInner(); err != nil {
		t.Errorf("remove: %v", err)
	}

	readOnly := filepath.Join(outer, "readonly")
	if err := os.Mkdir(readOnly, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(readOnly, "file"), nil, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(readOnly, 0o500); err != nil {
		t.Fatal(err)
	}
	// Restored so that a failed removal still leaves a tree the test's own cleanup can delete.
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o700) })
	if err := removeOuter(); err != nil {
		t.Errorf("remove over a read-only tree: %v", err)
	}
	if _, err := os.Lstat(outer); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lstat(%s) after remove = %v; want fs.ErrNotExist", outer, err)
	}
}
