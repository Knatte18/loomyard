// Package parentlock owns the parent lock.
// It is one record per parent branch that lets a single run at a time move that parent.
// A record is valid exactly while its owner process lives.
//
// The package is told every directory it works on and derives none beyond Dir.
//
// Merging into or landing on a local parent branch happens only when a run finalizes.
// It happens under this lock for that parent.
// A reset that drops commits from a branch runs under that branch's lock too.
//
// # Record
//
// A Record is Branch, Owner and AcquiredAt, stored as JSON at `<Dir>/<hex(branch)>.json`.
// A branch name with a slash, `..` or a case clash on Windows can therefore neither escape nor collide in the directory.
// An Owner names the run (slug, pair path, run id) and the process (pid, start time);
// SameRun compares the run, SameProcess the run and the process.
//
// # Liveness
//
// A record is valid while its owner process is alive, meaning the pid runs and carries the recorded start time.
// A record that holds no start time is judged by its pid alone.
// An owner that exited but its parent has not yet reaped is not alive.
// A host that sleeps keeps the lock and a crashed owner frees it at once.
// No clock decides validity: Store.Now only stamps AcquiredAt and ticket times.
//
// # Queue
//
// Two acquirers never both win, since they share a file lock on `<Dir>/<hex(branch)>.lock`.
// TryAcquire takes a free record, a record whose owner is not alive and a record naming the acquirer's own run.
// A free or stale record goes to the head of the queue.
// The queue is the live tickets kept at `<Dir>/<hex(branch)>.tickets/<pid>-<start>.json`:
// tickets at the front first, then the rest, each part oldest first.
// An acquirer that is not the head keeps its ticket and is not granted.
// A run a pause covers, as Store.Covered tells, yields the queue.
// It keeps its ticket and place and is not granted, unless the record already names its own run.
// A covered waiter still first in the queue at the resume is granted next.
//
// # Waiting
//
// Acquire waits until granted, with no time limit.
// A Waiter carries the wait's optional hooks and options.
// Its Front queues the caller at the front, for a run taking back a lock it freed to work outside it.
// Runs that queued meanwhile wait behind it.
// Its NotNeeded ends the wait of a caller that no longer needs the lock, which then gets ErrNotNeeded and no lock.
// It is read at each wake, so a wait behind an unchanged holder ends within one poll delay.
// Every way out of the wait without the lock removes the caller's ticket.
// The wait only waits and takes; it never frees another owner's live record.
// A wait is kept on disk as a Wait record at WaitRecordPath.
// A held landing is kept as one too, which names what holds it, before the lock is asked for.
// ReadWait ignores such a record once its writing process is dead.
//
// HoldOnce holds the lock over one short action and does not wait for it.
//
// # Idle
//
// An IdleWatch decides that a holder has stopped making progress.
// Observe reports whether the holder has stopped:
// no agent is busy and one has waited for the Bound on the caller's awake clock.
// Suspended time never counts.
// An unreadable agent state counts as nobody waiting.
//
// # Release and hand-off
//
// Release and HandOff compare on the owner process:
// a record owned by another process of the same run is left alone.
//
// # Force releases
//
// ForceRelease removes one record whatever its owner and ReleaseAll removes every record.
// Neither stops the owning run or touches tickets; the released run may take the lock again.
//
// An unreadable record returns an error wrapping ErrUnreadable naming the record path and changes nothing;
// List reports it with its error text instead.
package parentlock
