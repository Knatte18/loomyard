// linechange.go reads how a commit range changes a pair's code repository.
// It holds LineChange, which lists the changed paths, the line count and the added lines;
// DiffSize totals the added and deleted lines and the changed files.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// LineChange reads the tree difference from from to to in the pair's code repository.
// A binary file counts as one line.
// A failed read is an error naming both commits.
func (f *Fabric) LineChange(from, to string) (fabriclayout.LineChange, error) {
	paths, err := f.ChangedPathsBothSides(from, to)
	if err != nil {
		return fabriclayout.LineChange{}, fmt.Errorf("fabricengine: line change from %s to %s: %w", from, to, err)
	}
	counts, err := f.code.LineCounts(from, to)
	if err != nil {
		return fabriclayout.LineChange{}, fmt.Errorf("fabricengine: line change from %s to %s: %w", from, to, err)
	}
	lines := 0
	for _, count := range counts {
		if count.Binary {
			lines++
			continue
		}
		lines += count.Added + count.Deleted
	}
	added, err := f.code.AddedLines(from, to)
	if err != nil {
		return fabriclayout.LineChange{}, fmt.Errorf("fabricengine: line change from %s to %s: %w", from, to, err)
	}
	return fabriclayout.LineChange{Paths: paths, Lines: lines, AddedLines: added}, nil
}

// DiffSize reads the size of the tree difference from from to to in the pair's code repository.
// A binary file counts as a changed file and adds no lines.
// A failed read is an error naming both commits.
func (f *Fabric) DiffSize(from, to string) (fabriclayout.DiffSize, error) {
	counts, err := f.code.LineCounts(from, to)
	if err != nil {
		return fabriclayout.DiffSize{}, fmt.Errorf("fabricengine: diff size from %s to %s: %w", from, to, err)
	}
	var size fabriclayout.DiffSize
	for _, count := range counts {
		size.FilesChanged++
		size.LinesAdded += count.Added
		size.LinesDeleted += count.Deleted
	}
	return size, nil
}
