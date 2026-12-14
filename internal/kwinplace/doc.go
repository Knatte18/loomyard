// doc.go carries the package-level doc comment for internal/kwinplace.

// Package kwinplace places a terminal window on a KDE Plasma desktop, and puts a hub's windows back in their places.
// It owns the KWin and kscreen boundary, the placement flow and the retile.
//
// It reaches KWin only by loading a generated script through qdbus6.
// A script returns nothing to its caller, so each script logs marker lines carrying a run id, ending with an end marker.
// With the end marker it sends the whole report over the session bus to the running process.
// That process exports the method the script calls on a connection it opens for the run.
// The package takes the report from there or from the user journal of the plasma-kwin_wayland.service unit.
// It takes it from whichever holds the end marker first.
// The journal is the only channel left when the connection cannot be opened.
// journald files the messages of a user whose UID it counts as a container's in the system journal.
// SSSD may map a domain user to such a UID, and that user cannot read the system journal.
// Such a user's run with no bus connection fails at once and names that cause.
//
// A window is placed only when the environment of the process that opens it passes the pre-launch checks.
// A caller opens a window through Session.OpenWindow over ThisSession, which runs the checks first.
// A window that passes them opens in a process of its own; one that fails a check opens as it would without placement.
//
// Every script run holds a per-user script lock from before its load until its script has left KWin,
// so no two runs of this package overlap.
// A run records its plugin name beside the lock, and the next one unloads what a killed run left behind.
// A run reads the unit's journal lines from just before its load until its end marker shows on either channel.
// The one script that outlives its run is the arm script, which the run stops recording once it reports that it waits.
//
// The package never builds, splits or changes a desktop's tiling, and never creates a desktop.
// The operator sets each desktop's tiling in KWin.
// A desktop's tiles are the leaves of its root tile, or the root tile alone when it is not split.
// A tile is free when it holds no open window that is not minimized, whoever's the window is.
// Nor may an open window that is not minimized and that no tile holds stand over more than half of it.
// Such a window counts when it is on the tile's desktop and the tiling output; one on every desktop is on each.
// KWin may stop holding a window in a tile when its desktop's tiling changes, and the window still covers that tile.
// The windows a placement or retile is about to put into tiles cover no tile.
// A retile finding no tile for one of them plans again, with that window covering tiles for every window but itself.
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
// A window goes back to its home desktop.
// One without a home is counted from the desktop of its parent orch's window, never from the active desktop.
// The parent orch is the hub's orch for a task of the hub's root, and a beam's orch for that beam's tasks.
// The prime's own window has no parent and counts from the current desktop.
// A home that is no longer a desktop is forgotten once the window is placed.
// The window takes the desktop it lands on as its home.
// It takes none when it passed its full home, went untiled onto the last desktop, or was left where it opened.
//
// The parent orch's window is found through the process tree, not through the places file or a title.
// tmux lists the clients attached to the orch's session.
// The terminal window that shows a client is the one KWin reports for the nearest process up the client's ancestor chain.
// It is found whoever opened it, whatever its title reads, and on the desktop it stands on at the time.
// The window is left where it opens when no client is attached or KWin shows no window up any client's chain.
// The log then says why.
//
// The desktop is chosen before the window is launched, so the window never shows on the active desktop first.
// The opener plans it from the places file, the parent orch's window and each desktop's free tiles as they stand.
// It then loads a script that waits on KWin's windowAdded signal.
// The script finds the new Konsole window by its title, sets its desktop and output as KWin adds it, and unloads itself.
// A window never takes the focus: should KWin activate it, the script hands the focus back to the window that held it.
// The script is loaded for every window for that reason, one with no planned desktop included.
// A window whose plan or script load fails is moved only once it shows, and the log names why.
// The placement that follows the launch plans again under the placement lock and snaps the window into its tile.
// It unloads the arm script once the window shows, should the script still be loaded.
//
// A placement records its window and waits for it to appear.
// Each plan is logged with its mode, its anchor, the desktop it chose and why.
// The log also names the key and place that set the mode, and where the anchor came from.
// A window under the off mode logs that too, before its launch and once it shows.
// A window left where it opened therefore says why.
// It then takes the placement lock, kwinplace.lock beside the script lock.
// Under that lock it queries, plans, applies and records.
// A placement that moved its window logs the desktop, output and tile KWin then reports it in, beside the planned ones.
// A placement that fails because the window did not appear or a lock stayed taken is tried again a few times.
// A process holding the placement lock takes the script lock inside it for each run, never the other way round.
// The wait for the window happens outside the placement lock, so a placement never holds it while waiting on another.
// Every way a placement ends settles its window's entry, unless a newer window of the worktree has taken it.
// A placement that did not move the window runs the caller's command afterwards, unless a cancel ended it.
// One that moved it runs none, since the command may move the window off that desktop.
//
// A placement runs in a detached process of its own, which Spawn starts,
// so the verb that opened the window returns at once.
// Nothing watches a placed window once its placement ends, but a read on a timer records where the hub's windows stand.
// It records a window that stands in a tile of another desktop than its home as homed there,
// so the next placement or retile puts it back where the operator moved it.
// It finds each window through its session's terminal clients, as a placement finds its parent orch's window.
// While the window an entry names is open, it takes no other window for that entry.
// It holds the placement lock while it queries and writes, and it moves no window.
// A window keeps its home while its placement runs or it is minimized.
// It keeps it too while its worktree's mode is off or cannot be read.
// So does one on several desktops or on all, on another screen or in no tile.
// So does one that stands where it was last placed or seen, so a window put past its full home keeps that home.
//
// A retile, run by hand, puts the hub's open windows back on their home desktops under the same placement lock.
// A window already in a tile of its home stays in it.
// The others homed on a desktop take its free tiles in order-key order while there are free tiles.
// A window takes the tile it stands over ahead of an earlier key when no other is left for it.
// It does not take a window home while its placement runs or when its worktree's mode is off or cannot be read.
// Nor does it take one that is minimized, has no home that is still a desktop, or whose home has no free tile left.
// It then puts each of the hub's untiled windows into the first free tile of the desktop it sits on or a later one,
// and a window stays where it is when none of those has one.
// Such a window counts when its placement has finished and its worktree's mode is read and is not off.
// A retile changes no order key, and only the hub's own windows move.
package kwinplace
