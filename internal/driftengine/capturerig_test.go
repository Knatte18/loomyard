//go:build !windows

// capturerig_test.go holds the rig for capture and compare requests that spawn commands over a temp pool.
// It also holds the polling and lock helpers.

package driftengine

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lock"
)

// captureFixture is a capture request over a temp worktree and a one-slot pool.
type captureFixture struct {
	req  CaptureRequest
	pool *gateslot.Pool
}

// newCaptureFixture returns a fixture whose capture runs command in the temp worktree.
func newCaptureFixture(t *testing.T, command string) *captureFixture {
	t.Helper()
	root := t.TempDir()
	pool := &gateslot.Pool{
		Dir:    t.TempDir(),
		Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1}, nil },
		Poll:   5 * time.Millisecond,
	}
	return &captureFixture{
		pool: pool,
		req: CaptureRequest{
			Paths:       NewPaths(root),
			WorktreeDir: root,
			AnchorDir:   root,
			Step:        CommandStep{Command: command, TimeoutMin: 1},
			Pool:        pool,
			WaitDir:     t.TempDir(),
			Check:       func() (string, error) { return "head1", nil },
			Timeout:     time.Minute,
			Now:         time.Now,
			LockRetry:   time.Second,
		},
	}
}

// newCompareFixture returns a compare request, and the pool it takes a slot of, that runs command in a temp worktree.
func newCompareFixture(t *testing.T, command string) (CompareRequest, *gateslot.Pool) {
	t.Helper()
	f := newCaptureFixture(t, command)
	return CompareRequest{
		Paths:       f.req.Paths,
		WorktreeDir: f.req.WorktreeDir,
		AnchorDir:   f.req.AnchorDir,
		Step:        f.req.Step,
		Pool:        f.pool,
		WaitDir:     f.req.WaitDir,
		Timeout:     time.Minute,
		Now:         time.Now,
		LockRetry:   time.Second,
	}, f.pool
}

// eventually returns once cond holds, and fails the test if it does not hold within ten seconds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// slotFree reports whether the pool has no holder.
func slotFree(t *testing.T, pool *gateslot.Pool) bool {
	t.Helper()
	holders, err := pool.Holders()
	if err != nil {
		t.Fatalf("Holders() = %v; want nil", err)
	}
	return len(holders) == 0
}

// holdLock returns the write lock held on path, creating the directory that holds path.
func holdLock(t *testing.T, path string) *lock.FileLock {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() = %v; want nil", err)
	}
	held, err := lock.AcquireWriteLock(path)
	if err != nil {
		t.Fatalf("AcquireWriteLock() = %v; want nil", err)
	}
	return held
}
