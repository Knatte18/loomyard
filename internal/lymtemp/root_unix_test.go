// root_unix_test.go — tests for MkdirPrivate and SessionDir, whose 0700 mode and owner check Windows does not carry.

//go:build !windows

package lymtemp

import (
	"os"
	"path/filepath"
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
	root := t.TempDir()
	// The first four bytes of the SHA-256 of "/hubs/one/task", hex-encoded.
	want := filepath.Join(root, "se1273428")

	for range 2 {
		got, err := SessionDir(root, "/hubs/one/task")
		if err != nil || got != want {
			t.Fatalf("SessionDir(%q) = %q, %v; want %q", "/hubs/one/task", got, err, want)
		}
	}
	info, err := os.Lstat(want)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("Lstat(%q) = (%v, %v); want a directory of mode 0700", want, info, err)
	}
	if other, err := SessionDir(root, "/hubs/one/other"); err != nil || other == want || filepath.Dir(other) != root {
		t.Errorf("SessionDir(%q) = %q, %v; want another directory under %s", "/hubs/one/other", other, err, root)
	}
	// A clock past the creation grace makes every lockless run directory a candidate.
	later := func() time.Time { return time.Now().Add(time.Hour) }
	if report := (&Root{path: root, now: later}).Sweep(false); len(report.Candidates) != 0 {
		t.Errorf("Sweep() candidates = %q; want none, since a session directory is never swept", report.Candidates)
	}
}
