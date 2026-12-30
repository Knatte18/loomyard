// testhelpers.go finds the test-side files a test file reaches by its imports, such as a module of shared test steps.

package importimpact

import (
	"maps"
	"path"
	"slices"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// ChangedHelpers returns the test files of worktree that reach another test-side file of changed.
// Each maps to every other test-side file it reaches, sorted.
// A test file reaches what it imports, directly or through other test-side files.
// It also reaches each test-side file in its directory or above that the reader says selects below.
// What such a file imports is reached too.
// Every path is a worktree-relative slash path, and testSide reports whether one is test-side.
// tracked are the files git tracks, and row is the language's row.
func ChangedHelpers[S any](worktree string, changed []string, tracked TrackedFiles, row langtable.Row, reader Reader[S], testSide func(rel string) bool) (map[string][]string, error) {
	isChanged := map[string]bool{}
	for _, rel := range changed {
		if testSide(rel) {
			isChanged[rel] = true
		}
	}
	if len(isChanged) == 0 {
		return nil, nil
	}
	sources, err := scanTree(worktree, ".", tracked, row, reader)
	if err != nil {
		return nil, err
	}
	maps.DeleteFunc(sources, func(file string, _ []byte) bool { return !testSide(file) })
	imported := map[string][]string{}
	for target, importers := range importersOf(".", sources, slices.Sorted(maps.Keys(sources)), reader) {
		for _, importer := range importers {
			imported[importer] = append(imported[importer], target)
		}
	}

	helpers := map[string][]string{}
	for file := range sources {
		if !row.NamesTestFile(file) {
			continue
		}
		queue := slices.Clone(imported[file])
		for other := range sources {
			if reader.SelectsBelow(other) && underSelectingDir(file, map[string]bool{path.Dir(other): true}) {
				queue = append(queue, other)
			}
		}
		reached := map[string]bool{file: true}
		reachesChanged := false
		for len(queue) > 0 {
			helper := queue[0]
			queue = queue[1:]
			if reached[helper] {
				continue
			}
			reached[helper] = true
			reachesChanged = reachesChanged || isChanged[helper]
			queue = append(queue, imported[helper]...)
		}
		if reachesChanged {
			delete(reached, file)
			helpers[file] = slices.Sorted(maps.Keys(reached))
		}
	}
	return helpers, nil
}
