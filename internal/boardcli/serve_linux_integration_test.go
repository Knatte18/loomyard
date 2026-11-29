// serve_linux_integration_test.go drives the built lym through lym board open and lym board serve in a hubforge hub pair.
// The opener is a stub xdg-open first on PATH that records its argument, so no browser starts.

package boardcli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardserve"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// scenarioSlug names the task pair the scenario's hub holds.
const scenarioSlug = "scenario-pair"

// scenarioWait bounds one lym call of the scenario.
const scenarioWait = 2 * time.Minute

// openEnvelope is the JSON `lym board open` prints.
type openEnvelope struct {
	OK       bool   `json:"ok"`
	Address  string `json:"address"`
	Launcher string `json:"launcher"`
	Started  bool   `json:"started"`
}

// runningEnvelope is the JSON `lym board serve` prints when another server holds the lock.
type runningEnvelope struct {
	OK      bool `json:"ok"`
	Running bool `json:"running"`
}

// decodeLastLine decodes the last non-empty line of out, the one envelope a verb prints, into v.
func decodeLastLine(t *testing.T, out string, v any) {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), v); err != nil {
		t.Fatalf("decode the envelope from %q: %v", out, err)
	}
}

// TestBoardServeScenario runs lym board open twice and lym board serve once against a hub with a task pair.
// The first open starts the server in the prime's anchored directory and hands the stub opener the launcher;
// the second open reuses that server, and serve, run while the first server holds the lock, reports it running.
func TestBoardServeScenario(t *testing.T) {
	tiergate.Require(t, 1)

	bin := lymbin.Build(t)
	h := hubforge.NewHub(t, ".")
	pair := hubforge.AddPair(t, h, scenarioSlug).Path
	primeName, err := fabricengine.PrimeName(h.Location)
	if err != nil {
		t.Fatalf("resolve the prime: %v", err)
	}
	primeLocation, err := lymcwd.NamedWorktree(h.Path, primeName)
	if err != nil {
		t.Fatalf("resolve the prime's worktree: %v", err)
	}
	prime := primeLocation.AnchorPath()
	paths := boardserve.Paths(fabricengine.HubScratchDir(h.Path))
	runProcDir := fabricengine.RunProcDir(h.Path)
	t.Cleanup(func() {
		_, _ = runproc.EndRole(runProcDir, runproc.HubOwner, runproc.RoleBoardServer, os.Getpid())
	})

	stubDir := t.TempDir()
	record := filepath.Join(t.TempDir(), "opened.txt")
	script := "#!/bin/sh\nprintf '%s' \"$1\" > '" + record + "'\n"
	if err := os.WriteFile(filepath.Join(stubDir, "xdg-open"), []byte(script), 0o755); err != nil {
		t.Fatalf("write the stub opener: %v", err)
	}
	env := []string{
		agentname.StrandNameEnv + "=",
		"BOARD_SKIP_GIT=1",
		"PATH=" + stubDir + string(os.PathListSeparator) + os.Getenv("PATH"),
	}

	out, code, err := lymbin.RunWithEnv(bin, pair, env, scenarioWait, "board", "open")
	if err != nil {
		t.Fatalf("lym board open: %v", err)
	}
	if code != 0 {
		t.Fatalf("lym board open exited %d: %s", code, out)
	}
	var first openEnvelope
	decodeLastLine(t, out, &first)
	if !first.OK || !first.Started {
		t.Fatalf("first open = %+v; want a started server", first)
	}
	server, found, err := boardserve.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("read the server's state: found %t, %v", found, err)
	}
	if strings.Contains(first.Address, server.Token) {
		t.Errorf("the page's address %q holds the token", first.Address)
	}
	if first.Address != boardserve.PageAddress(server.Port) {
		t.Errorf("address = %q; want %q", first.Address, boardserve.PageAddress(server.Port))
	}
	opened, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("the stub opener wrote no record: %v", err)
	}
	if string(opened) != first.Launcher {
		t.Errorf("the opener was handed %q; want the launcher %q", opened, first.Launcher)
	}
	cwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", server.PID))
	if err != nil {
		t.Fatalf("read the server's working directory: %v", err)
	}
	wantPrime, err := filepath.EvalSymlinks(prime)
	if err != nil {
		t.Fatalf("resolve the prime's anchored directory: %v", err)
	}
	if cwd != wantPrime {
		t.Errorf("the server runs in %q; want the prime's anchored directory %q", cwd, wantPrime)
	}

	out, code, err = lymbin.RunWithEnv(bin, pair, env, scenarioWait, "board", "open")
	if err != nil {
		t.Fatalf("second lym board open: %v", err)
	}
	if code != 0 {
		t.Fatalf("second lym board open exited %d: %s", code, out)
	}
	var second openEnvelope
	decodeLastLine(t, out, &second)
	if !second.OK || second.Started {
		t.Errorf("second open = %+v; want a reused server, started false", second)
	}

	out, code, err = lymbin.RunWithEnv(bin, prime, env, scenarioWait, "board", "serve")
	if err != nil {
		t.Fatalf("lym board serve: %v", err)
	}
	if code != 0 {
		t.Fatalf("lym board serve exited %d: %s", code, out)
	}
	var running runningEnvelope
	decodeLastLine(t, out, &running)
	if !running.OK || !running.Running {
		t.Errorf("serve = %+v; want running true while the first server holds the lock", running)
	}
	if !boardserve.Probe(server.Port, server.Token) {
		t.Error("the first server no longer answers its probe after serve found its lock held")
	}
}
