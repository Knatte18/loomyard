// reinterpret_test.go covers FlagCodeAutoAccept over hub loom.yaml bytes.
// It also covers the flags of loom.raddle.auto_approve and motif.discussion.interactive over a hub file and local files.

package loomengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestFlagEveryLevelSettings pins which files FlagRaddleAutoApprove and FlagDiscussionInteractive flag.
// A hub file or a told worktree's local file that sets the key to true is flagged, naming the key.
// A local file's flag also names its path.
// A false, an unset key and an absent hub file are not flagged, and the hub file's bytes come back unchanged.
func TestFlagEveryLevelSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	flags := []struct {
		name   string
		module string
		flag   func([]byte, []configengine.HubWorktree) ([]byte, []string, []string, error)
		// setting holds the YAML of the key set to value, and the dotted key a flag line names.
		setting func(value string) string
		key     string
	}{
		{"RaddleAutoApprove", loomengine.LoomModule, loomengine.FlagRaddleAutoApprove,
			func(value string) string { return "raddle:\n  auto_approve: " + value + "\n" }, "raddle.auto_approve"},
		{"DiscussionInteractive", loomengine.MotifModule, loomengine.FlagDiscussionInteractive,
			func(value string) string { return "discussion:\n  interactive: " + value + "\n" }, "discussion.interactive"},
	}
	tests := []struct {
		name string
		// hub is the hub file's value of the key: "true", "false", or "" for a file that sets none.
		hub    string
		absent bool
		// local is the local file's value of the key, "" for no local file.
		local       string
		wantFlagged int
		wantLocal   bool
	}{
		{name: "HubTrue", hub: "true", wantFlagged: 1},
		{name: "HubFalse", hub: "false"},
		{name: "HubUnset"},
		{name: "AbsentHubFile", absent: true},
		{name: "LocalTrue", hub: "false", local: "true", wantFlagged: 1, wantLocal: true},
		{name: "LocalFalse", hub: "false", local: "false"},
	}
	for _, flag := range flags {
		for _, tt := range tests {
			t.Run(flag.name+"_"+tt.name, func(t *testing.T) {
				t.Parallel()
				var existing []byte
				if !tt.absent {
					existing = []byte("# tuned for this hub\n")
					if tt.hub != "" {
						existing = []byte(flag.setting(tt.hub))
					}
				}
				var worktrees []configengine.HubWorktree
				localPath := ""
				if tt.local != "" {
					anchor := t.TempDir()
					localPath = configengine.LocalFile(anchor, flag.module)
					if err := os.MkdirAll(filepath.Dir(localPath), 0o755); err != nil {
						t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(localPath), err)
					}
					if err := os.WriteFile(localPath, []byte(flag.setting(tt.local)), 0o644); err != nil {
						t.Fatalf("WriteFile(%q) = %v; want nil", localPath, err)
					}
					worktrees = []configengine.HubWorktree{{Name: "task-a", Anchor: anchor}}
				}

				rewritten, rewrote, flagged, err := flag.flag(existing, worktrees)

				if err != nil {
					t.Fatalf("%s(%q): %v", flag.name, existing, err)
				}
				if string(rewritten) != string(existing) || len(rewrote) != 0 {
					t.Errorf("%s(%q) = rewritten %q, rewrote %q; want the input unchanged and nothing rewritten", flag.name, existing, rewritten, rewrote)
				}
				if len(flagged) != tt.wantFlagged {
					t.Fatalf("%s(%q) flagged = %q; want %d lines", flag.name, existing, flagged, tt.wantFlagged)
				}
				for _, line := range flagged {
					if !strings.Contains(line, flag.key) || tt.wantLocal && !strings.Contains(line, localPath) {
						t.Errorf("%s(%q) flagged line = %q; want it to name %q and, for a local file, %q", flag.name, existing, line, flag.key, localPath)
					}
				}
			})
		}
	}
}

// TestFlagCodeAutoAccept pins the outcomes of the check.
// A file that sets loom.code.auto_accept to true is flagged with the way forward and left unchanged.
// A file that sets none, and an absent file, are flagged too, since they take the template default of true.
// A file that sets it to false is neither changed nor flagged.
// A file that is no mapping, or sets a value that is no bool, fails.
func TestFlagCodeAutoAccept(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const wayForward = "escalates to the run's parent with cause budget"
	tests := []struct {
		name  string
		input string
		// absent passes nil bytes, as the walk does for a hub with no loom.yaml.
		absent      bool
		wantFlagged bool
		wantError   bool
	}{
		{name: "SetOn", input: "model: sonnet\ncode: {auto_accept: true}\n", wantFlagged: true},
		{name: "SetOff", input: "code: {auto_accept: false}\n"},
		{name: "AreaWithoutTheKey", input: "code: {max_bounces: 2}\n", wantFlagged: true},
		{name: "OtherKeysOnly", input: "model: sonnet\n", wantFlagged: true},
		{name: "HeaderOnly", input: "# tuned for this hub\n", wantFlagged: true},
		{name: "AbsentFile", absent: true, wantFlagged: true},
		{name: "NotABool", input: "code: {auto_accept: maybe}\n", wantError: true},
		{name: "NotAMapping", input: "- a\n- b\n", wantError: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var existing []byte
			if !tt.absent {
				existing = []byte(tt.input)
			}
			rewritten, rewrote, flagged, err := loomengine.FlagCodeAutoAccept(existing, nil)
			if tt.wantError {
				if err == nil {
					t.Errorf("FlagCodeAutoAccept(%q) = nil error; want a parse error", tt.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("FlagCodeAutoAccept(%q): %v", tt.input, err)
			}
			if string(rewritten) != tt.input {
				t.Errorf("FlagCodeAutoAccept(%q) rewritten = %q; want the input unchanged", tt.input, rewritten)
			}
			if len(rewrote) != 0 {
				t.Errorf("FlagCodeAutoAccept(%q) rewrote = %v; want none", tt.input, rewrote)
			}
			switch {
			case tt.wantFlagged && (len(flagged) != 1 || !strings.Contains(flagged[0], wayForward)):
				t.Errorf("FlagCodeAutoAccept(%q) flagged = %v; want one line naming %q", tt.input, flagged, wayForward)
			case !tt.wantFlagged && len(flagged) != 0:
				t.Errorf("FlagCodeAutoAccept(%q) flagged = %v; want none", tt.input, flagged)
			}
		})
	}
}
