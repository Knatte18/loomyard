// farmskips.go holds what a run record keeps of the tests a farm skips for a program or host capability it lacks:
// their names, and the cost of running them on this machine.

package gateslot

import "time"

// SkippedTest is one test a farm attempt skipped for a program or host capability the farm lacks.
type SkippedTest struct {
	Package string `json:"package"`
	// Test is the test's whole path, a subtest's parents included.
	Test string `json:"test"`
}

// SkippedRerun is the cost of the local runs of tests a farm skips, kept apart from their run's test counts.
type SkippedRerun struct {
	// Tests counts the tests, subtests included, that started in the runs, however each ended.
	Tests int `json:"tests"`
	// Binaries counts the test binaries the runs started, one per package and run.
	// A package the test cache answered counts in neither figure.
	Binaries int `json:"binaries"`
	// Start is when the first of the runs started.
	// It is zero on a record written before the field existed.
	Start time.Time `json:"start,omitzero"`
}
