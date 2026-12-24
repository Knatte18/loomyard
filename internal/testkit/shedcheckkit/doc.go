// Package shedcheckkit is an authoring-time structural analysis of an assembled shedengine producer graph.
// It calls no producer.
// It reports every structural defect it finds.
// It also reports the engine set a recipe file's rows name.
//
// # Where to call Check
//
// Call Check on an assembled producer list in a go test, not as a runtime guard:
// a legitimately resumed run starts mid-graph from a persisted current_producer.
//
// # Both endpoints are told, never inferred
//
// List order is for display and enumeration only and has no routing meaning,
// so neither entry nor terminals is derived from it.
//
// # The finding kinds
//
// Check reports these kinds, in this fixed order:
//
//   - bad-entry: entry is empty, or names no producer in the list.
//   - no-terminals: terminals is nil or has length zero.
//   - bad-terminal: one per supplied terminal name that is empty or names no producer.
//   - dangling-target: a live row's OnDone or OnStuck names no producer in the list.
//   - unreachable: a row is not reachable from entry over done and stuck edges.
//   - unexpected-terminal: a live, reachable row whose raw OnDone is empty and whose Name was not told as a terminal.
//   - done-cycle: one finding per member of a cycle among live, reachable rows using done edges only.
//   - blind-gate: a live, reachable row's stuck target has no route back to it, over both edge types.
//
// bad-entry, no-terminals and bad-terminal are the endpoint findings.
// When any fires, Check returns those findings alone.
//
// # Dangling edges
//
// Dangling-target and unexpected-terminal never both fire for the same edge.
// A row whose stuck edge is dangling can never be a blind-gate.
//
// # Deterministic output order
//
// The returned slice concatenates the checks above in the order listed, each in producer list order.
// The exception is bad-terminal, which follows the order the caller supplied terminals in.
// A clean graph returns nil, not an empty non-nil slice.
//
// # Tolerated malformed input
//
// A nil or empty producers slice, and a row with an empty Name, are valid input and yield ordinary findings.
//
// A duplicate Name resolves to its first occurrence.
// The shadowed later row is therefore reported as unreachable, and Check emits no duplicate-specific kind.
// A duplicate Name is rejected elsewhere with its own message,
// so a caller who sees only this package's diagnosis should not read "unreachable" as the row's actual defect.
//
// # One perch mis-wiring Check cannot catch
//
// A perch round producer that hands back to its gate via OnDone instead of OnStuck is invisible to Check:
// both wirings make the gate reachable from the round producer, so the routing graph is identical either way.
// The difference is the verdict the round producer returns, which is behaviour of the producer itself.
package shedcheckkit
