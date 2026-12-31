// logfile_test.go pins the per-line append and size-bound rotation of the dobby's log and output files.
// It also pins the reading of the log back.

package dobbyengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readFile returns the content of path, failing the test on error.
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) = %v; want nil", path, err)
	}
	return string(data)
}

func TestReadLog_ReadsTheRotatedFileFirstAndTellsEachKindOfLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), LogFileName)
	filekit.Write(t, path+".1", "2026-11-16T09:00:00Z heartbeat: a running Weave; b blocked Plan-Write\n")
	filekit.Write(t, path, strings.Join([]string{
		"2026-11-16T09:01:00Z heartbeat: no runs",
		"2026-11-16T09:02:00Z heartbeat: runs unreadable: no such file",
		"2026-11-16T09:03:00Z start a",
		"2026-11-16T09:04:00Z refused start b: the branch exists: remove it",
		"2026-11-16T09:05:00Z hold start c: waiting for account room on A [1] (5h 82%, 7d 60%)",
		"2026-11-16T09:06:00Z hold starts: 4 runs in flight across the hub, at beam.hub_max_runs 4",
		"2026-11-16T09:07:00Z starts resume: 3 runs in flight across the hub, under beam.hub_max_runs 4",
		"2026-11-16T09:08:00Z catch-up origin: no answer",
		"2026-11-16T09:09:00Z catch-up succeeds again",
		"2026-11-16T09:10:00Z catch-up left d waiting: its code worktree has a detached HEAD",
		"2026-11-16T09:11:00Z re-exec onto the changed lym binary",
		"2026-11-16T09:12:00Z start re-exec pid 42",
		"2026-11-16T09:13:00Z start fresh pid 43 build 0123abc modified",
		"a line with no time",
	}, "\n")+"\n")

	got, err := ReadLog(path)
	if err != nil {
		t.Fatalf("ReadLog() = _, %v; want nil error", err)
	}

	at := func(minute int) time.Time { return time.Date(2026, 11, 16, 9, minute, 0, 0, time.UTC) }
	want := []LogEntry{
		{At: at(0), Kind: LogHeartbeat, Runs: []LoggedRun{{"a", "running"}, {"b", "blocked"}}},
		{At: at(1), Kind: LogHeartbeat},
		{At: at(2), Kind: LogOther, Detail: "heartbeat: runs unreadable: no such file"},
		{At: at(3), Kind: LogStarted, Slug: "a"},
		{At: at(4), Kind: LogStartRefused, Slug: "b", Detail: "the branch exists: remove it"},
		{At: at(5), Kind: LogStartHeld, Slug: "c", Detail: "waiting for account room on A [1] (5h 82%, 7d 60%)"},
		{At: at(6), Kind: LogStartsHeld, Detail: "4 runs in flight across the hub, at beam.hub_max_runs 4"},
		{At: at(7), Kind: LogStartsResumed, Detail: "3 runs in flight across the hub, under beam.hub_max_runs 4"},
		{At: at(8), Kind: LogCatchUpFailed, Detail: "origin: no answer"},
		{At: at(9), Kind: LogCatchUpSucceeded},
		{At: at(10), Kind: LogOther, Detail: "catch-up left d waiting: its code worktree has a detached HEAD"},
		{At: at(11), Kind: LogOther, Detail: "re-exec onto the changed lym binary"},
		{At: at(12), Kind: LogRestarted, Detail: "start re-exec pid 42"},
		{At: at(13), Kind: LogRestarted, Detail: "start fresh pid 43 build 0123abc modified", Build: "0123abc", BuildModified: true},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ReadLog() mismatch (-want +got):\n%s", diff)
	}

	if none, err := ReadLog(filepath.Join(t.TempDir(), LogFileName)); err != nil || none != nil {
		t.Errorf("ReadLog() of an absent log = %v, %v; want no entries and no error", none, err)
	}
}

func TestAppendLog(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	full := strings.Repeat("x", logRotateBytes)

	t.Run("an append below the bound adds the line", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), LogFileName)
		filekit.Write(t, path, "first\n")
		if err := AppendLog(path, "second", true); err != nil {
			t.Fatalf("AppendLog() = %v; want nil", err)
		}
		if got := readFile(t, path); got != "first\nsecond\n" {
			t.Errorf("log = %q; want both lines", got)
		}
	})

	t.Run("a rotating append past the bound moves the old content to .1, replacing an older one", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), LogFileName)
		filekit.Write(t, path+".1", "older\n")
		filekit.Write(t, path, full)
		if err := AppendLog(path, "new", true); err != nil {
			t.Fatalf("AppendLog() = %v; want nil", err)
		}
		if got := readFile(t, path); got != "new\n" {
			t.Errorf("log = %q; want only the new line", got)
		}
		if got := readFile(t, path+".1"); got != full {
			t.Errorf("previous log holds %d bytes; want the rotated %d", len(got), len(full))
		}
	})

	t.Run("a non-rotating append past the bound grows the file and writes no .1", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), LogFileName)
		filekit.Write(t, path, full)
		if err := AppendLog(path, "new", false); err != nil {
			t.Fatalf("AppendLog() = %v; want nil", err)
		}
		if got := readFile(t, path); got != full+"new\n" {
			t.Errorf("log holds %d bytes; want the old content and the new line", len(got))
		}
		if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
			t.Errorf("stat of the previous log = %v; want it absent", err)
		}
	})

	t.Run("an append into a missing directory fails and creates no directory", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "gone")
		if err := AppendLog(filepath.Join(dir, LogFileName), "line", true); err == nil {
			t.Error("AppendLog() = nil; want the open error")
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("stat of the directory = %v; want it still absent", err)
		}
	})
}

func TestRotateOutBeforeSpawn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	full := strings.Repeat("x", logRotateBytes)

	tests := []struct {
		name        string
		goos        string
		content     string
		holdLock    bool
		wantRotated bool
	}{
		{"WindowsFreeLockPastBoundRotates", "windows", full, false, true},
		{"WindowsHeldLockLeavesIt", "windows", full, true, false},
		{"LinuxFreeLockLeavesIt", "linux", full, false, false},
		{"WindowsFreeLockUnderBoundLeavesIt", "windows", "small\n", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			geom := Geometry{LockPath: filepath.Join(dir, LockFileName), OutPath: filepath.Join(dir, OutFileName)}
			filekit.Write(t, geom.OutPath, tt.content)
			if tt.holdLock {
				held, acquired, err := lock.TryAcquireWriteLock(geom.LockPath)
				if err != nil || !acquired {
					t.Fatalf("TryAcquireWriteLock() = %v, %v; want the lock", acquired, err)
				}
				t.Cleanup(func() { _ = held.Release() })
			}

			rotateOutBeforeSpawn(geom, tt.goos)

			_, err := os.Stat(geom.OutPath + ".1")
			if rotated := err == nil; rotated != tt.wantRotated {
				t.Errorf("rotated = %v; want %v", rotated, tt.wantRotated)
			}
		})
	}
}
