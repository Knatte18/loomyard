// geometry.go declares the paths creelengine is told, the socket name derived from a hub, and the clock seam.

package creelengine

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Geometry is the set of absolute paths the engine works on.
// The engine is told every one and derives none: its constructor's caller resolves them.
type Geometry struct {
	// HubPath is the hub container the daemon serves.
	HubPath string
	// Shortname is the hub's agent-name shortname.
	Shortname string
	// StateDir is the hub's creel state directory, the Bolt checkout's .lym/creel.
	StateDir string
	// JournalDir holds the journal files, one per UTC day.
	JournalDir string
	// LockPath is the daemon's single-instance lock file in StateDir.
	LockPath string
	// SocketPath is the daemon's unix socket.
	SocketPath string
	// DaemonLogPath is the file the detached daemon's stderr is appended to, in StateDir.
	DaemonLogPath string
	// FlagDir holds one empty flag file per strand with unread mail, named by agent-name file name; empty keeps no flags.
	FlagDir string
}

// socketHashHexLen is how many hex digits of the hub path's hash the socket directory's name carries.
const socketHashHexLen = 8

// SocketDirName returns the name of a hub's directory under the creel root, <shortname>-<h>.
// The directory holds the hub's socket alone.
// <h> is the first 8 hex digits of the SHA-256 of hubPath, so two hubs sharing a shortname get different directories.
func SocketDirName(shortname, hubPath string) string {
	sum := sha256.Sum256([]byte(hubPath))
	return shortname + "-" + hex.EncodeToString(sum[:])[:socketHashHexLen]
}

// Clock is the time seam: every wait and timestamp of the engine goes through it, so a test never waits out an interval.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// After returns a channel that receives once d has elapsed.
	After(d time.Duration) <-chan time.Time
}
