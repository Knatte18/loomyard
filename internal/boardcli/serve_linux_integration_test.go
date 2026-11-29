//go:build linux

// serve_linux_integration_test.go runs a built lym through lym board open and serve in a real hub.

package boardcli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBoardServeScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	hub := hubforge.NewHub(t, ".")
	hubforge.AddPair(t, hub, "task")
	paths := boardserve.Paths(fabricengine.HubScratchDir(hub.Path))

	stubDir := t.TempDir()
	opened := filepath.Join(stubDir, "opened")
	stub := "#!/bin/sh\nprintf '%s' \"$1\" > '" + opened + "'\n"
	if err := os.WriteFile(filepath.Join(stubDir, "xdg-open"), []byte(stub), 0o755); err != nil {
		t.Fatalf("write the opener stub: %v", err)
	}
	env := []string{
		"BOARD_SKIP_GIT=1",
		agentname.StrandNameEnv + "=",
		"PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}

	// The server is detached, so the test ends it before its hub goes.
	t.Cleanup(func() {
		server, found, err := boardserve.ReadState(paths)
		if err != nil || !found {
			return
		}
		_ = syscall.Kill(server.PID, syscall.SIGTERM)
		expired := time.After(time.Minute)
		for proc.IsRunning(server.PID) {
			select {
			case <-expired:
				t.Errorf("the board server %d did not end", server.PID)
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	})

	type envelope struct {
		OK       bool   `json:"ok"`
		Address  string `json:"address"`
		Launcher string `json:"launcher"`
		Started  bool   `json:"started"`
		Running  bool   `json:"running"`
	}
	run := func(dir, verb string) envelope {
		t.Helper()
		out, code, err := lymbin.RunWithEnv(bin, dir, env, time.Minute, "board", verb)
		if err != nil || code != 0 {
			t.Fatalf("lym board %s = %d, %v: %s", verb, code, err, out)
		}
		for line := range strings.Lines(out) {
			var got envelope
			if json.Unmarshal([]byte(line), &got) == nil && got.OK {
				return got
			}
		}
		t.Fatalf("lym board %s printed no envelope: %s", verb, out)
		return envelope{}
	}

	first := run(hub.PairCodeWorktree("task"), "open")

	server, found, err := boardserve.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("ReadState = %v, %v", found, err)
	}
	want := envelope{OK: true, Address: boardserve.PageAddress(server.Port), Launcher: paths.Launcher, Started: true}
	if first != want || strings.Contains(first.Address, server.Token) {
		t.Errorf("first open = %+v; want %+v with no token in the address", first, want)
	}
	if got, err := os.ReadFile(opened); err != nil || string(got) != paths.Launcher {
		t.Errorf("the opener got %q, %v; want the launcher %s", got, err, paths.Launcher)
	}
	cwd, err := os.Readlink(filepath.Join("/proc", strconv.Itoa(server.PID), "cwd"))
	if err != nil {
		t.Fatalf("read the server's cwd: %v", err)
	}
	prime, err := filepath.EvalSymlinks(hub.PrimeWorktree())
	if err != nil {
		t.Fatalf("resolve the prime: %v", err)
	}
	if cwd != prime {
		t.Errorf("the server runs in %s; want the prime %s", cwd, prime)
	}

	records, err := runproc.List(fabricengine.RunProcDir(hub.Path), runproc.HubOwner)
	if err != nil {
		t.Fatalf("runproc.List: %v", err)
	}
	if !slices.ContainsFunc(records, func(record runproc.Record) bool {
		return record.Role == runproc.RoleBoardServer && record.PID == server.PID
	}) {
		t.Errorf("hub records = %+v; want the server %d registered as the board server", records, server.PID)
	}
	logged, err := os.ReadFile(paths.Log)
	if err != nil {
		t.Fatalf("read the server log: %v", err)
	}
	if first, _, _ := strings.Cut(string(logged), "\n"); first != "lym board serve pid "+strconv.Itoa(server.PID) {
		t.Errorf("first log line = %q; want the server's pid line", first)
	}

	if second := run(hub.PairCodeWorktree("task"), "open"); second.Started {
		t.Errorf("second open = %+v; want started false", second)
	}
	if got := run(hub.PrimeWorktree(), "serve"); !got.Running {
		t.Errorf("a second serve = %+v; want running true", got)
	}
	if err := boardserve.Probe(server); err != nil {
		t.Errorf("the first server no longer answers: %v", err)
	}
}
