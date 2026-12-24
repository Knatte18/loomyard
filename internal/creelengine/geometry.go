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
	// HubPath is the hub container the engine serves.
	HubPath string
	// Shortname is the hub's agent-name shortname.
	Shortname string
	// StateDir is the hub's creel state directory, the .lym/creel of the hub's checkout.
	StateDir string
	// JournalDir holds the journal files, one per UTC day.
	JournalDir string
	// LockPath is the engine's single-instance lock file in StateDir.
	LockPath string
	// SocketPath is the engine's unix socket.
	SocketPath string
	// DaemonLogPath is the file the engine's stderr is appended to, in StateDir.
	DaemonLogPath string
	// FlagDir holds one empty flag file, named by agent-name file name,
	// per strand that has unread mail a claim can hand out or is owed an echo;
	// empty keeps no flags.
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

// Clock is the time seam: the engine's timers and timestamps go through it, but its socket deadlines do not.
type Clock interface {
	// Now returns the current time.
	Now() time.Time
	// After returns a channel that receives once d has elapsed.
	After(d time.Duration) <-chan time.Time
}
