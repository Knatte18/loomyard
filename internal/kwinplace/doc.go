// doc.go carries the package-level doc comment for internal/kwinplace.

// Package kwinplace places a terminal window on a KDE Plasma desktop, and puts a hub's windows back in their places.
// It owns the KWin and kscreen boundary, the placement flow and the retile.
//
// It reaches KWin only by loading a generated script through qdbus6.
// A script returns nothing to its caller, so each script logs marker lines carrying a run id, ending with an end marker,
// and the package reads them from the user journal of the plasma-kwin_wayland.service unit.
//
// A window is placed only when the environment of the process that opens it passes the pre-launch checks.
// A caller opens a window through Session.OpenWindow over ThisSession, which runs the checks first.
// A window that passes them opens in a process of its own; one that fails a check opens as it would without placement.
//
// Every script run holds a per-user script lock from before its load until its script has left KWin,
// so no two runs of this package overlap.
// A run records its plugin name beside the lock, and the next one unloads what a killed run left behind.
// The journal is the only channel back.
// A run reads the unit's lines from just before its load until its end marker shows.
//
// Where each worktree's window belongs is remembered in one places file per hub, a never-tracked cache.
// Every write is one locked read-modify-write, so concurrent placements keep each other's entries.
// An absent or undecodable file reads as empty, and the next write replaces an undecodable one.
//
// The planner is pure.
// From a snapshot, the remembered places and the mode, it chooses the desktop, the grid and the window order.
// A window goes back to its home desktop; one without a home is counted from its parent window's desktop.
// A home that is no longer a desktop is forgotten once the window is placed,
// and the window takes the desktop it lands on as its home unless it was placed on a stand-in anchor.
// A full desktop is never a target, and only the target desktop's windows are rearranged.
//
// A placement records its window, waits for it to appear, and then waits for its parent window's place.
// A parent with no entry in the places file is waited for only briefly.
// A parent whose window was never placed never gets one.
// A parent wait that gives up logs why, and the window is then counted from the current desktop.
// It then takes the placement lock, kwinplace.lock beside the script lock.
// Under that lock it queries, plans, applies and records.
// A process holding the placement lock takes the script lock inside it for each run, never the other way round.
// Both waits happen outside the placement lock, so a placement never holds it while waiting on another.
// Every way a placement ends settles its window's entry, unless a newer window of the worktree has taken it.
// All but a cancel run the caller's command afterwards.
//
// A placement runs in a detached process of its own, which Spawn starts,
// so the verb that opened the window returns at once.
//
// A retile, run by hand, puts the hub's open windows back on their home desktops under the same placement lock.
// It rebuilds each home desktop's grid with the hub's windows homed there first, in order-key order.
// That desktop's other windows follow as they stand, and a desktop whose grid already stands so is left untouched.
// It leaves a window where it is while its placement runs or when its worktree's mode is off or cannot be read.
// It also leaves a window that is minimized, has no home that is still a desktop, or whose home has no zone left for it.
// A window that did not get to its home may still sit on a desktop whose grid was built.
// It is put back into that grid while the grid has a zone for it.
// It changes no home and no order key, so a window moved by hand that a later placement rehomed stays where it was moved.
package kwinplace
