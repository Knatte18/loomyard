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
// The one script that outlives its run is the arm script, which the run stops recording once it reports that it waits.
//
// The package never builds, splits or changes a desktop's tiling, and never creates a desktop.
// The operator sets each desktop's tiling in KWin.
// A desktop's tiles are the leaves of its root tile, or the root tile alone when it is not split.
// A tile is free when it holds no open window that is not minimized, whoever's the window is.
// A window goes into the first free tile, in reading order, of the tiling that stands on its target desktop.
// A desktop with no free tile is full, and the window passes on to the next desktop.
// When every desktop from the window's start on is full, the window goes untiled onto the last desktop,
// so the operator sees that the desktops are full and can change a tiling.
// A window that closes leaves its tile free for the next window, and no window moves to fill it.
//
// Where each worktree's window belongs is remembered in one places file per hub, a never-tracked cache.
// Every write is one locked read-modify-write, so concurrent placements keep each other's entries.
// An absent or undecodable file reads as empty, and the next write replaces an undecodable one.
// A home is remembered by its desktop's id, name and position.
// When KWin gives the desktops new ids, as it may across a reboot, the home is found by its name, else by its position,
// and every placement records the ids, names and positions its query shows.
//
// The planner is pure.
// From a snapshot, the remembered places and the mode, it chooses the desktop and the tile there.
// A window goes back to its home desktop; one without a home is counted from its parent window's desktop.
// A home that is no longer a desktop is forgotten once the window is placed.
// The window takes the desktop it lands on as its home.
// It takes none when it was placed on a stand-in anchor, passed its full home, or went untiled onto the last desktop.
//
// The desktop is chosen before the window is launched, so the window never shows on the active desktop first.
// The opener asks for that plan from the places file, the parent's place and each desktop's free tiles as they stand,
// and loads a script that waits on KWin's windowAdded signal.
// The script finds the new Konsole window by its title, sets its desktop and output as KWin adds it, and unloads itself.
// A window that counts from a parent with no place yet is held back briefly for that place.
// When it is still not known, the window counts from the stand-in anchor the placement would fall back to.
// A window whose plan or script load fails is moved only once it shows, and the log names why.
// The placement that follows the launch plans again under the placement lock and snaps the window into its tile.
// It unloads the arm script once the window shows, should the script still be loaded.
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
// Each plan is logged with its mode, its anchor, the desktop it chose and why.
// The log also names the key and place that set the mode, and where the anchor came from.
// A window under the off mode logs that too, before its launch and once it shows.
// A window left where it opened therefore says why.
// It then takes the placement lock, kwinplace.lock beside the script lock.
// Under that lock it queries, plans, applies and records.
// A placement that fails because the window did not appear or a lock stayed taken is tried again a few times.
// A process holding the placement lock takes the script lock inside it for each run, never the other way round.
// Both waits happen outside the placement lock, so a placement never holds it while waiting on another.
// Every way a placement ends settles its window's entry, unless a newer window of the worktree has taken it.
// A placement that did not move the window runs the caller's command afterwards, unless a cancel ended it.
// One that moved it runs none, since the command may move the window off that desktop.
//
// A placement runs in a detached process of its own, which Spawn starts,
// so the verb that opened the window returns at once.
// Nothing watches a placed window once its placement ends.
//
// A retile, run by hand, puts the hub's open windows back on their home desktops under the same placement lock.
// A window already in a tile of its home stays in it.
// The others homed on a desktop take its free tiles in order-key order while there are free tiles.
// It does not take a window home while its placement runs or when its worktree's mode is off or cannot be read.
// Nor does it take one that is minimized, has no home that is still a desktop, or whose home has no free tile left.
// It then puts each of the hub's untiled windows into the first free tile of the desktop it sits on or a later one,
// and a window stays where it is when none of those has one.
// Such a window counts when its placement has finished and its worktree's mode is read and is not off.
// A retile changes no order key, and only the hub's own windows move.
package kwinplace
