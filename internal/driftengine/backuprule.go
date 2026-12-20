// backuprule.go decides the number of the backup a baseline moves to, over the names found taken.

package driftengine

import (
	"slices"
	"strconv"
)

// backupFacts is what has been read about the backups beside a baseline directory.
type backupFacts struct {
	// base is the baseline directory's base name.
	base string
	// taken lists the base names found to exist beside it.
	taken []string
}

// backupNumber returns the lowest positive number whose backup and backup metadata directory names are both untaken.
func backupNumber(f backupFacts) int {
	for n := 1; ; n++ {
		name := f.base + "." + strconv.Itoa(n)
		if !slices.Contains(f.taken, name) && !slices.Contains(f.taken, metaDirFor(name)) {
			return n
		}
	}
}
