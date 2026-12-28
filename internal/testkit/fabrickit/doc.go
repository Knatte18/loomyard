// Package fabrickit holds what tests read of fabric's reports and events.
// It looks up one entry or one branch in an origin reconcile's report, asserting nothing there.
// It also records the events fabric's worktree seam hears, passing each to the seam it wraps, and asserts on them.
//
// It imports only the standard library and internal/fabriclayout.
package fabrickit
