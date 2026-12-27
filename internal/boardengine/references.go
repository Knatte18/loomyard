// references.go strips removed slugs from the fields in which one entry waits on, holds or runs ahead of another.

package boardengine

import "slices"

// stripReferences takes each slug gone accepts out of the depends_on, holds and ahead_of of every entry of tasks.
func stripReferences(tasks []Task, gone func(slug string) bool) {
	for i := range tasks {
		tasks[i].DependsOn = slices.DeleteFunc(slices.Clone(tasks[i].DependsOn), gone)
	}
	stripHolds(tasks, gone)
}

// stripHolds takes each slug gone accepts out of the holds and ahead_of of every entry of tasks.
func stripHolds(tasks []Task, gone func(slug string) bool) {
	for i := range tasks {
		tasks[i].Holds = slices.DeleteFunc(slices.Clone(tasks[i].Holds), gone)
		tasks[i].AheadOf = slices.DeleteFunc(slices.Clone(tasks[i].AheadOf), gone)
	}
}
