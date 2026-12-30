// only.go finds the top-level tests marked `//lym:only <key>...` in `_test.go` files.

package impactset

import (
	"context"
	"fmt"
	"maps"
	"slices"
)

// onlyLine is the `//lym:only` marker.
var onlyLine = argumentMarker("//lym:only", "it holds back")

// OnlyMalformed is a `//lym:only` line that names no gate key.
const OnlyMalformed GuardScanKind = "only-malformed"

// OnlyTest is a test marked `//lym:only`: the gate keys whose calls run it, and the tier of the file declaring it.
type OnlyTest struct {
	// Name is the top-level test function's name.
	Name string
	// Tier is the tier of the file declaring the test, from its `tiergate.Require` calls or else its build constraint.
	// A file of the network module names it through `tiercheck.Require`.
	Tier int
	// Keys are the gate keys the marker names, sorted and without repeats.
	Keys []string
}

// ModuleOnlyTests returns, per package directory of the module at moduleDir, the tests marked `//lym:only`.
// It also returns the directory of every package of the module.
// Each directory is module-relative and slash-separated.
// A rejected marker is a *GuardScanError.
// ctx bounds the listing of the packages.
func ModuleOnlyTests(ctx context.Context, moduleDir string) (only map[string][]OnlyTest, dirs []string, err error) {
	absolute, dirs, err := modulePackageDirs(ctx, moduleDir)
	if err != nil {
		return nil, nil, err
	}
	only, err = FindOnlyTests(absolute, dirs)
	return only, dirs, err
}

// FindOnlyTests returns, per package directory, the tests with a `//lym:only <key>...` line in their doc comment.
// Each directory's tests are sorted by name, and each test carries the tier of its file.
// A directory with no such test is left out.
// The caller passes the package directories, worktree-relative and slash-separated.
// A rejected marker is a *GuardScanError.
func FindOnlyTests(worktree string, dirs []string) (map[string][]OnlyTest, error) {
	only, err := findMarkedTests(worktree, dirs, func(test OnlyTest) string { return test.Name },
		func(markers fileMarkers) markedTests[OnlyTest] { return markers.only })
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(only, func(_ string, tests []OnlyTest) bool { return len(tests) == 0 })
	return only, nil
}

// onlyTests returns the tests of the file marked `//lym:only`, in file order.
func (f testFile) onlyTests() ([]OnlyTest, error) {
	tier := FileTier(f.syntax)
	var tests []OnlyTest
	err := f.eachMarkedTest(onlyLine, func(test string, placed []placedMarker) error {
		var keys []string
		for _, line := range placed {
			if len(line.arguments) == 0 {
				return f.scanError(OnlyMalformed, line.line,
					fmt.Sprintf("%s names no gate key; way forward: write the marker as `%s <key>...` with the gate keys that run the test", onlyLine.text, onlyLine.text))
			}
			keys = append(keys, line.arguments...)
		}
		slices.Sort(keys)
		tests = append(tests, OnlyTest{Name: test, Tier: tier, Keys: slices.Compact(keys)})
		return nil
	})
	return tests, err
}
