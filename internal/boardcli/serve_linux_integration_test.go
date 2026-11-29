// serve_linux_integration_test.go runs a built lym's board server through `board open` and `board serve` in a real hub.

package boardcli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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

// serveEnvelope is what `board open` and `board serve` print.
type serveEnvelope struct {
	OK       bool   `json:"ok"`
	Address  string `json:"address"`
	Launcher string `json:"launcher"`
	Started  bool   `json:"started"`
	Running  bool   `json:"running"`
}

func TestBoardServeScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	bin := lymbin.Build(t)
	hub := hubforge.NewHub(t, ".")
	hubforge.AddPair(t, hub, "task-a")
	paths := boardserve.Paths(fabricengine.HubScratchDir(hub.Path))
	t.Cleanup(func() { endServer(t, paths) })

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
	run := func(dir, verb string) serveEnvelope {
		t.Helper()
		output, code, err := lymbin.RunWithEnv(bin, dir, env, time.Minute, "board", verb)
		if err != nil || code != 0 {
			t.Fatalf("lym board %s = %d, %v: %s", verb, code, err, output)
		}
		lines := strings.Split(strings.TrimSpace(output), "\n")
		var envelope serveEnvelope
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &envelope); err != nil || !envelope.OK {
			t.Fatalf("lym board %s printed no successful envelope (%v): %s", verb, err, output)
		}
		return envelope
	}

	first := run(hub.PairCodeWorktree("task-a"), "open")

	server, found, err := boardserve.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("ReadState = found %t, %v; want the server's state", found, err)
	}
	want := serveEnvelope{OK: true, Address: boardserve.PageAddress(server.Port), Launcher: paths.Launcher, Started: true}
	if first != want {
		t.Errorf("first open = %+v; want %+v", first, want)
	}
	records, err := runproc.List(fabricengine.RunProcDir(hub.Path), runproc.HubOwner)
	if err != nil {
		t.Fatalf("List the hub's processes: %v", err)
	}
	if !slices.ContainsFunc(records, func(record runproc.Record) bool {
		return record.PID == server.PID && record.Role == runproc.RoleBoardServer
	}) {
		t.Errorf("hub records = %+v; want the server %d as %s", records, server.PID, runproc.RoleBoardServer)
	}
	if strings.Contains(first.Address, server.Token) {
		t.Errorf("address %q holds the token", first.Address)
	}
	if argument, err := os.ReadFile(opened); err != nil || string(argument) != paths.Launcher {
		t.Errorf("opener argument = %q, %v; want %q", argument, err, paths.Launcher)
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
		t.Errorf("server cwd = %q; want the prime %q", cwd, prime)
	}

	if second := run(hub.PairCodeWorktree("task-a"), "open"); second.Started {
		t.Errorf("second open = %+v; want started false", second)
	}
	if again := run(hub.PrimeWorktree(), "serve"); !again.Running {
		t.Errorf("second serve = %+v; want running true", again)
	}
	if err := boardserve.Probe(server.Port, server.Token); err != nil {
		t.Errorf("the first server no longer answers: %v", err)
	}
}

// endServer kills the server the state under paths names and waits for it to be gone,
// so it writes nothing while the hub is removed.
func endServer(t *testing.T, paths boardserve.StatePaths) {
	t.Helper()
	server, found, err := boardserve.ReadState(paths)
	if err != nil || !found || !proc.IsRunning(server.PID) {
		return
	}
	if err := proc.KillPID(server.PID); err != nil {
		t.Errorf("end the board server %d: %v", server.PID, err)
		return
	}
	deadline := time.Now().Add(time.Minute)
	for proc.IsRunning(server.PID) {
		if time.Now().After(deadline) {
			t.Errorf("the board server %d outlived its kill", server.PID)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
