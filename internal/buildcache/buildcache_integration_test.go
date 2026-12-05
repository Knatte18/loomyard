// buildcache_integration_test.go covers Trim through the go command's own report of its cache directory.

package buildcache_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/buildcache"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// languageRow returns the shipped language row named name.
func languageRow(t *testing.T, name string) langtable.Row {
	t.Helper()
	row, ok := langtable.Shipped().Lookup(name)
	if !ok {
		t.Fatalf("the shipped language table holds no row %q", name)
	}
	return row
}

// TestTrim is not parallel: it points GOCACHE at a seeded cache with t.Setenv, so the trim never reaches the real one.
func TestTrim(t *testing.T) {
	tiergate.Require(t, 1)

	cache := t.TempDir()
	t.Setenv("GOCACHE", cache)
	if err := os.WriteFile(filepath.Join(cache, "README"), []byte("cache"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := filepath.Join(cache, "ab", "ab"+strings.Repeat("0", 62)+"-d")
	if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old, []byte("123"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(old, now.Add(-buildcache.MaxUnused-2*time.Hour), now.Add(-buildcache.MaxUnused-2*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// The skips run first, while the seeded entry is still there to survive them.
	for _, tt := range []struct {
		name, variable, value string
	}{
		{"HostWithoutTheGoCommandIsSkipped", "PATH", t.TempDir()},
		{"DisabledGoCacheIsSkipped", "GOCACHE", "off"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tt.variable, tt.value)

			report, err := buildcache.Trim(t.Context(), languageRow(t, "go"), now, true)
			if err != nil || report.Skipped == "" || report.Dir != "" || report.RemovedFiles != 0 {
				t.Errorf("Trim(go) with %s=%s = %+v, %v; want a skip that reads no cache", tt.variable, tt.value, report, err)
			}
			if _, err := os.Stat(old); err != nil {
				t.Errorf("a skipped trim touched the seeded entry: %v", err)
			}
		})
	}

	t.Run("GoScoperTrimsTheCacheTheGoCommandNames", func(t *testing.T) {
		report, err := buildcache.Trim(t.Context(), languageRow(t, "go"), now, true)
		want := buildcache.Report{Scoper: "go", Dir: cache, RemovedFiles: 1, RemovedBytes: 3}
		if err != nil || report != want {
			t.Errorf("Trim(go) = %+v, %v; want %+v, nil", report, err, want)
		}
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Errorf("the unused entry survived the trim: stat err %v", err)
		}
	})

	t.Run("ScoperWithoutARowIsSkipped", func(t *testing.T) {
		report, err := buildcache.Trim(t.Context(), languageRow(t, "none"), now, true)
		if err != nil || report.Skipped == "" || report.Dir != "" || report.RemovedFiles != 0 {
			t.Errorf("Trim(none) = %+v, %v; want a skip that reads no cache", report, err)
		}
	})
}
