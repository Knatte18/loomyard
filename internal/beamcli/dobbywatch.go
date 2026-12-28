// dobbywatch.go opens dobby's file watch over the directories of interest.
// The watch keeps which runs changed, takes in runs as they appear and lets go of them as they end.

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
// While the runs cannot be read, it lists those of its last call that could.
// While a run's pair cannot be located, it lists the status directory the last call listed for that pair, if it did.
// The returned function is not safe for concurrent use.
func dobbyWatchDirs(prime *lymcwd.Location, pauseRecordPath, boardDir, hibernateRequestPath string) func() map[string]watchedDir {
	var lastSlugs []string
	// lastChildStatuses is the child's status file of each run whose pair the last call listed.
	lastChildStatuses := map[string]string{}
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
			logger.Debug("beamcli: listing the runs for the watch failed; the last listed runs stand", "error", err)
			slugs = lastSlugs
		}
		lastSlugs = slugs
		childStatuses := map[string]string{}
		for _, slug := range slugs {
			battenStatus := shedrun.StatusFile(prime, slug)
			dirs[filepath.Dir(battenStatus)] = watchedDir{names: []string{filepath.Base(battenStatus)}, slug: slug}
			childStatus, located := lastChildStatuses[slug]
			if pair, err := pairLocation(prime, slug); err != nil {
				logger.Warn("beamcli: locating a pair for the watch failed; its last located status directory, if any, stands",
					"slug", slug, "error", err)
			} else {
				childStatus, located = shedrun.StatusFile(pair, shedrun.SelfRunID), true
			}
			if !located {
				continue
			}
			childStatuses[slug] = childStatus
			dirs[filepath.Dir(childStatus)] = watchedDir{names: []string{filepath.Base(childStatus)}, slug: slug}
		}
		lastChildStatuses = childStatuses
		return dirs
	}
}

// watchSet is a watch over many directories that signals their changes on one channel and keeps what changed until taken.
// It takes in each listed directory as it appears, and holds no watcher of one that is removed or no longer listed.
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

// openDobbyWatch watches every directory that list returns and that exists.
// It returns the merged event channel, the function that takes what changed since its last call,
// and the function that releases the watch.
// A listed directory that does not exist, or that cannot be watched, is tried again at the next event.
func openDobbyWatch(list func() map[string]watchedDir) (<-chan struct{}, func() dobbyengine.WatchChanges, func(), error) {
	set := &watchSet{
		list:        list,
		out:         make(chan struct{}, 1),
		resync:      make(chan struct{}, 1),
		done:        make(chan struct{}),
		watchers:    map[string]*fswatch.Watcher{},
		changedRuns: map[string]bool{},
	}
	err := set.sync()
	set.mu.Lock()
	open := len(set.watchers)
	set.mu.Unlock()
	if err != nil && open == 0 {
		return nil, nil, nil, err
	}
	set.workers.Add(1)
	go set.resyncLoop()
	return set.out, set.take, set.close, nil
}

// sync closes the watcher of every directory no longer listed and opens one for every listed directory that has none.
// It returns the last failure to open one.
func (s *watchSet) sync() error {
	listed := s.list()
	s.releaseUnlisted(listed)
	var last error
	for dir, watched := range listed {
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
		go s.forward(dir, watcher, watched.slug)
	}
	return last
}

// releaseUnlisted closes and forgets the watcher of every directory that listed does not hold.
func (s *watchSet) releaseUnlisted(listed map[string]watchedDir) {
	unlisted := map[string]*fswatch.Watcher{}
	s.mu.Lock()
	for dir, watcher := range s.watchers {
		if _, ok := listed[dir]; !ok {
			unlisted[dir] = watcher
		}
	}
	s.mu.Unlock()
	for dir, watcher := range unlisted {
		s.release(dir, watcher)
	}
}

// release closes watcher, and forgets it unless dir has another watcher by now.
func (s *watchSet) release(dir string, watcher *fswatch.Watcher) {
	s.mu.Lock()
	if s.watchers[dir] == watcher {
		delete(s.watchers, dir)
	}
	s.mu.Unlock()
	_ = watcher.Close()
}

// forward records each event of watcher as a change of the run slug, or of every run for an empty slug.
// It then sends one signal on the merged channel and one re-sync request.
// The change is recorded before the signal, so whoever the signal wakes can take it.
// Once dir is removed, it releases watcher and requests a re-sync, which watches a directory made again at that path.
func (s *watchSet) forward(dir string, watcher *fswatch.Watcher, slug string) {
	defer s.workers.Done()
	for {
		select {
		case _, open := <-watcher.Events():
			if !open {
				return
			}
			s.recordChange(slug)
			select {
			case s.out <- struct{}{}:
			default:
			}
			s.requestResync()
		case <-watcher.Removed():
			s.release(dir, watcher)
			s.requestResync()
			return
		}
	}
}

// recordChange keeps a change of the run slug, or of every run for an empty slug, until it is taken.
func (s *watchSet) recordChange(slug string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slug == "" {
		s.changedAll = true
	} else {
		s.changedRuns[slug] = true
	}
}

// requestResync asks for a re-sync, unless one is already asked for.
func (s *watchSet) requestResync() {
	select {
	case s.resync <- struct{}{}:
	default:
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

// resyncLoop fits the watchers to the listed directories, once per request, until the set is closed.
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
