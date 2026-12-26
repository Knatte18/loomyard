// buildcache_integration_test.go covers Trim through the go command's own report of its cache directory.

package buildcache_test

import (
	"os"
	"path/filepath"
	"slices"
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

// everyRowTwice returns each shipped row and then each again, all but those with a cache the test does not seed.
func everyRowTwice() []langtable.Row {
	rows := slices.DeleteFunc(langtable.Shipped().Rows(), func(row langtable.Row) bool {
		return row.Gate.BuildCache != langtable.BuildCacheNone && row.Gate.BuildCache != langtable.BuildCacheGo
	})
	return slices.Concat(rows, rows)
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

			reports, err := buildcache.Trim(t.Context(), []langtable.Row{languageRow(t, "go")}, now, true)
			if err != nil || len(reports) != 1 || reports[0].Skipped == "" || reports[0].Dir != "" || reports[0].RemovedFiles != 0 {
				t.Errorf("Trim(go) with %s=%s = %+v, %v; want a skip that reads no cache", tt.variable, tt.value, reports, err)
			}
			if _, err := os.Stat(old); err != nil {
				t.Errorf("a skipped trim touched the seeded entry: %v", err)
			}
		})
	}

	t.Run("AHubOfEveryLanguageTrimsTheCacheTheGoCommandNamesOnce", func(t *testing.T) {
		hub := everyRowTwice()
		reports, err := buildcache.Trim(t.Context(), hub, now, true)
		if err != nil || len(reports) != len(hub) {
			t.Fatalf("Trim(every row twice) = %+v, %v; want %d reports and no error", reports, err, len(hub))
		}
		want := buildcache.Report{Scoper: "go", Dir: cache, RemovedFiles: 1, RemovedBytes: 3}
		if !slices.Contains(reports, want) {
			t.Errorf("Trim(every row twice) = %+v; want it to hold %+v", reports, want)
		}
		for i, report := range reports {
			skipped := report.Skipped != "" && report.Dir == "" && report.RemovedFiles == 0
			if report.Scoper != hub[i].Name || !skipped && report != want {
				t.Errorf("report %d = %+v; want one of %s that reads no cache", i, report, hub[i].Name)
			}
		}
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Errorf("the unused entry survived the trim: stat err %v", err)
		}
	})
}
