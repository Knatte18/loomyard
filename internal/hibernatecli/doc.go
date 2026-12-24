// Package hibernatecli builds the `lym hibernate` group and wires the hibernate engine to the hub.
// The verbs are `lym hibernate request`, `lym hibernate cancel` and `lym hibernate status`.
// `request` takes `[--after <slug>] [--after-all] [--resume-on-wake]`.
// The package also builds the Carrier that carries the request out in the prime's dobby.
//
// Every verb runs from any worktree of the hub.
// The module is hub-only and not standalone-capable.
// `request`, `cancel` and `status` carry the operator audience, so the operator command index lists them.
// The envelope carries the engine's result under `request`, `cancel` or `status`.
// `request`'s result is the written request with whether the prime's dobby runs, `dobby_live`.
// When it does not run, the result also gives the way forward that starts it.
//
// # Wiring
//
// The request file lives in the `hibernate` directory under the hub's board-level `.lym` directory.
// Each pause, tender status reading and lift sees the hub's current pairs.
// The request's notice is creel mail to the orch signed as `HIBERNATE`, never keys typed into the orch's pane.
// `--resume-on-wake`, true or false, decides whether the wake lifts the pause that `request` added.
// Without the flag, the hub's hibernate.yaml decides, and it is off when the hub holds no such file.
//
// # The carrier
//
// `NewDobbyCarrier` returns the Carrier for the prime's dobby.
// The running process's pid and start time are the carrier's identity.
// `NewDobbyCarrier` also creates the hibernate directory, since a file watch opens only a directory that exists.
// The sequence's log lines go to the dobby's own output.
//
// # The hub stop's pause
//
// `PauseHub` pauses the hub and confirms the pause the same way the hibernate sequence does, with no request file.
// Its pause entry carries the caller label it is given.
//
// # Spawns
//
// The machine's hibernate is `systemctl hibernate`, which returns once the job is queued.
//
// # Bounds
//
// Checking whether the land lock is free holds it for an instant,
// so another taker of the lock can find it contended then.
package hibernatecli
