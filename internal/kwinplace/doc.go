// Package kwinplace places a terminal window on a KDE Plasma desktop, and puts a hub's windows back in their places.
// It owns the placement flow, the retile and the KWin and kscreen boundary.
//
// A window is placed only when the environment of the process that opens it passes the pre-launch checks.
// Session.OpenWindow runs the checks first, on the session that ThisSession returns.
// A window that fails a check opens as it would without placement, and the reason is logged.
//
// Every script run holds a per-user script lock from before its load until the run ends,
// so no two runs of this package overlap.
// The next run unloads a script that a killed run left loaded.
// The arm script alone stays loaded after its run ends, until its window shows.
//
// The package never builds, splits or changes a desktop's tiling, and never creates a desktop.
// The operator sets each desktop's tiling in KWin.
// A desktop's tiles are the leaves of its root tile, or the root tile alone when it is not split.
// A tile is free when it holds no open window that is not minimized, whether or not the hub opened it.
// Nor may an open window that is not minimized and that no tile holds stand over more than half of it.
// Such a window counts when it is on the tile's desktop and the tiling output; one on every desktop is on each.
// KWin may stop holding a window in a tile when its desktop's tiling changes,
// and the window still covers that tile.
// The windows a placement or retile is about to put into tiles cover no tile.
// A window that a retile finds no tile for covers tiles for every other window.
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
// When KWin gives the desktops new ids, as it may across a reboot, the home is found by its name,
// else by its position, and every placement records the ids, names and positions KWin reports.
//
// The planner is pure.
// From a snapshot, the remembered places and the mode, it chooses the desktop and the tile there.
// A window goes back to its home desktop.
// One without a home is counted from the desktop of its parent orch's window, never from the active desktop.
// The parent orch is the hub's orch for a task of the hub's root, and a beam's orch for that beam's tasks.
// The prime's own window has no parent and counts from the current desktop.
// A home that is no longer a desktop is forgotten once the window is placed.
// A window with no home among the desktops takes the desktop its placement started at as its home.
// It does so also when that desktop was full and passed the window on to a later one.
// A window whose mode is off takes the desktop it opened on.
// A window takes none when it is untiled on the full desktop it started at, or when its placement failed.
// Nor does it take one when it was left where it opened for want of its parent orch's window.
// A window's own placement never changes a home it has, also when the window passed that home because it was full.
// A window that its full home passed on awaits a free tile there.
//
// The parent orch's window is found from its terminal session, whoever opened it and whatever its title reads.
// The desktop the window stands on at the time is the one that counts.
// The window is left where it opens when no window of the parent orch's session is found.
// The log then says why.
//
// The desktop is chosen before the window is launched,
// so a window the arm script puts on its planned desktop never shows on another one first.
// The plan reads the places file, the parent orch's window and each desktop's free tiles as they stand.
// As KWin adds the new Konsole window, it is set onto its planned desktop and output.
// The focus stays with the window that held it, even when KWin activates the new one.
// Every window gets the arm script, one with no planned desktop included.
// A window whose plan or script load fails is moved only once it shows, and the log names why.
// The placement that follows the launch plans again under the placement lock and snaps the window into its tile.
// It unloads the arm script once the window shows, should the script still be loaded.
//
// A placement records its window and waits for it to appear.
// Placements of every hub of a user take their turn, under a placement lock.
// A placement is tried again a few times while its window has not appeared or a lock is taken.
// A process holding the placement lock takes the script lock inside it for each run, never the other way round.
// The wait for the window happens outside the placement lock, so a placement never holds it while waiting on another.
// Every way a placement ends settles its window's entry, unless a newer window of the worktree has taken it.
// A window the placement does not move gets the step given to NewFlow, unless its context ended.
// A moved window gets none, since the step may move it off its desktop.
//
// Spawn starts a placement in a detached process, so opening the window does not wait for it.
// Once a placement ends, nothing watches its window.
// Two methods that a caller runs now and then stand in for a watch.
//
// Flow.RecordMovedHomes records where the hub's windows stand.
// It records a window that stands in a tile of another desktop than its home as homed there,
// so the next placement or retile puts it back where the operator moved it.
// It finds each window through its session's terminal clients.
// While the window an entry names is open, it takes no other window for that entry.
// It holds the placement lock while it queries and writes, and it moves no window.
// A window keeps its home while its placement runs or it is minimized.
// It keeps it too while its worktree's mode is off or cannot be read.
// So does one on several desktops or on all, on another screen or in no tile.
// So does one that stands where it was last placed or seen, while its home is still a desktop,
// so a window put past its full home keeps that home.
//
// Flow.ReturnToFreedHomes puts the windows that await their home into free tiles there, under the placement lock.
// It moves no other window, so one the operator moved by hand is never moved back.
// A window that holds the focus stays, since its move would hand the focus to another window.
//
// A retile puts the hub's open windows back on their home desktops, under the same placement lock.
// A window already in a tile of its home stays in it.
// The others homed on a desktop take its free tiles in order-key order while there are free tiles.
// A window takes the tile it stands over ahead of an earlier key when no other is left for it.
// It does not take a window home while its placement runs or when its worktree's mode is off or cannot be read.
// Nor does it take one that is minimized, has no home that is still a desktop, or whose home has no free tile left.
// It then puts each of the hub's untiled windows into the first free tile of the desktop it sits on or a later one,
// and a window stays where it is when none of those has one.
// Such a window counts when its placement has finished and its worktree's mode is read and is not off.
// A window it takes off its full home that way awaits a free tile there.
// Such a retile changes no order key, and only the hub's own windows move.
//
// A retile to a named desktop first makes that desktop the home of the hub's open windows.
// The windows new to that desktop are ordered after those already homed there.
// It then puts them into its free tiles as any retile does, and seats no other untiled window.
// A window left without a tile there stays where it is until a later retile.
// One that already awaited that desktop still awaits it, and is taken there once a tile is free.
// A window whose placement runs, that is minimized, or whose mode is off or cannot be read keeps its home and its place.
package kwinplace
