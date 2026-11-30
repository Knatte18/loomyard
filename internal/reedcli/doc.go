// Package reedcli is the reed CLI, the cobra layer over the tmux window manager.
// The domain lives in `internal/reedengine`'s package doc.
//
// The per-hub watchdog daemon (`lym reed watchdog`) discovers the hub's tmux sessions and repairs their names.
// It retires when its own `lym` binary is replaced, so a deploy never leaves an old daemon running stale code.
// Every clean exit spawns a successor only when a session is still listed, so none is left without a watchdog.
// Each entered session's watch reads the OOM kill count of the cgroup of each capped strand pane.
// A new kill reaches the worktree's parent orch as a notice signed by the REED program.
// The notice names the strand, the pane and the killed process from the kernel journal.
// A daemon that starts afresh counts a pane's earlier kills as new and tells them again.
//
// In a task pair, `down` first calls `pairteardown.Teardown.EndBeforeSessionDown`, then kills the session.
// The pre-step reads local state only and never waits at the network gate.
// A run that is running and unpaused is refused, unless it is parked and nothing works on it.
// Parked is read from the committed park mark.
// The way forward is `lym tender pause <slug>`, then `lym reed down` again.
// The session stays live in each refusal.
// The envelope carries `ended_processes`, the `{pid, role}` of each process ended.
// `DownWorktree` runs the same `down` for a worktree its caller names, with no envelope.
//
// `attach` and `up` boot a session.
// So the pre-run refuses them in fabric's own checkouts through `fabricengine.RequireDrivableWorktree`.
// Every other verb still runs there.
// `attach` execs tmux over the lym process on Unix, so a shortcut that runs it runs it as its last argv.
//
// `window`, `follow` and `button` are run by launchers and tmux bindings, not by hand,
// and the hidden `place-window` is run by the verbs that open a window, to place it in a process of its own.
// The hidden `watch-window` is run by `place-window` for a window it placed:
// it waits for the window to close, then retiles the desktop the window left.
// `place-window` runs it with `--fork`, as an intermediate that starts the waiting process and exits.
// `follow` and `button` read no working directory, config or state and skip the root pre-run's stencil-seed pass.
// A failed `button` exits 0 and shows its message on the clicking client.
//
// `retile`, run by hand, puts the hub's open terminal windows back on their home desktops and tiling zones.
// It reads each window's placement mode as `place-window` does.
// A window whose mode is off or cannot be read stays where it is.
//
// `place-window`, `watch-window` and `retile` read the machine record of hubs for the machine's other live hubs.
// They tell the placement those hubs' Bolt checkouts,
// so the windows those hubs placed keep a zone in the grid built on a shared desktop.
package reedcli
