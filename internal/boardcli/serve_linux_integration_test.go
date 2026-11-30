//go:build linux

// serve_linux_integration_test.go runs a built binary through opening the board page of a real hub:
// the started server, its reuse and the opener it hands the launcher to.

package boardcli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBoardServeScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.NewHub(t, ".")
	hubforge.AddPair(t, h, "pair")
	bin := lymbin.Build(t)
	paths := boardserve.Paths(fabricengine.HubScratchDir(h.Path))
	t.Cleanup(func() { endBoardServer(t, paths) })

	stubDir := t.TempDir()
	opened := filepath.Join(stubDir, "opened")
	// No fork of a parallel test may inherit the open script, or running it fails as busy.
	syscall.ForkLock.RLock()
	err := os.WriteFile(filepath.Join(stubDir, "xdg-open"), []byte("#!/bin/sh\nprintf '%s' \"$1\" > '"+opened+"'\n"), 0o755)
	syscall.ForkLock.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{
		"BOARD_SKIP_GIT=1",
		agentname.StrandNameEnv + "=",
		"PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}
	pairAnchor := filepath.Join(h.PairCodeWorktree("pair"), h.Anchor)
	type opening struct {
		OK       bool   `json:"ok"`
		Address  string `json:"address"`
		Launcher string `json:"launcher"`
		Started  bool   `json:"started"`
	}
	open := func() opening {
		t.Helper()
		output, code, err := lymbin.RunWithEnv(bin, pairAnchor, env, time.Minute, "board", "open")
		if err != nil || code != 0 {
			log, _ := os.ReadFile(paths.Log)
			t.Fatalf("lym board open = %d, %v: %s\nserver log:\n%s", code, err, output, log)
		}
		for _, line := range strings.Split(output, "\n") {
			var answer opening
			if json.Unmarshal([]byte(line), &answer) == nil && answer.OK {
				return answer
			}
		}
		t.Fatalf("lym board open printed no success envelope: %s", output)
		return opening{}
	}

	first := open()
	server, found, err := boardserve.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("ReadState() = %v, %v; want the started server's state", found, err)
	}
	if !first.Started || first.Address != boardserve.PageAddress(server.Port) || strings.Contains(first.Address, server.Token) {
		t.Errorf("first open = %+v; want started, at port %d, with no token", first, server.Port)
	}
	if argument, err := os.ReadFile(opened); err != nil || string(argument) != first.Launcher {
		t.Errorf("opener argument = %q, %v; want the launcher %q", argument, err, first.Launcher)
	}
	wantCwd, err := filepath.EvalSymlinks(filepath.Join(h.PrimeWorktree(), h.Anchor))
	if err != nil {
		t.Fatal(err)
	}
	if cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", server.PID)); err != nil || cwd != wantCwd {
		t.Errorf("server cwd = %q, %v; want the prime's anchor %q", cwd, err, wantCwd)
	}

	if second := open(); second.Started {
		t.Errorf("second open = %+v; want the running server reused", second)
	}
	if err := boardserve.Probe(context.Background(), server.Port, server.Token); err != nil {
		t.Errorf("Probe() = %v; want the first server still answering", err)
	}
}

// endBoardServer ends the server the recorded state names, if any, and waits until it is gone.
func endBoardServer(t *testing.T, paths boardserve.StatePaths) {
	t.Helper()
	server, found, err := boardserve.ReadState(paths)
	if err != nil || !found {
		return
	}
	_ = syscall.Kill(server.PID, syscall.SIGTERM)
	deadline := time.After(time.Minute)
	for proc.IsRunning(server.PID) {
		select {
		case <-deadline:
			_ = syscall.Kill(server.PID, syscall.SIGKILL)
			t.Errorf("the board server %d did not end on SIGTERM", server.PID)
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}
