// watchloop.go owns the file-event seam: FileWatchOpener and its production opener.

package reedengine

import (
	"github.com/Knatte18/loomyard/internal/fswatch"
)

// FileWatchOpener opens a file-event source on dir for the entries called names.
// It returns the event channel and the func that closes the source.
// It is a seam: a test can pass an opener returning a channel it feeds.
type FileWatchOpener func(dir string, names ...string) (<-chan fswatch.Event, func() error, error)

// OpenFileWatch opens a file-event source on dir for the entries called names.
// It returns the event channel and the func that closes the source.
// It is the production FileWatchOpener.
func OpenFileWatch(dir string, names ...string) (<-chan fswatch.Event, func() error, error) {
	watcher, err := fswatch.Watch(dir, names...)
	if err != nil {
		return nil, nil, err
	}
	return watcher.Events(), watcher.Close, nil
}
