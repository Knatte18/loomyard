// tentermount_test.go covers `lym tenter`: the tenter module's own command under the lym root.

package main

import (
	"bytes"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTenterMount_RunsAsTentersOwnBinary pins that `lym tenter` prints tenter's own line under the mount's name.
// It exits with tenter's own usage status and writes no JSON envelope, a root flag before the mount included.
// run() rewrites package-global cobra state in newRoot, so neither the test nor its rows run in parallel.
func TestTenterMount_RunsAsTentersOwnBinary(t *testing.T) {
	tiergate.Require(t, 0)
	const usage = "usage: lym tenter run [--set <name>=<value>]... [--] [<program> [<args>]]"
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"NoVerb", []string{"tenter"}, "lym tenter: no verb given; " + usage + "\n"},
		{"UnknownVerbAfterARootFlag", []string{"-v", "tenter", "bogus"}, `lym tenter: unknown verb "bogus"; ` + usage + "\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr)
			if code != 125 {
				t.Errorf("run(%q) = %d; want 125", tt.args, code)
			}
			if stdout.String() != "" {
				t.Errorf("run(%q) stdout = %q; want none", tt.args, stdout.String())
			}
			if stderr.String() != tt.want {
				t.Errorf("run(%q) stderr = %q; want %q", tt.args, stderr.String(), tt.want)
			}
		})
	}
}
