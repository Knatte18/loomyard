// prune.go removes the forward files and answerer directories the relay no longer needs.
// So neither directory grows with every item the relay takes.

package relayengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
)

// forwardRetention is how long a forward file that no relay entry names stays after its last write.
// The relay sees no settle of an item other than a question, such as a run post the orch reads when it chooses,
// so the bound is what removes such a file.
const forwardRetention = 7 * 24 * time.Hour

// pruneFiles removes at now the forward files and answerer directories the relay record no longer needs.
// A forward file a relay entry names stays.
// Any other goes once its last write is as old as the forward retention bound.
// An answerer directory goes once no answerer entry names it, one that was never recorded included.
func (m *Relay) pruneFiles(now time.Time) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	liveForwards := map[string]bool{}
	for _, entry := range record.Forwards {
		if entry.Path != "" {
			liveForwards[filepath.Base(entry.Path)] = true
		}
	}
	liveAnswerers := map[string]bool{}
	for _, entry := range record.Answerers {
		liveAnswerers[filepath.Base(entry.Dir)] = true
	}
	return errors.Join(
		pruneForwards(m.deps.Paths.ForwardsDir, liveForwards, now),
		pruneAnswerers(m.deps.Paths.AnswerersDir, liveAnswerers))
}

// pruneForwards removes each file under dir whose name live does not hold.
// It removes such a file only once its last write is the forward retention bound before now.
func pruneForwards(dir string, live map[string]bool, now time.Time) error {
	entries, err := listDir(dir)
	if err != nil {
		return fmt.Errorf("list the forwards directory: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if live[entry.Name()] {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			failures = append(failures, fmt.Errorf("read the forward file %s: %w", entry.Name(), err))
			continue
		}
		if now.Sub(info.ModTime()) < forwardRetention {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, fmt.Errorf("remove the forward file %s: %w", entry.Name(), err))
		}
	}
	return errors.Join(failures...)
}

// pruneAnswerers removes each directory under dir whose name live does not hold.
func pruneAnswerers(dir string, live map[string]bool) error {
	entries, err := listDir(dir)
	if err != nil {
		return fmt.Errorf("list the answerers directory: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if live[entry.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			failures = append(failures, fmt.Errorf("remove the answerer directory %s: %w", entry.Name(), err))
		}
	}
	return errors.Join(failures...)
}

// listDir lists dir, and lists nothing where dir is absent or is no directory.
// Such a path holds nothing to prune.
func listDir(dir string) ([]fs.DirEntry, error) {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, nil
	}
	return os.ReadDir(dir)
}

// removeForwardFile removes the forward file at path, and does nothing for an empty path.
// A failure is only logged, and the file is then removed once it is past the forward retention bound.
func removeForwardFile(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("relayengine: a settled question's forward file did not go, so the retention bound removes it", "path", path, "error", err)
	}
}
