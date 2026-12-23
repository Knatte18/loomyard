// Package landingwait keeps a run's landing wait record: each wait its landing spent on other runs, by kind.
// A wait is the batch wait before the parent lock, a stretch of the parent lock wait,
// or a wait with no lock held for queued runs to land first.
// A stretch of the parent lock wait is queued behind another run's turn or behind the run that holds the lock.
//
// The record lives in the run's tracked records directory,
// so each transition commit carries it to the run's records and it outlives the run's worktree.
// Append is the record's one writer and Parse its one parser.
// Neither refuses a key the record's type does not declare, and a rewrite keeps such a key.
package landingwait
