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
// Any other goes once its last write is forwardRetention old.
// An answerer directory goes once no answerer entry names it, under the relay's directory and the old module's alike.
// That also removes one left by a start that failed between creating it and recording it.
// The old module's forwards directory is the autonomy module's now, which prunes it itself by age.
// So the write time of a forward file a taken-over entry names is renewed to now, which keeps it there.
func (m *Relay) pruneFiles(now time.Time) error {
	record, err := m.readRecord()
	if err != nil {
		return err
	}
	var failures []error
	liveForwards := map[string]bool{}
	for _, entry := range record.Forwards {
		if entry.Path == "" {
			continue
		}
		liveForwards[filepath.Base(entry.Path)] = true
		if entry.TakenOver {
			if err := os.Chtimes(entry.Path, now, now); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failures = append(failures, fmt.Errorf("renew the taken-over forward file %s: %w", entry.Path, err))
			}
		}
	}
	liveAnswerers := map[string]bool{}
	for _, entry := range record.Answerers {
		liveAnswerers[filepath.Base(entry.Dir)] = true
	}
	failures = append(failures,
		pruneForwards(m.deps.Paths.ForwardsDir, liveForwards, now),
		pruneAnswerers(m.deps.Paths.AnswerersDir, liveAnswerers))
	if m.deps.TakeOver.AnswerersDir != "" {
		failures = append(failures, pruneAnswerers(m.deps.TakeOver.AnswerersDir, liveAnswerers))
	}
	return errors.Join(failures...)
}

// pruneForwards removes each file under dir whose name live does not hold.
// It removes such a file only once its last write is forwardRetention before now.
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
// Such a path holds nothing to prune, and the write that needs it reports its own failure.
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
// A file that does not go is logged, and the prune removes it once it is past forwardRetention.
func removeForwardFile(path string) {
	if path == "" {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("relayengine: a settled question's forward file did not go, so the retention bound removes it", "path", path, "error", err)
	}
}
