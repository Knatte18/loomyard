// spawn_test.go — tier 0 tests for StartCapture, driven through its spawn and breakaway seams, and for ProbeLock.

package driftengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// spawnFixture is a StartCapture request over temp directories with a recording fake child.
type spawnFixture struct {
	req    SpawnRequest
	spawns []childSpawn
	// ends counts the calls that ended the run's capture children.
	ends int
}

// newSpawnFixture returns a fixture whose fake child is the test process, so its runproc record stays alive.
// The onSpawn callback runs inside the seam and returns the child's exit channel.
func newSpawnFixture(t *testing.T, onSpawn func(f *spawnFixture, spec childSpawn) (<-chan struct{}, error)) *spawnFixture {
	t.Helper()
	f := &spawnFixture{}
	root := t.TempDir()
	f.req = SpawnRequest{
		Executable:       "lym",
		AnchorDir:        root,
		Paths:            NewPaths(root),
		RunProcDir:       t.TempDir(),
		Owner:            "slug",
		WaitDir:          filepath.Join(root, "gate-waits"),
		RecordWait:       5 * time.Second,
		Poll:             time.Millisecond,
		queueWaitBase:    time.Millisecond,
		breakawayRefused: func(err error) bool { return strings.Contains(err.Error(), "refused") },
		spawn: func(spec childSpawn) (spawnedChild, error) {
			f.spawns = append(f.spawns, spec)
			exited, err := onSpawn(f, spec)
			return spawnedChild{pid: os.Getpid(), exited: exited}, err
		},
		end: func(int) error {
			f.ends++
			return nil
		},
	}
	return f
}

// startCaptureBounded runs StartCapture and fails the test when it has not returned by a deadline.
// No passing run nears that deadline.
// It ends the fake child by closing exited first, so the abandoned start does not wait on it.
func startCaptureBounded(t *testing.T, req SpawnRequest, exited chan struct{}) (int, error) {
	t.Helper()
	type result struct {
		pid int
		err error
	}
	done := make(chan result, 1)
	go func() {
		pid, err := StartCapture(req)
		done <- result{pid, err}
	}()
	select {
	case got := <-done:
		return got.pid, got.err
	case <-time.After(10 * time.Second):
		close(exited)
		t.Fatalf("StartCapture() had not returned after 10s")
		return 0, nil
	}
}

// writeQueuedWait writes the wait record a child shows while it queues for a gate slot, and returns its path.
func writeQueuedWait(t *testing.T, waitDir string) string {
	t.Helper()
	path, err := gateslot.WriteWait(waitDir, gateslot.Wait{Site: "drift capture", PID: os.Getpid(), Started: time.Now()})
	if err != nil {
		t.Errorf("WriteWait() = %v; want nil", err)
	}
	return path
}

// writeRunning writes the capture record a child writes after its precondition held.
func writeRunning(t *testing.T, p Paths, pid int) {
	t.Helper()
	if err := WriteCapture(p, CaptureRecord{State: CaptureRunning, Pid: pid}); err != nil {
		t.Errorf("WriteCapture() = %v; want nil", err)
	}
}

// TestStartCapture covers the child's argv and run-process record and the wait for the child's own running record.
// It covers a child that ends or stalls before recording, with the error its log ends on.
// It also covers a child queued for a gate slot, a lock held before the start, and both breakaway branches.
func TestStartCapture(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("it returns the pid once the child writes running with its pid", func(t *testing.T) {
		t.Parallel()
		release := make(chan struct{})
		spawned := make(chan struct{})
		f := newSpawnFixture(t, func(f *spawnFixture, _ childSpawn) (<-chan struct{}, error) {
			writeRunning(t, f.req.Paths, os.Getpid()+1)
			go func() {
				<-release
				writeRunning(t, f.req.Paths, os.Getpid())
			}()
			close(spawned)
			return make(chan struct{}), nil
		})

		type result struct {
			pid int
			err error
		}
		done := make(chan result, 1)
		go func() {
			pid, err := StartCapture(f.req)
			done <- result{pid, err}
		}()
		<-spawned
		select {
		case got := <-done:
			t.Fatalf("StartCapture() returned %+v before the child wrote its record; want it to wait", got)
		case <-time.After(50 * time.Millisecond):
		}
		close(release)

		got := <-done
		if got.err != nil || got.pid != os.Getpid() {
			t.Fatalf("StartCapture() = %d, %v; want %d, nil", got.pid, got.err, os.Getpid())
		}
		if want := []string{"lym", "drift", "capture-child"}; len(f.spawns) != 1 || strings.Join(f.spawns[0].argv, " ") != strings.Join(want, " ") || !f.spawns[0].breakaway || f.spawns[0].dir != f.req.AnchorDir {
			t.Errorf("spawns = %+v; want one breakaway start of %v in the anchored directory %s", f.spawns, want, f.req.AnchorDir)
		}
		records, err := runproc.List(f.req.RunProcDir, f.req.Owner)
		if err != nil || len(records) != 1 || records[0].Role != runproc.RoleCapture || records[0].PID != os.Getpid() {
			t.Errorf("runproc.List() = %+v, %v; want one %q record of the child", records, err, runproc.RoleCapture)
		}
	})

	lastingEnvelope := fmt.Sprintf(`{"error":"cwd /w does not equal the anchored directory /w/backend","%s":true,"ok":false}`, LastingFaultKey)
	failures := []struct {
		name     string
		fallback bool
		exits    bool
		// log is the child's log output before it ends.
		log         string
		want        []string
		wantNot     []string
		wantLasting bool
	}{
		{name: "a child that exits without its record, no fallback", exits: true, want: []string{"ended before it recorded its start", "its log is", "capture-child-"}},
		{name: "a child that exits without its record, with fallback", fallback: true, exits: true, want: []string{"ended before it recorded its start", "capture-child-", "run lym drift capture again", "lym drift defer followed by lym loom resume"}},
		{name: "a child that stalls past the record bound, no fallback", want: []string{"did not record its start within", "its log is"}},
		{name: "a child that stalls past the record bound, with fallback", fallback: true, want: []string{"did not record its start within", "lym drift capture again"}},
		{
			name:  "a child that ends on an error envelope carries its error on one line",
			exits: true,
			log:   "time=t level=INFO msg=start\n" + `{"error":"drift config key \"capture\":\n  missing","ok":false}` + "\n",
			want:  []string{`ended before it recorded its start: drift config key "capture": missing; its log is`},
		},
		{
			name:        "a lasting error offers no fresh capture, with fallback",
			fallback:    true,
			exits:       true,
			log:         lastingEnvelope + "\n",
			want:        []string{"does not equal the anchored directory", "cannot change this error", "lym drift defer followed by lym loom resume", "fix of the error's cause"},
			wantNot:     []string{"run lym drift capture again"},
			wantLasting: true,
		},
		{
			name:        "a lasting error is marked for the calling row, no fallback",
			exits:       true,
			log:         lastingEnvelope + "\n",
			want:        []string{"does not equal the anchored directory", "its log is"},
			wantLasting: true,
		},
		{
			name:  "the last error envelope wins and an ok envelope is skipped",
			exits: true,
			log: fmt.Sprintf(`{"error":"first error","%s":true,"ok":false}`, LastingFaultKey) + "\n" +
				`{"error":"second error","ok":false}` + "\n" +
				`{"error":"not an error","ok":true}` + "\n",
			want:    []string{"ended before it recorded its start: second error;"},
			wantNot: []string{"first error", "not an error"},
		},
		{
			name:    "an overlong error is cut to the bound on a rune",
			exits:   true,
			log:     `{"error":"` + strings.Repeat("å", 2*childErrorMaxRunes) + `","ok":false}`,
			want:    []string{strings.Repeat("å", childErrorMaxRunes-1) + "…"},
			wantNot: []string{strings.Repeat("å", childErrorMaxRunes)},
		},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSpawnFixture(t, func(_ *spawnFixture, spec childSpawn) (<-chan struct{}, error) {
				if _, err := spec.log.WriteString(tt.log); err != nil {
					t.Errorf("write the child log: %v", err)
				}
				exited := make(chan struct{})
				if tt.exits {
					close(exited)
				}
				return exited, nil
			})
			f.req.FallbackDetach = tt.fallback
			// A short bound is for the stalled child alone.
			// An exited child under it would race the bound against its exit on a loaded machine.
			if !tt.exits {
				f.req.RecordWait = 30 * time.Millisecond
			}

			_, err := StartCapture(f.req)
			if err == nil {
				t.Fatalf("StartCapture() = nil; want an error")
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("StartCapture() error = %q; want it to contain %q", err.Error(), want)
				}
			}
			for _, unwanted := range tt.wantNot {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("StartCapture() error = %q; want it without %q", err.Error(), unwanted)
				}
			}
			var noRecord childNoRecordError
			if !errors.As(err, &noRecord) || noRecord.lasting != tt.wantLasting {
				t.Errorf("StartCapture() error = %#v; want a childNoRecordError with lasting = %v", err, tt.wantLasting)
			}
		})
	}

	t.Run("a child queued for a gate slot is waited for, and the start window starts over once it leaves", func(t *testing.T) {
		t.Parallel()
		exited := make(chan struct{})
		left, restarted := make(chan struct{}), make(chan struct{})
		var queuedReads, freeReads atomic.Int32
		f := newSpawnFixture(t, func(f *spawnFixture, _ childSpawn) (<-chan struct{}, error) {
			waitPath := writeQueuedWait(t, f.req.WaitDir)
			go func() {
				<-left
				if err := os.Remove(waitPath); err != nil {
					t.Errorf("remove the wait record: %v", err)
				}
				<-restarted
				writeRunning(t, f.req.Paths, os.Getpid())
			}()
			return exited, nil
		})
		// The window is no length a run reaches, so only a read between the polls can find the queue.
		f.req.RecordWait = time.Hour
		// The child leaves the queue after three queued reads.
		// The second read that finds it gone is a poll after the window started over, and only then does the child record.
		f.req.onQueueRead = func(queued bool, _ error) {
			switch {
			case queued && queuedReads.Add(1) == 3:
				close(left)
			case !queued && freeReads.Add(1) == 2:
				close(restarted)
			}
		}

		_, err := startCaptureBounded(t, f.req, exited)

		if err != nil || len(f.spawns) != 1 || f.ends != 0 {
			t.Errorf("StartCapture() = %v after %d starts and %d ends; want nil after 1 start and no end", err, len(f.spawns), f.ends)
		}
	})

	t.Run("a child that stays queued past the queue cap is left running and its pid returned", func(t *testing.T) {
		t.Parallel()
		exited := make(chan struct{})
		f := newSpawnFixture(t, func(f *spawnFixture, _ childSpawn) (<-chan struct{}, error) {
			writeQueuedWait(t, f.req.WaitDir)
			return exited, nil
		})
		f.req.RecordWait = time.Hour
		f.req.QueueCap = 10 * time.Millisecond

		pid, err := startCaptureBounded(t, f.req, exited)

		if !errors.Is(err, ErrChildQueued) || pid != os.Getpid() || len(f.spawns) != 1 || f.ends != 0 {
			t.Errorf("StartCapture() = %d, %v after %d starts and %d ends; want %d, ErrChildQueued after 1 start and no end", pid, err, len(f.spawns), f.ends, os.Getpid())
		}
	})

	t.Run("an unreadable wait record keeps a queued child queued", func(t *testing.T) {
		t.Parallel()
		exited := make(chan struct{})
		var waitPath, badPath string
		var queuedReads, failedReads int
		f := newSpawnFixture(t, func(f *spawnFixture, _ childSpawn) (<-chan struct{}, error) {
			waitPath = writeQueuedWait(t, f.req.WaitDir)
			badPath = filepath.Join(f.req.WaitDir, "wait-bad.yaml")
			return exited, nil
		})
		f.req.RecordWait = time.Hour
		// The records change inside the read callback, so each read sees the files the read before it left, whatever the load.
		// The second failed read stays short of the failures that drop a child from the queue,
		// and the child leaves the queue and records its start before the next read.
		f.req.onQueueRead = func(queued bool, err error) {
			switch {
			case err != nil:
				if !queued {
					t.Errorf("a child read as queued before the bad record reads as not queued once it fails to parse")
				}
				failedReads++
				if failedReads < 2 {
					return
				}
				for _, path := range []string{badPath, waitPath} {
					if err := os.Remove(path); err != nil {
						t.Errorf("remove %s: %v", path, err)
					}
				}
				writeRunning(t, f.req.Paths, os.Getpid())
			case queued:
				queuedReads++
				if queuedReads != 2 {
					return
				}
				if err := os.WriteFile(badPath, []byte("site: [unterminated"), 0o644); err != nil {
					t.Errorf("write the bad wait record: %v", err)
				}
			}
		}

		_, err := startCaptureBounded(t, f.req, exited)

		if err != nil || len(f.spawns) != 1 || f.ends != 0 {
			t.Errorf("StartCapture() = %v after %d starts and %d ends; want nil after 1 start and no end", err, len(f.spawns), f.ends)
		}
	})

	t.Run("a wait record that stays unreadable stops holding a child queued", func(t *testing.T) {
		t.Parallel()
		exited := make(chan struct{})
		corrupt := make(chan struct{})
		var queuedReads atomic.Int32
		f := newSpawnFixture(t, func(f *spawnFixture, _ childSpawn) (<-chan struct{}, error) {
			if len(f.spawns) == captureStarts {
				writeRunning(t, f.req.Paths, os.Getpid())
				return exited, nil
			}
			waitPath := writeQueuedWait(t, f.req.WaitDir)
			go func() {
				<-corrupt
				if err := os.WriteFile(filepath.Join(f.req.WaitDir, "wait-bad.yaml"), []byte("site: [unterminated"), 0o644); err != nil {
					t.Errorf("write the bad wait record: %v", err)
				}
				if err := os.Remove(waitPath); err != nil {
					t.Errorf("remove the wait record: %v", err)
				}
			}()
			return exited, nil
		})
		f.req.RecordWait = 30 * time.Millisecond
		f.req.onQueueRead = func(_ bool, err error) {
			if err == nil && queuedReads.Add(1) == 2 {
				close(corrupt)
			}
		}

		pid, err := startCaptureBounded(t, f.req, exited)

		if err != nil || pid != os.Getpid() || len(f.spawns) != 2 || f.ends != 1 {
			t.Errorf("StartCapture() = %d, %v after %d starts and %d ends; want %d, nil after 2 starts and 1 end", pid, err, len(f.spawns), f.ends, os.Getpid())
		}
	})

	t.Run("a child that misses the start window is ended and a fresh child started", func(t *testing.T) {
		t.Parallel()
		f := newSpawnFixture(t, func(f *spawnFixture, _ childSpawn) (<-chan struct{}, error) {
			if len(f.spawns) == captureStarts {
				writeRunning(t, f.req.Paths, os.Getpid())
			}
			return make(chan struct{}), nil
		})
		f.req.RecordWait = 30 * time.Millisecond

		pid, err := StartCapture(f.req)
		if err != nil || pid != os.Getpid() || len(f.spawns) != 2 || f.ends != 1 {
			t.Errorf("StartCapture() = %d, %v after %d starts and %d ends; want %d, nil after 2 starts and 1 end", pid, err, len(f.spawns), f.ends, os.Getpid())
		}
	})

	t.Run("a child that misses the start window on every start is ended each time", func(t *testing.T) {
		t.Parallel()
		f := newSpawnFixture(t, func(*spawnFixture, childSpawn) (<-chan struct{}, error) { return make(chan struct{}), nil })
		f.req.RecordWait = 30 * time.Millisecond

		_, err := StartCapture(f.req)
		if err == nil || !strings.Contains(err.Error(), "did not record its start within 30ms on each of 2 starts, and each was ended") {
			t.Errorf("StartCapture() error = %v; want the missed window on each of 2 starts", err)
		}
		if len(f.spawns) != 2 || f.ends != 2 {
			t.Errorf("StartCapture() made %d starts and %d ends; want 2 of each", len(f.spawns), f.ends)
		}
	})

	t.Run("a child that cannot be ended is an error with no fresh start", func(t *testing.T) {
		t.Parallel()
		f := newSpawnFixture(t, func(*spawnFixture, childSpawn) (<-chan struct{}, error) { return make(chan struct{}), nil })
		f.req.RecordWait = 30 * time.Millisecond
		f.req.end = func(int) error { return errors.New("a survivor") }

		_, err := StartCapture(f.req)
		if err == nil || !strings.Contains(err.Error(), "did not record its start within 30ms, and ending it failed: a survivor") || len(f.spawns) != 1 {
			t.Errorf("StartCapture() = %v after %d starts; want the failed end after 1 start", err, len(f.spawns))
		}
	})

	t.Run("a child that records its start while it is ended is an error with no fresh start", func(t *testing.T) {
		t.Parallel()
		f := newSpawnFixture(t, func(*spawnFixture, childSpawn) (<-chan struct{}, error) { return make(chan struct{}), nil })
		f.req.RecordWait = 30 * time.Millisecond
		f.req.end = func(int) error {
			f.ends++
			writeRunning(t, f.req.Paths, os.Getpid())
			return nil
		}

		_, err := StartCapture(f.req)
		if err == nil || !strings.Contains(err.Error(), "was ended after its start window of 30ms ran out, and recorded its start as it ended") || len(f.spawns) != 1 || f.ends != 1 {
			t.Errorf("StartCapture() = %v after %d starts and %d ends; want the record made while ended after 1 start and 1 end", err, len(f.spawns), f.ends)
		}
	})

	t.Run("a failed fresh start after a missed window is the start error", func(t *testing.T) {
		t.Parallel()
		f := newSpawnFixture(t, func(f *spawnFixture, _ childSpawn) (<-chan struct{}, error) {
			if len(f.spawns) == captureStarts {
				return nil, errors.New("no fork")
			}
			return make(chan struct{}), nil
		})
		f.req.RecordWait = 30 * time.Millisecond

		_, err := StartCapture(f.req)
		if err == nil || !strings.Contains(err.Error(), "drift: start the capture child: no fork") || len(f.spawns) != 2 || f.ends != 1 {
			t.Errorf("StartCapture() = %v after %d starts and %d ends; want the start error after 2 starts and 1 end", err, len(f.spawns), f.ends)
		}
	})

	t.Run("a lock held before the start refuses with nothing spawned", func(t *testing.T) {
		t.Parallel()
		f := newSpawnFixture(t, func(*spawnFixture, childSpawn) (<-chan struct{}, error) { return nil, nil })
		if err := os.MkdirAll(filepath.Dir(f.req.Paths.CaptureLock), 0o755); err != nil {
			t.Fatalf("MkdirAll() = %v; want nil", err)
		}
		held, err := lock.AcquireWriteLock(f.req.Paths.CaptureLock)
		if err != nil {
			t.Fatalf("AcquireWriteLock() = %v; want nil", err)
		}
		defer held.Release()

		_, err = StartCapture(f.req)
		if err == nil || !strings.Contains(err.Error(), "a capture already holds") {
			t.Errorf("StartCapture() error = %v; want the held-lock refusal", err)
		}
		if len(f.spawns) != 0 {
			t.Errorf("spawns = %+v; want none", f.spawns)
		}
	})

	t.Run("a breakaway refusal is ErrBreakawayRefused, or retries detached with a fallback", func(t *testing.T) {
		t.Parallel()
		refuseBreakaway := func(f *spawnFixture, spec childSpawn) (<-chan struct{}, error) {
			if spec.breakaway {
				return nil, errors.New("access refused")
			}
			writeRunning(t, f.req.Paths, os.Getpid())
			return make(chan struct{}), nil
		}

		f := newSpawnFixture(t, refuseBreakaway)
		if _, err := StartCapture(f.req); !errors.Is(err, ErrBreakawayRefused) || len(f.spawns) != 1 {
			t.Errorf("StartCapture() without fallback = %v after %d spawns; want ErrBreakawayRefused after 1", err, len(f.spawns))
		}

		f = newSpawnFixture(t, refuseBreakaway)
		f.req.FallbackDetach = true
		if pid, err := StartCapture(f.req); err != nil || pid != os.Getpid() || len(f.spawns) != 2 || f.spawns[1].breakaway {
			t.Errorf("StartCapture() with fallback = %d, %v after %+v; want a plain detached second start", pid, err, f.spawns)
		}
	})

	t.Run("ProbeLock reads a missing directory as free and creates nothing", func(t *testing.T) {
		t.Parallel()
		missing := filepath.Join(t.TempDir(), "absent", "capture.lock")
		if held, err := ProbeLock(missing); held || err != nil {
			t.Errorf("ProbeLock() = %v, %v; want false, nil", held, err)
		}
		if _, err := os.Stat(filepath.Dir(missing)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("ProbeLock() created %s; want nothing created", filepath.Dir(missing))
		}
	})
}

// TestNextQueueWait covers the wait before a queued child's next check: the base, the doubling and the ceiling.
func TestNextQueueWait(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		base      time.Duration
		cap       time.Duration
		previous  time.Duration
		queuedFor time.Duration
		want      time.Duration
	}{
		{"FirstWaitIsTheDefaultBase", 0, 0, 0, 0, time.Second},
		{"FirstWaitIsTheToldBase", 5 * time.Millisecond, 0, 0, 0, 5 * time.Millisecond},
		{"WaitDoubles", 0, 0, time.Second, 3 * time.Second, 2 * time.Second},
		{"DoublingStopsAtTheCeiling", 0, 0, 16 * time.Second, 31 * time.Second, 30 * time.Second},
		{"WaitStaysAtTheCeiling", 0, 0, 30 * time.Second, time.Minute, 30 * time.Second},
		{"WaitIsCutToWhatIsLeftOfTheCap", 0, 40 * time.Second, 16 * time.Second, 31 * time.Second, 9 * time.Second},
		{"CapBeyondTheWaitChangesNothing", 0, time.Hour, time.Second, 3 * time.Second, 2 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			request := SpawnRequest{queueWaitBase: tt.base, QueueCap: tt.cap}
			if got := request.nextQueueWait(tt.previous, tt.queuedFor); got != tt.want {
				t.Errorf("nextQueueWait(%v, %v) with base %v and cap %v = %v; want %v", tt.previous, tt.queuedFor, tt.base, tt.cap, got, tt.want)
			}
		})
	}
}
