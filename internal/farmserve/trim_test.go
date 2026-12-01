// trim_test.go covers which cache items a trim removes, and how each kind of item is removed.

package farmserve

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestChooseTrim(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	at := func(minute int) time.Time { return time.Unix(int64(minute)*60, 0) }
	// Every row's bound is 80 bytes, so a trim's target is the literal 60.
	tests := []struct {
		name  string
		items []cacheItem
		want  []string
	}{
		{"TheLeastRecentlyUsedGoUntilTheTargetHolds", []cacheItem{
			{path: "new", bytes: 30, lastUse: at(3)},
			{path: "old", bytes: 40, lastUse: at(1)},
			{path: "mid", bytes: 30, lastUse: at(2)},
		}, []string{"old"}},
		{"ABinaryInUseStays", []cacheItem{
			{path: "new", bytes: 30, lastUse: at(3)},
			{path: "old", bytes: 40, lastUse: at(1), inUse: true},
			{path: "mid", bytes: 30, lastUse: at(2)},
		}, []string{"mid", "new"}},
		{"NothingGoesUnderTheTarget", []cacheItem{
			{path: "old", bytes: 20, lastUse: at(1)},
			{path: "new", bytes: 30, lastUse: at(2)},
		}, nil},
		{"HoldingLessThanTheBoundButMoreThanTheTargetTrims", []cacheItem{
			{path: "new", bytes: 25, lastUse: at(3)},
			{path: "old", bytes: 20, lastUse: at(1)},
			{path: "mid", bytes: 25, lastUse: at(2)},
		}, []string{"old"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, item := range chooseTrim(tt.items, 80) {
				got = append(got, item.path)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("chooseTrim(bound 80) = %q; want %q", got, tt.want)
			}
		})
	}
}

// makeWritable opens every directory below dir for writing, so t's cleanup can remove the read-only modules.
func makeWritable(dir string) {
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o755)
		}
		return nil
	})
}

// writeAged writes size bytes to the file at path, below directories it creates, and sets its modification time to when.
func writeAged(t *testing.T, path string, size int, when time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func TestTrimRemovesEveryKindOfItem(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	at := func(minute int) time.Time { return time.Unix(int64(minute)*60, 0) }
	dir := t.TempDir()
	// Registered after TempDir, so it runs before TempDir's removal.
	t.Cleanup(func() { makeWritable(dir) })
	moduleDir := filepath.Join(dir, lymdirs.FarmGoModCacheDirName, "example.com", "m@v1.0.0")
	cacheFile := filepath.Join(dir, lymdirs.FarmGoCacheDirName, "ab", "entry")
	prebuiltFile := filepath.Join(dir, lymdirs.FarmPrebuiltDirName, "runner")
	logFile := filepath.Join(dir, lymdirs.FarmLogName)
	// The bound is 1 MB, so the target is 768 KB: the log alone holds more, so the trim reaches it last.
	writeAged(t, filepath.Join(moduleDir, "m.go"), 100<<10, at(1))
	if err := os.Chtimes(moduleDir, at(1), at(1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(moduleDir, 0o555); err != nil {
		t.Fatal(err)
	}
	writeAged(t, cacheFile, 100<<10, at(2))
	writeAged(t, prebuiltFile, 100<<10, at(3))
	writeAged(t, logFile, 800<<10, at(4))

	(&ramRoot{dir: dir, boundMB: 1}).trim()

	for _, gone := range []string{moduleDir, cacheFile, prebuiltFile} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of %s after the trim = %v; want it removed", gone, err)
		}
	}
	if info, err := os.Stat(logFile); err != nil || info.Size() != 0 {
		t.Errorf("stat of the log after the trim = %v, %v; want it present and empty", info, err)
	}
}

func TestModuleCacheItemsKeepsEachDownloadedFileAnItem(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	at := time.Unix(60, 0)
	modFile := filepath.Join(dir, "cache", "download", "example.com", "m", "@v", "v1.0.0.mod")
	zipFile := filepath.Join(dir, "cache", "download", "example.com", "m", "@v", "v1.0.0.zip")
	extracted := filepath.Join(dir, "example.com", "m@v1.0.0")
	writeAged(t, modFile, 10, at)
	writeAged(t, zipFile, 10, at)
	writeAged(t, filepath.Join(extracted, "m.go"), 10, at)

	items, err := moduleCacheItems(dir)
	if err != nil {
		t.Fatalf("moduleCacheItems() error = %v", err)
	}

	got := map[string]int{}
	for _, item := range items {
		got[item.path] = item.kind
	}
	want := map[string]int{modFile: itemFile, zipFile: itemFile, extracted: itemModuleDir}
	if !maps.Equal(got, want) {
		t.Errorf("moduleCacheItems() kinds by path = %v; want %v", got, want)
	}
}

func TestRunningBinariesHoldsTheTestProcessExecutable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	if !runningBinaries()[executable] {
		t.Errorf("runningBinaries() lacks %s, the executable of this live process", executable)
	}
}
