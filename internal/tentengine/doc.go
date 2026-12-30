// Package tentengine is the one place in lym that starts a tent, and the only one that runs tenter.
//
// tenter is a program of its own that runs another program in a tent, where it sees only what a policy opens.
// A tent belongs to a camp, whose daemon serves the tents of one folder.
//
// # The start
//
// Command builds the `tenter run` start of a program from the folders it may write and the packs to leave out.
// It first sees to it that the hub's camp is up.
// Every failure is a refusal that names its way forward, so the caller stops there.
// A caller never runs the program outside a tent instead,
// and a new place that starts a program in a tent calls Command, never tenter.
//
// PacksNoGateGets names the packs that the tent of a gate leaves out: those that serve an agent's session,
// and each that lets a tent have a command run outside it.
// Leaving a pack out opens less, and it closes less too: what only that pack excluded is no longer excluded.
// A folder that must stay shut in every tent therefore stands under `exclude` in the policy itself.
//
// # The camp
//
// A hub has one camp, the one of the policy in the `_tenter` folder of the hub's own folder.
// EnsureCamp asks `tenter camps --json` and runs `tenter up` only when that camp is missing or has crashed.
// On a running camp `tenter up` would start a new daemon and cut the requests in flight.
// Starts at the same time wait for one another behind a lock, and only the first runs `tenter up`.
// Nothing stores which camp is the hub's: it is found by the hub's present path each time.
// After a move the camp of the old path is therefore never used, and the next start makes one for the new path.
//
// lym never writes the policy, touches no file and no socket of tenter's own, and never agrees to anything.
// A `tenter up` that needs a yes to a login fails, since lym gives it no terminal and never passes `--yes`.
// The operator's command is then named in the error and filed as a `user` note, one per machine.
// The note is closed once the camp is up, and opened again when a yes is needed anew.
//
// # What a camp must not inherit
//
// A camp outlives the process that started it.
// `tenter up` hands its environment on to the camp's daemon, and the daemon stays in the cgroup it was started in.
// So `tenter up` runs without the variables of lym, of an agent's session and of its tmux pane.
// It runs in a session and a systemd scope of its own, where neither the end of a pane nor its memory cap reaches it.
// On a host with no user bus there is no scope to leave, and it runs in the cgroup of its starter.
//
// # Bounds
//
// Linux only.
// A camp that runs with a policy changed since is not noticed here: `tenter run` itself then refuses the start.
package tentengine
