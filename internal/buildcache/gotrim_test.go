// gotrim_test.go covers which entries of a Go build cache the go row's trim counts and removes.
// It is an internal test because the row's walk runs only after `go env GOCACHE`, which a tier0 test cannot spawn.

package buildcache

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTrims_CoverEveryBuildCacheKind pins that trims holds an entry for every declared build cache kind.
func TestTrims_CoverEveryBuildCacheKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.BuildCacheKinds() {
		if _, ok := trims[kind]; !ok {
			t.Errorf("trims holds no entry for the build cache kind %s; want one per declared kind", kind)
		}
	}
}

func TestTrimGoCache(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	cutoff := now.Add(-24 * time.Hour)
	entry := func(prefix, suffix string) string {
		return filepath.Join(prefix[:2], prefix+strings.Repeat("0", 64-len(prefix))+suffix)
	}
	// Each seeded entry's path under the cache, its age and whether a trim at cutoff takes it.
	// An executable entry is a directory holding one file.
	// The entry aged 24h30m may have been used up to an hour after its modification time, so it is kept.
	seeded := []struct {
		rel        string
		age        time.Duration
		taken      bool
		executable bool
	}{
		{rel: entry("ab", "-a"), age: 26 * time.Hour, taken: true},
		{rel: entry("cd", "-d"), age: 48 * time.Hour, taken: true},
		{rel: entry("0a", "-d"), age: 48 * time.Hour, taken: true, executable: true},
		{rel: entry("0b", "-d"), age: 2 * time.Hour, executable: true},
		{rel: entry("ef", "-d"), age: 24*time.Hour + 30*time.Minute},
		{rel: "trim.txt", age: 48 * time.Hour},
		{rel: filepath.Join("fuzz", "corpus"), age: 48 * time.Hour},
		{rel: filepath.Join("ab", "not-an-entry"), age: 48 * time.Hour},
	}
	seed := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, goCacheReadme), []byte("cache"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, file := range seeded {
			path := filepath.Join(dir, file.rel)
			content := path
			if file.executable {
				content = filepath.Join(path, "tool")
			}
			if err := os.MkdirAll(filepath.Dir(content), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(content, []byte("12345"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, now.Add(-file.age), now.Add(-file.age)); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	const wantFiles, wantBytes = 3, 15

	for _, tt := range []struct {
		name  string
		apply bool
	}{
		{"DryRunCountsTheOldEntriesAndRemovesNothing", false},
		{"ApplyRemovesOnlyTheOldEntries", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := seed(t)
			files, bytes, err := trimGoCache(dir, cutoff, tt.apply)
			if err != nil || files != wantFiles || bytes != wantBytes {
				t.Errorf("trimGoCache(apply %v) = %d, %d, %v; want %d, %d, nil", tt.apply, files, bytes, err, wantFiles, wantBytes)
			}
			for _, file := range seeded {
				_, statErr := os.Stat(filepath.Join(dir, file.rel))
				if gone, wantGone := os.IsNotExist(statErr), tt.apply && file.taken; gone != wantGone {
					t.Errorf("%s removed = %v; want %v", file.rel, gone, wantGone)
				}
			}
		})
	}

	for _, tt := range []struct {
		name string
		mode fs.FileMode
	}{
		{"AFailedRemovalIsReturnedAfterTheOtherEntriesAreTried", 0o555},
		{"AnUnlistableSubdirectoryIsReturnedAfterTheOtherEntriesAreTried", 0o000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("permission bits do not block a directory's listing or writes on Windows or for root")
			}

			dir := seed(t)
			permkit.Chmod(t, filepath.Join(dir, "ab"), tt.mode)
			files, bytes, err := trimGoCache(dir, cutoff, true)
			// Every taken entry but the one under the restricted subdirectory is removed and counted.
			if err == nil || files != wantFiles-1 || bytes != wantBytes-5 {
				t.Errorf("trimGoCache() with a %v subdirectory = %d, %d, %v; want %d, %d and an error", tt.mode, files, bytes, err, wantFiles-1, wantBytes-5)
			}
			if _, err := os.Stat(filepath.Join(dir, entry("ab", "-a"))); os.IsNotExist(err) {
				t.Errorf("the entry of the restricted subdirectory is gone: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, entry("cd", "-d"))); !os.IsNotExist(err) {
				t.Errorf("the entry of another subdirectory survived: stat err %v", err)
			}
		})
	}

	t.Run("RefusesADirectoryWithoutTheReadme", func(t *testing.T) {
		t.Parallel()

		dir := seed(t)
		if err := os.Remove(filepath.Join(dir, goCacheReadme)); err != nil {
			t.Fatal(err)
		}
		files, _, err := trimGoCache(dir, cutoff, true)
		if err == nil || !strings.Contains(err.Error(), "way forward") || files != 0 {
			t.Errorf("trimGoCache() without a README = %d files, %v; want a refusal naming the way forward", files, err)
		}
		for _, file := range seeded {
			if _, err := os.Stat(filepath.Join(dir, file.rel)); err != nil {
				t.Errorf("%s was removed from a directory without the README: %v", file.rel, err)
			}
		}
	})
}
