// cancelwindows.go reads which registered processes of a run are still alive on Windows.
// It also words the refusal of a cancel that cannot end them.

package battencli

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/runproc"
)

// windowsGOOS is the GOOS value whose process table cannot tell a recycled pid from the registered process.
const windowsGOOS = "windows"

// windowsLive lists the registered processes that are alive, on Windows only;
// every other platform lists none, since the owner-record end is trusted there.
func windowsLive(deps cancelDeps) ([]runproc.Record, error) {
	if deps.GOOS != windowsGOOS {
		return nil, nil
	}
	records, err := deps.LiveRecords()
	if err != nil {
		return nil, err
	}
	return liveOnWindows(records, deps.CreatedAt), nil
}

// liveOnWindows drops every record whose pid was recycled: its process was created after the record was registered.
// A record whose creation time cannot be read is kept.
func liveOnWindows(records []runproc.Record, createdAt func(pid int) (time.Time, bool)) []runproc.Record {
	var live []runproc.Record
	for _, record := range records {
		if created, ok := createdAt(record.PID); ok && created.After(record.RegisteredAt) {
			continue
		}
		live = append(live, record)
	}
	return live
}

// windowsLiveRefusal words the refusal for registered processes that a Windows cancel cannot end.
// It names each process with the command that ends it, and the quoted rerun command to run after ending them.
func windowsLiveRefusal(slug, rerun string, records []runproc.Record) error {
	lines := make([]string, 0, len(records))
	for _, record := range records {
		lines = append(lines, fmt.Sprintf("pid %d (%s): taskkill /PID %d /T /F", record.PID, record.Role, record.PID))
	}
	return fmt.Errorf("processes of %s are still alive: %s; way forward: end each with its taskkill line, then run %s again", slug, strings.Join(lines, "; "), rerun)
}
