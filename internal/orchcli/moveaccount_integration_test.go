// moveaccount_integration_test.go drives the move of an orch to another account across real boundaries:
// the wait for a real process to exit, and the renewal of a recorded run through a hub's wired receiver.

package orchcli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/accountkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMoveAccountVerb_RelaunchesOnlyOnceTheStartingProcessHasExited(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newStartHarness(t, reedengine.StrandStatus{GUID: "g1", Name: "orch", Live: true})
	saveSeedState(t, h, orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"})
	fakeRenewal(h, movedRenewal, nil)
	// The starting process lives until its standard input closes, which the verb's first wait does.
	name, args := "cat", []string(nil)
	if runtime.GOOS == "windows" {
		name, args = "cmd", []string{"/c", "more"}
	}
	caller := execkit.Command(name, args...)
	stdin, err := caller.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.Start(); err != nil {
		t.Fatal(err)
	}
	exited := false
	startsBeforeExit := -1
	exit := func() {
		if exited {
			return
		}
		exited = true
		if err := stdin.Close(); err != nil {
			t.Error(err)
		}
		if err := caller.Wait(); err != nil {
			t.Error(err)
		}
	}
	t.Cleanup(exit)
	h.onSleep = func() {
		if !exited {
			startsBeforeExit = len(h.starter.specs)
			exit()
		}
	}

	var out bytes.Buffer
	code := clihelp.Execute(h.cli.moveAccountCmd(), &out, []string{"--" + afterPIDFlag, strconv.Itoa(caller.Process.Pid)})

	if code != 0 || !strings.Contains(out.String(), actionRelaunched) {
		t.Fatalf("move-account exit = %d, output %s; want a relaunch", code, out.String())
	}
	if startsBeforeExit != 0 || len(h.starter.specs) != 1 {
		t.Errorf("starts while the starting process lived = %d, in all = %d; want 0 and 1", startsBeforeExit, len(h.starter.specs))
	}
}

// TestWiredRenewal_MovesARunRecordedOnTheDefaultAccount pins the renewal a hub's wired orch runs over a recorded run.
// It also pins that the wiring sets the recorder of an interrupted stop.
// It changes the home and state directories, which are process-global, so it does not run in parallel.
func TestWiredRenewal_MovesARunRecordedOnTheDefaultAccount(t *testing.T) {
	tiergate.Require(t, 1)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := accountkit.SeedLoggedInAccount(home); err != nil {
		t.Fatal(err)
	}
	location := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."}).Location
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(location), hubgeom.EngineWorktree(location))
	if !ok {
		t.Fatal("no engine keeps accounts")
	}
	if err := keeper.RegisterAccount(1); err != nil {
		t.Fatalf("RegisterAccount(1): %v", err)
	}
	c := &orchCLI{}
	if err := wireCLI(c, location); err != nil {
		t.Fatalf("wireCLI: %v", err)
	}
	if c.recordStop == nil {
		t.Error("wireCLI left recordStop nil; want the runner's interrupted-stop recorder")
	}
	runDir := filepath.Join(shuttleengine.RunDirRoot(c.shuttleCfg, location.AnchorPath()), "run-1")
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	record, err := json.Marshal(shuttleengine.RunState{RunID: "run-1", StrandGUID: "g1", SessionID: "sess-1", Engine: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	accountPath := filepath.Join(runDir, "account.json")
	for path, content := range map[string][]byte{
		filepath.Join(runDir, "run.json"): record,
		accountPath:                       []byte(`{"account":"default"}`),
	} {
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	renewal, err := c.renewAccount("g1", false)

	if err != nil || !renewal.Moved || renewal.Account.Number != 1 || renewal.RunDir != runDir || renewal.SessionID != "sess-1" {
		t.Fatalf("renewAccount(g1) = %+v, %v; want a move to account 1 of session sess-1 in %s", renewal, err, runDir)
	}
	moved, err := os.ReadFile(accountPath)
	if err != nil {
		t.Fatal(err)
	}
	var launched map[string]string
	if err := json.Unmarshal(moved, &launched); err != nil || launched["account"] != "1" {
		t.Errorf("account.json = %s, %v; want account 1", moved, err)
	}
}
