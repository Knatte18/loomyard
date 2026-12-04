// Package prockit is the one stand-in for the Linux /proc tree that tests of several packages read.
// It writes a fake proc root and returns recordings of the host kernel's proc files.
// It imports only the standard library and fslink.
package prockit

import (
	"embed"
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fslink"
)

//go:embed testdata/*.txt
var recordings embed.FS

// Recording returns the text of the recorded proc file testdata/name.
// testdata/SOURCES.md names the command and the host that produced each file.
func Recording(t *testing.T, name string) string {
	t.Helper()
	data, err := recordings.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("ReadFile(testdata/%s) = %v; want nil", name, err)
	}
	return string(data)
}

// WriteLinks writes the cwd and exe links of the process name under root, whose directory exists.
// The targets need not exist.
func WriteLinks(t *testing.T, root, name, cwd, exe string) {
	t.Helper()
	if err := fslink.CreateDirLink(filepath.Join(root, name, "cwd"), cwd); err != nil {
		t.Fatalf("CreateDirLink(%s/cwd, %s) = %v; want nil", name, cwd, err)
	}
	if err := fslink.CreateFileLink(filepath.Join(root, name, "exe"), exe); err != nil {
		t.Fatalf("CreateFileLink(%s/exe, %s) = %v; want nil", name, exe, err)
	}
}

// WriteStat writes the stat file of the process name under root, creating its directory.
func WriteStat(t *testing.T, root, name, stat string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v; want nil", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644); err != nil {
		t.Fatalf("WriteFile(%s/stat) = %v; want nil", dir, err)
	}
}

// WriteEntry writes the status and cgroup files of the process name under root.
// A file whose content is empty is left out.
func WriteEntry(t *testing.T, root, name, status, cgroup string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%s) = %v; want nil", dir, err)
	}
	for file, content := range map[string]string{"status": status, "cgroup": cgroup} {
		if content == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s/%s) = %v; want nil", dir, file, err)
		}
	}
}
