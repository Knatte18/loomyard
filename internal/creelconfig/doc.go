// doc.go carries the package godoc for creelconfig.

// Package creelconfig owns the hub-wide creel.yaml.
// It names which other hubs' orch this hub obeys and which hubs it owns as sandboxes.
//
// creel.trusted_hubs lists the trusted hubs by repository name, owner/repo.
// Each name is read from the hub's origin remote.
// The key is classified guard, since it grants authority over this hub's agents.
// A worktree's local override therefore cannot set it.
//
// creel.sandbox_hubs lists, by shortname, the hubs of the machine this hub owns as sandboxes.
// This hub's run sessions may write their hub-wide config, bar creel.yaml, and create tasks on their boards.
// They may also set a task's profile there.
// They may release a draft task, change a run status and reopen a done task or project there too.
// They may also pause, resume and revive any of their runs, or the whole hub.
// They may do none of these on another hub.
// A dev build made in this hub brings up, and writes the hub-wide files of, the listed hubs,
// and no other hub but its worktree's harden sandboxes.
// The key is classified guard, since it grants this hub's agents authority over those hubs.
// KeyName renders a key in full.
//
// LoadConfig degrades to the template when the hub holds no creel.yaml, so a hub with no file trusts no hub.
// The module sits apart from the creel engine,
// so that registering its template does not make the engine import the registry's dependencies.
// LoadConfig never resolves cwd itself: the caller hands it the directories.
package creelconfig
