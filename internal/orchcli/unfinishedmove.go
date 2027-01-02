// unfinishedmove.go keeps the record of a hub's move that has not ended, which tells the folders the hub stood in.

package orchcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/state"
)

// unfinishedMove is the record of a move of a hub that has not ended.
type unfinishedMove struct {
	// Folders holds each spelling of each folder the hub stood in since the move began, the present one included.
	Folders []string `json:"folders"`
}

// RecordUnfinishedMove records that a move of the hub at hubPath has not ended.
// folders holds each spelling of each folder the hub stood in, its present folder included.
// It replaces the folders of an earlier record.
func RecordUnfinishedMove(hubPath string, folders []string) error {
	path := fabriclayout.UnfinishedMoveFile(hubPath)
	if err := state.WriteJSON(path, unfinishedMoveLock(path), unfinishedMove{Folders: folders}); err != nil {
		return fmt.Errorf("record the unfinished move in %s: %w", path, err)
	}
	return nil
}

// ClearUnfinishedMove deletes the record of the unfinished move of the hub at hubPath, if it has one.
func ClearUnfinishedMove(hubPath string) error {
	if err := os.Remove(fabriclayout.UnfinishedMoveFile(hubPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("delete the record of the unfinished move: %w", err)
	}
	return nil
}

// FoldersOfUnfinishedMove returns each other folder the record of an unfinished move of the hub at hubPath names.
// It returns none for a hub with no such record.
// hubPath is absolute.
func FoldersOfUnfinishedMove(hubPath string) ([]string, error) {
	path := fabriclayout.UnfinishedMoveFile(hubPath)
	// A read takes a lock, and a hub with no record is to get no lock file.
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	record, _, err := state.ReadJSON[unfinishedMove](path, unfinishedMoveLock(path))
	if err != nil {
		return nil, fmt.Errorf("the record of an unfinished move of the hub %s does not read: %w; "+
			"way forward: repair the file %s, then run the command again", hubPath, err, path)
	}
	var folders []string
	for _, folder := range record.Folders {
		if !isSameFolder(folder, hubPath) {
			folders = append(folders, folder)
		}
	}
	return folders, nil
}

// unfinishedMoveLock returns the lock file of the record at path.
func unfinishedMoveLock(path string) string {
	return path + ".lock"
}

// isSameFolder reports whether folder and other are one folder, under any spelling.
func isSameFolder(folder, other string) bool {
	if folder == other {
		return true
	}
	first, err := os.Stat(folder)
	if err != nil {
		return false
	}
	second, err := os.Stat(other)
	return err == nil && os.SameFile(first, second)
}
