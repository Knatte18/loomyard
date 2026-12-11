// runsettings.go rewrites the run_settings and account field of every board entry in one board write.

package boardengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// EntrySettings is what a rewrite of the board's entries reads and writes of one entry.
type EntrySettings struct {
	// RunSettings is the entry's run_settings, empty while it holds none.
	RunSettings map[string]any
	// Account is the entry's account field, "" while it is unset.
	Account string
}

// RewriteEntrySettings hands the run_settings and account field of every entry of the hub board at boardDir to rewrite.
// It does so in one board write.
// An entry that holds neither is passed over.
// It opens the board from the board config under boardDir.
// rewrite returns an entry's new settings and one line per change, and an entry with no line is left as it is.
// With no line from any entry, nothing is saved, rendered or synced.
// afterSave, when non-nil, runs under the write lock after the save and before the render.
// A failure of afterSave puts board.json back as it was, so a later call finds the same settings.
// It returns every line, each prefixed with its entry's slug.
func RewriteEntrySettings(boardDir string, rewrite func(slug string, entry EntrySettings) (EntrySettings, []string, error), afterSave func() error) ([]string, error) {
	cfg, err := LoadConfig(configengine.Dirs{Board: boardDir}, "board")
	if err != nil {
		return nil, err
	}
	cfg.Path = boardDir
	board := New(ApplySkipEnv(cfg))

	path := filepath.Join(boardDir, boardFile)
	var before []byte
	var lines []string
	_, _, err = board.boardCriticalSectionRollingBack(func(store *Store) (any, error) {
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		before = data
		for i := range store.tasks {
			entry := &store.tasks[i]
			if len(entry.RunSettings) == 0 && entry.Account == "" {
				continue
			}
			rewritten, changes, err := rewrite(entry.Slug, EntrySettings{RunSettings: entry.RunSettings, Account: entry.Account})
			if err != nil {
				return nil, fmt.Errorf("settings of entry %q: %w", entry.Slug, err)
			}
			if len(changes) == 0 {
				continue
			}
			entry.RunSettings = rewritten.RunSettings
			entry.Account = rewritten.Account
			for _, change := range changes {
				lines = append(lines, entry.Slug+" "+change)
			}
		}
		if len(lines) == 0 {
			return noWrite{}, nil
		}
		return nil, nil
	}, afterSave, func() error { return fsx.AtomicWriteBytes(path, before) })
	if err != nil {
		return nil, err
	}
	return lines, nil
}
