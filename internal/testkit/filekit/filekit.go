// Package filekit writes the files a test starts from.
//
// Each function creates the missing directories above a file and replaces a file that is already there.
// It fails the test when a write fails.
// The kit imports the standard library only.
package filekit

import (
	"os"
	"path/filepath"
	"testing"
)

// Write writes content to the file at path with mode 0644.
func Write(tb testing.TB, path, content string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		tb.Fatalf("filekit: create the directory of %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		tb.Fatalf("filekit: write %s: %v", path, err)
	}
}

// WriteIn writes content to the file at rel, a slash-separated path relative to dir, with mode 0644.
func WriteIn(tb testing.TB, dir, rel, content string) {
	tb.Helper()
	Write(tb, filepath.Join(dir, filepath.FromSlash(rel)), content)
}

// WriteTree writes files, keyed by slash-separated path relative to root, with mode 0644.
func WriteTree(tb testing.TB, root string, files map[string]string) {
	tb.Helper()
	for rel, content := range files {
		WriteIn(tb, root, rel, content)
	}
}
