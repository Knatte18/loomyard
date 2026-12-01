// gostore_test.go covers how a Go distribution's stream is kept as a version's directory in the Go directory.

package farmserve

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStoreGoKeepsADistributionOnlyWithItsGoBinary(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// existing are the files, by path, that the version's directory already holds.
		existing map[string]string
		// stream are the files, by path, of the distribution that is sent.
		stream  map[string]string
		wantErr string
		// wantGo is the content of the kept bin/go; empty means no version directory is kept.
		wantGo string
		// wantAbsent is a path that the kept version directory does not hold.
		wantAbsent string
	}{
		{"ADirectoryWithoutAGoBinaryIsReplaced", map[string]string{"stale": "x"}, map[string]string{"bin/go": "new"},
			"", "new", "stale"},
		{"ADirectoryWithAGoBinaryIsKept", map[string]string{"bin/go": "old"}, map[string]string{"bin/go": "new"},
			"", "old", ""},
		{"ADistributionWithoutAGoBinaryIsRefused", nil, map[string]string{"README": "x"},
			"no go binary at bin/go", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := &machine{goDir: t.TempDir()}
			target := filepath.Join(m.goDir, "go1.99.0")
			for name, content := range tt.existing {
				mustDo(t, os.MkdirAll(filepath.Dir(filepath.Join(target, name)), 0o755))
				mustDo(t, os.WriteFile(filepath.Join(target, name), []byte(content), 0o755))
			}
			staging := filepath.Join(m.goDir, ".incoming-test")
			mustDo(t, os.Mkdir(staging, 0o755))

			err := m.storeGo("go1.99.0", io.NopCloser(distributionStream(t, tt.stream)), staging)

			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("storeGo() error = %v; want one naming %q", err, tt.wantErr)
			}
			kept, readErr := os.ReadFile(filepath.Join(target, "bin", "go"))
			if tt.wantGo == "" && readErr == nil || tt.wantGo != "" && string(kept) != tt.wantGo {
				t.Errorf("kept bin/go = %q, %v; want %q", kept, readErr, tt.wantGo)
			}
			if tt.wantAbsent != "" {
				if _, err := os.Stat(filepath.Join(target, tt.wantAbsent)); !os.IsNotExist(err) {
					t.Errorf("Stat(%s) error = %v; want the replaced directory's file gone", tt.wantAbsent, err)
				}
			}
		})
	}
}

// distributionStream returns a tar stream of the regular files in files, by path.
func distributionStream(t *testing.T, files map[string]string) io.Reader {
	t.Helper()
	var stream bytes.Buffer
	archive := tar.NewWriter(&stream)
	for name, content := range files {
		mustDo(t, archive.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(content))}))
		_, err := archive.Write([]byte(content))
		mustDo(t, err)
	}
	mustDo(t, archive.Close())
	return &stream
}
