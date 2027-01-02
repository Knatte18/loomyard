// Package reedcli is the reed CLI, the cobra layer over the tmux window manager.
// The domain lives in `internal/reedengine`'s package doc.
//
// `lym reed watchdog` runs the per-hub daemon that repairs the names of the hub's tmux sessions.
// It retires when its own `lym` binary is replaced, so a deploy never leaves an old daemon running stale code.
// It retires only once two checks in a row read the same new binary.
// Every clean exit spawns a successor only when a session is still listed, so none is left without a watchdog.
// The daemon tells a worktree's parent orch of each new OOM kill in a capped strand pane.
// The notice is signed by the REED program and tagged with the worktree's name as its run.
// It names the strand, the pane and the killed process from the kernel journal.
// A daemon that starts afresh counts a pane's earlier kills as new and tells them again.
// The daemon also keeps the status bar's sync field and each session's Slack and autonomy state lines current,
// so a redraw of the bar starts no process.
// They are refreshed on their own cadence, and also when the daemon enters a session,
// a toggle is clicked or a cold session boots.
//
// In a task pair, `down` ends processes before it kills the session.
// That step reads local state only and never waits at the network gate.
// A run whose loop it ends is left to its next driver, which resumes it once no pause covers it.
// The envelope carries `ended_processes`, the `{pid, role}` of each process ended.
// `DownWorktree` runs the same `down` for a worktree its caller names, with no envelope.
//
// `attach` and `up` boot a session.
// `attach` takes no positional word.
// It execs tmux over the lym process on Unix, so a shortcut that runs it runs it as its last argv.
//
// `detach` takes a worktree directory and detaches every client of that worktree's reed session, ending nothing.
//
// `window`, `follow`, `button` and `copy` are for launchers and tmux, not for running by hand.
// The hidden `arm-window` and `place-window`, run before and after a window's launch, put the window on its desktop.
// `follow`, `button` and `copy` read no working directory, config or state.
// They also skip the root pre-run's stencil-seed pass.
// A failed `button` exits 0 and shows its message on the clicking client.
// `copy` puts text marked in a pane into the clipboard of the client that marked it.
// The text goes through that client's terminal and, for a local client, its desktop.
// Text copied by keyboard or by a double or triple click goes to the most recently active client.
//
// `retile`, run by hand, puts the hub's open terminal windows back into free tiles of their home desktops.
// With `--to` it puts them into free tiles of the named desktop, which becomes their home.
// A window whose placement mode is off or cannot be read stays where it is.
//
// `WindowHomeReader` reads every few minutes where the hub's terminal windows stand.
// It records a window the operator moved into a tile of another desktop as homed there.
// It takes a window that its full home passed on back to that home once a tile is free there.
// It follows the same desktop config and placement modes as `retile`.
package reedcli
