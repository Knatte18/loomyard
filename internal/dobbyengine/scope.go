// scope.go moves a dobby into a memory-capped scope of its own once it holds its lock.
// It also logs the OOM kill that ended the dobby before it, when the kernel journal records one.

package dobbyengine

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

// ScopeUnitPrefix starts the name of the scope a dobby runs in; the dobby's pid and ".scope" end it.
const ScopeUnitPrefix = "lym-dobby-"

// ScopeUnit returns the name of the scope the dobby whose process id is pid runs in.
func ScopeUnit(pid int) string {
	return fmt.Sprintf("%s%d.scope", ScopeUnitPrefix, pid)
}

// confine moves this process into a scope of its own through Deps.Confine and keeps the cgroup it then runs in.
// The scope's memory is capped at beam.dobby_memory_max_mib.
// The dobby and the passes it starts then never count against the cap of the pane or shell that started it.
// A kill at that cap could otherwise end the dobby beside the pane's own processes.
// A config that does not load moves the dobby into a scope with no cap.
// A scope that does not start leaves the dobby where it runs, with a line in its log naming the cause;
// a host whose environment names no user bus, or Windows, logs that at Info alone, since it never starts one.
func (d *daemon) confine(now time.Time) {
	if d.deps.Confine == nil {
		return
	}
	var limit int64
	if cfg, err := d.deps.LoadConfig(); err != nil {
		logger.Warn("dobbyengine: beam.yaml does not load, so the dobby's scope gets no memory cap", "worktree", d.geom.WorktreeName, "key", keyName(dobbyMemoryMaxKey), "error", err)
	} else {
		limit = int64(cfg.DobbyMemoryMaxMiB) << 20
	}
	cgroup, err := d.deps.Confine(limit)
	d.cgroup = cgroup
	switch {
	case err == nil:
		logger.Info("dobbyengine: the dobby runs in a scope of its own", "worktree", d.geom.WorktreeName, "cgroup", cgroup, "bytes", limit)
	case errors.Is(err, proc.ErrNoUserBus) || errors.Is(err, errors.ErrUnsupported):
		logger.Info("dobbyengine: the dobby runs where it was started, since this host starts no scope", "worktree", d.geom.WorktreeName, "cgroup", cgroup, "cause", err)
	default:
		logger.Warn("dobbyengine: the dobby runs where it was started, since its scope did not start", "worktree", d.geom.WorktreeName, "cgroup", cgroup, "error", err)
		d.logOwn(now, "scope not started, so the dobby runs where it was started: "+oneLine(err.Error()))
	}
}

// logPreviousEnd writes a line to the dobby's log when the kernel's OOM killer ended previous.
// previous is the dobby the state record named before this start.
// It reads the kernel journal of the cgroup previous recorded, through Deps.OOMKills, for a kill of previous's pid.
// A record with no pid or cgroup reads nothing, and neither does a nil Deps.OOMKills.
// A journal that does not read is logged at Warn and leaves the dobby's log alone.
func (d *daemon) logPreviousEnd(now time.Time, previous State) {
	if previous.PID == 0 || previous.Cgroup == "" || d.deps.OOMKills == nil {
		return
	}
	kills, err := d.deps.OOMKills(previous.Cgroup)
	if err != nil {
		logger.Warn("dobbyengine: the kernel journal does not read, so why the previous dobby ended is not logged", "worktree", d.geom.WorktreeName, "pid", previous.PID, "cgroup", previous.Cgroup, "error", err)
		return
	}
	for _, kill := range kills {
		if kill.PID == previous.PID {
			d.logOwn(now, fmt.Sprintf("the previous dobby, pid %d, was ended by the kernel's OOM killer in %s", previous.PID, previous.Cgroup))
			return
		}
	}
}

// recordCgroup writes the cgroup this dobby runs in to the state record when record names another.
// A re-exec keeps its process and so its scope,
// but the first start onto a binary that confines moves a dobby that ran before it into one.
func (d *daemon) recordCgroup(record State) error {
	if d.cgroup == "" || record.Cgroup == d.cgroup {
		return nil
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.Cgroup = d.cgroup
		return nil
	})
}
