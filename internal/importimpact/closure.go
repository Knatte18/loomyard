// closure.go reads which files import which.
// It declares the import closure, which selects the test files a narrowed run takes from the scanned sources,
// and the search for the files that serve tests alone.

package importimpact

import (
	"maps"
	"path"
	"slices"

	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// closure returns the Scope of seeds over sources.
// dir is the tier's directory, slash-separated and relative to the worktree.
// sources maps each scanned file, relative to the tier's dir, to its text.
// seeds are the changed source files relative to the tier's dir, deleted and renamed-away paths included.
// The closure holds the seeds and every scanned file that imports them, directly or through other files.
// Importing a seed counts even when sources lacks that seed.
// A test file of sources in the closure is selected.
// So is every test file of sources in the directory, or below it, of a file in the closure the reader says selects below.
// The Scope also says which test files each seed selects.
func closure[S any](dir string, sources map[string][]byte, seeds []string, row langtable.Row, reader Reader[S]) Scope {
	files := slices.Sorted(maps.Keys(sources))
	known := slices.Clone(files)
	for _, seed := range seeds {
		if _, scanned := sources[seed]; !scanned {
			known = append(known, seed)
		}
	}
	importers := importersOf(dir, sources, known, reader)
	testFiles := slices.DeleteFunc(files, func(file string) bool { return !row.NamesTestFile(file) })

	var scope Scope
	selected := map[string]bool{}
	for _, seed := range seeds {
		change := Change{File: path.Join(dir, seed)}
		reached, selectingDirs := importClosure(seed, importers, reader)
		for _, file := range testFiles {
			if reached[file] || underSelectingDir(file, selectingDirs) {
				change.Tests = append(change.Tests, file)
				selected[file] = true
			}
		}
		scope.Changes = append(scope.Changes, change)
	}
	scope.Files = slices.Sorted(maps.Keys(selected))
	scope.NoTestFile = len(selected) == 0
	return scope
}

// importClosure returns seed and every file that imports it, directly or through other files.
// importers maps a file to those that import it.
// selectingDirs are the directories of the files among them that the reader says select below.
func importClosure[S any](seed string, importers map[string][]string, reader Reader[S]) (reached, selectingDirs map[string]bool) {
	reached, selectingDirs = map[string]bool{}, map[string]bool{}
	queue := []string{seed}
	for len(queue) > 0 {
		file := queue[0]
		queue = queue[1:]
		if reached[file] {
			continue
		}
		reached[file] = true
		if reader.SelectsBelow(file) {
			selectingDirs[path.Dir(file)] = true
		}
		queue = append(queue, importers[file]...)
	}
	return reached, selectingDirs
}

// importersOf maps each of the files known to the files of sources that import it, in path order.
// dir is the slash-separated root of the paths, relative to the worktree.
func importersOf[S any](dir string, sources map[string][]byte, known []string, reader Reader[S]) map[string][]string {
	resolve := reader.Resolver(dir, known)
	importers := map[string][]string{}
	for _, file := range slices.Sorted(maps.Keys(sources)) {
		for _, specifier := range reader.Imports(file, sources[file]) {
			for _, target := range resolve(specifier) {
				importers[target] = append(importers[target], file)
			}
		}
	}
	return importers
}

// TestSupport returns the source files of worktree that serve tests alone though the reader does not call them test-side.
// The keys are worktree-relative slash paths.
// Such a file has a path in which a word opens with `test`, and only test-side and other such files import it.
// tracked are the files git tracks, and row is the language's row.
func TestSupport[S any](worktree string, tracked TrackedFiles, row langtable.Row, reader Reader[S]) (map[string]bool, error) {
	sources, err := scanTree(worktree, ".", tracked, row, reader)
	if err != nil {
		return nil, err
	}
	importers := importersOf(".", sources, slices.Sorted(maps.Keys(sources)), reader)
	testSide := func(file string) bool { return reader.TestSide(row, file) }
	support := impactset.TestSupport(importers, testSide, impactset.NamesTests)
	maps.DeleteFunc(support, func(file string, _ bool) bool { return testSide(file) })
	return support, nil
}

// underSelectingDir reports whether a directory of selectingDirs is the directory of file or a directory above it.
func underSelectingDir(file string, selectingDirs map[string]bool) bool {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if selectingDirs[dir] {
			return true
		}
		if dir == "." {
			return false
		}
	}
}
