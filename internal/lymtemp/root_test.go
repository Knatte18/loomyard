// root_test.go — tests for how the temp root is located, created and checked (root.go).

package lymtemp

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func fixedClock() time.Time {
	return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
}

// entryNames lists the names directly inside dir.
func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestOpenRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	uid := os.Getuid()

	t.Run("creates a private root", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), rootName(uid))
		root, err := openRoot(path, uid, fixedClock)
		if err != nil {
			t.Fatalf("openRoot: %v", err)
		}
		if root.Path() != path {
			t.Errorf("Path() = %q, want %q", root.Path(), path)
		}
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			t.Fatalf("root not created as a directory: %v", err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Errorf("mode = %04o, want 0700", info.Mode().Perm())
		}
	})

	t.Run("area root is named by uid and hub path, created private, and holds a run directory the sweep spares", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		one := AreaRootPath(base, uid, "/hubs/one")
		two := AreaRootPath(base, uid, "/hubs/two")
		if one == two {
			t.Fatalf("two hub paths share the area root %q", one)
		}
		for _, path := range []string{one, two} {
			if !regexp.MustCompile(`^lyma-` + strconv.Itoa(uid) + `-[0-9a-f]{8}$`).MatchString(filepath.Base(path)) {
				t.Errorf("area root name %q does not match lyma-<uid>-<8 hex>", filepath.Base(path))
			}
		}
		root, err := openRoot(one, uid, fixedClock)
		if err != nil {
			t.Fatalf("openRoot: %v", err)
		}
		info, err := os.Lstat(one)
		if err != nil || !info.IsDir() {
			t.Fatalf("area root not created as a directory: %v", err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Errorf("mode = %04o, want 0700", info.Mode().Perm())
		}
		dir, err := root.NewRun()
		if err != nil {
			t.Fatalf("NewRun: %v", err)
		}
		if filepath.Dir(dir) != one {
			t.Errorf("run directory %q is not directly under %q", dir, one)
		}
		if runtime.GOOS != "windows" {
			runInfo, err := os.Lstat(dir)
			if err != nil || runInfo.Mode().Perm() != 0o700 {
				t.Errorf("run directory mode = %v, err %v, want 0700", runInfo, err)
			}
		}
		report := root.Sweep(true)
		if len(report.Candidates) != 0 {
			t.Errorf("sweep took %v, want the held run directory left in place", report.Candidates)
		}
		if _, err := os.Lstat(dir); err != nil {
			t.Errorf("run directory gone after the sweep: %v", err)
		}
	})

	t.Run("reopens an existing root", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), rootName(uid))
		for range 2 {
			if _, err := openRoot(path, uid, fixedClock); err != nil {
				t.Fatalf("openRoot: %v", err)
			}
		}
	})

	t.Run("refuses a root that is a link", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		target := filepath.Join(base, "target")
		if err := os.Mkdir(target, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(base, rootName(uid))
		if err := fslink.CreateDirLink(path, target); err != nil {
			t.Fatalf("create link: %v", err)
		}
		_, err := openRoot(path, uid, fixedClock)
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("error = %v, want one naming %q", err, path)
		}
		if names := entryNames(t, target); len(names) != 0 {
			t.Errorf("link target holds %v, want nothing created", names)
		}
	})

	t.Run("refuses a missing parent", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "absent", rootName(uid))
		_, err := openRoot(path, uid, fixedClock)
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("error = %v, want one naming %q", err, path)
		}
		if _, statErr := os.Lstat(filepath.Dir(path)); statErr == nil {
			t.Error("a missing parent was created")
		}
	})

	if runtime.GOOS == "windows" {
		return
	}

	t.Run("refuses a mode other than 0700", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), rootName(uid))
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := openRoot(path, uid, fixedClock)
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("error = %v, want one naming %q", err, path)
		}
		if names := entryNames(t, path); len(names) != 0 {
			t.Errorf("root holds %v, want nothing created", names)
		}
	})

	t.Run("refuses another owner", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), rootName(uid))
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := openRoot(path, uid+1, fixedClock)
		if err == nil || !strings.Contains(err.Error(), path) {
			t.Fatalf("error = %v, want one naming %q", err, path)
		}
		if names := entryNames(t, path); len(names) != 0 {
			t.Errorf("root holds %v, want nothing created", names)
		}
	})
}

func TestResolveRootPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	uid := os.Getuid()
	name := rootName(uid)
	base := filepath.Join(string(filepath.Separator), "var", "tmp")
	root := filepath.Join(base, name)
	areaRoot := AreaRootPath(base, uid, "/hubs/one")
	otherAreaRoot := AreaRootPath(base, uid+1, "/hubs/one")

	rows := []struct {
		name    string
		tempDir string
		want    string
	}{
		{"plain temp directory", base, root},
		{"inherited run directory under a root", filepath.Join(root, runPrefix+"123456"), root},
		{"run-prefixed directory whose parent is not a root", filepath.Join(base, "elsewhere", runPrefix+"123456"), filepath.Join(base, "elsewhere", runPrefix+"123456", name)},
		{"directory under a root without the run prefix", filepath.Join(root, "x123456"), filepath.Join(root, "x123456", name)},
		{"inherited session directory under a root", filepath.Join(root, sessionPrefix+"0a1b2c3d"), root},
		{"run directory under an area root of this uid", filepath.Join(areaRoot, runPrefix+"abcd"), areaRoot},
		{"run directory under an area root of another uid", filepath.Join(otherAreaRoot, runPrefix+"abcd"), filepath.Join(otherAreaRoot, runPrefix+"abcd", name)},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if got := resolveRootPath(row.tempDir, uid); got != row.want {
				t.Errorf("resolveRootPath(%q) = %q, want %q", row.tempDir, got, row.want)
			}
		})
	}
}
