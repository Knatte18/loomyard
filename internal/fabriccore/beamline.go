// beamline.go holds the rules of a beam's own first-parent line:
// whether a parent branch is known, whether a commit only records state, and which commits a merged pull request lacks.

package fabriccore

import (
	"fmt"
	"slices"
	"strings"
)

// BeamLineRefusal names why a beam's line cannot be measured.
type BeamLineRefusal int

// The reasons a beam's line is refused, or its absence.
const (
	// BeamLineMeasurable means the line can be measured from the parent branch.
	BeamLineMeasurable BeamLineRefusal = iota
	// BeamLineNoParentBranch means the pair records no parent branch to measure the line from.
	BeamLineNoParentBranch
)

// BeamLineRefusalFor decides whether a beam's line can be measured from parentBranch.
// An empty parentBranch, meaning a pair with no origin record, has nothing to measure from.
func BeamLineRefusalFor(parentBranch string) BeamLineRefusal {
	if parentBranch == "" {
		return BeamLineNoParentBranch
	}
	return BeamLineMeasurable
}

// CommitRecordsOnly reports whether a commit's changed paths all lie under recordsPrefix.
// Such a commit is bookkeeping and never a landing of work.
// A commit with no changed paths is not records-only.
func CommitRecordsOnly(changedPaths []string, recordsPrefix string) bool {
	return len(changedPaths) > 0 &&
		!slices.ContainsFunc(changedPaths, func(path string) bool { return !strings.HasPrefix(path, recordsPrefix) })
}

// BeamLineEntry is what the rule of a merged pull request's missing commits reads of one commit on a beam's line.
type BeamLineEntry struct {
	// SHA is the commit's full hex object name.
	SHA string
	// Message is the commit's full message: its subject line, then its body.
	Message string
	// Parents are the commit's parent object names, first parent first.
	Parents []string
	// RecordsOnly reports whether the commit only changes the pair's records.
	RecordsOnly bool
}

// CommitsPastMergedHead lists the commits of a beam's line, oldest first, that a pull request merged at mergedHead lacks.
// Each entry is a short object name and its subject.
// The candidates are the commits after mergedHead on the line, or the whole line when mergedHead is not on it.
// Records-only commits are left out.
// So are merges whose second parent parentHolds reports the parent branch already holds.
// parentHolds is asked only for the second parent of a candidate merge; its error ends the decision.
func CommitsPastMergedHead(line []BeamLineEntry, mergedHead string, parentHolds func(sha string) (bool, error)) ([]string, error) {
	past := line
	for i, entry := range line {
		if entry.SHA == mergedHead {
			past = line[i+1:]
			break
		}
	}
	var lacking []string
	for _, entry := range past {
		if entry.RecordsOnly {
			continue
		}
		if len(entry.Parents) > 1 {
			fromParent, err := parentHolds(entry.Parents[1])
			if err != nil {
				return nil, err
			}
			if fromParent {
				continue
			}
		}
		subject, _, _ := strings.Cut(entry.Message, "\n")
		lacking = append(lacking, fmt.Sprintf("%.7s %s", entry.SHA, subject))
	}
	return lacking, nil
}
