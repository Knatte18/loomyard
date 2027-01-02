// gatetemp_linux.go reads when a file last changed on Linux.

package gatecli

import (
	"io/fs"
	"syscall"
	"time"
)

// lastChange returns when the file that info describes last changed:
// the later of its modification time and its status change time.
// info must come from the filesystem.
func lastChange(info fs.FileInfo) time.Time {
	// A copy or an extraction can set the modification time back, never the status change time.
	changed := time.Unix(info.Sys().(*syscall.Stat_t).Ctim.Unix())
	if modified := info.ModTime(); modified.After(changed) {
		return modified
	}
	return changed
}
