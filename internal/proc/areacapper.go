// areacapper.go holds the seam through which a process inside a closed area caps memory by asking the area's supervisor.

package proc

import "sync/atomic"

// Kinds of scope the memory caps ask an AreaCapper for.
const (
	// AreaKindPane names the scope of a pane's process tree, made for CapProcessMemory.
	AreaKindPane = "pane"
	// AreaKindRun names the scope of one capped or scoped command, made for RunMemoryCapped and RunScopedVia.
	AreaKindRun = "run"
)

// AreaCapper caps memory for a process inside a closed area, which has no user bus to ask.
// The area's supervisor does the work, so an implementation forwards each call to it.
type AreaCapper interface {
	// CapMemory moves process pid into a new scope of the given kind, AreaKindPane or AreaKindRun.
	// The scope's memory limit is limit bytes, none when limit is 0.
	// It answers the scope's cgroup path below the cgroup v2 mount.
	// The supervisor names the scope and refuses a pid it may not cap.
	CapMemory(pid int, limit int64, kind string) (cgroup string, err error)
	// KillScope kills every process left in the scope whose cgroup is cgroup.
	// The supervisor refuses a cgroup it did not make for a pane or a run.
	KillScope(cgroup string) error
}

// installedAreaCapper is the process-wide capper, nil outside a closed area.
var installedAreaCapper atomic.Pointer[AreaCapper]

// InstallAreaCapper makes CapProcessMemory, RunMemoryCapped and RunScopedVia cap memory through capper.
// It replaces the systemd user manager for them.
// A nil capper removes it.
// The process installs one only where it finds itself inside a closed area; it has no effect on Windows.
func InstallAreaCapper(capper AreaCapper) {
	if capper == nil {
		installedAreaCapper.Store(nil)
		return
	}
	installedAreaCapper.Store(&capper)
}
