// Package parentlock owns the parent lock.
// It is one record per parent branch that lets a single run at a time move that parent.
// A record is valid exactly while its owner process lives.
//
// The package is told every directory it works on and derives none beyond Dir.
// Dir spells the ephemeral directory name only through internal/lymdirs.
//
// Moving, merging into or landing on a local parent branch happens only in a run's Finalize.
// It happens under this lock for that parent (PATTERN-landing).
//
// # Record
//
// A Record is Branch, Owner and AcquiredAt, stored as JSON at `<Dir>/<hex(branch)>.json`.
// The branch is hex-encoded into the file name.
// A name with a slash, `..` or a case clash on Windows can therefore neither escape nor collide in the directory.
// An Owner names the run (slug, pair path, run id) and the process (pid, start time);
// SameRun compares the run, SameProcess the run and the process.
//
// # Liveness
//
// A record is valid while its owner process is alive, meaning the pid runs and carries the recorded start time.
// An owner that exited but its parent has not yet reaped is not alive.
// A host that sleeps keeps the lock and a crashed owner frees it at once.
// No clock decides validity: Store.Now only stamps AcquiredAt and ticket times.
//
// # Queue
//
// Every read-modify-write runs under a file lock on `<Dir>/<hex(branch)>.lock`, so two acquirers never both win.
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
// Acquire loops attempts until granted, with no time limit.
// A release or any other change to the record ends the poll delay early.
// A Waiter tells it optional seams:
// OnWait when the wait starts and the holder changes;
// Paused before every sleep;
// Sleep in place of the timer;
// Now in place of the clock.
// Its Front queues the caller at the front, for a run taking back a lock it freed to work outside it.
// Runs that queued meanwhile wait behind it.
// A pause, a cancelled context and an attempt error each return with the caller's ticket removed.
// The wait only waits and takes; it never frees another owner's live record.
// A caller keeps its wait on disk as a Wait record at WaitRecordPath.
// A run whose landing is held keeps one too, which names what holds it, before it asks for the lock.
// ReadWait ignores such a record once its writing process is dead.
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
// a record owned by another process of the same run, such as batten's or a newer loop's, is left alone.
//
// # Force releases
//
// ForceRelease removes one record whatever its owner and ReleaseAll removes every record.
// Neither stops the owning run or touches tickets; the released run reacquires at its next lock-taking row.
//
// An unreadable record returns an error wrapping ErrUnreadable naming the record path and changes nothing;
// List reports it with its error text instead.
package parentlock
