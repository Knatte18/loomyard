//go:build !windows

// lymchild_integration_test.go covers the wait for a lym child that left a program holding its output.
// The child is a shell script, which the shell reads from the directory the child runs in.

package loomcli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hardenshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLymChildrenAreNotWaitedForPastAProgramTheyLeft(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	shell := func() (string, error) { return exec.LookPath("sh") }
	tests := []struct {
		name string
		// script is the file the shell runs, named after the child's first argument.
		script string
		run    func(dir string) error
	}{
		{
			name:   "ALymChild",
			script: "beam",
			run:    func(dir string) error { return runLymChild(shell, dir, "beam") },
		},
		{
			name:   "TheHardenerLiveGateCall",
			script: "gate",
			run: func(dir string) error {
				location := &lymcwd.Location{HubPath: dir, WorktreeName: "."}
				live, err := hardenLiveRunner(location, shell)(hardenshed.LiveGateKey, 0, nil)
				if err == nil && !live.Passed {
					return errors.New("the live call did not pass: " + live.Output)
				}
				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			t.Cleanup(func() {
				content, _ := os.ReadFile(filepath.Join(dir, "left-pid"))
				if pid, err := strconv.Atoi(strings.TrimSpace(string(content))); err == nil {
					_ = proc.KillPID(pid)
				}
			})
			if err := os.WriteFile(filepath.Join(dir, tt.script), []byte("sleep 120 &\necho $! > left-pid\nexit 0\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			began := time.Now()
			err := tt.run(dir)

			if took := time.Since(began); took >= time.Minute {
				t.Errorf("the call took %v; want it back before the left program ends", took)
			}
			if err != nil {
				t.Errorf("the call error = %v; want nil", err)
			}
		})
	}
}
