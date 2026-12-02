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
// A home is remembered by its desktop's id, name and position.
// When KWin gives the desktops new ids, as it may across a reboot, the home is found by its name, else by its position,
// and every placement records the ids, names and positions its query shows.
//
// The planner is pure.
// From a snapshot, the remembered places and the mode, it chooses the desktop, the grid and the window order.
// A window goes back to its home desktop; one without a home is counted from its parent window's desktop.
// A home that stood past the last desktop, and a desktop next counts to past the last one, are created first.
// So is a desktop after the last one when every desktop from the window's start on is full.
// A home that is no longer a desktop otherwise is forgotten once the window is placed,
// and the window takes the desktop it lands on as its home unless it was placed on a stand-in anchor.
// Only lym's own windows count on a desktop.
// Those are the windows of the hub's entries and the ones remembered by the machine's other hubs.
// The caller names those hubs' Bolt checkouts.
// The grid holds as many zones as they are, so a placement keeps another hub's windows on a shared desktop tiled.
// The zones are spread over the fewest rows, and no zone is smaller than the smallest tile.
// A desktop whose next window would need a smaller zone is full and never a target.
// A placement rearranges the target desktop's windows,
// and those of the desktops it moves windows past capacity to or from.
//
// Windows can reach a desktop with no placement, and put more on it than its grid takes.
// The hub's windows past a desktop's capacity are moved to the first later desktops with room.
// Desktops are created after the last one when none has room.
// A placement that put its window in a grid makes that move once the window is placed.
// A retile and a watch's regrid make it before they build their own grids.
// A window moved so keeps its home and order key.
// Another hub's windows, and those whose placement runs or whose worktree's mode is off or cannot be read, never move.
//
// A placement records its window, waits for it to appear, and then waits for its parent window's place.
// A parent with no entry in the places file is waited for only briefly.
// A parent whose window was never placed never gets one.
// A parent wait that gives up logs why, and the window is then counted from a stand-in anchor:
// the desktop KWin shows the parent's window on, else the parent's home.
// Failing both, the window starts at the first desktop that is home to a counted window of the hub.
// The mode takes no step from it.
// Only an open window the next mode placed counts.
// The prime's window, a window under another mode, and a closed window or one off its home do not.
// Failing that too, the mode counts from the current desktop.
// A parent with no entry is known by the title its window opens with, when exactly one Konsole window bears it.
// A shell that retitles the window hides it so.
// Each plan is logged with its anchor, where the anchor came from, the desktop it chose and why.
// It then takes the placement lock, kwinplace.lock beside the script lock.
// Under that lock it queries, plans, applies and records.
// A placement that fails because the window did not appear or a lock stayed taken is tried again a few times.
// A process holding the placement lock takes the script lock inside it for each run, never the other way round.
// Both waits happen outside the placement lock, so a placement never holds it while waiting on another.
// Every way a placement ends settles its window's entry, unless a newer window of the worktree has taken it.
// A placement that did not move the window into a grid runs the caller's command afterwards, unless a cancel ended it.
// One that moved it there runs none, since the command may move the window off that desktop.
//
// A placement runs in a detached process of its own, which Spawn starts,
// so the verb that opened the window returns at once.
// A window it put in a grid and recorded there is then watched by another detached process.
// SpawnWatch starts that process as the hub's own.
// It starts it through an intermediate that exits at once.
// Once the window's process ends, the watch builds again, under the placement lock, the grid of the desktop it left.
// A watch whose worktree's entry has taken a newer window builds that of the desktop the window was placed on.
// That grid has one zone to each window of the hub still there, and one to each window another hub remembers there.
// A watch's regrid that fails because a lock stayed taken is tried again a few times.
//
// A retile, run by hand, puts the hub's open windows back on their home desktops under the same placement lock.
// It rebuilds each home desktop's grid with the hub's windows homed there first, in order-key order.
// The other windows on that desktop that the hub or another hub of the machine remembers follow as they stand,
// and a window no hub remembers takes no zone.
// A desktop whose grid already stands so is left untouched.
// It does not take a window home while its placement runs or when its worktree's mode is off or cannot be read.
// Nor does it take one that is minimized, has no home that is still a desktop, or whose home has no zone left for it.
// Such a window stays where it is unless it is moved off a desktop over its capacity.
// A window that did not get to its home may still sit on a desktop whose grid was built.
// It is put back into that grid while the grid has a zone for it.
// It changes no home and no order key.
// So it does not take back a window moved by hand that a later placement rehomed.
package kwinplace
