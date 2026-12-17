// pool.go implements the hub-wide pool of gate slots.
// It covers acquiring a slot, the holder records beside the slot locks, and the environment a slot's child inherits.

package gateslot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/lymnet/farmwire"
)

// InheritEnv names the environment variable that carries the lock path of the slot a gate run holds,
// so a nested gate run inside it does not acquire a second slot.
const InheritEnv = farmwire.GateSlotEnv

// PrebuiltLymEnv names the environment variable that carries the path of the `lym` binary.
// A tagged gate run whose tests may use the binary builds it once for all packages,
// and each test binary runs that build instead.
const PrebuiltLymEnv = "LYM_PREBUILT_LYM"

// StripPrebuilt returns env without PrebuiltLymEnv.
// A command that is not given a fresh build from the same tree must not inherit a stale one.
func StripPrebuilt(env []string) []string {
	stripped := make([]string, 0, len(env))
	for _, entry := range env {
		if key, _, _ := strings.Cut(entry, "="); key != PrebuiltLymEnv {
			stripped = append(stripped, entry)
		}
	}
	return stripped
}

// defaultPoll is the pause between acquire attempts while every slot is held.
const defaultPoll = 2 * time.Second

const (
	slotPrefix        = "slot-"
	lockSuffix        = ".lock"
	holderSuffix      = ".yaml"
	goFlagsEnvName    = "GOFLAGS"
	gateDirName       = "gate"
	drainLockName     = "drain.lock"
	prebuiltDirName   = "prebuilt"
	slotLockPattern   = slotPrefix + "*" + lockSuffix
	holderGlobPattern = slotPrefix + "*" + holderSuffix
)

// Limits are the pool bounds read at every acquire.
type Limits struct {
	// Slots is the number of gate runs that may hold a slot at once.
	Slots int
	// Tier0Parallel is the effective parallel of `tier0`, this machine's override included.
	// Go commands of a non-tier slot holder run under it; it is 0 when the hub declares no `tier0`.
	Tier0Parallel int
	// BusyQuit is the continuous CPU-busy window after which `lym gate test` quits a Go test binary.
	// Zero means the watchdog is off.
	BusyQuit time.Duration
}

// Holder is the record written beside a held slot's lock.
type Holder struct {
	// Worktree is the directory the holding run works in: its worktree root, or the anchored directory inside it.
	Worktree string `yaml:"worktree"`
	// Site is the command or Go-side site label that holds the slot.
	Site string `yaml:"site"`
	// PID is the holding process; Acquire sets it.
	PID int `yaml:"pid"`
	// Started is when the slot was acquired; Acquire sets it.
	Started time.Time `yaml:"started"`
	// Tier is the tier key, such as tier0, of the tier run holding the slot; empty when the holder is not a tier run.
	Tier string `yaml:"tier,omitempty"`
	// GateKey is the gate key of the call holding the slot, empty for a call with none or a holder that is no tier run.
	GateKey string `yaml:"gate_key,omitempty"`
	// Marker is the `NAME=value` entry every process the tier run starts carries in its environment;
	// empty for a holder that is no tier run.
	// A nested `lym gate test` run inside the slot replaces the entry for the processes it starts,
	// so those do not carry this marker.
	Marker string `yaml:"marker,omitempty"`
	// Priority is the rank the holder waited with; while it waits, no acquirer of a lower one takes a slot.
	Priority Priority `yaml:"priority,omitempty"`
	// Slot is the number of the held slot, read from the record's file name; the record never carries it.
	Slot int `yaml:"-"`
}

// Pool is the hub-wide pool of gate slots, one OS file lock per slot in Dir.
type Pool struct {
	// Dir is the directory that holds the slot locks and holder records.
	Dir string
	// Limits is read at every acquire attempt.
	// A lowered count takes effect at the next acquire, and a running holder of a higher slot finishes.
	Limits func() (Limits, error)
	// Poll is the pause between attempts while every slot is held; zero means two seconds.
	Poll time.Duration
	// kept is the limits a failed read of Limits falls back to: the last read that succeeded, or KeepLimits's.
	kept atomic.Pointer[Limits]
	// warnedKept is whether the fallback to kept has been warned about since the last read that succeeded.
	warnedKept atomic.Bool
}

// KeepLimits tells the pool the limits its caller loaded at its start.
// A later read of Limits that fails falls back to them, or to a newer read that succeeded, with a warning.
// A config another lym build rewrites during a call therefore never fails the call's slot wait.
func (p *Pool) KeepLimits(limits Limits) {
	p.kept.Store(&limits)
}

// Lease is the slots one holder holds, in ascending slot order.
type Lease struct {
	slots []heldSlot
}

// heldSlot is one slot a Lease holds: its lock and its holder record.
type heldSlot struct {
	lock       *lock.FileLock
	lockPath   string
	recordPath string
}

// Dir returns the hub-wide slot directory under boardDir.
func Dir(boardDir string) string {
	return filepath.Join(boardDir, lymdirs.DotLymDirName, gateDirName)
}

// PrebuiltDir returns the hub's store of prebuilt `lym` binaries, a directory inside the pool's slot directory.
// A tagged gate run keeps its build there under a name derived from the binary's content, so an unchanged tree hands every run the same path.
// The store also holds an index entry per source key that names the binary built from that source.
func (p *Pool) PrebuiltDir() string {
	return filepath.Join(p.Dir, prebuiltDirName)
}

// Acquire holds one slot for h until the lease is released.
// It tries every slot from 1 to the current Limits().Slots.
// While all are held, it logs the wait start, polls, and logs the wait end on acquiring.
// While a multi-slot acquire holds the drain lock, it waits the same way.
// The drain lock keeps a multi-slot waiter from being starved by new single-slot holders.
// While a waiter of a priority above h.Priority waits, it waits the same way, even with a slot free.
// From its wait's start until it returns, it keeps a queue ticket naming its priority, tier, gate key and one slot.
// It imposes no deadline of its own; a caller wanting a bound passes a deadline context.
// A cancelled context returns its error with no slot held.
// Polling gives no FIFO order among waiters of one priority.
func (p *Pool) Acquire(ctx context.Context, h Holder) (*Lease, error) {
	poll, err := p.prepare(&h)
	if err != nil {
		return nil, err
	}

	var waitStart time.Time
	var waiting *ticket
	defer func() { dropTicket(waiting) }()
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("wait for gate slot: %w", err)
		}
		limits, err := p.readLimits()
		if err != nil {
			return nil, err
		}
		draining, err := lockIsHeld(p.drainLockPath())
		if err != nil {
			return nil, err
		}
		outranked, err := p.outranked(h.Priority)
		if err != nil {
			return nil, err
		}
		var lease *Lease
		if !draining && !outranked {
			if lease, err = p.tryAcquireAny(limits, h); err != nil {
				return nil, err
			}
		}
		if lease != nil {
			if !waitStart.IsZero() {
				logger.Info("gate slot wait end", "site", h.Site, "worktree", h.Worktree, "waited", time.Since(waitStart).String())
			}
			return lease, nil
		}
		if waitStart.IsZero() {
			waitStart = time.Now()
			logger.Info("gate slot wait start", "site", h.Site, "worktree", h.Worktree, "priority", int(h.Priority))
			if waiting, err = p.queueTicket(waiterOf(h, 1, waitStart)); err != nil {
				return nil, err
			}
		}
		sleepPoll(ctx, poll)
	}
}

// AcquireSlots holds count slots for h until the lease is released.
// A count of 1 takes one slot and does not take the drain lock.
// A count of 0, or above the current Limits().Slots, is clamped to every slot.
// A multi-slot acquire first takes the pool's drain lock at `<Dir>/drain.lock`, an OS file lock.
// Process death releases it, and new single-slot acquires queue behind it.
// It then takes slots one at a time in ascending slot order, holding each while it waits for the next.
// It releases the drain lock once it holds them all.
// The drain admits one multi-slot waiter at a time.
// Every single-slot holder finishes, so two multi-slot waiters never deadlock.
// While a waiter of a priority above h.Priority waits, it does not take the drain lock.
// When one starts waiting before it holds every slot, it releases the slots and the drain lock and waits again.
// It keeps a queue ticket for its wait as Acquire does, naming count as its slots.
// A cancelled context releases every slot and the drain lock already taken and returns its error with nothing held.
func (p *Pool) AcquireSlots(ctx context.Context, h Holder, count int) (*Lease, error) {
	if count == 1 {
		return p.Acquire(ctx, h)
	}
	poll, err := p.prepare(&h)
	if err != nil {
		return nil, err
	}

	var waitStart time.Time
	var waiting *ticket
	defer func() { dropTicket(waiting) }()
	noteWait := func() error {
		if !waitStart.IsZero() {
			return nil
		}
		waitStart = time.Now()
		logger.Info("gate slot wait start", "site", h.Site, "worktree", h.Worktree, "slots", count, "priority", int(h.Priority))
		var err error
		waiting, err = p.queueTicket(waiterOf(h, count, waitStart))
		return err
	}
	for {
		drain, err := p.acquireDrain(ctx, h.Priority, poll, noteWait)
		if err != nil {
			return nil, err
		}
		lease, yielded, err := p.takeSlotsInOrder(ctx, h, count, poll, noteWait)
		if err != nil {
			return nil, errors.Join(err, drain.Release())
		}
		releaseErr := drain.Release()
		if yielded {
			if releaseErr != nil {
				return nil, fmt.Errorf("release gate drain lock: %w", releaseErr)
			}
			logger.Info("gate slot wait yields to a higher priority", "site", h.Site, "worktree", h.Worktree, "slots", count)
			continue
		}
		if releaseErr != nil {
			return nil, errors.Join(fmt.Errorf("release gate drain lock: %w", releaseErr), lease.Release())
		}
		if !waitStart.IsZero() {
			logger.Info("gate slot wait end", "site", h.Site, "worktree", h.Worktree, "waited", time.Since(waitStart).String())
		}
		return lease, nil
	}
}

// waiterOf returns the description of h's wait for count slots, begun at started.
func waiterOf(h Holder, count int, started time.Time) Waiter {
	return Waiter{
		Priority: h.Priority, Tier: h.Tier, GateKey: h.GateKey, Worktree: h.Worktree, Slots: count, PID: h.PID, Started: started,
	}
}

// prepare creates the slot directory, stamps h with this process and returns the poll interval.
func (p *Pool) prepare(h *Holder) (time.Duration, error) {
	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return 0, fmt.Errorf("create gate slot directory: %w", err)
	}
	h.PID = os.Getpid()
	if p.Poll == 0 {
		return defaultPoll, nil
	}
	return p.Poll, nil
}

// readLimits returns the current limits, refusing a count of slots below 1.
// A failed read returns the kept limits when the pool has some, and the read's error otherwise.
// The fallback warns once per run of failed reads, so a long slot wait polls without repeating the warning.
func (p *Pool) readLimits() (Limits, error) {
	limits, err := p.Limits()
	if err != nil {
		kept := p.kept.Load()
		if kept == nil {
			return Limits{}, fmt.Errorf("read gate limits: %w", err)
		}
		if p.warnedKept.CompareAndSwap(false, true) {
			logger.Warn("gate slot: the gate limits did not read, so the wait keeps the limits it read last", "slots", kept.Slots, "error", err)
		}
		return *kept, nil
	}
	if limits.Slots < 1 {
		return Limits{}, fmt.Errorf("gate limits name %d slots; want at least 1", limits.Slots)
	}
	p.kept.Store(&limits)
	p.warnedKept.Store(false)
	return limits, nil
}

// sleepPoll waits one poll interval, or until ctx is done.
func sleepPoll(ctx context.Context, poll time.Duration) {
	timer := time.NewTimer(poll)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// acquireDrain takes the drain lock, calling noteWait before each wait.
// It waits while another holder has the drain lock or a waiter of a priority above priority waits.
func (p *Pool) acquireDrain(ctx context.Context, priority Priority, poll time.Duration, noteWait func() error) (*lock.FileLock, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("wait for gate drain lock: %w", err)
		}
		outranked, err := p.outranked(priority)
		if err != nil {
			return nil, err
		}
		if !outranked {
			drain, acquired, err := lock.TryAcquireWriteLock(p.drainLockPath())
			if err != nil {
				return nil, err
			}
			if acquired {
				return drain, nil
			}
		}
		if err := noteWait(); err != nil {
			return nil, err
		}
		sleepPoll(ctx, poll)
	}
}

// takeSlotsInOrder takes slots 1, 2, ... one at a time, holding each while it waits for the next.
// It returns once it holds count slots.
// A count of 0, or above the current Limits().Slots, means every slot.
// Limits are re-read at each attempt, so a lowered count takes effect.
// It does not check the drain lock, which the caller holds.
// Once a waiter of a priority above h.Priority waits, it releases every slot it holds and reports yielded.
// On an error or a cancelled context it releases every slot it holds.
func (p *Pool) takeSlotsInOrder(ctx context.Context, h Holder, count int, poll time.Duration, noteWait func() error) (lease *Lease, yielded bool, err error) {
	lease = &Lease{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, false, errors.Join(fmt.Errorf("wait for gate slots: %w", err), lease.Release())
		}
		limits, err := p.readLimits()
		if err != nil {
			return nil, false, errors.Join(err, lease.Release())
		}
		target := count
		if target < 1 || target > limits.Slots {
			target = limits.Slots
		}
		if len(lease.slots) >= target {
			return lease, false, nil
		}
		outranked, err := p.outranked(h.Priority)
		if err != nil {
			return nil, false, errors.Join(err, lease.Release())
		}
		if outranked {
			return nil, true, lease.Release()
		}
		slot, acquired, err := p.tryAcquireSlot(len(lease.slots)+1, h)
		if err != nil {
			return nil, false, errors.Join(err, lease.Release())
		}
		if acquired {
			lease.slots = append(lease.slots, slot)
			continue
		}
		if err := noteWait(); err != nil {
			return nil, false, errors.Join(err, lease.Release())
		}
		sleepPoll(ctx, poll)
	}
}

// tryAcquireAny takes the first free slot, or reports (nil, nil) when every slot is held.
func (p *Pool) tryAcquireAny(limits Limits, h Holder) (*Lease, error) {
	for number := 1; number <= limits.Slots; number++ {
		slot, acquired, err := p.tryAcquireSlot(number, h)
		if err != nil {
			return nil, err
		}
		if acquired {
			return &Lease{slots: []heldSlot{slot}}, nil
		}
	}
	return nil, nil
}

// tryAcquireSlot takes slot number and writes its holder record, or reports false when the slot is held.
// It does not check the drain lock, so the drain holder's own slot takes go through it.
func (p *Pool) tryAcquireSlot(number int, h Holder) (heldSlot, bool, error) {
	lockPath := p.slotLockPath(number)
	fileLock, acquired, err := lock.TryAcquireWriteLock(lockPath)
	if err != nil || !acquired {
		return heldSlot{}, false, err
	}
	h.Started = time.Now()
	recordPath := p.holderRecordPath(number)
	data, err := yaml.Marshal(h)
	if err == nil {
		err = fsx.AtomicWriteBytes(recordPath, data)
	}
	if err != nil {
		_ = fileLock.Release()
		return heldSlot{}, false, fmt.Errorf("write gate holder record: %w", err)
	}
	return heldSlot{lock: fileLock, lockPath: lockPath, recordPath: recordPath}, true, nil
}

// Holders returns the holder records of the slots whose lock is held right now, oldest first, each with its slot number.
// A record is trusted only while its lock is held, so a record a crashed holder left behind is dropped.
// It reads every slot record in the directory, so a holder of a slot above a lowered count still shows.
func (p *Pool) Holders() ([]Holder, error) {
	records, err := filepath.Glob(filepath.Join(p.Dir, holderGlobPattern))
	if err != nil {
		return nil, fmt.Errorf("list gate holder records: %w", err)
	}
	var holders []Holder
	for _, recordPath := range records {
		lockPath := strings.TrimSuffix(recordPath, holderSuffix) + lockSuffix
		held, err := lockIsHeld(lockPath)
		if err != nil {
			return nil, err
		}
		if !held {
			continue
		}
		h, found, err := readHolder(recordPath)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		h.Slot, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(recordPath), slotPrefix), holderSuffix))
		holders = append(holders, h)
	}
	sort.Slice(holders, func(i, j int) bool { return holders[i].Started.Before(holders[j].Started) })
	return holders, nil
}

// Draining reports whether a multi-slot acquire holds the drain lock.
// While it does, every new single-slot acquire waits, even when a slot is free.
// A pool whose drain lock file was never created is not draining, and the check creates no file there.
func (p *Pool) Draining() (bool, error) {
	if _, err := os.Stat(p.drainLockPath()); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return lockIsHeld(p.drainLockPath())
}

// readHolder reads the holder record at recordPath, reporting false when the file does not exist.
func readHolder(recordPath string) (Holder, bool, error) {
	data, err := os.ReadFile(recordPath)
	if errors.Is(err, os.ErrNotExist) {
		return Holder{}, false, nil
	}
	if err != nil {
		return Holder{}, false, fmt.Errorf("read gate holder record: %w", err)
	}
	var h Holder
	if err := yaml.Unmarshal(data, &h); err != nil {
		return Holder{}, false, fmt.Errorf("parse gate holder record %s: %w", recordPath, err)
	}
	return h, true, nil
}

// Inherited reports whether slot names a held slot lock inside Dir whose holder is the calling process or an ancestor.
// The holder is the pid in the slot's holder record.
// A process that outlives the run which handed it the slot still carries the slot's path,
// and a later holder of that slot is no ancestor of it, so the slot is not inherited.
// A lock file that does not exist is not inherited, and the check creates none.
func (p *Pool) Inherited(slot string) bool {
	slot = filepath.Clean(slot)
	if filepath.Dir(slot) != filepath.Clean(p.Dir) {
		return false
	}
	if matched, _ := filepath.Match(slotLockPattern, filepath.Base(slot)); !matched {
		return false
	}
	if _, err := os.Stat(slot); err != nil {
		return false
	}
	if held, err := lockIsHeld(slot); err != nil || !held {
		return false
	}
	holder, found, err := readHolder(strings.TrimSuffix(slot, lockSuffix) + holderSuffix)
	if err != nil || !found {
		return false
	}
	return holder.PID == os.Getpid() || proc.IsAncestor(holder.PID)
}

// lockIsHeld reports whether a holder has lockPath locked exclusively.
// It probes with a shared lock, released at once, so a concurrent probe never reads as a holder.
func lockIsHeld(lockPath string) (bool, error) {
	fileLock, free, err := lock.TryAcquireReadLock(lockPath)
	if err != nil {
		return false, err
	}
	if !free {
		return true, nil
	}
	return false, fileLock.Release()
}

func (p *Pool) slotLockPath(slot int) string {
	return filepath.Join(p.Dir, slotPrefix+strconv.Itoa(slot)+lockSuffix)
}

func (p *Pool) holderRecordPath(slot int) string {
	return filepath.Join(p.Dir, slotPrefix+strconv.Itoa(slot)+holderSuffix)
}

func (p *Pool) drainLockPath() string {
	return filepath.Join(p.Dir, drainLockName)
}

// Release removes the holder record and releases the lock of every slot the lease holds.
// An OS lock is released by process death too, so a crashed holder never leaks a slot.
func (l *Lease) Release() error {
	var errs []error
	for _, slot := range l.slots {
		removeErr := os.Remove(slot.recordPath)
		if errors.Is(removeErr, os.ErrNotExist) {
			removeErr = nil
		}
		errs = append(errs, removeErr, slot.lock.Release())
	}
	return errors.Join(errs...)
}

// TestCacheOffFlag is the go flag that makes `go test` neither read nor write its test result cache.
// The gate puts it first in the GOFLAGS of every non-tier slot holder's child.
// It also puts it first for every tier command but that of a tier with TestCache and without NoCarry.
// A cacheable test run logs every file and environment variable its test touches into the build cache.
// A gate run's tests touch fresh temp directories, so that log grows large and its result is never reused;
// the gate's own green record already carries a pass over an unchanged tree.
// The build cache is unaffected, and a later `-count` in GOFLAGS or on the command line wins.
const TestCacheOffFlag = "-count=1"

// TierCacheKeyFlag returns the go flag that gives the cached test results of tier number a cache entry of their own.
// Go keys the list of files and environment variables a cached result read by the test binary and its flags alone.
// Tiers that share a binary and flags would overwrite each other's list, so each lookup after another tier's run misses.
// The flag skips only a top-level test named `tier<N>`, a name no Go test, benchmark, fuzz test or example takes,
// so it skips none, and `go test` counts it among the flags a cached result may carry.
func TierCacheKeyFlag(number int) string {
	return "-skip=^" + tierKey(number) + "$"
}

// TierEnv returns a copy of env for a run of tier number, whose GOFLAGS opens with the tier's test cache flag.
// A tier with TestCache gets TierCacheKeyFlag there, so `go test` keeps and reuses its results;
// any other tier gets TestCacheOffFlag, and so does one with NoCarry, whose every run must start its tests.
// The rest of the value is that of env's last GOFLAGS entry, the one a child sees; env with none gets the flag alone.
// When the tier's own Env sets no GOFLAGS, the value is inherited,
// and a caching tier drops every TestCacheOffFlag that opens it, as a slot holder's child gets them.
// The copy holds one GOFLAGS entry, last.
func TierEnv(env []string, number int, tier Tier) []string {
	if !tier.TestCache || tier.NoCarry {
		return withLeadingGoFlag(env, TestCacheOffFlag)
	}
	if _, ownGoFlags := tier.Env[goFlagsEnvName]; !ownGoFlags {
		env = withoutOpeningTestCacheOff(env)
	}
	return withLeadingGoFlag(env, TierCacheKeyFlag(number))
}

// withoutOpeningTestCacheOff returns a copy of env whose GOFLAGS entries open with no TestCacheOffFlag.
// A holder nested in another holder's child leaves one such flag each, so all of them go.
func withoutOpeningTestCacheOff(env []string) []string {
	stripped := slices.Clone(env)
	for i, entry := range stripped {
		key, value, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, goFlagsEnvName) {
			continue
		}
		for first, rest, _ := strings.Cut(value, " "); first == TestCacheOffFlag; first, rest, _ = strings.Cut(value, " ") {
			value = rest
		}
		stripped[i] = key + "=" + value
	}
	return stripped
}

// withLeadingGoFlag returns a copy of env whose one GOFLAGS entry, last, opens with flag.
// The rest of the value is that of env's last GOFLAGS entry; env with none gets the flag alone.
func withLeadingGoFlag(env []string, flag string) []string {
	flags := []string{flag}
	kept := make([]string, 0, len(env)+1)
	existingFlags := ""
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, goFlagsEnvName) {
			kept = append(kept, entry)
			continue
		}
		existingFlags = value
	}
	if existingFlags != "" {
		flags = append(flags, existingFlags)
	}
	return append(kept, goFlagsEnvName+"="+strings.Join(flags, " "))
}

// HolderEnv returns a copy of base for a non-tier slot holder's child.
// GOFLAGS is TestCacheOffFlag, then the base's value when it has one, then `-p=<tier0Parallel>` and `-trimpath`.
// The `-p` flag is added only when tier0Parallel is above 0.
// A non-nil lease also sets InheritEnv to its first slot's lock path,
// so a gate run inside the child runs without acquiring.
func HolderEnv(base []string, lease *Lease, tier0Parallel int) []string {
	existingFlags := ""
	env := make([]string, 0, len(base)+2)
	for _, entry := range base {
		key, value, _ := strings.Cut(entry, "=")
		switch {
		case strings.EqualFold(key, goFlagsEnvName):
			existingFlags = value
		case key == InheritEnv && lease != nil:
		default:
			env = append(env, entry)
		}
	}
	flags := []string{TestCacheOffFlag}
	if existingFlags != "" {
		flags = append(flags, existingFlags)
	}
	if tier0Parallel > 0 {
		flags = append(flags, "-p="+strconv.Itoa(tier0Parallel))
	}
	flags = append(flags, "-trimpath")
	env = append(env, goFlagsEnvName+"="+strings.Join(flags, " "))
	if lease != nil {
		env = append(env, InheritEnv+"="+lease.slots[0].lockPath)
	}
	return env
}

// HolderVars returns the entries of env that a slot holder's child is given for its slot: its Go flags,
// and the lock path of the slot it runs inside.
// A caller whose child gets only the variables named to it passes these on.
func HolderVars(env []string) []string {
	var vars []string
	for _, entry := range env {
		if key, _, _ := strings.Cut(entry, "="); strings.EqualFold(key, goFlagsEnvName) || key == InheritEnv {
			vars = append(vars, entry)
		}
	}
	return vars
}

// InheritEnv returns a copy of base with InheritEnv replaced by the first held slot's lock path,
// so a nested gate run inside the lease runs without acquiring.
// It appends no GOFLAGS: a tier's command and env set its own parallelism.
func (l *Lease) InheritEnv(base []string) []string {
	env := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if key, _, _ := strings.Cut(entry, "="); key != InheritEnv {
			env = append(env, entry)
		}
	}
	return append(env, InheritEnv+"="+l.slots[0].lockPath)
}
