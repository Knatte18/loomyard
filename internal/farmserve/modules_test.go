// modules_test.go covers the install of a run's module stream into the module cache.

package farmserve

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// moduleStream returns a tar stream of the files, a map from entry name to content.
func moduleStream(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var stream bytes.Buffer
	writer := tar.NewWriter(&stream)
	for name, content := range files {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return stream.Bytes()
}

func TestReceiveModules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const modFile = "example.com/m/@v/v1.0.0.mod"
	tests := []struct {
		name  string
		files map[string]string
		// extraBytes is added to the stream's length to give the length the caller names.
		extraBytes int64
		// prepare lays out the module cache before the install; it may return a directory the install must leave empty.
		prepare func(t *testing.T, cache string) (untouched string)
		// wantErr is what the error holds; empty means the install succeeds.
		wantErr string
		// wantFile is the content the file modFile holds in the download directory afterwards; empty means it is absent.
		wantFile string
	}{
		{name: "AModuleFileIsInstalled", files: map[string]string{modFile: "module m"}, wantFile: "module m"},
		{name: "AModuleCacheThatDoesNotExistIsCreated", files: map[string]string{modFile: "module m"}, wantFile: "module m",
			prepare: func(t *testing.T, cache string) string {
				if err := os.Remove(cache); err != nil {
					t.Fatal(err)
				}
				return ""
			}},
		{name: "AFileTheCacheHoldsIsKept", files: map[string]string{modFile: "new"}, wantFile: "old",
			prepare: func(t *testing.T, cache string) string {
				path := filepath.Join(cache, "cache", "download", "example.com", "m", "@v", "v1.0.0.mod")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
					t.Fatal(err)
				}
				return ""
			}},
		{name: "AnEntryThatIsNoModuleFileIsRefused", files: map[string]string{"example.com/m/@v/list": "v1.0.0"},
			wantErr: `"example.com/m/@v/list" is no module file`},
		{name: "AStreamEndingShortOfItsLengthIsRefused", files: map[string]string{modFile: "module m"}, extraBytes: 512,
			wantErr: "the module stream ended after"},
		{name: "ASymlinkInTheModulePathIsRefusedAndNothingIsWrittenThroughIt", files: map[string]string{modFile: "module m"},
			wantErr: "is no directory",
			prepare: func(t *testing.T, cache string) string {
				elsewhere := t.TempDir()
				download := filepath.Join(cache, "cache", "download")
				if err := os.MkdirAll(download, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(elsewhere, filepath.Join(download, "example.com")); err != nil {
					t.Fatal(err)
				}
				return elsewhere
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cache := t.TempDir()
			untouched := ""
			if tt.prepare != nil {
				untouched = tt.prepare(t, cache)
			}
			stream := moduleStream(t, tt.files)

			err := receiveModules(bytes.NewReader(stream), int64(len(stream))+tt.extraBytes,
				filepath.Join(t.TempDir(), "staging"), cache, nil)

			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("receiveModules() error = %v; want one holding %q", err, tt.wantErr)
			}
			got, readErr := os.ReadFile(filepath.Join(cache, "cache", "download", "example.com", "m", "@v", "v1.0.0.mod"))
			if tt.wantFile == "" && untouched == "" {
				if readErr == nil {
					t.Errorf("the refused stream left the file with %q", got)
				}
			} else if tt.wantFile != "" && string(got) != tt.wantFile {
				t.Errorf("the module file = %q, %v; want %q", got, readErr, tt.wantFile)
			}
			if untouched != "" {
				entries, err := os.ReadDir(untouched)
				if err != nil || len(entries) != 0 {
					t.Errorf("the directory the symlink names = %v, %v; want it empty", entries, err)
				}
			}
		})
	}
}
