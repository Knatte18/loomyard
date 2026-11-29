// serve_linux_integration_test.go drives the built `lym board open` and `lym board serve` in a hubforge hub pair.
// A stub xdg-open first on PATH records the launcher it is handed; the server is ended by its state's pid.

package boardcli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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

// scenarioPair is the task pair the scenario's open runs from.
const scenarioPair = hubforge.TemplatePairSlug

// integrationVerbWait bounds one built lym call, which may start the server and wait for it.
const integrationVerbWait = time.Minute

// openEnvelope is the envelope `lym board open` writes.
type openEnvelope struct {
	OK       bool   `json:"ok"`
	Address  string `json:"address"`
	Launcher string `json:"launcher"`
	Started  bool   `json:"started"`
}

// TestBoardServeScenario opens the board page from a task pair, reuses the running server, and serves from the prime.
// The operator's unnamed shell runs every call, so the strand name is empty and the opener waits to exit.
func TestBoardServeScenario(t *testing.T) {
	tiergate.Require(t, 1)

	bin := lymbin.Build(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: ".", Pairs: []string{scenarioPair}})
	pair := h.PairCodeWorktree(scenarioPair)
	primeName, err := fabricengine.PrimeName(h.Location)
	if err != nil {
		t.Fatal(err)
	}
	prime, err := lymcwd.NamedWorktree(h.Path, primeName)
	if err != nil {
		t.Fatal(err)
	}
	primeAnchor := prime.AnchorPath()
	paths := boardserve.Paths(fabricengine.HubScratchDir(h.Path))
	t.Cleanup(func() { stopScenarioServer(t, paths) })

	recorded := filepath.Join(t.TempDir(), "opened.txt")
	stubDir := t.TempDir()
	stub := "#!/bin/sh\nprintf '%s' \"$1\" > " + recorded + "\n"
	if err := os.WriteFile(filepath.Join(stubDir, "xdg-open"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", stubDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	extra := []string{agentname.StrandNameEnv + "=", "BOARD_SKIP_GIT=1"}

	out, code, err := lymbin.RunWithEnv(bin, pair, extra, integrationVerbWait, "board", "open")
	if err != nil || code != 0 {
		t.Fatalf("lym board open: exit %d, err %v, output %s", code, err, out)
	}
	first := decodeOpenEnvelope(t, out)
	if !first.OK || !first.Started {
		t.Fatalf("lym board open envelope = %+v; want ok and started", first)
	}
	current, found, err := boardserve.ReadState(paths)
	if err != nil || !found {
		t.Fatalf("read the server state: found %v, err %v", found, err)
	}
	records, err := runproc.List(fabricengine.RunProcDir(h.Path), runproc.HubOwner)
	if err != nil {
		t.Fatalf("list the hub's processes: %v", err)
	}
	if !slices.ContainsFunc(records, func(r runproc.Record) bool { return r.PID == current.PID && r.Role == runproc.RoleBoardServer }) {
		t.Errorf("the hub's processes %+v lack the server %d under role %s", records, current.PID, runproc.RoleBoardServer)
	}
	if strings.Contains(first.Address, current.Token) {
		t.Errorf("address %s holds the token", first.Address)
	}
	opened, err := os.ReadFile(recorded)
	if err != nil {
		t.Fatalf("read the stub's record: %v", err)
	}
	if string(opened) != first.Launcher {
		t.Errorf("the opener was handed %q; want the launcher %q", opened, first.Launcher)
	}
	gotCwd, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", current.PID))
	if err != nil {
		t.Fatalf("read the server's working directory: %v", err)
	}
	wantCwd, err := filepath.EvalSymlinks(primeAnchor)
	if err != nil {
		t.Fatal(err)
	}
	if gotCwd != wantCwd {
		t.Errorf("server working directory = %s; want the prime's anchored directory %s", gotCwd, wantCwd)
	}

	out, code, err = lymbin.RunWithEnv(bin, pair, extra, integrationVerbWait, "board", "open")
	if err != nil || code != 0 {
		t.Fatalf("second lym board open: exit %d, err %v, output %s", code, err, out)
	}
	if second := decodeOpenEnvelope(t, out); second.Started {
		t.Error("second open started a server; want it to reuse the running one")
	}

	out, code, err = lymbin.RunWithEnv(bin, primeAnchor, extra, integrationVerbWait, "board", "serve")
	if err != nil || code != 0 {
		t.Fatalf("lym board serve: exit %d, err %v, output %s", code, err, out)
	}
	if !strings.Contains(out, `"running":true`) {
		t.Errorf("lym board serve output = %s; want running true", out)
	}
	if err := boardserve.Probe(current.Port, current.Token); err != nil {
		t.Errorf("the first server stopped answering: %v", err)
	}
}

// decodeOpenEnvelope decodes the last line of out, the envelope `lym board open` writes.
func decodeOpenEnvelope(t *testing.T, out string) openEnvelope {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var envelope openEnvelope
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &envelope); err != nil {
		t.Fatalf("decode the open envelope from %s: %v", out, err)
	}
	return envelope
}

// stopScenarioServer ends the server whose state paths names, by the pid its state file records.
func stopScenarioServer(t *testing.T, paths boardserve.StatePaths) {
	t.Helper()
	current, found, err := boardserve.ReadState(paths)
	if err != nil || !found {
		return
	}
	process, err := os.FindProcess(current.PID)
	if err != nil {
		t.Errorf("find the board server %d: %v", current.PID, err)
		return
	}
	_ = process.Kill()
}
