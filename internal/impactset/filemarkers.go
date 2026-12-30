// filemarkers.go reads the markers of every kind from a `_test.go` file in one parse.
// It keeps them while the file's content stays as it was.

package impactset

import (
	"hash/maphash"
	"os"
	"path/filepath"
	"sync"
)

// markedTests holds the tests of one file that carry one kind of marker, or the error that kind of marker gives.
type markedTests[T any] struct {
	tests []T
	err   error
}

// markedBy returns the tests and the error of one kind of marker as a markedTests.
func markedBy[T any](tests []T, err error) markedTests[T] {
	return markedTests[T]{tests: tests, err: err}
}

// fileMarkers holds the marked tests of one `_test.go` file, per kind of marker.
type fileMarkers struct {
	guards  markedTests[GuardTest]
	only    markedTests[OnlyTest]
	seams   markedTests[SeamTest]
	watched markedTests[WatchedTest]
}

// markedFile names a test file by its path on disk and by the worktree-relative path its markers are reported under.
type markedFile struct {
	path, rel string
}

// keptMarkers is the markers of a file with the hash of the content they were read from.
type keptMarkers struct {
	content uint64
	markers fileMarkers
}

// markersRead holds the markers last read from each test file.
var markersRead = struct {
	sync.Mutex
	byFile map[markedFile]keptMarkers
}{byFile: map[markedFile]keptMarkers{}}

// readFileMarkers returns the markers of the file called name in the package directory dir of worktree.
// dir is worktree-relative and slash-separated.
// The caller changes nothing in the result.
// A file that cannot be read or parsed gives a *GuardScanError.
func readFileMarkers(worktree, dir, name string) (fileMarkers, error) {
	rel := dir + "/" + name
	if dir == "." {
		rel = name
	}
	key := markedFile{path: filepath.Join(worktree, filepath.FromSlash(rel)), rel: rel}
	source, err := os.ReadFile(key.path)
	if err != nil {
		return fileMarkers{}, parseFailure(rel, err)
	}
	content := maphash.Bytes(fingerprintSeed, source)
	markersRead.Lock()
	kept, found := markersRead.byFile[key]
	markersRead.Unlock()
	if found && kept.content == content {
		return kept.markers, nil
	}
	file, err := parseTestFile(key.path, dir, rel, source)
	if err != nil {
		return fileMarkers{}, err
	}
	markers := fileMarkers{
		guards: markedBy(file.guardTests()), only: markedBy(file.onlyTests()),
		seams: markedBy(file.seamTests()), watched: markedBy(file.watchedTests()),
	}
	markersRead.Lock()
	markersRead.byFile[key] = keptMarkers{content: content, markers: markers}
	markersRead.Unlock()
	return markers, nil
}
