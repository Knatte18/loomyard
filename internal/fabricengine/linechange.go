// linechange.go reads how a commit range changes a pair's code repository.

package fabricengine

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// LineChange reads the tree difference from from to to in the pair's code repository.
// A binary file counts as one line.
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

// FileLines lists each file that differs between from and to in the pair's code repository, with its changed lines.
// A renamed file is listed once.
func (f *Fabric) FileLines(from, to string) ([]fabriclayout.FileLines, error) {
	counts, err := f.code.LineCounts(from, to)
	if err != nil {
		return nil, fmt.Errorf("fabricengine: file lines from %s to %s: %w", from, to, err)
	}
	files := make([]fabriclayout.FileLines, len(counts))
	for i, count := range counts {
		files[i] = fabriclayout.FileLines{Path: count.Path, Added: count.Added, Deleted: count.Deleted, Binary: count.Binary}
	}
	return files, nil
}

// DiffSize reads the size of the tree difference from from to to in the pair's code repository.
// A binary file counts as a changed file and adds no lines.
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
