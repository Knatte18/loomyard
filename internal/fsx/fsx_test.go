// fsx_test.go tests the filesystem-safety primitives in fsx.go.

package fsx_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestPathGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{"empty string", "", true},
		{"absolute path on unix", "/absolute/path", true},
		{"absolute path on windows", "C:\\absolute\\path", true},
		{"path with .. component", "foo/../bar", true},
		{"path with .. at start", "../foo", true},
		{"valid relative path", "valid/path.txt", false},
		{"valid relative single file", "file.txt", false},
		{"valid nested path", "a/b/c/d.txt", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := fsx.PathGuard(tt.path)
			if (err != nil) != tt.wantErr {
				t.Errorf("PathGuard(%q) error = %v, wantErr %v", tt.path, err, tt.wantErr)
			}
		})
	}
}

func TestAtomicWrite(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tmpDir := t.TempDir()

	t.Run("creates file with correct content", func(t *testing.T) {
		relPath := "file.txt"
		content := "test content"
		if err := fsx.AtomicWrite(tmpDir, relPath, content); err != nil {
			t.Fatalf("AtomicWrite failed: %v", err)
		}

		fullPath := filepath.Join(tmpDir, relPath)
		got, err := os.ReadFile(fullPath)
		if err != nil {
			t.Fatalf("ReadFile failed: %v", err)
		}
		if string(got) != content {
			t.Errorf("content = %q, want %q", string(got), content)
		}
	})

	t.Run("creates parent directories", func(t *testing.T) {
		relPath := "deep/nested/path/file.txt"
		content := "nested content"
		if err := fsx.AtomicWrite(tmpDir, relPath, content); err != nil {
			t.Fatalf("AtomicWrite failed: %v", err)
		}

		fullPath := filepath.Join(tmpDir, relPath)
		got, err := os.ReadFile(fullPath)
		if err != nil {
			t.Fatalf("ReadFile failed: %v", err)
		}
		if string(got) != content {
			t.Errorf("content = %q, want %q", string(got), content)
		}
	})

	t.Run("no temp file left on disk", func(t *testing.T) {
		relPath := "atomic.txt"
		if err := fsx.AtomicWrite(tmpDir, relPath, "content"); err != nil {
			t.Fatalf("AtomicWrite failed: %v", err)
		}

		entries, err := os.ReadDir(tmpDir)
		if err != nil {
			t.Fatalf("ReadDir failed: %v", err)
		}

		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".tmp-") {
				t.Errorf("found temp file: %s", entry.Name())
			}
		}
	})
}

func TestAtomicWriteInExistingDir_KeepsTheModeAndLeavesAMissingDirectoryAlone(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "file")
	for _, mode := range []os.FileMode{0o600, 0o644, 0o755, 0o444} {
		content := mode.String()
		if err := fsx.AtomicWriteInExistingDir(path, []byte(content), mode); err != nil {
			t.Fatalf("AtomicWriteInExistingDir(mode %v) = %v; want nil", mode, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat after a write with mode %v = %v; want nil", mode, err)
		}
		if got := info.Mode().Perm(); got != mode {
			t.Errorf("mode after a write with mode %v = %v", mode, got)
		}
		if got, err := os.ReadFile(path); err != nil || string(got) != content {
			t.Errorf("content after a write with mode %v = %q, %v; want %q, nil", mode, got, err, content)
		}
	}

	missing := filepath.Join(dir, "missing")
	if err := fsx.AtomicWriteInExistingDir(filepath.Join(missing, "file"), []byte("x"), 0o644); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("AtomicWriteInExistingDir(missing directory) = %v; want fs.ErrNotExist", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir = %v; want nil", err)
	}
	if len(entries) != 1 || entries[0].Name() != "file" {
		t.Errorf("directory holds %v after the writes; want the file alone", entries)
	}
}

//testtiming:keep pins the exported byte writer's absolute-path, binary-data and overwrite contract, which AtomicWrite's string subtests reach only through delegation
func TestAtomicWriteBytes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("writes binary data creating missing parent directories", func(t *testing.T) {
		absPath := filepath.Join(t.TempDir(), "deep/nested/f.bin")
		data := []byte{0x00, 0x01, 0x02, 0xff}

		if err := fsx.AtomicWriteBytes(absPath, data); err != nil {
			t.Fatalf("AtomicWriteBytes failed: %v", err)
		}

		got, err := os.ReadFile(absPath)
		if err != nil {
			t.Fatalf("ReadFile failed: %v", err)
		}
		if string(got) != string(data) {
			t.Errorf("content = %v, want %v", got, data)
		}
	})

	t.Run("overwrites existing file", func(t *testing.T) {
		absPath := filepath.Join(t.TempDir(), "overwrite.txt")

		if err := fsx.AtomicWriteBytes(absPath, []byte("initial")); err != nil {
			t.Fatalf("first AtomicWriteBytes failed: %v", err)
		}
		if err := fsx.AtomicWriteBytes(absPath, []byte("overwritten")); err != nil {
			t.Fatalf("second AtomicWriteBytes failed: %v", err)
		}

		got, err := os.ReadFile(absPath)
		if err != nil {
			t.Fatalf("ReadFile failed: %v", err)
		}
		if string(got) != "overwritten" {
			t.Errorf("content = %q, want %q", string(got), "overwritten")
		}
	})
}
