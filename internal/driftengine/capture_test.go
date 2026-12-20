//go:build !windows

// capture_test.go — tier 1 tests for the main and current captures.
// They drive fake sh commands against a temp gate-slot pool.

package driftengine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// captureCase is one row of the capture flow.
type captureCase struct {
	name    string
	command string
	// current drives CaptureCurrent in place of RunCapture.
	current bool
	// setup changes the fixture before the capture.
	setup func(t *testing.T, f *captureFixture)
	// check reads the result of RunCapture's record, or of CaptureCurrent's when current is set.
	check func(t *testing.T, f *captureFixture, rec CaptureRecord, got CurrentCapture, err error)
	// play, when set, makes the calls itself in place of the single one.
	play func(t *testing.T, f *captureFixture)
}

// outcomeCase is a RunCapture row whose record ends in wantState.
// wantEnds is the exact end of its reason, where "{dir}" stands for the directory the command ran in.
func outcomeCase(name, command, wantState, wantReason, wantEnds string, wroteNoFile bool) captureCase {
	return captureCase{
		name:    name,
		command: command,
		check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
			if err != nil {
				t.Fatalf("RunCapture() = _, %v; want nil", err)
			}
			if rec.State != wantState || !strings.HasPrefix(rec.Reason, wantReason) {
				t.Errorf("RunCapture() record = %+v; want state %q and a reason opening %q", rec, wantState, wantReason)
			}
			if ends := strings.ReplaceAll(wantEnds, "{dir}", f.req.WorktreeDir); !strings.HasSuffix(rec.Reason, ends) {
				t.Errorf("RunCapture() reason = %q; want it to end %q", rec.Reason, ends)
			}
			if rec.WroteNoFile != wroteNoFile {
				t.Errorf("RunCapture() wrote_no_file = %v; want %v", rec.WroteNoFile, wroteNoFile)
			}
			stored, found, readErr := ReadCapture(f.req.Paths)
			if readErr != nil || !found || !reflect.DeepEqual(stored, rec) {
				t.Errorf("ReadCapture() = %+v, %v, %v; want the returned record", stored, found, readErr)
			}
			if rec.Pid != os.Getpid() || rec.Head != "head1" || rec.SlotAcquiredAt == "" || rec.CommandStartedAt == "" || rec.EndedAt == "" {
				t.Errorf("record = %+v; want the pid, head and the slot, start and end times", rec)
			}
			if _, err := os.Stat(rec.Log); err != nil {
				t.Errorf("record log %q: %v; want the log file", rec.Log, err)
			}
			if rec.State != CaptureFailed {
				return
			}
			failed := FailedCaptureError(rec)
			opens := "drift: the baseline capture ended failed (" + rec.Reason + "), log " + rec.Log + "; way forward: "
			if failed == nil || !strings.HasPrefix(failed.Error(), opens) || !strings.Contains(failed.Error(), "lym drift capture followed by lym loom resume") || strings.Contains(failed.Error(), "lym drift scope") {
				t.Errorf("FailedCaptureError() = %v; want it to open %q and name capture then resume, with no scope", failed, opens)
			}
		},
	}
}

// requireUntouchedBaseline checks old.json is still the baseline's and no backup was made.
func requireUntouchedBaseline(t *testing.T, p Paths) {
	t.Helper()
	if got := readFileString(t, filepath.Join(p.BaselineDir, "old.json")); got != "old" {
		t.Errorf("baseline/old.json = %q; want the baseline untouched", got)
	}
	if _, err := os.Stat(p.BaselineDir + ".1"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a baseline backup exists; want none")
	}
}

// requireNoRecord checks no capture record was written.
func requireNoRecord(t *testing.T, p Paths) {
	t.Helper()
	if _, found, _ := ReadCapture(p); found {
		t.Errorf("a capture record was written; want none")
	}
}

// atAnchorSubdir moves the fixture's anchor to the dotnet subdirectory, so the worktree and anchor bases differ.
func atAnchorSubdir(t *testing.T, f *captureFixture) {
	t.Helper()
	f.req.AnchorDir = filepath.Join(f.req.WorktreeDir, "dotnet")
	if err := os.MkdirAll(f.req.AnchorDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() = %v; want nil", err)
	}
}

// TestRunCapture is the flow over the main capture, and over the current capture where a row names it.
// It covers success, failure, a timeout's tree kill, a held capture lock and a held slot,
// and each way the capture wires its directories and its refusals.
func TestRunCapture(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	var waits []time.Duration
	var ended []CaptureRecord
	var heldInsideOnEnd bool
	refusal := errors.New("drift capture refused: test")

	tests := []captureCase{
		{
			name:    "a command writing a file passes",
			command: "echo profile > {baseline_dir}/p.json",
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				if err != nil || rec.State != CapturePassed || rec.Reason != "" {
					t.Fatalf("RunCapture() = %+v, %v; want a passed record", rec, err)
				}
				if got := readFileString(t, filepath.Join(f.req.Paths.BaselineDir, "p.json")); got != "profile\n" {
					t.Errorf("baseline/p.json = %q; want the command's file", got)
				}
			},
		},
		outcomeCase("exit 0 with no file and no output fails and says the command printed nothing",
			"true", CaptureFailed, "exit 0 but wrote no file to ", "; it ran in {dir} and printed nothing", true),
		outcomeCase("exit 0 with only a meta file fails as a capture that wrote no file",
			"echo meta > {meta_dir}/provenance.json", CaptureFailed, "exit 0 but wrote no file to ", "", true),
		outcomeCase("a non-zero exit fails", "exit 3", CaptureFailed, "exit 3", "", false),
		outcomeCase("a non-zero exit after several lines quotes the directory and only the last three non-empty lines",
			"echo one; echo two; echo; echo three; echo four; exit 5", CaptureFailed, "exit 5", "; it ran in {dir} and its last output was: two / three / four", false),
		outcomeCase("an over-long last line is cut to the output bound with an ellipsis",
			"printf '%0500d\\n' 0; exit 2", CaptureFailed, "exit 2", "and its last output was: …"+strings.Repeat("0", outputTailMaxRunes-1), false),
		outcomeCase("a short last line after two long lines is quoted whole",
			"printf '%0500d\\n' 0; printf '%0500d\\n' 0; echo cause; exit 2", CaptureFailed, "exit 2",
			"and its last output was: …"+strings.Repeat("0", outputTailMaxRunes-1-len(" / cause"))+" / cause", false),
		outcomeCase("a log past the read window quotes the lines inside it and drops the line the window begins in",
			"head -c 100000 /dev/zero | tr '\\0' x; echo; echo cause; exit 2", CaptureFailed, "exit 2", "and its last output was: cause", false),
		{
			name:    "a command past the timeout has its tree killed and fails",
			command: "sleep 60 & echo $! > {baseline_dir}/child.pid; wait",
			setup:   func(_ *testing.T, f *captureFixture) { f.req.Timeout = 500 * time.Millisecond },
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				if err != nil || rec.State != CaptureFailed || !strings.HasPrefix(rec.Reason, "timed out after ") {
					t.Fatalf("RunCapture() = %+v, %v; want a failed record that timed out", rec, err)
				}
				pid, err := strconv.Atoi(strings.TrimSpace(readFileString(t, filepath.Join(f.req.Paths.BaselineDir, "child.pid"))))
				if err != nil {
					t.Fatalf("child.pid is no pid: %v", err)
				}
				eventually(t, "the sleeping grandchild to die", func() bool { return !proc.IsAlive(pid) })
			},
		},
		{
			name:    "a log the command removed is reported unreadable beside the directory",
			command: "true",
			setup: func(_ *testing.T, f *captureFixture) {
				f.req.Step.Command = "rm -f " + f.req.Paths.LogsDir + "/capture-*.log; exit 4"
			},
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				wantEnds := "exit 4; it ran in " + f.req.WorktreeDir + " and its log could not be read: "
				if err != nil || rec.State != CaptureFailed || !strings.Contains(rec.Reason, wantEnds) {
					t.Errorf("RunCapture() = %+v, %v; want a failed record whose reason holds %q", rec, err, wantEnds)
				}
			},
		},
		{
			name:    "a missing dir is refused before the command starts",
			command: "true",
			setup: func(t *testing.T, f *captureFixture) {
				atAnchorSubdir(t, f)
				f.req.Step.Dir = "dotnet/dotnet"
				f.req.OnEnd = func(CaptureRecord) { t.Errorf("OnEnd was called for a capture whose command never ran") }
			},
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				for _, want := range []string{filepath.Join(f.req.WorktreeDir, "dotnet", "dotnet"), `config key "drift.capture.dir"`} {
					if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(rec.Reason, want) {
						t.Errorf("RunCapture() = %+v, %v; want an error and a reason naming %q", rec, err, want)
					}
				}
				if _, statErr := os.Stat(rec.Log); rec.State != CaptureFailed || !errors.Is(statErr, os.ErrNotExist) {
					t.Errorf("RunCapture() state = %q, stat log %v; want a failed record with no command started", rec.State, statErr)
				}
			},
		},
		{
			name:    "a relative dir joins the worktree root, not the anchor",
			command: "pwd -P > {baseline_dir}/ran",
			setup: func(t *testing.T, f *captureFixture) {
				atAnchorSubdir(t, f)
				f.req.Step.Dir = "dotnet"
			},
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				if err != nil || rec.State != CapturePassed {
					t.Fatalf("RunCapture() = %+v, %v; want a passed record", rec, err)
				}
				want, err := filepath.EvalSymlinks(f.req.AnchorDir)
				if err != nil {
					t.Fatalf("EvalSymlinks() = %v; want nil", err)
				}
				if got := strings.TrimSpace(readFileString(t, filepath.Join(f.req.Paths.BaselineDir, "ran"))); got != want {
					t.Errorf("the command ran in %s; want %s", got, want)
				}
			},
		},
		{
			name:    "an existing baseline is moved to a numbered backup with its meta dir",
			command: "echo new > {baseline_dir}/p.json; echo new > {meta_dir}/provenance.json",
			setup: func(t *testing.T, f *captureFixture) {
				writeTree(t, f.req.Paths.BaselineDir, map[string]string{"old.json": "old"})
				writeTree(t, f.req.Paths.BaselineMetaDir, map[string]string{"provenance.json": "old"})
			},
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				p := f.req.Paths
				if err != nil || rec.State != CapturePassed {
					t.Fatalf("RunCapture() = %+v, %v; want a passed record", rec, err)
				}
				for path, want := range map[string]string{
					p.BaselineDir + ".1/old.json":                       "old",
					p.BaselineDir + ".1.meta/provenance.json":           "old",
					filepath.Join(p.BaselineMetaDir, "provenance.json"): "new\n",
				} {
					if got := readFileString(t, path); got != want {
						t.Errorf("%s = %q; want %q", path, got, want)
					}
				}
				for _, gone := range []string{filepath.Join(p.BaselineDir, "old.json"), filepath.Join(p.BaselineDir, "provenance.json")} {
					if _, err := os.Stat(gone); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("%s exists; want the old file moved out and the meta file in the meta dir alone", gone)
					}
				}
			},
		},
		{
			name:    "a meta dir beside an empty baseline is cleared before the capture",
			command: "echo new > {baseline_dir}/p.json",
			setup: func(t *testing.T, f *captureFixture) {
				writeTree(t, f.req.Paths.BaselineDir, nil)
				writeTree(t, f.req.Paths.BaselineMetaDir, map[string]string{"stale.json": "stale"})
			},
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				if err != nil || rec.State != CapturePassed {
					t.Fatalf("RunCapture() = %+v, %v; want a passed record", rec, err)
				}
				if _, err := os.Stat(filepath.Join(f.req.Paths.BaselineMetaDir, "stale.json")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the stale metadata is still beside the new baseline; want it cleared")
				}
			},
		},
		{
			name:    "a capture lock held past LockRetry refuses, and one held briefly inside it does not",
			command: "echo x > {baseline_dir}/p.json",
			play: func(t *testing.T, f *captureFixture) {
				held := holdLock(t, f.req.Paths.CaptureLock)
				f.req.LockRetry = 30 * time.Millisecond
				if _, err := RunCapture(context.Background(), f.req); err == nil || !strings.Contains(err.Error(), "a capture already holds") {
					t.Errorf("RunCapture() with the lock held = %v; want the held-lock refusal", err)
				}
				f.req.LockRetry = 10 * time.Second
				time.AfterFunc(50*time.Millisecond, func() { _ = held.Release() })
				if rec, err := RunCapture(context.Background(), f.req); err != nil || rec.State != CapturePassed {
					t.Errorf("RunCapture() with a brief hold = %+v, %v; want a passed record", rec, err)
				}
			},
		},
		{
			name:    "with the only slot held the capture reads active but holds no capture lock and writes no record while it waits",
			command: "echo x > {baseline_dir}/p.json",
			play: func(t *testing.T, f *captureFixture) {
				lease, err := f.pool.Acquire(context.Background(), gateslot.Holder{Worktree: f.req.AnchorDir, Site: "test"})
				if err != nil {
					t.Fatalf("Acquire() = %v; want nil", err)
				}
				done := make(chan CaptureRecord, 1)
				go func() {
					rec, err := RunCapture(context.Background(), f.req)
					if err != nil {
						t.Errorf("RunCapture() = _, %v; want nil", err)
					}
					done <- rec
				}()
				eventually(t, "the capture's wait record", func() bool {
					waits, _ := gateslot.ReadWaits(f.req.WaitDir)
					return len(waits) == 1
				})
				if rec, found, err := ReadCapture(f.req.Paths); err != nil || found {
					t.Errorf("ReadCapture() while waiting = %+v, %v, %v; want no record before the slot is taken", rec, found, err)
				}
				if held, _ := ProbeLock(f.req.Paths.CaptureLock); held {
					t.Errorf("the capture lock is held while the capture waits for its slot")
				}
				if active, err := Active(f.req.Paths); !active || err != nil {
					t.Errorf("Active() while the capture waits for its slot = %v, %v; want true", active, err)
				}
				if err := lease.Release(); err != nil {
					t.Fatalf("Release() = %v; want nil", err)
				}
				if final := <-done; final.State != CapturePassed || final.SlotAcquiredAt == "" {
					t.Errorf("final record = %+v; want passed with a slot time", final)
				}
				if active, err := Active(f.req.Paths); active || err != nil {
					t.Errorf("Active() after the capture = %v, %v; want false", active, err)
				}
				if waits, _ := gateslot.ReadWaits(f.req.WaitDir); len(waits) != 0 {
					t.Errorf("wait records after the capture = %+v; want none", waits)
				}
			},
		},
		{
			name:    "Check's refusal is returned untouched and writes no record",
			command: "echo x > {baseline_dir}/p.json",
			setup: func(t *testing.T, f *captureFixture) {
				f.req.Check = func() (string, error) { return "", refusal }
				f.req.OnEnd = func(CaptureRecord) { t.Errorf("OnEnd was called for a refused capture") }
			},
			check: func(t *testing.T, f *captureFixture, _ CaptureRecord, _ CurrentCapture, err error) {
				if err != refusal {
					t.Errorf("RunCapture() = %v; want Check's error untouched", err)
				}
				requireNoRecord(t, f.req.Paths)
			},
		},
		{
			name:    "a command holding the retired skip file placeholder is refused naming the edit",
			command: "cat {skip_file} > {baseline_dir}/seen",
			setup: func(t *testing.T, f *captureFixture) {
				writeTree(t, f.req.Paths.BaselineDir, map[string]string{"old.json": "old"})
			},
			check: func(t *testing.T, f *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				for _, want := range []string{"the drift capture command holds {skip_file}, which drift no longer renders", "the operator or the hub orch removes every use of it", "from drift.capture with lym config drift --set from the hub's prime worktree"} {
					if err == nil || !strings.Contains(err.Error(), want) {
						t.Errorf("RunCapture() = %v; want an error naming %q", err, want)
					}
				}
				if !reflect.DeepEqual(rec, CaptureRecord{}) {
					t.Errorf("RunCapture() record = %+v; want none for a refused command", rec)
				}
				requireNoRecord(t, f.req.Paths)
				requireUntouchedBaseline(t, f.req.Paths)
			},
		},
		{
			name:    "a tenter that cannot start the command records the refusal and leaves the baseline untouched",
			command: "echo x > {baseline_dir}/p.json",
			setup: func(t *testing.T, f *captureFixture) {
				writeTree(t, f.req.Paths.BaselineDir, map[string]string{"old.json": "old"})
				f.req.Confine = func() (tenting.Confinement, error) {
					return tenting.Confinement{}, errors.New("no lym binary runs tenter")
				}
			},
			check: func(t *testing.T, f *captureFixture, _ CaptureRecord, _ CurrentCapture, err error) {
				var cannotStart *stepRefusal
				if want := "drift: the drift capture command cannot start: no lym binary runs tenter"; !errors.As(err, &cannotStart) || err.Error() != want {
					t.Errorf("RunCapture() error = %v; want the refusal %q", err, want)
				}
				if rec, found, _ := ReadCapture(f.req.Paths); !found || rec.State != CaptureFailed || rec.Pid != os.Getpid() || err == nil || rec.Reason != err.Error() {
					t.Errorf("ReadCapture() = %+v, %v; want a failed record of this process holding the refusal", rec, found)
				}
				requireUntouchedBaseline(t, f.req.Paths)
			},
		},
		{
			name:    "OnEnd is called once with the final record while the capture lock is held",
			command: "exit 3",
			setup: func(_ *testing.T, f *captureFixture) {
				f.req.OnEnd = func(rec CaptureRecord) {
					ended = append(ended, rec)
					heldInsideOnEnd, _ = ProbeLock(f.req.Paths.CaptureLock)
				}
			},
			check: func(t *testing.T, _ *captureFixture, rec CaptureRecord, _ CurrentCapture, err error) {
				if err != nil {
					t.Fatalf("RunCapture() = _, %v; want nil", err)
				}
				if len(ended) != 1 || !reflect.DeepEqual(ended[0], rec) || rec.State != CaptureFailed || !heldInsideOnEnd {
					t.Errorf("OnEnd calls = %+v, lock held %v; want one call with the returned failed record %+v under the lock", ended, heldInsideOnEnd, rec)
				}
			},
		},
		{
			name:    "concurrent current captures each write their own directory and leave the baseline and the records alone",
			command: "echo profile > {baseline_dir}/p.json",
			current: true,
			play: func(t *testing.T, f *captureFixture) {
				p := f.req.Paths
				writeTree(t, p.BaselineDir, map[string]string{"old.json": "old"})
				results := make([]CurrentCapture, 2)
				var wg sync.WaitGroup
				for i := range results {
					wg.Add(1)
					go func() {
						defer wg.Done()
						got, err := CaptureCurrent(context.Background(), f.req)
						if err != nil {
							t.Errorf("CaptureCurrent() = _, %v; want nil", err)
						}
						results[i] = got
					}()
				}
				wg.Wait()

				if results[0].Dir == results[1].Dir {
					t.Errorf("both captures wrote %s; want a directory each", results[0].Dir)
				}
				for _, got := range results {
					if !got.Passed || filepath.Dir(got.Dir) != p.CurrentDir || readFileString(t, filepath.Join(got.Dir, "p.json")) != "profile\n" {
						t.Errorf("CaptureCurrent() = %+v; want a passed capture with its file under %s", got, p.CurrentDir)
					}
				}
				requireNoRecord(t, p)
				requireUntouchedBaseline(t, p)
			},
		},
		{
			name:    "a current capture waits for a held capture lock through Sleep from one second doubling",
			command: "echo profile > {baseline_dir}/p.json",
			current: true,
			setup: func(t *testing.T, f *captureFixture) {
				held := holdLock(t, f.req.Paths.CaptureLock)
				f.req.Sleep = func(_ context.Context, d time.Duration) error {
					waits = append(waits, d)
					if len(waits) == 2 {
						return held.Release()
					}
					return nil
				}
			},
			check: func(t *testing.T, _ *captureFixture, _ CaptureRecord, got CurrentCapture, err error) {
				if err != nil || !got.Passed {
					t.Fatalf("CaptureCurrent() = %+v, %v; want a passed capture once the lock was released", got, err)
				}
				if want := []time.Duration{time.Second, 2 * time.Second}; !slices.Equal(waits, want) {
					t.Errorf("Sleep waits = %v; want %v", waits, want)
				}
			},
		},
		{
			name:    "a current capture inside a gate runs in the gate's slot and a second waits for the slot",
			command: "echo profile > {baseline_dir}/p.json",
			current: true,
			play: func(t *testing.T, f *captureFixture) {
				gate, err := f.pool.Acquire(context.Background(), gateslot.Holder{Worktree: f.req.AnchorDir, Site: "test gate"})
				if err != nil {
					t.Fatalf("Acquire() = %v; want nil", err)
				}
				inside := f.req
				inside.InheritedSlot, _ = strings.CutPrefix(gate.InheritEnv(nil)[0], gateslot.InheritEnv+"=")
				if got, err := CaptureCurrent(context.Background(), inside); err != nil || !got.Passed {
					t.Fatalf("CaptureCurrent() inside the gate = %+v, %v; want a passed capture with no slot of its own", got, err)
				}

				done := make(chan CurrentCapture, 1)
				go func() {
					got, err := CaptureCurrent(context.Background(), f.req)
					if err != nil {
						t.Errorf("CaptureCurrent() = _, %v; want nil", err)
					}
					done <- got
				}()
				eventually(t, "the second capture's wait record", func() bool {
					waits, _ := gateslot.ReadWaits(f.req.WaitDir)
					return len(waits) == 1
				})
				if active, err := Active(f.req.Paths); !active || err != nil {
					t.Errorf("Active() while the capture waits for its slot = %v, %v; want true", active, err)
				}
				if err := gate.Release(); err != nil {
					t.Fatalf("Release() = %v; want nil", err)
				}
				if got := <-done; !got.Passed {
					t.Errorf("CaptureCurrent() after the gate released = %+v; want a passed capture", got)
				}
			},
		},
		{
			name:    "a current capture writing to the meta dir lands beside the capture directory, not in it",
			command: "echo meta > {meta_dir}/provenance.json; echo profile > {baseline_dir}/p.json",
			current: true,
			check: func(t *testing.T, _ *captureFixture, _ CaptureRecord, got CurrentCapture, err error) {
				if err != nil || !got.Passed || got.MetaDir != got.Dir+".meta" {
					t.Fatalf("CaptureCurrent() = %+v, %v; want a passed capture with its meta dir beside its directory", got, err)
				}
				if text := readFileString(t, filepath.Join(got.MetaDir, "provenance.json")); text != "meta\n" {
					t.Errorf("meta dir provenance.json = %q; want %q", text, "meta\n")
				}
				if _, err := os.Stat(filepath.Join(got.Dir, "provenance.json")); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("the meta file is under the capture directory; want it only in the meta dir")
				}
			},
		},
		{
			name:    "a failing current capture does not pass and names the exit, where it ran, its last output and its log",
			command: "echo boom; exit 3",
			current: true,
			check: func(t *testing.T, f *captureFixture, _ CaptureRecord, got CurrentCapture, err error) {
				want := "exit 3; it ran in " + f.req.WorktreeDir + " and its last output was: boom"
				if err != nil || got.Passed || !strings.Contains(got.Reason, want) || !strings.Contains(readFileString(t, got.Log), "boom") {
					t.Errorf("CaptureCurrent() = %+v, %v; want no pass, a reason naming %q and the output in the log", got, err, want)
				}
			},
		},
		{
			name:    "a current capture with no file does not pass and names the directory",
			command: "true",
			current: true,
			check: func(t *testing.T, _ *captureFixture, _ CaptureRecord, got CurrentCapture, err error) {
				if want := "exit 0 but wrote no file to " + got.Dir; err != nil || got.Passed || !strings.Contains(got.Reason, want) {
					t.Errorf("CaptureCurrent() = %+v, %v; want no pass and a reason naming %q", got, err, want)
				}
			},
		},
		{
			name:    "a current capture's refused dir is a result naming the dir write, not an error",
			command: "true",
			current: true,
			setup:   func(_ *testing.T, f *captureFixture) { f.req.Step.Dir = "gone" },
			check: func(t *testing.T, _ *captureFixture, _ CaptureRecord, got CurrentCapture, err error) {
				if want := "lym config drift --set capture.dir=<dir> from the prime"; err != nil || got.Passed || !strings.Contains(got.Reason, want) {
					t.Errorf("CaptureCurrent() = %+v, %v; want no pass and a reason naming %q", got, err, want)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newCaptureFixture(t, tt.command)
			if tt.setup != nil {
				tt.setup(t, f)
			}
			switch {
			case tt.play != nil:
				tt.play(t, f)
			case tt.current:
				got, err := CaptureCurrent(context.Background(), f.req)
				tt.check(t, f, CaptureRecord{}, got, err)
			default:
				rec, err := RunCapture(context.Background(), f.req)
				tt.check(t, f, rec, CurrentCapture{}, err)
			}
			if !slotFree(t, f.pool) {
				t.Errorf("the slot is still held after the capture")
			}
			if held, _ := ProbeLock(f.req.Paths.CaptureLock); held {
				t.Errorf("the capture lock is still held after the capture")
			}
		})
	}
}
