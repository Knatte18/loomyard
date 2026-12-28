// samename.go finds which tests a run over several packages may leave out by name alone.

package impactset

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// SkippableByName returns leftOut without the names a skip by name alone would take from another test.
// leftOut holds, per package directory, the names of the top-level tests a run of the packages at dirs leaves out.
// It lists a name once per left-out declaration.
// A name stays only when no directory of dirs declares a test of that name more often than leftOut lists it there.
// Directories are relative to worktree and slash-separated, and one left with no name is left out.
// Build constraints are not read, so a file only another platform compiles still counts.
func SkippableByName(worktree string, dirs []string, leftOut map[string][]string) (map[string][]string, error) {
	names := slices.Compact(slices.Sorted(func(yield func(string) bool) {
		for _, dirNames := range leftOut {
			for _, name := range dirNames {
				if !yield(name) {
					return
				}
			}
		}
	}))
	if len(names) == 0 {
		return nil, nil
	}
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = regexp.QuoteMeta(name)
	}
	declaration := regexp.MustCompile(`(?m)^func (` + strings.Join(quoted, "|") + `)\(`)
	taken := map[string]bool{}
	for _, dir := range dirs {
		absolute := filepath.Join(worktree, filepath.FromSlash(dir))
		entries, err := os.ReadDir(absolute)
		if err != nil {
			return nil, fmt.Errorf("impactset: read %s: %w", dir, err)
		}
		// A package and its external test package share the directory and may each declare a name.
		declared := map[string]int{}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), "_test.go") {
				continue
			}
			source, err := os.ReadFile(filepath.Join(absolute, entry.Name()))
			if err != nil {
				return nil, fmt.Errorf("impactset: read a test file of %s: %w", dir, err)
			}
			for _, match := range declaration.FindAllSubmatch(source, -1) {
				declared[string(match[1])]++
			}
		}
		for _, name := range leftOut[dir] {
			declared[name]--
		}
		for name, unlisted := range declared {
			if unlisted > 0 {
				taken[name] = true
			}
		}
	}
	var skippable map[string][]string
	for _, dir := range slices.Sorted(maps.Keys(leftOut)) {
		kept := slices.DeleteFunc(slices.Clone(leftOut[dir]), func(name string) bool { return taken[name] })
		if len(kept) == 0 {
			continue
		}
		if skippable == nil {
			skippable = map[string][]string{}
		}
		skippable[dir] = kept
	}
	return skippable, nil
}
