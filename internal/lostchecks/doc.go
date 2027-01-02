// doc.go carries the package godoc for lostchecks: what counts as a check a change takes away, and what does not.

// Package lostchecks lists the checks a change takes away from a repository's tests:
// the tests it removes, the skips it adds and the assertions it drops.
// It compares each changed file's text before and after the change and reads nothing else.
//
// How a language spells a test, a skip and an assertion comes from the language table,
// so every language with test forms there is read.
//
// A test that left its place is no lost test when the change holds it elsewhere.
// It moved when a test of its name that is not wholly different appeared in another file.
// It was renamed when a new test reads much like it.
// A new test of its file whose name extends or shortens its name by whole words need only be not wholly different.
// It was carried when other tests gained most of the lines that only it held, as after a split or a merge.
// The report names every such pairing, since likeness is a judgement the reader may overrule.
// It also names a test of a name its file holds twice as replaced when the one now under that name reads little like it.
// A test folded into a table row in other words has no line in common with it, and so counts as lost.
//
// A skip is new when a test that stood before the change has more of them after it.
// A skip over a class or a module counts for each test it covers.
// A test that arrives skipped took no check away, and neither did a skip that came with the lines a test took over.
//
// A dropped assertion is a line that asserts, gone from a test that stays and found in no other test the change touched.
// A reworded assertion is listed too.
//
// A lost test or new skip is named when a commit trailer gives its test, or gives its file and no test of that file.
package lostchecks
