// retention_test.go tests the retention rules of Sweep.
// The tests touch only the filesystem and spawn no git or other process.

package logger

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const deadTestPID = 999999999

// traceTestFileName returns the trace file name for timestamp ts, trace id and pid.
func traceTestFileName(ts time.Time, id string, pid int) string {
	return fmt.Sprintf("trace-%s-%s-%d.log", ts.UTC().Format(traceFileTimestampLayout), id, pid)
}

// writeTraceTestFile writes a trace file named for ts and sets its mtime to ts, so ranking by activity is deterministic.
func writeTraceTestFile(t *testing.T, dir string, ts time.Time, id string, pid int) string {
	t.Helper()
	path := filepath.Join(dir, traceTestFileName(ts, id, pid))
	if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
		t.Fatalf("write test trace file %s: %v", path, err)
	}
	if err := os.Chtimes(path, ts, ts); err != nil {
		t.Fatalf("Chtimes(%s) = %v", path, err)
	}
	return path
}

// setMtime sets the access and modification times of path to mtime.
func setMtime(t *testing.T, path string, mtime time.Time) {
	t.Helper()
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatalf("Chtimes(%s) = %v", path, err)
	}
}

// hexID returns n as a trace id of 16 hex digits.
func hexID(n int) string {
	return fmt.Sprintf("%016x", n)
}

// assertExists marks the test failed unless path exists.
func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Errorf("expected %s to exist, got: %v", path, err)
	}
}

// assertAbsent marks the test failed unless path does not exist.
func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("expected %s to be deleted, stat err = %v", path, err)
	}
}

var testBounds = RetentionBounds{Count: 3, MaxAge: 14 * 24 * time.Hour}

func TestDefaultRetentionBounds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	got := DefaultRetentionBounds()
	want := RetentionBounds{Count: 200, MaxAge: 14 * 24 * time.Hour}
	if got != want {
		t.Errorf("DefaultRetentionBounds() = %+v; want %+v", got, want)
	}
}

func TestSweep_AgeBound(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()

	oldFile := writeTraceTestFile(t, dir, now.Add(-15*24*time.Hour), hexID(1), deadTestPID)
	recentFile := writeTraceTestFile(t, dir, now.Add(-1*time.Hour), hexID(2), deadTestPID)

	if err := Sweep(dir, testBounds); err != nil {
		t.Fatalf("Sweep(%s) = %v; want nil", dir, err)
	}

	assertAbsent(t, oldFile)
	assertExists(t, recentFile)
}

func TestSweepDir_DryRunListsWhatApplyRemoves(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()

	agedFiles := []string{
		writeTraceTestFile(t, dir, now.Add(-15*24*time.Hour), hexID(1), deadTestPID),
		writeTraceTestFile(t, dir, now.Add(-16*24*time.Hour), hexID(1), deadTestPID),
	}
	sort.Strings(agedFiles)
	freshFile := writeTraceTestFile(t, dir, now.Add(-time.Hour), hexID(2), deadTestPID)

	dryRun, err := SweepDir(dir, testBounds, false)
	if err != nil {
		t.Fatalf("SweepDir dry run = %v; want nil", err)
	}
	if !slices.Equal(dryRun, agedFiles) {
		t.Errorf("dry run listed %v; want %v", dryRun, agedFiles)
	}
	for _, path := range append(slices.Clone(agedFiles), freshFile) {
		assertExists(t, path)
	}

	applied, err := SweepDir(dir, testBounds, true)
	if err != nil {
		t.Fatalf("SweepDir apply = %v; want nil", err)
	}
	if !slices.Equal(applied, dryRun) {
		t.Errorf("apply listed %v; want the dry run's %v", applied, dryRun)
	}
	for _, path := range agedFiles {
		assertAbsent(t, path)
	}
	assertExists(t, freshFile)
}

func TestSweep_CountBoundKeepsNewestGroupsWhole(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	base := time.Now().Add(-time.Minute)

	const groups = 5
	files := make([][]string, groups)
	for i := 0; i < groups; i++ {
		ts := base.Add(-time.Duration(i) * time.Hour)
		files[i] = append(files[i], writeTraceTestFile(t, dir, ts, hexID(i), deadTestPID))
		// Files that share a trace id form one group.
		files[i] = append(files[i], writeTraceTestFile(t, dir, ts.Add(time.Second), hexID(i), deadTestPID+1))
	}
	// A heap report beside a kept trace and one beside a doomed trace.
	for _, i := range []int{0, groups - 1} {
		report := files[i][0] + HeapReportFileSuffix
		if err := os.WriteFile(report, []byte("{}"), 0o644); err != nil {
			t.Fatalf("write heap report %s: %v", report, err)
		}
		setMtime(t, report, base.Add(-time.Duration(i)*time.Hour))
		files[i] = append(files[i], report)
	}

	if err := Sweep(dir, testBounds); err != nil {
		t.Fatalf("Sweep(%s) = %v; want nil", dir, err)
	}

	for i, paths := range files {
		for _, path := range paths {
			if i < testBounds.Count {
				assertExists(t, path)
			} else {
				assertAbsent(t, path)
			}
		}
	}
}

func TestSweep_OnlyTheWritingProcessKeepsAFilePastTheBounds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-30 * 24 * time.Hour)

	live := writeTraceTestFile(t, dir, now, hexID(0), os.Getpid())
	youngSibling := writeTraceTestFile(t, dir, now.Add(-24*time.Hour), hexID(0), deadTestPID)
	oldSibling := writeTraceTestFile(t, dir, old, hexID(0), deadTestPID)
	// This test process started long after the file was last written, so its pid is a reused one there.
	reusedPID := writeTraceTestFile(t, dir, old, hexID(100), os.Getpid())
	oldShared := filepath.Join(dir, sharedFileName("batten-step-a", old))
	youngShared := filepath.Join(dir, sharedFileName("batten-step-a", now))
	for path, mtime := range map[string]time.Time{oldShared: old, youngShared: now.Add(-7 * 24 * time.Hour)} {
		if err := os.WriteFile(path, []byte("test"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		setMtime(t, path, mtime)
	}

	// These fill the count bound, so a live or shared file that counted would push one out.
	var deadFiles []string
	for i := 0; i < testBounds.Count; i++ {
		ts := now.Add(-time.Duration(i+1) * time.Hour)
		deadFiles = append(deadFiles, writeTraceTestFile(t, dir, ts, hexID(i+1), deadTestPID))
	}

	if err := Sweep(dir, testBounds); err != nil {
		t.Fatalf("Sweep(%s) = %v; want nil", dir, err)
	}

	for _, path := range append(deadFiles, live, youngSibling, youngShared) {
		assertExists(t, path)
	}
	for _, path := range []string{oldSibling, reusedPID, oldShared} {
		assertAbsent(t, path)
	}

	silent := writeTraceTestFile(t, dir, old, hexID(101), deadTestPID)
	reads := currentReads()
	reads.writerLives = func(pid int, _ time.Time) bool { return pid == deadTestPID }
	if err := sweep(dir, testBounds, reads); err != nil {
		t.Fatalf("sweep(%s) = %v; want nil", dir, err)
	}
	assertExists(t, silent)
}

func TestSweep_LongRunningStepSurvivesByMtime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()

	long := writeTraceTestFile(t, dir, now.Add(-10*24*time.Hour), hexID(0), deadTestPID)
	setMtime(t, long, now.Add(-time.Second))

	var others []string
	for i := 0; i < testBounds.Count+1; i++ {
		ts := now.Add(-time.Duration(i+1) * time.Hour)
		others = append(others, writeTraceTestFile(t, dir, ts, hexID(i+1), deadTestPID))
	}

	if err := Sweep(dir, testBounds); err != nil {
		t.Fatalf("Sweep(%s) = %v; want nil", dir, err)
	}

	assertExists(t, long)
	for i, path := range others {
		// The long-running group takes one of the Count slots, so one fewer of the others survives.
		if i < testBounds.Count-1 {
			assertExists(t, path)
		} else {
			assertAbsent(t, path)
		}
	}
}

func TestSweep_StatFailureFallsBackToFilenameTimestamp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	now := time.Now()

	// Old by filename, but with a fresh mtime; the stat failure hides the mtime.
	failing := writeTraceTestFile(t, dir, now.Add(-20*24*time.Hour), hexID(1), deadTestPID)
	setMtime(t, failing, now)
	recent := writeTraceTestFile(t, dir, now.Add(-time.Hour), hexID(2), deadTestPID)
	stale := writeTraceTestFile(t, dir, now.Add(-21*24*time.Hour), hexID(3), deadTestPID)

	stat := func(path string) (fs.FileInfo, error) {
		if path == failing {
			return nil, errors.New("stat failed")
		}
		return os.Stat(path)
	}
	if err := sweep(dir, testBounds, sweepReads{now: now, stat: stat, writerLives: writerLives}); err != nil {
		t.Fatalf("sweep(%s) = %v; want nil", dir, err)
	}

	assertAbsent(t, failing)
	assertAbsent(t, stale)
	assertExists(t, recent)
}

func TestSweep_GrammarScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	foreign := filepath.Join(dir, "tmux-server-1234.log")
	if err := os.WriteFile(foreign, []byte("test"), 0o644); err != nil {
		t.Fatalf("write foreign file: %v", err)
	}
	setMtime(t, foreign, time.Now().Add(-100*24*time.Hour))

	subdir := filepath.Join(dir, traceTestFileName(time.Now().Add(-100*24*time.Hour), hexID(9), deadTestPID))
	if err := os.Mkdir(subdir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", subdir, err)
	}

	base := time.Now().Add(-time.Minute)
	for i := 0; i <= testBounds.Count; i++ {
		writeTraceTestFile(t, dir, base.Add(-time.Duration(i)*time.Minute), hexID(i), deadTestPID)
	}

	if err := Sweep(dir, testBounds); err != nil {
		t.Fatalf("Sweep(%s) = %v; want nil", dir, err)
	}

	assertExists(t, foreign)
	assertExists(t, subdir)
}

//testtiming:keep pins that Sweep returns nil and keeps the stale file when its unlink fails.
func TestSweep_DeleteFailureTolerance(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("running as root: directory permissions do not block unlink, cannot simulate a delete failure this way")
	}

	dir := t.TempDir()
	stale := writeTraceTestFile(t, dir, time.Now().Add(-15*24*time.Hour), hexID(1), deadTestPID)

	permkit.Chmod(t, dir, 0o555)

	if err := Sweep(dir, testBounds); err != nil {
		t.Fatalf("Sweep(%s) = %v; want nil even when a delete fails", dir, err)
	}

	assertExists(t, stale)
}

func TestSweep_EmptyOrAbsentDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("Empty", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := Sweep(dir, testBounds); err != nil {
			t.Errorf("Sweep(%s) = %v; want nil", dir, err)
		}
	})

	t.Run("Absent", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "does-not-exist")
		if err := Sweep(dir, testBounds); err != nil {
			t.Errorf("Sweep(%s) = %v; want nil", dir, err)
		}
	})
}
