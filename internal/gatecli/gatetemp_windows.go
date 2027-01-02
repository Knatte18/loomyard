// gatetemp_windows.go reads when a file last changed on Windows.

package gatecli

import (
	"io/fs"
	"time"
)

// lastChange returns when the file that info describes was last modified.
func lastChange(info fs.FileInfo) time.Time {
	return info.ModTime()
}
