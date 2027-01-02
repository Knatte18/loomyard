// gatetent_test.go pins that a call from inside a tent starts no tier outside one.

package gatecli

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestACallFromATentStartsNoTierOutsideOne(t *testing.T) {
	tiergate.Require(t, 0)
	// Not parallel: the mark of such a call is an environment variable.
	tents := gateTents{outside: []string{"tier7"}}
	confined, open := []tierRun{{number: 0}, {number: 1}}, []tierRun{{number: 0}, {number: 7}}

	t.Setenv(agentname.DoorEnv, "")
	if got := tents.doorRefusal(open, true); got != "" {
		t.Errorf("doorRefusal() of a call from outside = %q; want none", got)
	}
	hub := t.TempDir()
	own := &lymcwd.Location{HubPath: hub, WorktreeName: "mine", AnchorRel: "."}
	t.Setenv(agentname.DoorEnv, own.WorktreePath())
	if got := tents.doorRefusal(confined, false); got != "" {
		t.Errorf("doorRefusal() of tiers in a tent = %q; want none", got)
	}
	if got := tents.doorRefusal(open, false); !strings.Contains(got, "tier7") || !strings.Contains(got, "way forward: ") || strings.Contains(got, "`lym gate test`") {
		t.Errorf("doorRefusal() of tier7 = %q; want a refusal that names it and its way forward, and no plain call", got)
	}
	if got := tents.doorRefusal(open, true); !strings.Contains(got, "`lym gate test`") {
		t.Errorf("doorRefusal() of a call that computes its own scope = %q; want the way to the plain call", got)
	}

	// A repository made inside the agent's worktree is in no hub, and gets no run of its own.
	nested := &lymcwd.Location{HubPath: own.WorktreePath(), WorktreeName: "sub", AnchorRel: "."}
	if _, err := loadGateTents(nested, false, ""); err == nil || !strings.Contains(err.Error(), "way forward: ") {
		t.Errorf("loadGateTents() of a repository inside the worktree = %v; want a refusal and its way forward", err)
	}
	// Nor does a call found to be in no hub, though its path is the agent's own worktree.
	if _, err := loadGateTents(own, false, ""); err == nil || !strings.Contains(err.Error(), "way forward: ") {
		t.Errorf("loadGateTents() in no hub = %v; want a refusal and its way forward", err)
	}

	// The run files of such a call lie where no tent can write.
	if key := callKeyDir(frontCall{location: own, verb: verbTest, dir: own.WorktreePath()}); strings.HasPrefix(key, own.WorktreePath()+string(os.PathSeparator)) {
		t.Errorf("callKeyDir() of a call from a tent = %q; want a folder outside the worktree", key)
	}

	// An orch's calls reach each worktree of its hub, and still no repository inside one.
	t.Setenv(agentname.DoorEnv, hubgeom.HubDoorMark(hub))
	if err := hubgeom.CheckDoorWorktree(own); err != nil {
		t.Errorf("CheckDoorWorktree() of a worktree in the orch's hub = %v; want nil", err)
	}
	if err := hubgeom.CheckDoorWorktree(nested); err == nil {
		t.Error("CheckDoorWorktree() of a repository inside a worktree of the orch's hub = nil; want a refusal")
	}
}
