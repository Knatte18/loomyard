// copy_test.go covers CopyNotes and IsCopyTempName against real files in t.TempDir().
// Every test here is in tier 0 and spawns nothing.

package friction

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeFile writes content to path, creating its parent directories, failing the test on any error.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
	}
}

// dirNames returns the sorted entry names of dir, failing the test on a read error.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir(%q) = %v; want nil", dir, err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// TestCopyNotes_CopiesOnlyNotesNotSkipped copies a directory into a destination holding a leftover temp file.
// The directory holds notes, the report, a non-note file, a subdirectory of notes and a note named in skip.
// Only the notes not skipped land, with their content, each reported once in order;
// the leftover temp file is gone and the source is unchanged.
func TestCopyNotes_CopiesOnlyNotesNotSkipped(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "runs", "some-slug")
	writeFile(t, filepath.Join(src, "a.md"), "note a")
	writeFile(t, filepath.Join(src, "b.md"), "note b")
	writeFile(t, filepath.Join(src, "handed.md"), "handed before")
	writeFile(t, filepath.Join(src, ReportFileName), "report")
	writeFile(t, filepath.Join(src, "covered.json"), "{}")
	writeFile(t, filepath.Join(src, "nested", "c.md"), "nested note")
	writeFile(t, filepath.Join(dst, "a.md"+copyTempSuffix), "partial")

	var renamed []string
	if err := CopyNotes(src, dst, []string{"handed.md"}, func(name string) { renamed = append(renamed, name) }); err != nil {
		t.Fatalf("CopyNotes() = %v; want nil", err)
	}

	if want := []string{"a.md", "b.md"}; !slices.Equal(renamed, want) {
		t.Errorf("CopyNotes() renamed %v; want %v", renamed, want)
	}
	if got, want := dirNames(t, dst), []string{"a.md", "b.md"}; !slices.Equal(got, want) {
		t.Errorf("destination holds %v; want %v", got, want)
	}
	for name, want := range map[string]string{"a.md": "note a", "b.md": "note b"} {
		got, err := os.ReadFile(filepath.Join(dst, name))
		if err != nil {
			t.Fatalf("ReadFile(%q) = %v; want nil", name, err)
		}
		if string(got) != want {
			t.Errorf("copy of %s = %q; want %q", name, got, want)
		}
	}
	if got, want := dirNames(t, src), []string{"a.md", "b.md", "covered.json", "handed.md", "nested", ReportFileName}; !slices.Equal(got, want) {
		t.Errorf("source holds %v after the copy; want %v", got, want)
	}
}

// TestCopyNotes_AbsentSourceCopiesNothing pins that a source directory that does not exist is no error.
// The destination is left uncreated.
func TestCopyNotes_AbsentSourceCopiesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dst := filepath.Join(t.TempDir(), "dst")
	if err := CopyNotes(filepath.Join(t.TempDir(), "missing"), dst, nil, nil); err != nil {
		t.Fatalf("CopyNotes(absent source) = %v; want nil", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Errorf("Stat(destination) = %v; want it absent", err)
	}
}

// TestIsCopyTempName pins which names read as a copy's temp name.
func TestIsCopyTempName(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		file string
		want bool
	}{
		{"TempName", "note.md.copying", true},
		{"Note", "note.md", false},
		{"Report", ReportFileName, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := IsCopyTempName(tt.file); got != tt.want {
				t.Errorf("IsCopyTempName(%q) = %v; want %v", tt.file, got, tt.want)
			}
		})
	}
}
