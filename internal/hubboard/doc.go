// Package hubboard opens the board of a hub from a resolved worktree layout, and builds the board config for it.
// It loads the hub's `board` module,
// and it sets the seams that answer from the layout and from the other hubs of the machine.
//
// OpenSession opens the board for what a person or an agent asks for.
// It names the calling session and sets the seams that judge that session's writes.
// SessionConfig gives the same config to a caller that needs the config itself or opens the board from it.
// Config names no session, so a write under it is the operator's.
// OpenFiling opens the board for what a run itself files, and names no session.
// A caller never sets a session's name on a config itself, since the board would then lack the session's other checks.
package hubboard
