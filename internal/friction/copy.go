// copy.go implements CopyNotes, which copies a directory's friction notes into another directory.
// It also holds IsCopyTempName, the test for the temp names a copy writes before it renames a note into place.

package friction

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NoteExtension is the file extension of every friction note.
const NoteExtension = ".md"

// copyTempSuffix ends the temp name CopyNotes writes a note under before renaming it into place.
// The temp name keeps no note extension, so a scan of a directory's notes passes over it.
const copyTempSuffix = ".copying"

// IsCopyTempName reports whether name is a temp name CopyNotes writes a note under before renaming it into place.
// A reader of a destination directory skips such a name, since its copy may be partial.
func IsCopyTempName(name string) bool {
	return strings.HasSuffix(name, copyTempSuffix)
}

// CopyNotes copies every note of srcDir into dstDir, creating dstDir when it is absent.
// A note is a regular file directly in srcDir whose name ends in ".md";
// the reflection report, ReportFileName, and every name in skip are not copied, and nor is a subdirectory.
// It first removes the temp-named files an interrupted copy left in dstDir.
// It writes each note under a temp name and renames it into place, so no reader sees a partial note.
// It then calls renamed, when non-nil, with the note's name.
// An absent srcDir holds no notes and copies nothing.
// It stops at the first failure and returns it; the notes already renamed stay in dstDir.
// It copies and never moves: srcDir is left as it was.
func CopyNotes(srcDir, dstDir string, skip []string, renamed func(name string)) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("friction: read notes directory %s: %w", srcDir, err)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return fmt.Errorf("friction: create copy destination %s: %w", dstDir, err)
	}
	if err := removeCopyTemps(dstDir); err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, NoteExtension) || name == ReportFileName || slices.Contains(skip, name) {
			continue
		}
		if err := copyNote(filepath.Join(srcDir, name), dstDir, name); err != nil {
			return err
		}
		if renamed != nil {
			renamed(name)
		}
	}
	return nil
}

// removeCopyTemps removes every temp-named file in dir.
func removeCopyTemps(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("friction: read copy destination %s: %w", dir, err)
	}
	for _, entry := range entries {
		if !IsCopyTempName(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("friction: remove leftover copy %s: %w", path, err)
		}
	}
	return nil
}

// copyNote writes the note at srcPath to dstDir under a temp name, then renames it to name there.
func copyNote(srcPath, dstDir, name string) error {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return fmt.Errorf("friction: read note %s: %w", srcPath, err)
	}
	tempPath := filepath.Join(dstDir, name+copyTempSuffix)
	if err := os.WriteFile(tempPath, data, 0o644); err != nil {
		return fmt.Errorf("friction: write note copy %s: %w", tempPath, err)
	}
	if err := os.Rename(tempPath, filepath.Join(dstDir, name)); err != nil {
		return fmt.Errorf("friction: rename note copy %s into place: %w", tempPath, err)
	}
	return nil
}
