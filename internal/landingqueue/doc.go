// doc.go carries the package documentation for internal/landingqueue.

// Package landingqueue keeps the landing queue: the runs waiting to land on one parent branch.
// The run that takes the parent branch's lock reads the queue and lands the waiting runs together.
//
// The queue lives in one directory under the hub's board-level never-tracked directory, as Dir returns it.
// Each parent branch has a subdirectory named by the hex of its name.
// It holds one JSON entry per queued run, named by the hex of the run's slug.
// It also holds at most one move mark and at most one gate mark.
// The move mark records a move of the parent branch that is under way,
// so a landing that the mover died before recording is recorded by the next backstop.
// The gate mark records a gate under the parent branch's lock, or a landing batch from its first build to its landing.
// It names the runs the gate or the batch holds.
// It also names until when the leader stops its gate to take a run that joins into its batch.
// A gate mark whose leader is dead reads as none.
//
// An entry belongs to the process that wrote it, judged by its pid and start time,
// so a recycled pid is not taken for its dead predecessor.
// An entry that holds no start time is judged by its pid alone.
// An entry whose owner is dead and that has no outcome is pruned.
// A held entry, of a run whose landing gate judged no code, stays while its pair does.
// A run that joins again keeps the time it first joined, and so its place in the order a leader takes runs in.
// The place reserves no turn of the parent branch's lock:
// a run whose process ends frees that lock, and the run that takes it next lands first.
// A failed or conflict outcome can outlast its run, as when the run is cancelled.
// A later run of the same slug, told by its run id, takes over neither that outcome nor the join time.
//
// The directory is a cache that is never tracked: an absent directory, entry or mark reads as none.
// Every write keeps the keys of the file it replaces that this version does not know.
package landingqueue
