// dobbywatch.go opens dobby's file watch.
// It runs one fswatch watcher per directory of interest and merges their events into one channel the loop reads.
// It keeps which runs changed, so a tick reads again only those.
// The watch re-syncs its watchers as runs appear.

package beamcli

import (
	"path/filepath"
	"slices"
	"sync"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fswatch"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// watchedDir is one directory dobby watches.
type watchedDir struct {
	// names are the file names to watch in the directory; an empty list means every entry.
	names []string
	// slug is the run whose status file the directory holds, empty for a directory whose change may touch every run.
	slug string
}

// dobbyWatchDirs returns a function that lists the directories dobby watches.
// The listed directories are the prime's batten runs directory, where a new run appears;
// each run's directory, for batten's own status file;
// each task pair's status directory, for the child's status file;
// the board directory, for `board.json`;
// the hub's pause record directory;
// and the hibernate request's directory.
// A run's directory and its pair's status directory name the run; every other directory names none.
// The request's directory is left out when hibernateRequestPath is empty.
// A beam's dobby carries no request, so it is set up that way.
func dobbyWatchDirs(prime *lymcwd.Location, pauseRecordPath, boardDir, hibernateRequestPath string) func() map[string]watchedDir {
	return func() map[string]watchedDir {
		dirs := map[string]watchedDir{
			shedrun.RunsRoot(prime):       {},
			boardDir:                      {names: []string{boardengine.BoardFileRel()}},
			filepath.Dir(pauseRecordPath): {names: []string{pauserecord.RecordFileName}},
		}
		if hibernateRequestPath != "" {
			dirs[filepath.Dir(hibernateRequestPath)] = watchedDir{names: []string{filepath.Base(hibernateRequestPath)}}
		}
		slugs, err := shedrun.List(prime)
		if err != nil {
			logger.Debug("beamcli: listing the runs for the watch failed", "error", err)
			return dirs
		}
		for _, slug := range slugs {
			battenStatus := shedrun.StatusFile(prime, slug)
			dirs[filepath.Dir(battenStatus)] = watchedDir{names: []string{filepath.Base(battenStatus)}, slug: slug}
			pair, err := pairLocation(prime, slug)
			if err != nil {
				logger.Warn("beamcli: locating a pair for the watch failed; the pair is left out", "slug", slug, "error", err)
				continue
			}
			childStatus := shedrun.StatusFile(pair, shedrun.SelfRunID)
			dirs[filepath.Dir(childStatus)] = watchedDir{names: []string{filepath.Base(childStatus)}, slug: slug}
		}
		return dirs
	}
}

// watchSet merges the events of many fswatch watchers into one channel and keeps what changed until taken.
// It opens a watcher for each directory that list returns, as it appears.
type watchSet struct {
	list    func() map[string]watchedDir
	out     chan struct{}
	resync  chan struct{}
	done    chan struct{}
	workers sync.WaitGroup

	mu       sync.Mutex
	watchers map[string]*fswatch.Watcher
	closed   bool
	// changedAll and changedRuns are what changed since the last take: a change that may touch every run,
	// and the runs whose status files changed.
	changedAll  bool
	changedRuns map[string]bool
}

// openDobbyWatch opens a watcher for every directory that list returns and that exists.
// It returns the merged event channel, the function that takes what changed since its last call,
// and the function that releases the watchers.
// A directory that does not exist yet, or that cannot be watched, is tried again at the next event.
// When none opens, the error of the last attempt is returned, and the loop's timer drives alone.
func openDobbyWatch(list func() map[string]watchedDir) (<-chan struct{}, func() dobbyengine.WatchChanges, func(), error) {
	set := &watchSet{
		list:        list,
		out:         make(chan struct{}, 1),
		resync:      make(chan struct{}, 1),
		done:        make(chan struct{}),
		watchers:    map[string]*fswatch.Watcher{},
		changedRuns: map[string]bool{},
	}
	if err := set.sync(); err != nil && len(set.watchers) == 0 {
		return nil, nil, nil, err
	}
	set.workers.Add(1)
	go set.resyncLoop()
	return set.out, set.take, set.close, nil
}

// sync opens a watcher for every listed directory that has none, and returns the last failure to open one.
func (s *watchSet) sync() error {
	var last error
	for dir, watched := range s.list() {
		s.mu.Lock()
		_, open := s.watchers[dir]
		closed := s.closed
		s.mu.Unlock()
		if open || closed {
			continue
		}
		watcher, err := fswatch.Watch(dir, watched.names...)
		if err != nil {
			last = err
			continue
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = watcher.Close()
			continue
		}
		s.watchers[dir] = watcher
		s.mu.Unlock()
		s.workers.Add(1)
		go s.forward(watcher, watched.slug)
	}
	return last
}

// forward records each event of watcher as a change of the run slug, or of every run for an empty slug.
// It then sends one signal on the merged channel and one re-sync request.
// The change is recorded before the signal, so the tick the signal wakes takes it.
func (s *watchSet) forward(watcher *fswatch.Watcher, slug string) {
	defer s.workers.Done()
	for range watcher.Events() {
		s.mu.Lock()
		if slug == "" {
			s.changedAll = true
		} else {
			s.changedRuns[slug] = true
		}
		s.mu.Unlock()
		select {
		case s.out <- struct{}{}:
		default:
		}
		select {
		case s.resync <- struct{}{}:
		default:
		}
	}
}

// take returns what changed since its last call and forgets it.
func (s *watchSet) take() dobbyengine.WatchChanges {
	s.mu.Lock()
	defer s.mu.Unlock()
	changes := dobbyengine.WatchChanges{All: s.changedAll}
	for slug := range s.changedRuns {
		changes.Slugs = append(changes.Slugs, slug)
	}
	slices.Sort(changes.Slugs)
	s.changedAll = false
	clear(s.changedRuns)
	return changes
}

// resyncLoop opens the watchers a new directory needs, once per request, until the set is closed.
func (s *watchSet) resyncLoop() {
	defer s.workers.Done()
	for {
		select {
		case <-s.resync:
			_ = s.sync()
		case <-s.done:
			return
		}
	}
}

// close releases every watcher and waits for the goroutines that forward their events.
func (s *watchSet) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.done)
	for _, watcher := range s.watchers {
		_ = watcher.Close()
	}
	s.mu.Unlock()
	s.workers.Wait()
}
