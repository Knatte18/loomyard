// Package tenting holds what lym knows of tenter, the confinement the lym binary runs as its `lym tenter` verb.
// It names that verb and the variables that mark a process inside a tent.
// It tells whether this process carries the mark.
// It tells whether a checkout belongs to the code store of the tented session this process runs in.
// It reads a stored pane line that starts a program inside tenter back to the line it runs.
// It drops the line tenter prints at every start for a read-only path the policy expects may be absent.
package tenting

import "os"

// Program names tenter, and is the verb under which the lym binary runs tenter's command, as in `lym tenter run`.
const Program = "tenter"

// HostCommand is the name of the lym command, under which tenter's command is mounted.
// tenter opens each line it prints with its command's path, HostCommand then Program.
const HostCommand = "lym"

// ConfigDirEnv is the environment variable that names the directory tenter reads its policy from.
const ConfigDirEnv = "TENTER_CONFIG_DIR"

// InsideEnv is the environment variable that marks a process inside a tent, with any value but the empty one.
// lym sets it for no session, and tenter marks no process it confines, so a tent carries it only when its policy sets it.
const InsideEnv = "LYM_TENTED"

// Inside reports whether this process carries the mark of a tent.
// Every process a marked process starts inherits the mark, unless it clears it.
func Inside() bool {
	return os.Getenv(InsideEnv) != ""
}
