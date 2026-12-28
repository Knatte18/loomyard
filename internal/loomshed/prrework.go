// prrework.go holds the seams that read the committed plan and archive the run record.
// It also numbers the first card of a rework plan.

package loomshed

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// reworkPriorRunRecord names the subdirectory of a plan archive that holds the archived run record.
const reworkPriorRunRecord = "weaver"

// PRReworkDeps carries the seams that read a committed file and archive the run record.
type PRReworkDeps struct {
	// ReadCommitted returns an anchor-relative file as committed at HEAD; found is false when HEAD has no such file.
	ReadCommitted func(anchorRel string) ([]byte, bool, error)
	// ArchiveRunRecord moves the durable run record into dest, so the next run starts fresh.
	ArchiveRunRecord func(dest string) error
}

// NextReworkCardNumber returns the number a rework round's first new card takes:
// one past the highest card of the plan at planDir as committed at HEAD.
// readCommitted takes an anchor-relative path;
// a file absent at HEAD is an error wrapping fs.ErrNotExist.
func NextReworkCardNumber(planDir string, readCommitted func(anchorRel string) ([]byte, bool, error)) (int, error) {
	// Only the cards' numbers are read, which no plan language changes.
	committed, err := planparser.ParsePlanFrom(langtable.HubWithLanguages, planDir, func(name string) ([]byte, error) {
		rel := path.Join(planparser.PlanDirRel(), name)
		data, found, err := readCommitted(rel)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("%s not committed at HEAD: %w", rel, fs.ErrNotExist)
		}
		return data, nil
	})
	if err != nil {
		return 0, err
	}
	highest := 0
	for _, c := range committed.Cards {
		highest = max(highest, c.Number)
	}
	return highest + 1, nil
}
