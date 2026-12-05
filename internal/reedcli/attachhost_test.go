// attachhost_test.go pins the host form of the `attach` reed verb against a hub that is an area hub.
// Every case is refused before the worktree is entered, so no test changes the working directory.

package reedcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAttachHostForm_RefusesBeforeReadingAnythingUnderTheHub(t *testing.T) {
	tiergate.Require(t, 0)
	// t.Setenv places the user's lym config directory, which holds the hub's area file.

	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hub := filepath.Join(base, "hub-LYMHUB")
	linked := filepath.Join(base, "linked")
	stateDir := filepath.Join(base, "state")
	configHome := filepath.Join(base, "config")
	marker := filepath.Join(base, "tmux-ran")
	script := filepath.Join(base, "tmux.sh")
	for _, dir := range []string{hub, linked, stateDir, filepath.Dir(configengine.ConfigFile(linked, "reed")), filepath.Join(configHome, "lym")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configengine.ConfigFile(linked, "reed"), []byte("tmux: "+script+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linked, filepath.Join(hub, "wt")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", configHome)
	areaFile := areaengine.AreaFilePath(filepath.Join(configHome, "lym"), areaengine.HubKey(hub))
	if err := areaengine.WriteFile(areaFile, areaengine.File{Shortname: "hub"}); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		args []string
		want string
	}{
		{"HubKeyOfAnotherHub", []string{"--hub", hub, "--hub-key", areaengine.HubKey(base), "--worktree", "wt"}, "is not the key of the hub"},
		{"WorktreeThatIsASymbolicLink", []string{"--hub", hub, "--hub-key", areaengine.HubKey(hub), "--worktree", "wt"}, "wt"},
		{"HubThatIsNotCleanOrAbsolute", []string{"--hub", "hub/../hub", "--hub-key", areaengine.HubKey(hub), "--worktree", "wt"}, "absolute clean path"},
		{"PartialFlags", []string{"--hub", hub}, "together"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			exitCode := clihelp.ExecuteIn(Command(), stateDir, &out, append([]string{"attach"}, tt.args...))
			if exitCode == 0 {
				t.Fatalf("attach %v exited 0; want a refusal, output: %s", tt.args, out.String())
			}
			if got := envelope.Decode(t, out.String()).Error; !strings.Contains(got, tt.want) {
				t.Errorf("attach %v error = %q; want it to hold %q", tt.args, got, tt.want)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Errorf("stat the tmux script's marker = %v; want it absent, since the script must never run", err)
			}
		})
	}
}
