// pool_test.go covers the slot pool over file locks in a temp directory:
// its holder records, the inherited slot check, the child environment and the wait records.
// File locks are not spawns, so the tests stay untagged and run with a shortened poll interval.

package gateslot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const testPoll = 5 * time.Millisecond

// newPool returns a pool with the given limits and the poll interval testPoll, on a temporary directory not yet created.
func newPool(t *testing.T, limits func() (Limits, error)) *Pool {
	t.Helper()
	return &Pool{Dir: filepath.Join(t.TempDir(), "gate"), Limits: limits, Poll: testPoll}
}

// fixedLimits returns a limits read that always succeeds with the slot count slots.
func fixedLimits(slots int) func() (Limits, error) {
	return func() (Limits, error) { return Limits{Slots: slots}, nil }
}

// shortContext returns a context that expires after 10 seconds and is cancelled when the test ends.
func shortContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestAcquire_TakesFreeSlotsUpToLimitThenRefusesAnother(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pool := newPool(t, fixedLimits(2))
	var leases []*Lease
	for range 2 {
		lease, err := pool.Acquire(shortContext(t), Holder{Worktree: "wt", Site: "site"})
		if err != nil {
			t.Fatalf("Acquire() error = %v; want a free slot", err)
		}
		leases = append(leases, lease)
	}

	short, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if lease, err := pool.Acquire(short, Holder{Site: "third"}); !errors.Is(err, context.DeadlineExceeded) || lease != nil {
		t.Fatalf("third Acquire() = (%v, %v); want a deadline error and no lease with both slots held", lease, err)
	}

	for _, lease := range leases {
		if err := lease.Release(); err != nil {
			t.Fatal(err)
		}
	}
}

// The logger's output is process-global, so this test does not run in parallel.
func TestAcquire_WaitsForReleaseAndLogsWaitStartAndEnd(t *testing.T) {
	tiergate.Require(t, 0)
	logs := logcapture.CaptureVerbose(t)
	pool := newPool(t, fixedLimits(1))
	first, err := pool.Acquire(shortContext(t), Holder{Site: "first"})
	if err != nil {
		t.Fatal(err)
	}

	type result struct {
		lease *Lease
		err   error
	}
	second := make(chan result, 1)
	go func() {
		lease, err := pool.Acquire(shortContext(t), Holder{Site: "second"})
		second <- result{lease, err}
	}()

	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(logs.String(), "gate slot wait start") {
		if time.Now().After(deadline) {
			t.Fatal("no wait start line logged while the only slot was held")
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case got := <-second:
		t.Fatalf("second Acquire returned (%v, %v) while the first still held the slot", got.lease, got.err)
	default:
	}

	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	got := <-second
	if got.err != nil {
		t.Fatalf("second Acquire() error = %v; want the released slot", got.err)
	}
	if !strings.Contains(logs.String(), "gate slot wait end") {
		t.Errorf("log = %q; want a wait end line once the slot was acquired", logs.String())
	}
	if err := got.lease.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquire_CancelledWaitHoldsNoSlot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pool := newPool(t, fixedLimits(1))
	first, err := pool.Acquire(shortContext(t), Holder{Site: "first"})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if lease, err := pool.Acquire(cancelled, Holder{Site: "cancelled"}); !errors.Is(err, context.Canceled) || lease != nil {
		t.Fatalf("Acquire(cancelled) = (%v, %v); want context.Canceled and no lease", lease, err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}

	again, err := pool.Acquire(shortContext(t), Holder{Site: "again"})
	if err != nil {
		t.Fatalf("Acquire() after the cancelled wait = %v; want the slot free", err)
	}
	if err := again.Release(); err != nil {
		t.Fatal(err)
	}
}

func TestAcquire_ReadsLimitsAtEveryAcquire(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	slots := 2
	pool := newPool(t, func() (Limits, error) { return Limits{Slots: slots}, nil })
	first, err := pool.Acquire(shortContext(t), Holder{Site: "first"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := pool.Acquire(shortContext(t), Holder{Site: "second"})
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}

	// Lowering the count to one lets a new acquire take the free slot 1 while slot 2's holder, above the count, finishes.
	slots = 1
	third, err := pool.Acquire(shortContext(t), Holder{Site: "third"})
	if err != nil {
		t.Fatalf("Acquire() after lowering the count = %v; want slot 1", err)
	}
	short, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := pool.Acquire(short, Holder{Site: "fourth"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Acquire() with one slot held under a count of one = %v; want a deadline error", err)
	}

	holders, err := pool.Holders()
	if err != nil {
		t.Fatal(err)
	}
	if len(holders) != 2 {
		t.Errorf("Holders() = %v; want the holder of slot 2 above the lowered count to show beside slot 1's", holders)
	}
	for _, lease := range []*Lease{second, third} {
		if err := lease.Release(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAcquire_FailedLimitsReadFallsBackToKeptLimits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// kept is what KeepLimits tells the pool before the reads; nil tells nothing.
		kept *Limits
		// readFirst lets one read succeed with two slots before the reads start failing.
		readFirst bool
		wantErr   bool
	}{
		{name: "NothingKept", wantErr: true},
		{name: "KeptAtStart", kept: &Limits{Slots: 1}},
		{name: "LastSuccessfulRead", readFirst: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			failing := !tt.readFirst
			pool := newPool(t, func() (Limits, error) {
				if failing {
					return Limits{}, errors.New("config key \"gate.gates.x\": scope \"newer\"")
				}
				return Limits{Slots: 2}, nil
			})
			if tt.kept != nil {
				pool.KeepLimits(*tt.kept)
			}
			if tt.readFirst {
				lease, err := pool.Acquire(shortContext(t), Holder{Site: "before"})
				if err != nil {
					t.Fatal(err)
				}
				if err := lease.Release(); err != nil {
					t.Fatal(err)
				}
				failing = true
			}

			lease, err := pool.Acquire(shortContext(t), Holder{Site: "after"})
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "read gate limits") {
					t.Errorf("Acquire() error = %v; want the failed read of the gate limits", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Acquire() error = %v; want a slot under the kept limits", err)
			}
			if err := lease.Release(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHolders_NamesLiveHoldersAndDropsRecordsOfFreeLocks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pool := newPool(t, fixedLimits(2))
	lease, err := pool.Acquire(shortContext(t), Holder{Worktree: "wt", Site: "weave gate", Marker: "RUN_MARKER=7", GateKey: "card"})
	if err != nil {
		t.Fatal(err)
	}
	// Neither this record nor the second live holder's below has a marker key, as a record an older binary wrote.
	otherRecord := filepath.Join(pool.Dir, "slot-2.yaml")
	if err := os.WriteFile(otherRecord, []byte("site: crashed\npid: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	holders, err := pool.Holders()
	if err != nil {
		t.Fatal(err)
	}
	if len(holders) != 1 || holders[0].Slot != 1 || holders[0].Worktree != "wt" || holders[0].Site != "weave gate" || holders[0].PID != os.Getpid() || holders[0].Started.IsZero() || holders[0].Marker != "RUN_MARKER=7" || holders[0].GateKey != "card" {
		t.Fatalf("Holders() = %+v; want only the live holder of slot 1 with worktree, site, pid, start time, marker and gate key", holders)
	}

	older, err := pool.Acquire(shortContext(t), Holder{Site: "older"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherRecord, []byte("site: older\npid: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	holders, err = pool.Holders()
	if err != nil {
		t.Fatal(err)
	}
	if len(holders) != 2 || !slices.ContainsFunc(holders, func(h Holder) bool { return h.Slot == 2 && h.Site == "older" && h.Marker == "" }) {
		t.Fatalf("Holders() = %+v; want the second holder, of slot 2, with no marker", holders)
	}

	if err := older.Release(); err != nil {
		t.Fatal(err)
	}
	if err := lease.Release(); err != nil {
		t.Fatal(err)
	}
	holders, err = pool.Holders()
	if err != nil {
		t.Fatal(err)
	}
	if len(holders) != 0 {
		t.Errorf("Holders() after release = %+v; want none", holders)
	}
}

func TestDraining_ReportsTheDrainLockWithoutCreatingIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pool := newPool(t, fixedLimits(2))
	if draining, err := pool.Draining(); err != nil || draining {
		t.Errorf("Draining() on a pool with no directory = (%v, %v); want (false, nil)", draining, err)
	}
	if _, err := os.Stat(pool.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Draining() left %s behind (stat error %v); want nothing created", pool.Dir, err)
	}

	if err := os.MkdirAll(pool.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	drain, acquired, err := lock.TryAcquireWriteLock(pool.drainLockPath())
	if err != nil || !acquired {
		t.Fatalf("TryAcquireWriteLock(drain) = (%v, %v); want the drain held", acquired, err)
	}
	if draining, err := pool.Draining(); err != nil || !draining {
		t.Errorf("Draining() with the drain held = (%v, %v); want (true, nil)", draining, err)
	}
	if err := drain.Release(); err != nil {
		t.Fatal(err)
	}
	if draining, err := pool.Draining(); err != nil || draining {
		t.Errorf("Draining() after the drain is released = (%v, %v); want (false, nil)", draining, err)
	}
}

func TestInherited(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pool := newPool(t, fixedLimits(4))
	if err := os.MkdirAll(pool.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// noProcess is above Linux's highest pid and no multiple of four, so it names no process on any platform.
	const noProcess = 1<<22 + 1
	for number, pid := range map[int]int{1: os.Getppid(), 2: os.Getpid(), 3: noProcess} {
		slot, acquired, err := pool.tryAcquireSlot(number, Holder{Site: "holder", PID: pid})
		if err != nil || !acquired {
			t.Fatalf("tryAcquireSlot(%d) = (%v, %v); want the slot", number, acquired, err)
		}
		t.Cleanup(func() { _ = (&Lease{slots: []heldSlot{slot}}).Release() })
	}
	free := filepath.Join(pool.Dir, "slot-4.lock")
	if err := os.WriteFile(free, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		slot string
		want bool
	}{
		{"slot an ancestor holds", filepath.Join(pool.Dir, "slot-1.lock"), true},
		{"slot the calling process holds", filepath.Join(pool.Dir, "slot-2.lock"), true},
		{"slot a process that is no ancestor holds", filepath.Join(pool.Dir, "slot-3.lock"), false},
		{"free slot in the pool", free, false},
		{"slot whose lock file does not exist", filepath.Join(pool.Dir, "slot-5.lock"), false},
		{"lock held outside the pool", filepath.Join(t.TempDir(), "slot-1.lock"), false},
		{"file in the pool that is no slot lock", filepath.Join(pool.Dir, "slot-1.yaml"), false},
		{"empty value", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, statErr := os.Stat(tc.slot)
			if got := pool.Inherited(tc.slot); got != tc.want {
				t.Errorf("Inherited(%q) = %v; want %v", tc.slot, got, tc.want)
			}
			if _, err := os.Stat(tc.slot); (err == nil) != (statErr == nil) {
				t.Errorf("Inherited(%q) changed whether the file exists; want the check to create and remove nothing", tc.slot)
			}
		})
	}
}

// acquireResult is what a goroutine running an acquire reports.
type acquireResult struct {
	lease *Lease
	err   error
}

// acquireSlotsAsync starts an acquire of count slots and returns the channel its result arrives on.
func acquireSlotsAsync(ctx context.Context, pool *Pool, h Holder, count int) <-chan acquireResult {
	done := make(chan acquireResult, 1)
	go func() {
		lease, err := pool.AcquireSlots(ctx, h, count)
		done <- acquireResult{lease, err}
	}()
	return done
}

// awaitResult returns the result on done.
func awaitResult(t *testing.T, done <-chan acquireResult) acquireResult {
	t.Helper()
	select {
	case got := <-done:
		return got
	case <-time.After(10 * time.Second):
		t.Fatal("no acquire result within 10s")
		return acquireResult{}
	}
}

// The limit and interval of a poll for a state the code under test has no signal for.
const (
	waitLimit    = 10 * time.Second
	waitInterval = time.Millisecond
)

// holdSlot takes slot number directly, as another holder would, and returns the lease that releases it.
func holdSlot(t *testing.T, pool *Pool, number int) *Lease {
	t.Helper()
	if err := os.MkdirAll(pool.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	slot, acquired, err := pool.tryAcquireSlot(number, Holder{Site: "blocker"})
	if err != nil || !acquired {
		t.Fatalf("tryAcquireSlot(%d) = (%v, %v); want the slot", number, acquired, err)
	}
	return &Lease{slots: []heldSlot{slot}}
}

// holdsSlot reports whether the pool's holder records show slot number held.
func holdsSlot(pool *Pool, number int) bool {
	held, err := lockIsHeld(pool.slotLockPath(number))
	return err == nil && held
}

func TestAcquireSlots(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a count of 1 takes one slot as Acquire does", func(t *testing.T) {
		t.Parallel()
		pool := newPool(t, fixedLimits(3))
		lease, err := pool.AcquireSlots(shortContext(t), Holder{Site: "site", Tier: "tier0"}, 1)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lease.Release() })
		if got := len(lease.slots); got != 1 {
			t.Errorf("AcquireSlots(1) holds %d slots; want 1", got)
		}
		if holders, err := pool.Holders(); err != nil || len(holders) != 1 {
			t.Errorf("Holders() = (%v, %v); want the one holder", holders, err)
		}
	})

	t.Run("two slots on a free pool are slots 1 and 2 and their records name the tier", func(t *testing.T) {
		t.Parallel()
		pool := newPool(t, fixedLimits(3))
		lease, err := pool.AcquireSlots(shortContext(t), Holder{Site: "site", Tier: "tier1"}, 2)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lease.Release() })
		holders, err := pool.Holders()
		if err != nil || len(holders) != 2 {
			t.Fatalf("Holders() = (%v, %v); want two holders", holders, err)
		}
		for _, h := range holders {
			if h.Tier != "tier1" {
				t.Errorf("holder record Tier = %q; want tier1", h.Tier)
			}
		}
		for number, want := range map[int]bool{1: true, 2: true, 3: false} {
			if got := holdsSlot(pool, number); got != want {
				t.Errorf("slot %d held = %v; want %v", number, got, want)
			}
		}
	})

	t.Run("a count of 0 and a count above the pool each take every slot", func(t *testing.T) {
		t.Parallel()
		for _, count := range []int{0, 5} {
			pool := newPool(t, fixedLimits(2))
			lease, err := pool.AcquireSlots(shortContext(t), Holder{Site: "site"}, count)
			if err != nil {
				t.Fatalf("AcquireSlots(%d) error = %v", count, err)
			}
			if got := len(lease.slots); got != 2 {
				t.Errorf("AcquireSlots(%d) holds %d slots; want every slot, 2", count, got)
			}
			if err := lease.Release(); err != nil {
				t.Fatal(err)
			}
		}
	})

	t.Run("a multi-slot waiter holds slot 1 while slot 2 stays held and completes once it frees", func(t *testing.T) {
		t.Parallel()
		pool := newPool(t, fixedLimits(2))
		blocker := holdSlot(t, pool, 2)
		done := acquireSlotsAsync(shortContext(t), pool, Holder{Site: "waiter", Tier: "tier1"}, 2)

		pollkit.WaitFor(t, waitLimit, waitInterval, "the waiter holding slot 1", func() bool { return holdsSlot(pool, 1) })
		select {
		case got := <-done:
			t.Fatalf("AcquireSlots returned (%v, %v) while slot 2 was held", got.lease, got.err)
		default:
		}

		if err := blocker.Release(); err != nil {
			t.Fatal(err)
		}
		got := awaitResult(t, done)
		if got.err != nil {
			t.Fatalf("AcquireSlots error = %v; want both slots once slot 2 freed", got.err)
		}
		t.Cleanup(func() { _ = got.lease.Release() })
		if n := len(got.lease.slots); n != 2 {
			t.Errorf("AcquireSlots holds %d slots; want 2", n)
		}
	})

	t.Run("a single-slot Acquire queues behind a multi-slot waiter holding the drain lock", func(t *testing.T) {
		t.Parallel()
		pool := newPool(t, fixedLimits(3))
		blocker := holdSlot(t, pool, 2)
		done := acquireSlotsAsync(shortContext(t), pool, Holder{Site: "waiter"}, 2)
		pollkit.WaitFor(t, waitLimit, waitInterval, "the waiter holding slot 1 and the drain lock", func() bool {
			draining, err := lockIsHeld(pool.drainLockPath())
			return err == nil && draining && holdsSlot(pool, 1)
		})

		// Slot 3 is free, so only the drain lock keeps this acquire from taking it.
		short, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		if lease, err := pool.Acquire(short, Holder{Site: "single"}); !errors.Is(err, context.DeadlineExceeded) || lease != nil {
			t.Fatalf("Acquire() during the drain = (%v, %v); want a deadline error and no lease", lease, err)
		}

		if err := blocker.Release(); err != nil {
			t.Fatal(err)
		}
		waiter := awaitResult(t, done)
		if waiter.err != nil {
			t.Fatalf("AcquireSlots error = %v", waiter.err)
		}
		if err := waiter.lease.Release(); err != nil {
			t.Fatal(err)
		}
		single, err := pool.Acquire(shortContext(t), Holder{Site: "single"})
		if err != nil {
			t.Fatalf("Acquire() after the drain = %v; want a slot", err)
		}
		_ = single.Release()
	})

	t.Run("two concurrent multi-slot acquires both complete", func(t *testing.T) {
		t.Parallel()
		pool := newPool(t, fixedLimits(2))
		// Each waiter releases its lease on completing, so the other can take the slots.
		errs := make(chan error, 2)
		for _, site := range []string{"first", "second"} {
			go func() {
				lease, err := pool.AcquireSlots(shortContext(t), Holder{Site: site}, 2)
				if err == nil {
					err = lease.Release()
				}
				errs <- err
			}()
		}
		for range 2 {
			select {
			case err := <-errs:
				if err != nil {
					t.Fatalf("AcquireSlots error = %v; want both waiters to complete", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("a multi-slot waiter never completed")
			}
		}
	})

	t.Run("a cancelled multi-slot wait releases the slots it held and the drain lock", func(t *testing.T) {
		t.Parallel()
		pool := newPool(t, fixedLimits(2))
		blocker := holdSlot(t, pool, 2)
		t.Cleanup(func() { _ = blocker.Release() })
		ctx, cancel := context.WithCancel(shortContext(t))
		done := acquireSlotsAsync(ctx, pool, Holder{Site: "waiter"}, 2)
		pollkit.WaitFor(t, waitLimit, waitInterval, "the waiter holding slot 1", func() bool { return holdsSlot(pool, 1) })

		cancel()
		got := awaitResult(t, done)
		if !errors.Is(got.err, context.Canceled) || got.lease != nil {
			t.Fatalf("AcquireSlots after cancel = (%v, %v); want context.Canceled and no lease", got.lease, got.err)
		}
		if holdsSlot(pool, 1) {
			t.Error("slot 1 is still held after the cancelled wait")
		}
		if draining, err := lockIsHeld(pool.drainLockPath()); err != nil || draining {
			t.Errorf("drain lock held = (%v, %v) after the cancelled wait; want it released", draining, err)
		}
		if !holdsSlot(pool, 2) {
			t.Error("slot 2, held by another holder, was released by the cancelled wait")
		}
	})
}

func TestLeaseEnv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	pool := newPool(t, fixedLimits(1))
	lease, err := pool.Acquire(shortContext(t), Holder{Site: "site"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Release() })
	slotPath := filepath.Join(pool.Dir, "slot-1.lock")
	tempPool := newPool(t, fixedLimits(1))
	tempPool.TempDir = func() string { return "/shared" }
	tempLease, err := tempPool.Acquire(shortContext(t), Holder{Site: "site"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tempLease.Release() })
	tempSlotPath := filepath.Join(tempPool.Dir, "slot-1.lock")

	holderTests := []struct {
		name          string
		base          []string
		lease         *Lease
		tier0Parallel int
		want          []string
	}{
		{"tier0 parallel above 0 adds the cache-off flag, -p and -trimpath", []string{"A=1"}, nil, 3, []string{"A=1", "GOFLAGS=-count=1 -p=3 -trimpath"}},
		{"tier0 parallel 0 adds the cache-off flag and -trimpath alone", []string{"A=1"}, nil, 0, []string{"A=1", "GOFLAGS=-count=1 -trimpath"}},
		{"existing GOFLAGS sits between the cache-off flag and the added flags", []string{"GOFLAGS=-mod=readonly", "A=1"}, nil, 2, []string{"A=1", "GOFLAGS=-count=1 -mod=readonly -p=2 -trimpath"}},
		{"a lease sets the inheritance variable over an older one", []string{"LYM_GATE_SLOT=old", "A=1"}, lease, 0, []string{"A=1", "GOFLAGS=-count=1 -trimpath", "LYM_GATE_SLOT=" + slotPath}},
		{"no lease leaves an inherited slot variable alone", []string{"LYM_GATE_SLOT=old", "A=1"}, nil, 0, []string{"LYM_GATE_SLOT=old", "A=1", "GOFLAGS=-count=1 -trimpath"}},
		{"the pool's temporary directory replaces the inherited one", []string{"TMPDIR=" + os.Getenv("TMPDIR"), "A=1"}, tempLease, 0, []string{"A=1", "GOFLAGS=-count=1 -trimpath", "TMPDIR=/shared", "LYM_GATE_SLOT=" + tempSlotPath}},
		{"a temporary directory the base sets itself wins over the pool's", []string{"TMPDIR=/own", "A=1"}, tempLease, 0, []string{"TMPDIR=/own", "A=1", "GOFLAGS=-count=1 -trimpath", "LYM_GATE_SLOT=" + tempSlotPath}},
	}
	for _, tc := range holderTests {
		t.Run("HolderEnv "+tc.name, func(t *testing.T) {
			base := slices.Clone(tc.base)
			if got := HolderEnv(base, tc.lease, tc.tier0Parallel); !slices.Equal(got, tc.want) {
				t.Errorf("HolderEnv(%v, %d) = %v; want %v", tc.base, tc.tier0Parallel, got, tc.want)
			}
			if !slices.Equal(base, tc.base) {
				t.Errorf("HolderEnv changed its base to %v; want it left as %v", base, tc.base)
			}
		})
	}

	cacheOffTests := []struct {
		name string
		base []string
		want []string
	}{
		{"no GOFLAGS gets the cache-off flag alone", []string{"A=1"}, []string{"A=1", "GOFLAGS=-count=1"}},
		{"the last GOFLAGS follows the cache-off flag in one entry", []string{"GOFLAGS=-inherited", "A=1", "GOFLAGS=-trimpath -p=3"}, []string{"A=1", "GOFLAGS=-count=1 -trimpath -p=3"}},
		{"an empty GOFLAGS gets the cache-off flag alone", []string{"GOFLAGS="}, []string{"GOFLAGS=-count=1"}},
		{"a lowercase goflags entry is replaced", []string{"goflags=-trimpath"}, []string{"GOFLAGS=-count=1 -trimpath"}},
	}
	for _, tc := range cacheOffTests {
		t.Run("TierEnv without test_cache: "+tc.name, func(t *testing.T) {
			base := slices.Clone(tc.base)
			if got := TierEnv(base, 0, Tier{}); !slices.Equal(got, tc.want) {
				t.Errorf("TierEnv(%v) = %v; want %v", tc.base, got, tc.want)
			}
			if !slices.Equal(base, tc.base) {
				t.Errorf("TierEnv changed its base to %v; want it left as %v", base, tc.base)
			}
		})
	}

	tierEnvTests := []struct {
		name   string
		base   []string
		number int
		tier   Tier
		want   []string
	}{
		{"a tier without test_cache opens GOFLAGS with the cache-off flag", []string{"GOFLAGS=-trimpath", "A=1"}, 2, Tier{}, []string{"A=1", "GOFLAGS=-count=1 -trimpath"}},
		{"a tier0 with test_cache opens GOFLAGS with its own cache key flag", []string{"GOFLAGS=-trimpath", "A=1"}, 0, Tier{TestCache: true}, []string{"A=1", "GOFLAGS=-skip=^tier0$ -trimpath"}},
		{"a tier2 with test_cache gets a cache key flag of its own", []string{"A=1"}, 2, Tier{TestCache: true}, []string{"A=1", "GOFLAGS=-skip=^tier2$"}},
		{"a tier with test_cache drops the cache-off flags that open an inherited GOFLAGS", []string{"GOFLAGS=-count=1 -count=1 -p=4 -trimpath", "A=1"}, 0, Tier{TestCache: true}, []string{"A=1", "GOFLAGS=-skip=^tier0$ -p=4 -trimpath"}},
		{"a tier with test_cache keeps another count that opens GOFLAGS", []string{"GOFLAGS=-count=10"}, 0, Tier{TestCache: true}, []string{"GOFLAGS=-skip=^tier0$ -count=10"}},
		{"a tier with test_cache keeps the cache-off flag of its own GOFLAGS", []string{"GOFLAGS=-count=1 -trimpath"}, 0, Tier{TestCache: true, Env: map[string]string{"GOFLAGS": "-count=1 -trimpath"}}, []string{"GOFLAGS=-skip=^tier0$ -count=1 -trimpath"}},
		{"a tier with test_cache that carries nothing opens GOFLAGS with the cache-off flag", []string{"GOFLAGS=-trimpath", "A=1"}, 0, Tier{TestCache: true, NoCarry: true}, []string{"A=1", "GOFLAGS=-count=1 -trimpath"}},
	}
	for _, tc := range tierEnvTests {
		t.Run("TierEnv "+tc.name, func(t *testing.T) {
			base := slices.Clone(tc.base)
			if got := TierEnv(base, tc.number, tc.tier); !slices.Equal(got, tc.want) {
				t.Errorf("TierEnv(%v, %d, %+v) = %v; want %v", tc.base, tc.number, tc.tier, got, tc.want)
			}
			if !slices.Equal(base, tc.base) {
				t.Errorf("TierEnv changed its base to %v; want it left as %v", base, tc.base)
			}
		})
	}

	t.Run("InheritEnv sets only the inheritance variable", func(t *testing.T) {
		base := []string{"GOFLAGS=-count=1", "LYM_GATE_SLOT=old", "A=1"}
		want := []string{"GOFLAGS=-count=1", "A=1", "LYM_GATE_SLOT=" + slotPath}
		if got := lease.InheritEnv(slices.Clone(base)); !slices.Equal(got, want) {
			t.Errorf("InheritEnv(%v) = %v; want %v", base, got, want)
		}
	})
}

func TestReadWaits_ReturnsLiveWaitersOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := WaitDir(t.TempDir())
	if waits, err := ReadWaits(dir); err != nil || len(waits) != 0 {
		t.Fatalf("ReadWaits(missing dir) = (%v, %v); want none", waits, err)
	}

	live := Wait{Site: "lym gate test", PID: os.Getpid(), Started: time.Now().UTC().Truncate(time.Second)}
	path, err := WriteWait(dir, live)
	if err != nil {
		t.Fatal(err)
	}
	start, _ := proc.StartTime(live.PID)
	if raw, err := os.ReadFile(path); err != nil || !strings.Contains(string(raw), start) {
		t.Errorf("record written = %q, %v; want it to hold this process's start time %q", raw, err, start)
	}
	stale := map[string]string{
		// A pid beyond any pid_max is never alive.
		"wait-dead.yaml":  "site: crashed\npid: 2147483000\n",
		"wait-later.yaml": fmt.Sprintf("site: crashed, its pid reused\npid: %d\nstart_time: \"1\"\n", live.PID),
	}
	for name, body := range stale {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	waits, err := ReadWaits(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(waits) != 1 || waits[0].Site != live.Site || waits[0].PID != live.PID || !waits[0].Started.Equal(live.Started) || waits[0].Host != "" {
		t.Fatalf("ReadWaits() = %+v; want only %+v", waits, live)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if waits, err := ReadWaits(dir); err != nil || len(waits) != 0 {
		t.Errorf("ReadWaits() after the writer removed its record = (%v, %v); want none", waits, err)
	}
}
