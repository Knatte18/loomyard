// replayfiles.go replays the files a board commit changes beside the entry store:
// design files, decision records and raddle store files, each taken whole.

package boardengine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// applyDesignFile writes the commit's side of one design file, decision record or raddle store file into boardDir.
// It writes when origin's file still matches the merge base or the commit's parent, and it reports whether it wrote.
// label names the kind of file: "design file", "decision record" or "raddle store file".
// A design file or decision record must be a plain file name, and a store file a path directly in a store directory.
// A path of any other shape is refused.
// A file origin changed too stays as origin holds it and is reported lost.
func (r *replayRun) applyDesignFile(boardDir, label string, file fabriclayout.ReplayFile) (bool, error) {
	_, inStore := raddleStorePath(file.Path)
	if file.Path == "" || (!inStore && file.Path != filepath.Base(file.Path)) {
		r.refuse(file.Path, label, fmt.Errorf("%s name %q is not a plain file name", label, file.Path))
		return false, nil
	}
	path := filepath.Join(boardDir, file.Path)
	current, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		current, err = nil, nil
	}
	if err != nil {
		return false, fmt.Errorf("read %s: %w", label, err)
	}
	if sameFile(current, file.After) {
		return false, nil
	}
	if !sameFile(current, file.Base) && !sameFile(current, file.Before) {
		r.lost(file.Path, label, "origin changed the file too", "")
		return false, nil
	}
	if file.After == nil {
		if err := os.Remove(path); err != nil {
			return false, fmt.Errorf("remove %s: %w", label, err)
		}
		if inStore {
			// The directory's removal fails while it still holds a file, and that file stays.
			_ = os.Remove(filepath.Dir(path))
		}
		return true, nil
	}
	if err := fsx.AtomicWrite(boardDir, file.Path, string(file.After)); err != nil {
		return false, fmt.Errorf("write %s: %w", label, err)
	}
	return true, nil
}

// sameFile reports whether two file contents are equal, an absent file (nil) differing from an empty one.
func sameFile(a, b []byte) bool {
	return (a == nil) == (b == nil) && bytes.Equal(a, b)
}
