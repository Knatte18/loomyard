// priority.go orders the waiters for gate slots by priority.
// It covers the queue ticket a waiter holds while it waits, the waiters the tickets describe,
// and the check that makes a lower-priority acquirer stand back.

package gateslot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/lymnet/farmwire"
)

// Priority orders the acquirers of gate slots.
// While a waiter of a higher priority waits, no acquirer of a lower one takes a slot or the drain lock,
// so a slot that frees goes to a waiter of the highest priority waiting.
// A slot already held is never taken back.
type Priority int

const (
	// PriorityOther is the zero value: every acquirer that is neither a lock holder's gate nor an implementer's.
	PriorityOther Priority = iota
	// PriorityImplementer is a gate call that checks an implementer's card or batch.
	PriorityImplementer
	// PriorityLockHolder is a gate call whose run holds a parent lock.
	// Its landing moves the parent, which makes the gates of the runs queued behind that lock stale.
	PriorityLockHolder Priority = farmwire.LockHolderPriority
)

// SlotPriority returns the priority a call of the gate key key takes its slots with.
// A call whose run holds a parent lock comes first, whatever its key.
// A call of the card or batch key comes next,
// and every other call, one with no key included, comes last.
func SlotPriority(key string, holdsParentLock bool) Priority {
	switch {
	case holdsParentLock:
		return PriorityLockHolder
	case key == CardGateKey || key == BatchGateKey:
		return PriorityImplementer
	default:
		return PriorityOther
	}
}

const (
	queueDirName = "queue"
	ticketSuffix = ".lock"
	// waiterSuffix ends the file beside a ticket that describes its waiter.
	waiterSuffix = ".yaml"
	// staleTicketAge is the age past which a ticket file whose lock no process holds is removed.
	// A younger one may belong to a waiter that has created the file and not yet locked it.
	staleTicketAge = time.Minute
	// ticketLockAttempts and ticketLockRetry bound how long a waiter retries the lock of its new ticket file.
	ticketLockAttempts = 100
	ticketLockRetry    = time.Millisecond
)

// ticketSequence makes the ticket names of one process unique.
var ticketSequence atomic.Uint64

// Waiter is one acquirer that waits for slots of the pool, as the description beside its queue ticket gives it.
type Waiter struct {
	// Priority is the rank the waiter waits with.
	Priority Priority `yaml:"priority"`
	// Tier is the tier key, such as tier0, of the tier run that waits; empty for a waiter that is no tier run.
	Tier string `yaml:"tier,omitempty"`
	// GateKey is the gate key of the call that waits, empty for a call with none.
	GateKey string `yaml:"gate_key,omitempty"`
	// Worktree is the directory the waiting run works in: its worktree root, or the anchored directory inside it.
	// It is empty on a ticket an older binary wrote.
	Worktree string `yaml:"worktree,omitempty"`
	// Slots is how many slots the waiter asks for; 0 asks for every slot.
	Slots int `yaml:"slots"`
	// PID is the waiting process.
	PID int `yaml:"pid"`
	// Started is when the wait began.
	Started time.Time `yaml:"started"`
}

// ticket is the queue file a waiter holds an OS lock on while it waits, and the description beside it.
// Process death releases the lock, so a crashed waiter outranks nobody.
type ticket struct {
	lock *lock.FileLock
	path string
}

// heldTicket is a queue ticket whose lock a waiter holds.
type heldTicket struct {
	path string
	rank Priority
}

// QueueDir returns the directory of the queue tickets of the hub-wide slot pool under boardDir.
// A ticket file in it ends in `.lock`, and its waiter holds an OS lock on it.
func QueueDir(boardDir string) string {
	return filepath.Join(Dir(boardDir), queueDirName)
}

// queueDir returns the path of the directory of the pool's queue tickets.
func (p *Pool) queueDir() string {
	return filepath.Join(p.Dir, queueDirName)
}

// waiterPath returns the path of the description beside the ticket at ticketPath.
func waiterPath(ticketPath string) string {
	return strings.TrimSuffix(ticketPath, ticketSuffix) + waiterSuffix
}

// queueTicket holds a ticket at `<Dir>/queue/<priority>-<pid>-<n>.lock` until it is dropped.
// Beside it, at the same stem with `.yaml`, it writes w, which names the priority in the ticket's name.
// Every waiter holds one, PriorityOther included, so the queue shows every waiter of the pool.
func (p *Pool) queueTicket(w Waiter) (*ticket, error) {
	if err := os.MkdirAll(p.queueDir(), 0o755); err != nil {
		return nil, fmt.Errorf("create gate queue directory: %w", err)
	}
	name := fmt.Sprintf("%d-%d-%d%s", w.Priority, os.Getpid(), ticketSequence.Add(1), ticketSuffix)
	path := filepath.Join(p.queueDir(), name)
	fileLock, err := lockNewTicket(path)
	if err != nil {
		return nil, err
	}
	held := &ticket{lock: fileLock, path: path}
	data, err := yaml.Marshal(w)
	if err == nil {
		err = fsx.AtomicWriteBytes(waiterPath(path), data)
	}
	if err != nil {
		dropTicket(held)
		return nil, fmt.Errorf("describe gate queue ticket: %w", err)
	}
	return held, nil
}

// lockNewTicket takes the lock of the ticket file at path, which must be named after the calling process.
// The file exists before it is locked, so a probe of the queue can lock it first, for an instant;
// the lock is still taken after such a probe.
func lockNewTicket(path string) (*lock.FileLock, error) {
	for range ticketLockAttempts {
		fileLock, acquired, err := lock.TryAcquireWriteLock(path)
		if err != nil {
			return nil, fmt.Errorf("take gate queue ticket: %w", err)
		}
		if acquired {
			fileLock.MarkLasting()
			return fileLock, nil
		}
		time.Sleep(ticketLockRetry)
	}
	return nil, errors.Join(fmt.Errorf("take gate queue ticket: %s is locked by another holder", path), removeIfPresent(path))
}

// dropTicket removes the ticket's description and file and then releases its lock;
// a nil ticket holds nothing.
// A failure is logged, since the wait it served has already ended.
func dropTicket(t *ticket) {
	if t == nil {
		return
	}
	if err := errors.Join(removeIfPresent(waiterPath(t.path)), removeIfPresent(t.path), t.lock.Release()); err != nil {
		logger.Warn("gate slot: could not drop the queue ticket", "ticket", t.path, "cause", err)
	}
}

// removeIfPresent removes path, and counts a path that is already gone as removed.
func removeIfPresent(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// outranked reports whether a waiter of a priority above priority holds its ticket.
func (p *Pool) outranked(priority Priority) (bool, error) {
	tickets, err := p.heldTickets()
	if err != nil {
		return false, err
	}
	for _, held := range tickets {
		if held.rank > priority {
			return true, nil
		}
	}
	return false, nil
}

// heldTickets returns the queue tickets whose lock a waiter holds, in name order.
// Concurrent calls never count each other as waiters.
// A ticket file of any rank that no process holds is removed with its description once it is older than a minute,
// so a crashed waiter counts as ahead of nobody.
func (p *Pool) heldTickets() ([]heldTicket, error) {
	entries, err := os.ReadDir(p.queueDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list gate queue tickets: %w", err)
	}
	var tickets []heldTicket
	for _, entry := range entries {
		rank, _, found := strings.Cut(entry.Name(), "-")
		if !found || !strings.HasSuffix(entry.Name(), ticketSuffix) {
			continue
		}
		ranked, err := strconv.Atoi(rank)
		if err != nil {
			continue
		}
		path := filepath.Join(p.queueDir(), entry.Name())
		listed, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read gate queue ticket: %w", err)
		}
		fileLock, free, err := lock.TryAcquireReadLock(path)
		if err != nil {
			return nil, err
		}
		if !free {
			tickets = append(tickets, heldTicket{path: path, rank: Priority(ranked)})
			continue
		}
		// Taking the lock creates a file that is gone.
		// A file other than the listed one, or one with a different modification time, is therefore the probe's own.
		// The modification time is compared too because the filesystem may reuse the freed inode number,
		// and only a ticket's exclusive holder writes it, which none can be while the probe holds its shared lock.
		locked, err := os.Stat(path)
		recreated := err == nil && (!os.SameFile(listed, locked) || !locked.ModTime().Equal(listed.ModTime()))
		// The file is removed while the probe holds its lock, so no waiter can be holding it meanwhile.
		if recreated || time.Since(listed.ModTime()) > staleTicketAge {
			if err := errors.Join(removeIfPresent(waiterPath(path)), removeIfPresent(path)); err != nil {
				logger.Warn("gate slot: could not remove a stale queue ticket", "ticket", path, "cause", err)
			}
		}
		if err := fileLock.Release(); err != nil {
			return nil, err
		}
	}
	return tickets, nil
}

// Waiters returns the waiters whose ticket's lock is held right now, oldest first.
// A ticket a crashed waiter left behind is dropped,
// and one older than a minute is removed.
// A held ticket whose description is not yet written is left out.
func (p *Pool) Waiters() ([]Waiter, error) {
	tickets, err := p.heldTickets()
	if err != nil {
		return nil, err
	}
	var waiters []Waiter
	for _, held := range tickets {
		data, err := os.ReadFile(waiterPath(held.path))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read gate queue ticket description: %w", err)
		}
		var w Waiter
		if err := yaml.Unmarshal(data, &w); err != nil {
			return nil, fmt.Errorf("parse gate queue ticket description %s: %w", waiterPath(held.path), err)
		}
		waiters = append(waiters, w)
	}
	sort.SliceStable(waiters, func(i, j int) bool { return waiters[i].Started.Before(waiters[j].Started) })
	return waiters, nil
}
