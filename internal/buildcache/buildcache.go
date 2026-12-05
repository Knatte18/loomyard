// Package buildcache trims the shared build cache of the hub's language of the entries no build used for a set age.
// The cache is the one the build cache kind of the hub's language row names:
// a registry keyed by that kind holds each kind's trim, and the kind none keeps no cache this package trims.
//
// The go row reads the cache directory from `go env GOCACHE`.
// The go command refreshes an entry's modification time when a build uses it, but only once that time is an hour old,
// so the time lags the entry's last use by at most an hour.
// The go command's own trim takes only entries unused for five days, too loose a bound when many worktrees build at once.
// The row removes only entries in the cache's two-hex-digit subdirectories:
// the entry files, and the directories that hold a cached executable.
// It refuses a directory without the README the go command writes into every cache it opens,
// so a wrong path removes nothing.
// A build that looks up an entry after the trim removed it rebuilds it;
// a build that looked it up just before the removal can fail on the missing file, and passes when run again.
package buildcache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// MaxUnused is how long a build cache entry may go unused before a trim removes it.
const MaxUnused = 24 * time.Hour

const (
	// goCommand is the go toolchain's command, which names its cache directory.
	goCommand = "go"
	// goCacheReadme is the file the go command writes at the root of every build cache it opens.
	goCacheReadme = "README"
	// goCacheOff is what the go command reports as its cache directory when it has no cache.
	goCacheOff = "off"
	// goMtimeRefreshInterval is the most by which the go command lets an entry's modification time lag its last use.
	goMtimeRefreshInterval = time.Hour
)

// errGoCacheOff is the go row's locate error for a host whose go build cache is disabled.
var errGoCacheOff = errors.New("go env GOCACHE reports the build cache as off")

var (
	goCacheSubdirPattern = regexp.MustCompile(`^[0-9a-f]{2}$`)
	goCacheEntryPattern  = regexp.MustCompile(`^[0-9a-f]{64}-[ad]$`)
)

// Report is the outcome of one trim.
// RemovedFiles and RemovedBytes count the entries the trim removed, or in a dry run would remove.
// Skipped says why the trim touched no cache, and is empty when it read one.
type Report struct {
	Scoper       string `json:"scoper"`
	Dir          string `json:"dir,omitempty"`
	RemovedFiles int    `json:"removed_files"`
	RemovedBytes int64  `json:"removed_bytes"`
	Skipped      string `json:"skipped,omitempty"`
}

// languageTrim is one build cache kind's code:
// how to find its cache, and how to trim the entries of it unused since cutoff.
// Both are nil for a kind that keeps no cache.
type languageTrim struct {
	locate func(ctx context.Context) (string, error)
	trim   func(dir string, cutoff time.Time, apply bool) (files int, bytes int64, err error)
}

// trims holds each build cache kind's trim, keyed by the kind a language row names.
var trims = map[langtable.BuildCacheKind]languageTrim{
	langtable.BuildCacheNone: {},
	langtable.BuildCacheGo:   {locate: locateGoCache, trim: trimGoCache},
}

// Trim counts the entries of a build cache unused for MaxUnused before now.
// The cache is the one the build cache kind of the language row language names.
// It removes them only when apply is true, so a dry run and an apply count the same entries.
// A row whose kind keeps no cache reports Skipped and no error.
// So does the go kind on a host with no go command or with its build cache disabled.
// A failed removal is returned once every other entry has been tried, beside the counts of the entries removed.
func Trim(ctx context.Context, language langtable.Row, now time.Time, apply bool) (Report, error) {
	report := Report{Scoper: language.Name}
	row := trims[language.Gate.BuildCache]
	if row.locate == nil {
		report.Skipped = fmt.Sprintf("the %q scoper has no build cache to trim", language.Name)
		return report, nil
	}
	dir, err := row.locate(ctx)
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, errGoCacheOff) {
		report.Skipped = err.Error()
		return report, nil
	}
	if err != nil {
		return report, err
	}
	report.Dir = dir
	report.RemovedFiles, report.RemovedBytes, err = row.trim(dir, now.Add(-MaxUnused), apply)
	return report, err
}

// locateGoCache returns the build cache directory the go command on PATH uses.
// An absent go command is an error matching exec.ErrNotFound, and a disabled cache one matching errGoCacheOff.
func locateGoCache(ctx context.Context) (string, error) {
	cmd := exec.CommandContext(ctx, goCommand, "env", "GOCACHE")
	logger.Info("build cache trim: spawning go env GOCACHE")
	out, err := cmd.Output()
	logger.Info("build cache trim: go env GOCACHE ended", "error", err)
	if err != nil {
		return "", fmt.Errorf("build cache trim: go env GOCACHE: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == goCacheOff {
		return "", errGoCacheOff
	}
	return dir, nil
}

// trimGoCache counts the entries of the Go build cache at dir unused since cutoff, with their total size.
// An entry's modification time may lag its last use, so it takes only one older than cutoff by that lag too.
// It removes them when apply is true.
// It refuses a dir that holds no README, and it touches nothing outside the two-hex-digit subdirectories.
// An entry another process removed first is no error.
func trimGoCache(dir string, cutoff time.Time, apply bool) (files int, bytes int64, err error) {
	if _, err := os.Stat(filepath.Join(dir, goCacheReadme)); err != nil {
		return 0, 0, fmt.Errorf("build cache trim: %s holds no %s, so it is no go build cache: %w; way forward: point GOCACHE at the go command's cache, then re-run lym cleanup", dir, goCacheReadme, err)
	}
	subdirs, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0, fmt.Errorf("build cache trim: list %s: %w", dir, err)
	}
	modifiedBefore := cutoff.Add(-goMtimeRefreshInterval)
	var failures []error
	for _, subdir := range subdirs {
		if !subdir.IsDir() || !goCacheSubdirPattern.MatchString(subdir.Name()) {
			continue
		}
		subdirPath := filepath.Join(dir, subdir.Name())
		entries, err := os.ReadDir(subdirPath)
		if err != nil {
			failures = append(failures, err)
			continue
		}
		for _, entry := range entries {
			if !(entry.IsDir() || entry.Type().IsRegular()) || !goCacheEntryPattern.MatchString(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.ModTime().Before(modifiedBefore) {
				continue
			}
			path := filepath.Join(subdirPath, entry.Name())
			size, remove := info.Size(), os.Remove
			if entry.IsDir() {
				remove = os.RemoveAll
				if size, err = executableEntrySize(path); err != nil {
					if !errors.Is(err, os.ErrNotExist) {
						failures = append(failures, err)
					}
					continue
				}
			}
			if apply {
				if err := remove(path); err != nil {
					if !errors.Is(err, os.ErrNotExist) {
						failures = append(failures, err)
					}
					continue
				}
			}
			files++
			bytes += size
		}
	}
	if len(failures) > 0 {
		return files, bytes, fmt.Errorf("build cache trim: %d entries or subdirectories failed under %s: %w", len(failures), dir, errors.Join(failures...))
	}
	return files, bytes, nil
}

// executableEntrySize returns the total size of the files in the directory the go command keeps a cached executable in.
func executableEntrySize(dir string) (int64, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var size int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			return 0, err
		}
		size += info.Size()
	}
	return size, nil
}
