// Package prockit is the one stand-in for the Linux /proc tree that tests of several packages read.
// It writes a fake proc root and returns recordings of the host kernel's proc files.
// It imports only the standard library.
package prockit

import (
	"embed"
	"os"
	"path/filepath"
	"testing"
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
