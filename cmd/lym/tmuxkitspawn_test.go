// tmuxkitspawn_test.go holds the one definition of a tmux spawn used by the Test Tier Purity scan.
// Every exported tmuxkit identifier starts tmux servers or serves the code that does.
// The test main kit's KillServer kills one, so it is a spawn too.
// A reference to any of them marks a file as spawning.
// The test main kit's other exports, its entry point and its /proc probes among them, start no server.
// Matching on an exported identifier keeps a file-name mention such as tmuxkit.go out of the rule.
// This file names no such export, so it never trips the scan.
// It carries no build tag, so the guards of every tier that read it compile it.

package main

import "regexp"

// tmuxSpawnReference matches a tmuxkit-qualified exported identifier or the test main kit's server kill.
var tmuxSpawnReference = regexp.MustCompile(`tmuxkit\.[A-Z][A-Za-z0-9_]*|testmain\.KillServer\b`)

// tmuxkitSpawnReference reports whether content references an export that starts or kills tmux servers.
// It returns the first such reference as written.
func tmuxkitSpawnReference(content string) (string, bool) {
	ref := tmuxSpawnReference.FindString(content)
	return ref, ref != ""
}
