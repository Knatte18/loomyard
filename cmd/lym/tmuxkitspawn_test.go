// tmuxkitspawn_test.go holds the one definition of a tmux spawn, a reference to which marks a file as spawning.
// This file names no export that the definition matches, so it never trips the scan.
// It carries no build tag, so the guards of every tier that read it compile it.

package main

import "regexp"

// tmuxSpawnReference matches a tmuxkit-qualified exported identifier or the test main kit's server kill.
// Every exported tmuxkit identifier starts tmux servers or serves the code that does.
// The test main kit's KillServer kills one, so it is a spawn too.
// The test main kit's other exports, its entry point and its /proc probes among them, start no server.
// Matching on an exported identifier keeps a file-name mention such as tmuxkit.go out of the rule.
var tmuxSpawnReference = regexp.MustCompile(`tmuxkit\.[A-Z][A-Za-z0-9_]*|testmain\.KillServer\b`)

// tmuxkitSpawnReference reports whether content references an export that starts or kills tmux servers.
// It returns the first such reference as written.
func tmuxkitSpawnReference(content string) (string, bool) {
	ref := tmuxSpawnReference.FindString(content)
	return ref, ref != ""
}
