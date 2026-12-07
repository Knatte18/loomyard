// closure.go declares the import closure, which selects the test files a narrowed run takes from the scanned sources.

package importimpact

import (
	"maps"
	"path"
	"slices"

	"github.com/Knatte18/loomyard/internal/langtable"
)

// closure returns the Scope of seeds over sources.
// dir is the tier's directory, slash-separated and relative to the worktree.
// sources maps each scanned source file, relative to the tier's dir, to its text.
// seeds are the changed source files relative to the tier's dir, deleted and renamed-away paths included.
// The closure starts from the seeds and adds every source file that imports a file already in it, until nothing changes.
// A seed absent from sources still resolves as a file, so a file that imports it joins the closure.
// A test file of sources in the closure is selected.
// So is every test file of sources in the directory, or below it, of a file in the closure the reader says selects below.
func closure[S any](dir string, sources map[string][]byte, seeds []string, row langtable.Row, reader Reader[S]) Scope {
	files := slices.Sorted(maps.Keys(sources))
	known := slices.Clone(files)
	for _, seed := range seeds {
		if _, scanned := sources[seed]; !scanned {
			known = append(known, seed)
		}
	}
	resolve := reader.Resolver(dir, known)
	importers := map[string][]string{}
	for _, file := range files {
		for _, specifier := range reader.Imports(file, sources[file]) {
			for _, target := range resolve(specifier) {
				importers[target] = append(importers[target], file)
			}
		}
	}

	reached := map[string]bool{}
	selectingDirs := map[string]bool{}
	queue := slices.Clone(seeds)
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

	var selected []string
	for _, file := range files {
		if row.NamesTestFile(file) && (reached[file] || underSelectingDir(file, selectingDirs)) {
			selected = append(selected, file)
		}
	}
	if len(selected) == 0 {
		return Scope{NoTestFile: true}
	}
	return Scope{Files: selected}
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
