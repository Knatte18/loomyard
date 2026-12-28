// tied_linux.go ties a child to its parent's life and kills its process tree on Linux.

package proc

import (
	"os"
	"runtime"
	"strconv"
	"syscall"
)

// startPlatform starts the child in its own process group with a parent-death SIGKILL.
func (t *Tied) startPlatform() error {
	if t.cmd.SysProcAttr == nil {
		t.cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	t.cmd.SysProcAttr.Setpgid = true
	t.cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL

	started := make(chan error, 1)
	// The parent-death signal follows the thread that started the child,
	// so the start and the wait run on one goroutine locked to its OS thread.
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := t.cmd.Start(); err != nil {
			started <- err
			return
		}
		pid := t.cmd.Process.Pid
		startTime, _ := StartTime(pid)
		t.record = TreeRecord{PID: pid, PGID: pid, StartTime: startTime}
		started <- nil
		t.done <- t.cmd.Wait()
	}()
	return <-started
}

// releasePlatform has nothing to release on Linux.
func (t *Tied) releasePlatform() {}

// quitPlatform sends SIGQUIT to the child alone.
func (t *Tied) quitPlatform() error {
	return syscall.Kill(t.record.PID, syscall.SIGQUIT)
}

// killPlatform sends SIGKILL to the child's process group, killing the child alone when the group kill fails.
func (t *Tied) killPlatform() error {
	// A context can end before the record is set, and a kill of group 0 would end the caller's own group.
	// The process is set before exec.Cmd watches the context, and its pid is the group id.
	if err := syscall.Kill(-t.cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return t.cmd.Process.Kill()
	}
	return nil
}

// killTreePlatform kills rec's process group when some live process reports that group id,
// and reports whether it killed anything.
// That process must have started at or after the recorded start time.
// It need not be the group leader, so a group whose leader is dead is still killed.
// A live process whose pid is the group id but whose start time is not the recorded one reused the id.
// It may lead a group of its own, so nothing is killed then.
func killTreePlatform(rec TreeRecord) (bool, error) {
	if rec.PGID <= 1 {
		return false, nil
	}
	recordedStart, err := strconv.ParseUint(rec.StartTime, 10, 64)
	if err != nil {
		return false, nil
	}
	if leader, ok := statFieldsAfterName(rec.PGID); ok {
		// Field 22 is the start time, the 20th entry after the name.
		if start, err := strconv.ParseUint(leader[19], 10, 64); err != nil || start != recordedStart {
			return false, nil
		}
	}
	// Linux keeps a group id unassigned while any member lives, so a matching member belongs to the recorded tree,
	// even after the group leader is dead.
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		fields, ok := statFieldsAfterName(pid)
		if !ok {
			continue
		}
		// Field 5 is the process group, the third entry after the name.
		pgid, err := strconv.Atoi(fields[2])
		if err != nil || pgid != rec.PGID {
			continue
		}
		start, err := strconv.ParseUint(fields[19], 10, 64)
		if err != nil || start < recordedStart {
			continue
		}
		if err := syscall.Kill(-rec.PGID, syscall.SIGKILL); err != nil {
			if err == syscall.ESRCH {
				return false, nil
			}
			return false, err
		}
		return true, nil
	}
	return false, nil
}

// isBreakawayRefusedPlatform reports whether err is a refused breakaway start, which is always false on Linux:
// only Windows has a job that forbids breakaway.
func isBreakawayRefusedPlatform(err error) bool {
	return false
}
