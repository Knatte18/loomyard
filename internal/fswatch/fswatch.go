// fswatch.go names the file watcher's types and its Watch function for lym's own packages.

package fswatch

import "github.com/Knatte18/lymnet/filewatch"

// Event is one change to an entry of the watched directory.
type Event = filewatch.Event

// Watcher delivers the events of one watched directory.
type Watcher = filewatch.Watcher

// Watch returns a Watcher on the directory dir.
// Its Events channel delivers one Event per create, write, rename or remove of an entry whose base name is in names.
// When names is empty, it delivers the event of any entry.
func Watch(dir string, names ...string) (*Watcher, error) {
	return filewatch.Watch(dir, names...)
}
