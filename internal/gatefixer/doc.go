// Package gatefixer owns the life of one cold fixer strand:
// the agent a failed gate hands its mechanical failures to before the gate is run again.
//
// # Roles
//
// A fixer strand runs under one of two roles:
// RoleGateFixer serves a failed gate.
// RoleVerifyFixer serves the cold fixer of an implementer's plan-level verify.
//
// # Record and store
//
// A Record is what a caller keeps of one spawned fixer.
// It is live while its status is empty, and terminal with StatusDone or StatusDead.
// A terminal record keeps the time its fixer ended.
// Once a gate judged over the fixer's finished tree, it also keeps that verdict.
// The verdict is passed, pending, handed back or terminal.
// The caller owns where records live and reaches them through a Store.
// ParseRecords decodes the content of a row entry's records file.
// VisitRow reads back the row of a visit directory VisitDirName names.
//
// # Spawn, wait and stop
//
// SpawnOrAttach attaches to the live record a Store holds.
// Otherwise it spawns a strand whose only output file is the reply file.
// The strand is recorded before its provider's startup, so a process that dies meanwhile leaves a live record.
// A later call then waits for that fixer or stops it, and one whose start was cut off reads as interrupted.
// No fixer outlives its call unrecorded.
// A start that fails leaves no live record, unless its strand could not be stopped.
// Await waits, for a bounded time, for the strand to be done or dead.
// Registrar builds the Deps.Register seam that registers a fixer's pane process,
// so that ending its run also stops the fixer.
//
// # Row gates
//
// A Fixer is the spawn-and-wait seam, and NewStrandFixer is its production form over real strands.
// WrapRowGate wraps a shuttle gate spec.
// A failure of one named entry at the writer's idle boundary then goes to a fixer,
// and the entry is judged again over the fixer's finished tree.
// At most one fixer runs per failed evaluation, and at most the entry's attempts plus one per row visit.
// An interrupted fixer is replaced on the same files and counts toward neither bound.
// A failing result its gate marks WriterOnly is meant for the writer alone, so it spawns no fixer.
// Every other entry only waits for a live fixer, and the entry's final closure spawns none but a replacement,
// so every entry is judged over the fixer's finished tree.
// A wrap may also carry a guard pass, a gate run each time the named entry passes.
// Its failure goes to a fixer from the same budget and never back to the writer:
// a guard failure no fixer clears leaves the entry passed, for a later gate to catch.
//
// # Judging
//
// A fixer never judges its gate: the caller runs the gate again and that run decides.
// This package imports nothing of any caller, so every gate caller can import it.
package gatefixer
