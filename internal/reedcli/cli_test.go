// cli_test.go covers the reed command's flag refusals and where its verbs refuse the directory they run from.
// No test here needs a live tmux session;
// config resolution against a real fixture hub is tested in cli_integration_test.go.

package reedcli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCommand_Watchdog_RefusesBadHubPath(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		args []string
		// nonGitDir runs the verb from a directory outside any git repository.
		nonGitDir bool
	}{
		{name: "absent", args: []string{"watchdog", "--tmux", "/usr/bin/tmux"}},
		{name: "relative", args: []string{"watchdog", "--hub-path", "relative/path", "--tmux", "/usr/bin/tmux"}},
		{name: "absent from a non-git directory", args: []string{"watchdog"}, nonGitDir: true},
	}

	// t.Chdir is process-global state, so neither this test nor its subtests run in parallel.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.nonGitDir {
				t.Chdir(t.TempDir())
			}

			var out bytes.Buffer
			exitCode := clihelp.Execute(Command(), &out, tt.args)

			if exitCode == 0 {
				t.Fatalf("Execute(%v) = 0; want non-zero", tt.args)
			}
			errMsg := envelope.Decode(t, out.String()).Error
			if errMsg == "not a git repository" {
				t.Errorf("Execute(%v) error = %q; want the --hub-path validation error, not lymcwd.Resolve's not-a-git-repository error", tt.args, errMsg)
			}
			if !strings.Contains(errMsg, "--hub-path") {
				t.Errorf("Execute(%v) error = %q; want it to name --hub-path", tt.args, errMsg)
			}
		})
	}
}

func TestCommand_RefusesOutsideADrivableWorktree(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	hub := filepath.Join(t.TempDir(), "repo-LYMHUB")
	recordsSibling := filepath.Base(fabricengine.RecordsWorktree(&lymcwd.Location{HubPath: hub, WorktreeName: "prime"}))
	// The checkouts hold no config, so a refusal proves it comes before the config read and any tmux call.
	for _, checkout := range []string{lymcwd.BoltDirName, recordsSibling} {
		writeBareGitDir(t, filepath.Join(hub, checkout))
	}
	resolvedHub, err := filepath.EvalSymlinks(hub)
	if err != nil {
		t.Fatalf("resolve the hub path: %v", err)
	}

	tests := []struct {
		name     string
		verb     string
		checkout string
	}{
		{name: "AttachInBolt", verb: "attach", checkout: lymcwd.BoltDirName},
		{name: "UpInBolt", verb: "up", checkout: lymcwd.BoltDirName},
		{name: "AttachInRecordsSibling", verb: "attach", checkout: recordsSibling},
		{name: "UpInRecordsSibling", verb: "up", checkout: recordsSibling},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			exitCode := clihelp.ExecuteIn(Command(), filepath.Join(hub, tt.checkout), &out, []string{tt.verb})

			if exitCode != 1 {
				t.Errorf("ExecuteIn(%s) in %s = %d; want 1", tt.verb, tt.checkout, exitCode)
			}
			errMsg := envelope.Decode(t, out.String()).Error
			fabricRefusal := fabricengine.RequireDrivableWorktree(&lymcwd.Location{HubPath: resolvedHub, WorktreeName: tt.checkout})
			if fabricRefusal == nil {
				t.Fatalf("fabric accepts %s as a drivable worktree; want a refusal", tt.checkout)
			}
			for _, want := range []string{
				"reed: lym reed " + tt.verb + " " + fabricRefusalText,
				fabricRefusal.Error(),
				"way forward: run it from the hub's prime or a task worktree under " + resolvedHub,
			} {
				if !strings.Contains(errMsg, want) {
					t.Errorf("ExecuteIn(%s) in %s error = %q; want it to contain %q", tt.verb, tt.checkout, errMsg, want)
				}
			}
		})
	}

	// Down goes on to fail for want of config or to print nothing, so only the refusal's absence is asserted.
	t.Run("DownInBoltIsNotRefused", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		clihelp.ExecuteIn(Command(), filepath.Join(hub, lymcwd.BoltDirName), &out, []string{"down"})

		if strings.Contains(out.String(), fabricRefusalText) {
			t.Errorf("ExecuteIn(down) in Bolt output = %q; want no refusal %q", out.String(), fabricRefusalText)
		}
	})

	t.Run("StatusOutsideAGitRepository", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		exitCode := clihelp.ExecuteIn(Command(), t.TempDir(), &out, []string{"status"})

		if exitCode != 1 {
			t.Errorf("ExecuteIn(status) in non-git dir = %d; want 1", exitCode)
		}
		if errMsg := envelope.Decode(t, out.String()).Error; errMsg != "not a git repository" {
			t.Errorf("ExecuteIn(status) error = %q; want exactly \"not a git repository\"", errMsg)
		}
	})
}

// fabricRefusalText is the part of reed's refusal of attach and up that every refused checkout shares.
const fabricRefusalText = "boots a session only in a worktree of the hub"

// writeBareGitDir makes dir a git worktree root with the least .git directory a repository read accepts, running no git.
func writeBareGitDir(t *testing.T, dir string) {
	t.Helper()
	gitDir := filepath.Join(dir, ".git")
	for _, sub := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(gitDir, sub), 0o755); err != nil {
			t.Fatalf("create %s: %v", sub, err)
		}
	}
	if err := os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatalf("write HEAD: %v", err)
	}
}

func TestCommand_Button_RefusesBadFlagsAndNeedsNoRepository(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		args    []string
		wantErr string
		// wantOK marks a call that passes its flag checks: it exits 0 and prints nothing.
		wantOK bool
	}{
		{name: "button missing socket", args: []string{"button", "--tmux", "tmux", "--session", "s", "--range", "lymbtn0", "--client", "c"}, wantErr: "--socket"},
		{name: "button missing tmux", args: []string{"button", "--socket", "/tmp/s", "--session", "s", "--range", "lymbtn0", "--client", "c"}, wantErr: "--tmux"},
		{name: "button missing session", args: []string{"button", "--socket", "/tmp/s", "--tmux", "tmux", "--range", "lymbtn0", "--client", "c"}, wantErr: "--session"},
		{name: "button missing range", args: []string{"button", "--socket", "/tmp/s", "--tmux", "tmux", "--session", "s", "--client", "c"}, wantErr: "--range"},
		{name: "button missing client", args: []string{"button", "--socket", "/tmp/s", "--tmux", "tmux", "--session", "s", "--range", "lymbtn0"}, wantErr: "--client"},
		{name: "button confirmed without hash", args: []string{"button", "--socket", "/tmp/s", "--tmux", "tmux", "--session", "s", "--range", "lymbtn0", "--client", "c", "--confirmed"}, wantErr: "--hash"},
		{name: "button answered without hash", args: []string{"button", "--socket", "/tmp/s", "--tmux", "tmux", "--session", "s", "--range", "lymbtn0", "--client", "c", "--answered"}, wantErr: "--hash"},
		{name: "button with every flag needs no repository", args: []string{"button", "--socket", "/nonexistent/lym-socket", "--tmux", "/nonexistent/lym-tmux", "--session", "s", "--range", "lymbtn0", "--client", "c"}, wantOK: true},
		{name: "copy missing socket", args: []string{"copy", "--tmux", "tmux"}, wantErr: "--socket"},
		{name: "copy missing tmux", args: []string{"copy", "--socket", "/tmp/s"}, wantErr: "--tmux"},
	}
	// t.Chdir is process-global state, so neither this test nor its subtests run in parallel.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Outside a git repository, a refusal naming its flag proves the verb skips the root pre-run's resolution.
			t.Chdir(t.TempDir())

			var out bytes.Buffer
			exitCode := clihelp.Execute(Command(), &out, tt.args)

			if tt.wantOK {
				if exitCode != 0 || out.Len() != 0 {
					t.Errorf("Execute(%v) = %d with output %q; want exit 0 and no output", tt.args, exitCode, out.String())
				}
				return
			}
			if exitCode == 0 {
				t.Fatalf("Execute(%v) = 0; want non-zero", tt.args)
			}
			if errMsg := envelope.Decode(t, out.String()).Error; !strings.Contains(errMsg, tt.wantErr) {
				t.Errorf("Execute(%v) error = %q; want it to contain %q", tt.args, errMsg, tt.wantErr)
			}
		})
	}
}
