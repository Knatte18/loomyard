// Package reedcli is the reed CLI, the cobra layer over the tmux window manager.
// The domain lives in `internal/reedengine`'s package doc.
//
// The per-hub watchdog daemon (`lym reed watchdog`) discovers the hub's tmux sessions and repairs their names.
// It retires when its own `lym` binary is replaced, so a deploy never leaves an old daemon running stale code.
// Every clean exit spawns a successor only when a session is still listed, so none is left without a watchdog.
// Each entered session's watch reads the OOM kill count of the cgroup of each capped strand pane.
// A new kill reaches the worktree's parent orch as a notice signed by the REED program.
// The notice is tagged with the worktree's name as its run.
// The notice names the strand, the pane and the killed process from the kernel journal.
// A daemon that starts afresh counts a pane's earlier kills as new and tells them again.
// The daemon also runs the bar push (barpush.go).
// It computes the status bar's sync field and each session's Slack and autonomy state lines in its own process.
// It reads them from the hub's records and sets each in the hub's tmux server.
// A field is set when it changes, and again when a fresh session may lack it.
// The bar draws only those options, so a redraw starts no process.
// The push wakes on its own backed-off cadence and on a session the daemon enters.
// It also wakes on the bar refresh signal that a click on a toggle or an autonomy button writes.
// So does the discover signal a cold session boot writes.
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
// In an area hub, `attach` run outside the area instead hands the whole verb to `areacli.Attach`.
// It does so before it resolves a location or reads a config, and waits on the client that runs.
// `attach` also has a host form, run by the window the area's supervisor opens.
// It takes `--hub`, `--hub-key` and `--worktree`.
// It takes the hub from them and never from its working directory, so the pre-run resolves nothing for it.
// It refuses inside an area, a hub that is no absolute clean path, and a key that is not the hub's.
// It enters the worktree through `areaengine.ChdirWorktree` before it reads anything, then runs `areacli.Attach`.
// `window` and `watchdog` take their directory as an argument.
// Each refuses one on or under an area hub from outside its area before it reads anything there.
// Inside an area, `window` opens no terminal and runs no window command.
// It asks the area's supervisor for a window on the worktree holding the directory.
// That worktree must lie directly under the hub root.
//
// Inside a tent (`tenting.Inside`) no verb reaches reed's tmux server.
// `list`, `status` and `remove` take their reed access from `shuttleengines.Access` through the strand broker.
// They answer from the broker's listing of the caller's scope, and `remove` ends one strand through the broker's end.
// A tented `remove` refuses `--recursive` and `--detach`, which the broker's end does not serve.
// A tented `list` leaves worktree, pane_id and title empty and reports no drift.
// The pre-run refuses every other verb there, bar the socket probe, naming the host shell as the way forward.
// `DownWorktree` refuses there in the same way.
//
// `detach` takes a worktree directory and detaches every client of that worktree's reed session, ending nothing.
//
// `window`, `follow` and `button` are run by launchers and tmux bindings, not by hand.
// The verbs that open a window run the hidden `arm-window` before the launch and wait for it:
// it plans the window's desktop and loads the KWin script that puts the window there as KWin adds it.
// They then run the hidden `place-window` after the launch, to place the window in a process of its own.
// `follow` and `button` read no working directory, config or state and skip the root pre-run's stencil-seed pass.
// A failed `button` exits 0 and shows its message on the clicking client.
//
// `retile`, run by hand, puts the hub's open terminal windows back into free tiles of their home desktops.
// It reads each window's placement mode as `place-window` does.
// A window whose mode is off or cannot be read stays where it is.
//
// WindowHomeReader, which the prime's dobby ticks, reads every few minutes where the hub's terminal windows stand.
// It records a window the operator moved into a tile of another desktop as homed there.
// It reads the desktop config and placement modes `retile` reads.
package reedcli
