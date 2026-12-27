// Package hubboard builds the board config of a hub from a resolved worktree layout.
// It loads the hub's `board` module,
// and it sets the seams that answer from the layout and from the other hubs of the machine.
// SessionConfig also names the calling session and sets the seams that judge that session's writes.
package hubboard
