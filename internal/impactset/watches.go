// watches.go finds the top-level tests marked `//lym:watch` in `_test.go` files.
// It also names those of them that no changed path concerns.

package impactset

import (
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
)

const watchMarker = "//lym:watch"

// watchLine is the `//lym:watch` marker.
var watchLine = argumentMarker(watchMarker, "it scopes")

// WatchMalformed is a `//lym:watch` line that names no pattern, or a pattern `path.Match` rejects.
const WatchMalformed GuardScanKind = "watch-malformed"

// WatchedTest is a test marked `//lym:watch`, with the file patterns whose change concerns it.
type WatchedTest struct {
	// Name is the top-level test function's name.
	Name string
	// File is the worktree-relative, slash-separated path of the test file declaring the test.
	File string
	// Tier is the tier of File, or 0 when the file names none.
	Tier int
	// Patterns are the marker's `path.Match` patterns, in comment order.
	// A pattern holding a `/` matches a worktree-relative path, and any other matches a path's base name.
	Patterns []string
}

// FindWatchedTests returns, per package directory, the tests with a `//lym:watch <pattern>...` line in their doc comment.
// Each directory's tests are sorted by name.
// The caller passes the package directories, worktree-relative and slash-separated.
func FindWatchedTests(worktree string, dirs []string) (map[string][]WatchedTest, error) {
	return findMarkedTests(worktree, dirs, func(test WatchedTest) string { return test.Name },
		func(markers fileMarkers) markedTests[WatchedTest] { return markers.watched })
}

// watchedTests returns the tests of the file marked `//lym:watch`, in file order.
func (f testFile) watchedTests() ([]WatchedTest, error) {
	tier := FileTier(f.syntax)
	var tests []WatchedTest
	err := f.eachMarkedTest(watchLine, func(test string, placed []placedMarker) error {
		var patterns []string
		for _, line := range placed {
			if bad := malformedWatch(line.arguments); bad != "" {
				return f.scanError(WatchMalformed, line.line,
					fmt.Sprintf("%s; way forward: write the marker as `%s <pattern>...` with `path.Match` patterns", bad, watchMarker))
			}
			patterns = append(patterns, line.arguments...)
		}
		tests = append(tests, WatchedTest{Name: test, File: f.rel, Tier: tier, Patterns: patterns})
		return nil
	})
	return tests, err
}

// UnwatchedTests returns, per package directory of watched, the sorted names of its tests that changedPaths leave alone.
// It lists a name once per such test.
// A test is left alone when no changed path matches one of its patterns and its own file did not change.
// A directory with no such test is left out, and an empty result is nil.
func UnwatchedTests(watched map[string][]WatchedTest, changedPaths []string) map[string][]string {
	var unwatched map[string][]string
	for dir, tests := range watched {
		for _, test := range tests {
			if slices.Contains(changedPaths, test.File) || slices.ContainsFunc(changedPaths, func(changed string) bool { return test.watches(changed) }) {
				continue
			}
			if unwatched == nil {
				unwatched = map[string][]string{}
			}
			unwatched[dir] = append(unwatched[dir], test.Name)
		}
		sort.Strings(unwatched[dir])
	}
	return unwatched
}

// watches reports whether one of the test's patterns matches the worktree-relative, slash-separated changed path.
func (w WatchedTest) watches(changed string) bool {
	for _, pattern := range w.Patterns {
		subject := path.Base(changed)
		if strings.Contains(pattern, "/") {
			subject = changed
		}
		if matched, _ := path.Match(pattern, subject); matched {
			return true
		}
	}
	return false
}

// malformedWatch returns what is wrong with a marker's patterns, or "" when there is at least one and each is valid.
func malformedWatch(patterns []string) string {
	if len(patterns) == 0 {
		return watchMarker + " names no pattern"
	}
	for _, pattern := range patterns {
		if _, err := path.Match(pattern, ""); err != nil {
			return fmt.Sprintf("%s pattern %q is malformed: %v", watchMarker, pattern, err)
		}
	}
	return ""
}
