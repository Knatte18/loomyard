// channelmap.go holds the hub's channel map: the Slack channel of each orch and the forward-only cursors read in it.

package slackengine

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/state"
)

// threadRetention is how long a thread's cursor is kept, and how far behind now the thread floor stands after a prune.
const threadRetention = 24 * time.Hour

// ChannelMap is the hub's record of the Slack channel of each orch, keyed by the orch's creel name.
// The key is `<shortname>:orch` for the prime and `<shortname>:<slug>:orch` for a beam.
type ChannelMap struct {
	// Channels holds one entry per orch.
	Channels map[string]ChannelEntry `json:"channels"`
}

// ChannelEntry is the Slack channel of one orch and how far the relay has read it.
type ChannelEntry struct {
	// ID is the channel's Slack id.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Cursor is the timestamp of the newest top-level message handled.
	Cursor string `json:"cursor"`
	ThreadCursors
	// Operator is the Slack user id of the operator invited to the channel, empty for none.
	Operator string `json:"operator"`
	// Renamed reports whether the channel carries the dated name a retiring channel takes before its archive.
	Renamed  bool `json:"renamed,omitempty"`
	Archived bool `json:"archived"`
}

// ThreadCursors is how far the relay has read the threads of one channel.
// A channel's entry embeds it, so its keys stand among the entry's own in the stored file.
type ThreadCursors struct {
	// Threads maps a thread's timestamp to the timestamp of the newest reply handled.
	Threads map[string]string `json:"threads"`
	// ThreadFloor is the timestamp before which a thread with no cursor has nothing left to read.
	ThreadFloor string `json:"thread_floor"`
}

// ReadChannelMap reads the channel map at path, and reads a missing file as an empty map.
// A file that does not decode returns an error that wraps state.ErrDecode.
func ReadChannelMap(path string) (ChannelMap, error) {
	channelMap, _, err := state.ReadJSON[ChannelMap](path, recordLockPath(path))
	if err != nil {
		return ChannelMap{}, fmt.Errorf("slack: read the channel map %s: %w; way forward: move the file aside", path, err)
	}
	return channelMap, nil
}

// UpdateChannelMap applies mutate to the channel map at path under the map's lock, and writes the result.
// Keys the file holds that ChannelMap does not declare are kept.
// Two updates never lose one another's changes.
// mutate must make no Slack call, since the lock is held while it runs.
func UpdateChannelMap(path string, mutate func(*ChannelMap) error) error {
	err := state.UpdateJSON(path, recordLockPath(path), func(current ChannelMap, _ bool) (ChannelMap, error) {
		if current.Channels == nil {
			current.Channels = map[string]ChannelEntry{}
		}
		if err := mutate(&current); err != nil {
			return ChannelMap{}, err
		}
		return current, nil
	})
	if err != nil {
		return fmt.Errorf("slack: update the channel map %s: %w", path, err)
	}
	return nil
}

// updateChannelEntry applies change to the orch's entry in the hub's channel map when it still holds the channel id.
// change must make no Slack call, since the map's lock is held while it runs.
func updateChannelEntry(geom Geometry, orch, channelID string, change func(*ChannelEntry)) error {
	return UpdateChannelMap(geom.ChannelMapPath, func(channelMap *ChannelMap) error {
		if entry, held := channelMap.Channels[orch]; held && entry.ID == channelID {
			change(&entry)
			channelMap.Channels[orch] = entry
		}
		return nil
	})
}

// OrchOf returns the creel name of the orch whose entry holds the channel id, archived or not.
func (m ChannelMap) OrchOf(channelID string) (string, bool) {
	for orch, entry := range m.Channels {
		if entry.ID == channelID {
			return orch, true
		}
	}
	return "", false
}

// Advance moves the entry's cursor to ts when ts is later.
func (e *ChannelEntry) Advance(ts string) {
	if compareTS(ts, e.Cursor) > 0 {
		e.Cursor = ts
	}
}

// AdvanceThread moves the thread's cursor to ts when ts is later.
func (c *ThreadCursors) AdvanceThread(thread, ts string) {
	if current, ok := c.Threads[thread]; ok && compareTS(ts, current) <= 0 {
		return
	}
	if c.Threads == nil {
		c.Threads = map[string]string{}
	}
	c.Threads[thread] = ts
}

// ThreadStart returns the timestamp after which a read of the thread starts.
// It is the thread's cursor, or with none the later of the thread's own timestamp and the thread floor,
// so a reply the channel handled before the floor is not read again.
func (c ThreadCursors) ThreadStart(thread string) string {
	if cursor, ok := c.Threads[thread]; ok {
		return cursor
	}
	if compareTS(c.ThreadFloor, thread) > 0 {
		return c.ThreadFloor
	}
	return thread
}

// PruneThreads drops each thread cursor older than `threadRetention` before now,
// and raises the thread floor to that time.
// A reply that no read caught before the prune is not recovered.
func (c *ThreadCursors) PruneThreads(now time.Time) {
	cutoff := slackTimestamp(now.Add(-threadRetention))
	for thread, cursor := range c.Threads {
		if compareTS(cursor, cutoff) < 0 {
			delete(c.Threads, thread)
		}
	}
	if compareTS(cutoff, c.ThreadFloor) > 0 {
		c.ThreadFloor = cutoff
	}
}
