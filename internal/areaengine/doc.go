// doc.go documents the areaengine package.

// Package areaengine names a hub's closed area and tells whether a process is inside one.
//
// A hub's area is keyed by its hub key, the tmux server name reed derives from the hub's canonical path.
// The area is on while the hub's area file, `area-<hub key>.yaml` in the user's lym config directory, exists.
// Every scope of an area is named with the hub key.
// The supervisor's is `lym-area-<hub key>.scope`.
// Each scope made for the area is `lym-area-<hub key>-<kind>-<pid>.scope`, `<kind>` being `pane`, `run` or `attach`.
// A scope belongs to a hub's area only when its whole name has one of those forms,
// so a hub never counts another hub's scope whose key its own key extends.
//
// The inside test reads two files of `/proc` and no supervisor record:
// a process is inside a hub's area when both of these hold:
// its `Seccomp_filters` count is one or more;
// its cgroup is a scope of that hub's area, read with a trailing ` (deleted)` removed.
// lym applies the test to its own pid to learn whether it runs inside an area, and the area's hub key;
// creel applies it to a peer that connects to a hub's daemon.
//
// Bound: the package reads no area file's content and starts no area; it only names them and reads `/proc`.
package areaengine
