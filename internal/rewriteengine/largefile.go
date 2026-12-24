// largefile.go holds the rule for large files: which files are large, and the record of the round that took each whole.

package rewriteengine

import (
	"fmt"
	"maps"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// LargeFileBytes is the size above which a source file is a large file:
	// at 3.1 tokens per byte an ordinary worker would pass 100,000 tokens of context on it.
	// It stays fixed whatever rate a round is divided by, so that every round finds the same files large.
	LargeFileBytes = 25_800
	// largeFileRate is the context tokens the worker of a large file is reckoned to spend per byte of it.
	largeFileRate = 1.0
	// largeFileScope says in the prompt of a large file's worker what it rewrites.
	largeFileScope = "comment block and docstring, and write every missing docstring,"
	// largeFilesFileName names the file that holds a worktree's record of large files.
	largeFilesFileName = "large-files.json"
)

// isLarge reports whether a file of size bytes is a large file of the round.
func (r Round) isLarge(size int) bool {
	return r.LargeFileModel != "" && size > LargeFileBytes
}

// largeFileRecord is the stored form of a worktree's record of large files.
type largeFileRecord struct {
	// Rounds holds the round that took each large file, by the file's path.
	Rounds map[string]string `json:"rounds"`
}

// ReadLargeFiles returns the name of the round that took each large file whole, by the file's path,
// in the worktree anchored at anchor.
func ReadLargeFiles(anchor string) (map[string]string, error) {
	file := largeFilesPath(anchor)
	record, _, err := state.ReadJSON[largeFileRecord](file, file+".lock")
	if err != nil {
		return nil, fmt.Errorf("read the record of large files in %s: %w", file, err)
	}
	return record.Rounds, nil
}

// recordLargeFiles records the large files of plan as taken by its round in the worktree anchored at anchor.
// They take the place of those the round took earlier under the same include and exclude paths.
func recordLargeFiles(anchor string, plan Plan, include, exclude []string) error {
	file := largeFilesPath(anchor)
	return state.UpdateJSON(file, file+".lock", func(record largeFileRecord, _ bool) (largeFileRecord, error) {
		if record.Rounds == nil {
			record.Rounds = map[string]string{}
		}
		maps.DeleteFunc(record.Rounds, func(path, round string) bool {
			return round == plan.Round && isIncluded(path, include, exclude)
		})
		for _, area := range plan.Areas {
			for _, block := range area.Blocks {
				if block.LargeFile {
					record.Rounds[block.Files[0]] = plan.Round
				}
			}
		}
		return record, nil
	})
}

// largeFilesPath returns the file that holds the record of large files of the worktree anchored at anchor.
func largeFilesPath(anchor string) string {
	return filepath.Join(anchor, lymdirs.DotLymDirName, lymdirs.RewriteDirName, largeFilesFileName)
}
