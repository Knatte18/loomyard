// Package gatefixer owns the life of one cold fixer strand:
// the agent a failed gate hands its mechanical failures to before the gate is run again.
//
// # Roles
//
// A fixer strand runs under one of two reed roles:
// RoleGateFixer serves the callers of this package.
// RoleVerifyFixer serves the cold fixer of an implementer's plan-level verify, Webster's or Weaver's.
//
// # Record and store
//
// A Record is what a caller keeps of one spawned fixer.
// It is live while its status is empty, and terminal with StatusDone or StatusDead.
// A terminal record keeps the time its fixer ended.
// Once a gate judged over the fixer's finished tree, it also keeps that verdict.
// The verdict is passed, pending, handed back or terminal.
// The caller owns where records live and reaches them through a Store.
// ParseRecords decodes a row entry's records file as a git tree read hands it over.
// VisitRow reads back the row of a visit directory VisitDirName names.
//
// # Spawn, wait and stop
//
// SpawnOrAttach attaches to the live record a Store holds.
// Otherwise it spawns a strand whose only output file is the reply file.
// A spawn that cannot be recorded or registered stops the strand again, so no fixer outlives its call unrecorded.
// Await polls the strand until it is done or dead.
// The strand is done on its reply file.
// It is dead when its newest turn ended without one, its strand is gone or its timeout passed.
// A Starter with the UsageLimitHolder capability holds a fixer whose newest turn the usage limit ended, past no turn end,
// and the time the fixer's run waited at usage limits counts toward no timeout.
// A Starter with the WaitReader capability also leaves out the time the fixer waited on gate calls of its own.
// A gone strand whose shuttle run lym recorded as interrupted is dead as interrupted, never as timed out.
// A machine stop leaves a run recorded that way.
// A poll that fails to read the fixer's state is read again on the next tick.
// Only a bounded run of failed polls in a row ends Await with an error.
// Every terminal result stops the strand.
// Await never marks a record terminal; the caller does.
// Registrar builds the Deps.Register seam that registers a fixer's pane process with runproc,
// so runproc's end verbs stop it with the rest of its run.
//
// # Row gates
//
// A Fixer is the spawn-and-wait seam callers drive, and NewStrandFixer is its production form over real strands.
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
