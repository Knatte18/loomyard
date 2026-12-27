// scrub.go declares what of a Claude session's environment a process spawned beside it must not inherit:
// environment keys and PATH entries.

package claudeengine

import (
	"path/filepath"
	"strings"
)

// rmGuardDirName names the folder of Claude Code's config directory that holds each session's `rm` stand-in.
const rmGuardDirName = "rm-guard"

// ScrubbedEnv returns the environment keys Claude Code injects into its own process, or a launch sets for one account:
// the exact names and the key prefixes.
// A server spawned from inside a Claude session that kept them would hand every child a stale session identity.
// One spawned from a pane on one account would hand its config directory to a pane with no export.
func ScrubbedEnv() (names []string, prefixes []string) {
	return []string{"CLAUDECODE", claudeConfigDirEnv}, []string{"CLAUDE_CODE_"}
}

// IsSessionPathDir reports whether dir, an entry of PATH, is one Claude Code adds for its own session:
// an `rm-guard` folder, or a folder right under one whose name is all hexadecimal digits.
// It goes by those names whatever config directory holds them, since a session may run on any account's.
func IsSessionPathDir(dir string) bool {
	dir = filepath.Clean(dir)
	name := filepath.Base(dir)
	if name == rmGuardDirName {
		return true
	}
	return filepath.Base(filepath.Dir(dir)) == rmGuardDirName && strings.Trim(name, "0123456789abcdefABCDEF") == ""
}
