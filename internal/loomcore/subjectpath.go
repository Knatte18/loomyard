// subjectpath.go decides how a review's document subject hashes each artifact path.
// It also selects and orders the files of a plan directory the subject hashes.

package loomcore

import (
	"path/filepath"
	"slices"
)

// SubjectPathKind is how a document subject hashes one artifact path.
type SubjectPathKind int

const (
	// SubjectPathAbsent hashes the path as absent, so creating it changes the subject.
	SubjectPathAbsent SubjectPathKind = iota
	// SubjectPathPlan hashes a directory as the plan it holds.
	SubjectPathPlan
	// SubjectPathDecisionRecord hashes the decision record through its identity text,
	// so a carry-over block or an entry added after the discussion never changes it.
	SubjectPathDecisionRecord
	// SubjectPathFile hashes a file's whole content.
	SubjectPathFile
)

// ClassifySubjectPath returns how a document subject hashes path.
// exists and isDir describe what stands at path, and decisionRecord is the path of the run's decision record.
func ClassifySubjectPath(path, decisionRecord string, exists, isDir bool) SubjectPathKind {
	switch {
	case !exists:
		return SubjectPathAbsent
	case isDir:
		return SubjectPathPlan
	case filepath.Clean(path) == filepath.Clean(decisionRecord):
		return SubjectPathDecisionRecord
	}
	return SubjectPathFile
}

// PlanSubjectFiles returns the names among a plan directory's file names that its subject hashes, in name order.
// They are the names isPlanFile reports as files of the plan.
func PlanSubjectFiles(names []string, isPlanFile func(name string) bool) []string {
	var hashed []string
	for _, name := range names {
		if isPlanFile(name) {
			hashed = append(hashed, name)
		}
	}
	slices.Sort(hashed)
	return hashed
}
