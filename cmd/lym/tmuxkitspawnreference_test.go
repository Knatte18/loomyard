// tmuxkitspawnreference_test.go tests `tmuxkitSpawnReference`, the spawn matcher defined in tmuxkitspawn_test.go.
// This file names no tmux spawn, so the tier purity scan never flags it.

package main

import "testing"

import "github.com/Knatte18/loomyard/internal/testkit/tiergate"

//testtiming:keep pins the tmux-spawn definition the TestTierPurity_UntaggedTestsSpawnNothing guard uses: every tmuxkit export and the test main kit's server kill spawn, its entry point, its probes and file-name mentions do not
func TestTmuxkitSpawnReference(t *testing.T) {
	tiergate.Require(t, 0)
	// The sample references are assembled at run time so this file's own source carries none.
	pkg := "tmux" + "kit."
	kit := "test" + "main."
	tests := []struct {
		name    string
		content string
		want    string
		found   bool
	}{
		{"spawning export", "k := " + pkg + "Socket(t, tmux)", pkg + "Socket", true},
		{"test main entry point only", "os.Exit(" + kit + "Main(m))", "", false},
		{"test main probe", "for _, pid := range " + kit + "Pids() {", "", false},
		{"test main server kill", kit + "KillServer(tmux, key)", kit + "KillServer", true},
		{"entry point then spawn", kit + "Main(m)\n" + pkg + "Socket(t, tmux)", pkg + "Socket", true},
		{"file name mention", "see " + pkg + "go for details", "", false},
		{"no mention", "package p", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := tmuxkitSpawnReference(tt.content)
			if got != tt.want || found != tt.found {
				t.Errorf("tmuxkitSpawnReference(%q) = %q, %v; want %q, %v", tt.content, got, found, tt.want, tt.found)
			}
		})
	}
}
