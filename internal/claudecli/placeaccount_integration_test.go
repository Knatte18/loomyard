// placeaccount_integration_test.go drives `account set`'s write in the prime and in a beam over a real hub.

package claudecli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configcli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSetPlaceAccount_MovesTheOrchAndKeepsTheTasksAccount pins that set in the prime or a beam moves its orch alone.
// The tasks below keep the account they resolved to before, through the task account the first set writes.
// A later set finds that task account and writes none.
// A letter whose number the machine does not register is refused.
// A beam keeps for its tasks the account its own files give them, and leaves the prime's accounts alone.
// It changes the home and state directories and the push switch, which are process-global,
// so it does not run in parallel.
func TestSetPlaceAccount_MovesTheOrchAndKeepsTheTasksAccount(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	// The config write's commit starts a detached push, which a test binary refuses to fork.
	t.Setenv("FABRIC_SKIP_PUSH", "1")

	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := hub.Location
	keeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(prime), hubgeom.EngineWorktree(prime))
	if !ok {
		t.Fatal("no engine keeps accounts")
	}
	for _, number := range []int{1, 2} {
		if err := keeper.RegisterAccount(number); err != nil {
			t.Fatalf("RegisterAccount(%d): %v", number, err)
		}
	}
	// accounts reads the orch account of the beam slug, empty for the prime, and the account of the tasks directly below it.
	accounts := func(slug string) (orch, tasks string) {
		t.Helper()
		chain, err := hubgeom.TaskSettingChain(prime, slug)
		if err != nil {
			t.Fatalf("TaskSettingChain: %v", err)
		}
		// The beam has no board entry, so the chain takes its head for a task.
		chain.Places[0].Entry = false
		if orch, _, err = dobbyengine.LookupOrchAccount(chain); err != nil {
			t.Fatalf("LookupOrchAccount: %v", err)
		}
		if tasks, _, err = dobbyengine.LookupTaskAccount(chain); err != nil {
			t.Fatalf("LookupTaskAccount: %v", err)
		}
		return orch, tasks
	}
	_, tasksBefore := accounts("")

	for _, step := range []struct {
		value string
		// wantWritten is the task account the set writes, empty for none.
		wantWritten string
	}{{value: "B", wantWritten: tasksBefore}, {value: "A"}} {
		written, err := setPlaceAccount(prime, keeper, shuttleengine.WorktreePrime, step.value)
		if err != nil || written != step.wantWritten {
			t.Fatalf("setPlaceAccount(%q) = %q, %v; want the task account %q written", step.value, written, err, step.wantWritten)
		}
		if orch, tasks := accounts(""); orch != step.value || tasks != tasksBefore {
			t.Errorf("after set %s: orch account = %q, tasks' account = %q; want %q and the tasks' earlier %q", step.value, orch, tasks, step.value, tasksBefore)
		}
	}

	if _, err := setPlaceAccount(prime, keeper, shuttleengine.WorktreePrime, "C"); err == nil || !strings.Contains(err.Error(), "does not register") {
		t.Errorf("setPlaceAccount(C) = %v; want the refusal of a number this machine does not register", err)
	}
	if orch, _ := accounts(""); orch != "A" {
		t.Errorf("after the refused set: orch account = %q; want A unchanged", orch)
	}

	hubforge.AddPairWith(t, hub, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	beam, err := lymcwd.Resolve(hub.PairCodeWorktree("b"))
	if err != nil {
		t.Fatalf("resolve the beam: %v", err)
	}
	// The new pair starts from the prime's files, so the beam's own account is set and the task account it inherited removed.
	for _, args := range [][]string{{"beam", "--set", "account=B"}, {"beam", "--unset", "task_account"}} {
		var out bytes.Buffer
		if code := clihelp.ExecuteIn(configcli.Command(), beam.WorktreePath(), &out, args); code != 0 {
			t.Fatalf("lym config %v in the beam: %s", args, out.String())
		}
	}
	beamKeeper, ok := shuttleengines.AccountKeeper(fabricengine.ConfigDirs(beam), hubgeom.EngineWorktree(beam))
	if !ok {
		t.Fatal("no engine keeps accounts in the beam")
	}
	written, err := setPlaceAccount(beam, beamKeeper, shuttleengine.WorktreeBeam, "A")
	if err != nil || written != "B" {
		t.Fatalf("setPlaceAccount(A) in the beam = %q, %v; want the task account B written", written, err)
	}
	if orch, tasks := accounts("b"); orch != "A" || tasks != "B" {
		t.Errorf("the beam after set A: orch account = %q, tasks' account = %q; want A and B", orch, tasks)
	}
	if orch, tasks := accounts(""); orch != "A" || tasks != tasksBefore {
		t.Errorf("the prime after the beam's set: orch account = %q, tasks' account = %q; want A and %q", orch, tasks, tasksBefore)
	}
}
