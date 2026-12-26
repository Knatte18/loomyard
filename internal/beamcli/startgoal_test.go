// startgoal_test.go drives `lym beam start-goal` over a real hub with a real board.
// Only the steps that start a process or an agent, or write through a lym child, are recorded in place of run.

package beamcli

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/vscode"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// goalHub is the prime-anchored hub with the pair "group", not yet marked a beam.
var goalHub = hubforge.Registration{
	Key:  "beamcli-goal",
	Base: hubforge.Shape{Anchor: ".", Pairs: []string{"group"}},
}

// goalRig is one copy of goalHub whose board holds the projects "group" and "fresh", the latter with no pair.
type goalRig struct {
	hub      *hubforge.Hub
	board    *boardengine.Board
	identity boardengine.OwnerRequest
	// approvedAt is when the goals were approved, zero when they were not.
	approvedAt time.Time
}

func newGoalRig(t *testing.T, approve bool) goalRig {
	t.Helper()
	h := hubforge.CopyRegistered(t, &goalHub)
	cfg, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	cfg.Path = h.BoardDir()
	identity, err := boardengine.EnsureIdentity()
	if err != nil {
		t.Fatalf("EnsureIdentity() = %v; want nil", err)
	}
	rig := goalRig{hub: h, board: boardengine.New(cfg), identity: boardengine.OwnerRequest{Identity: identity, Machine: identity.Name}}
	for _, slug := range []string{"group", "fresh"} {
		_, err := rig.board.UpsertTask(map[string]any{
			"slug": slug, "kind": "project", "title": slug, "labels": []string{"bug"}, "end_pull_request": true,
			"body":   "## Goal\n\nShip it.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n",
			"budget": map[string]any{"hours": 10, "runs": 5, "evaluations": 2},
		})
		if err != nil {
			t.Fatalf("seed the project %s: %v", slug, err)
		}
		if !approve {
			continue
		}
		project, _, err := rig.board.ApproveGoal(slug)
		if err != nil {
			t.Fatalf("approve the goal of %s: %v", slug, err)
		}
		rig.approvedAt = project.GoalApproved
	}
	prime := rig.identity
	prime.Prime = true
	rig.setOwners(t, prime)
	return rig
}

func (r goalRig) setOwners(t *testing.T, request boardengine.OwnerRequest) {
	t.Helper()
	if _, err := boardengine.SetOwners(r.hub.BoardDir(), request); err != nil {
		t.Fatalf("SetOwners(%+v) = %v; want nil", request, err)
	}
}

// bringUp makes "group" a beam owned here, root-driven or self-driven, with its pair marked as its run does.
func (r goalRig) bringUp(t *testing.T, rootDriven bool) {
	t.Helper()
	request := r.identity
	request.Slugs, request.Beam, request.BeamColor = []string{"group"}, true, vscode.PickBeamColor
	request.RootDriven, request.SelfDriven = rootDriven, !rootDriven
	r.setOwners(t, request)
	if _, err := fabricengine.MarkBeam(fabricengine.NewMutations(""), r.hub.Location, "group"); err != nil {
		t.Fatalf("MarkBeam(group) = %v; want nil", err)
	}
}

// pair resolves the worktree of the pair "group".
func (r goalRig) pair(t *testing.T) *lymcwd.Location {
	t.Helper()
	location, err := lymcwd.ResolveWorktree(r.hub.PairCodeWorktree("group"))
	if err != nil {
		t.Fatalf("ResolveWorktree(group) = %v; want nil", err)
	}
	return location
}

// statePath is the state record of the dobby of the beam "group".
func (r goalRig) statePath(t *testing.T) string {
	t.Helper()
	geometry, err := hubgeom.DobbyGeometry(r.hub.Location, "group")
	if err != nil {
		t.Fatalf("DobbyGeometry(group) = %v; want nil", err)
	}
	return geometry.StatePath
}

func TestStartGoal(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	boardkit.InstallReplay(t)

	const orch = "ly:orch"
	selfDrivenAndUp := func(t *testing.T, r goalRig) { r.bringUp(t, false) }
	// setOff brings "group" up self-driven with a level of its own with auto off.
	setOff := func(t *testing.T, r goalRig) {
		r.bringUp(t, false)
		off := []yamlengine.KV{{Key: beamsetting.AutonomyKey, Value: string(dobbyengine.AutonomyOff)}}
		if _, err := configengine.Set(fabricengine.ConfigDirs(r.pair(t)), dobbyengine.ConfigSpec(), configengine.LayerWorktree, off); err != nil {
			t.Fatalf("set auto off on group: %v", err)
		}
	}
	tests := []struct {
		name string
		// slug is the project the verb runs on, "group" when empty.
		slug        string
		notApproved bool
		// age is how long ago the goal was approved.
		age    time.Duration
		strand string
		setup  func(t *testing.T, r goalRig)
		// autoErr is what turning auto on fails with, and envelope what the first pass answers when it is not ok.
		autoErr   error
		envelope  map[string]any
		wantErr   []string
		wantCalls []string
		// wantUp is whether the verb itself turned auto on and brought the beam up.
		wantUp bool
	}{
		{name: "AGoalNotApprovedIsRefused", notApproved: true, wantErr: []string{"lym board approve-goal group", "outside any lym session"}},
		{name: "AReachedLimitIsRefused", age: 10 * time.Hour, wantErr: []string{"hours 10 of 10", "lym board upsert", "lym beam start-goal group"}},
		{name: "AFreshProjectLeavesAutoAndTheOrchToItsRun", slug: "fresh", strand: orch, wantCalls: []string{"owner", "account", "start"}},
		{name: "ARootDrivenBeamThatIsUpBecomesSelfDriven", strand: orch,
			setup:     func(t *testing.T, r goalRig) { r.bringUp(t, true) },
			wantCalls: []string{"owner", "account", "start", "auto", "up"}, wantUp: true},
		{name: "ARerunOverABeamThatIsUpFinishesTheLastSteps", strand: orch, setup: selfDrivenAndUp,
			wantCalls: []string{"account", "start", "auto", "up"}, wantUp: true},
		{name: "ASessionOverABeamWithAutoTurnedOffIsRefused", strand: orch, setup: setOff,
			wantErr: []string{orch, "lym beam start-goal group", "outside any lym session"}},
		{name: "ASessionOverABeamSetBackToInheritAfterTheWorkBeganIsRefused", strand: orch,
			setup: func(t *testing.T, r goalRig) {
				r.bringUp(t, false)
				if err := dobbyengine.RecordGoalWorkGoing(r.statePath(t)); err != nil {
					t.Fatalf("RecordGoalWorkGoing() = %v; want nil", err)
				}
			},
			wantErr: []string{orch, "outside any lym session"}},
		{name: "ASessionOverALevelThatDoesNotReadIsRefused", strand: orch,
			setup: func(t *testing.T, r goalRig) {
				r.bringUp(t, false)
				// A directory in the file's place reads as no level.
				path := configengine.ConfigFile(r.pair(t).AnchorPath(), beamsetting.Module)
				if err := os.RemoveAll(path); err != nil {
					t.Fatalf("RemoveAll(%s) = %v; want nil", path, err)
				}
				if err := os.MkdirAll(path, 0o755); err != nil {
					t.Fatalf("MkdirAll(%s) = %v; want nil", path, err)
				}
			},
			wantErr: []string{"does not read", "lym beam start-goal group"}},
		{name: "TheOperatorTurnsAutoOnAgain", setup: setOff, wantCalls: []string{"account", "start", "auto", "up"}, wantUp: true},
		{name: "AFailedAutoWriteBringsNothingUp", setup: selfDrivenAndUp, autoErr: errors.New("commit refused"),
			wantErr: []string{"commit refused", "lym beam start-goal group"}, wantCalls: []string{"account", "start", "auto"}},
		{name: "ARefusedFirstPassNamesThisVerb", slug: "fresh",
			envelope: map[string]any{"ok": false, "error": "a hub pause covers the prime"},
			wantErr:  []string{"a hub pause covers the prime", "lym beam start-goal fresh"}, wantCalls: []string{"owner", "account", "start"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			slug := tt.slug
			if slug == "" {
				slug = "group"
			}
			rig := newGoalRig(t, !tt.notApproved)
			if tt.setup != nil {
				tt.setup(t, rig)
			}
			envelope := tt.envelope
			if envelope == nil {
				envelope = map[string]any{"ok": true}
			}
			prime := rig.hub.Location
			deps, err := hubStartGoalDeps(prime, prime.WorktreeName)
			if err != nil {
				t.Fatalf("hubStartGoalDeps() = %v; want nil", err)
			}
			var calls []string
			deps.Strand = tt.strand
			deps.Now = func() time.Time { return rig.approvedAt.Add(tt.age) }
			setOwners := deps.Create.SetOwners
			deps.Create.SetOwners = func(request boardengine.OwnerRequest) (boardengine.OwnerWrite, error) {
				calls = append(calls, "owner")
				return setOwners(request)
			}
			// Each of these starts a process or an agent, or writes through a lym child that a test binary cannot start.
			deps.Create.StartRun = func(string, string) (map[string]any, error) {
				calls = append(calls, "start")
				return envelope, nil
			}
			deps.Create.ResolveAccount = func(string) error {
				calls = append(calls, "account")
				return nil
			}
			deps.TurnAutoOn = func(string) error {
				calls = append(calls, "auto")
				return tt.autoErr
			}
			deps.BringUp = func(string) error {
				calls = append(calls, "up")
				return nil
			}

			got, err := startGoal(deps, slug, "")

			if !slices.Equal(calls, tt.wantCalls) {
				t.Errorf("startGoal ran %v; want %v", calls, tt.wantCalls)
			}
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("startGoal = nil; want a refusal naming %v", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("startGoal error = %q; want it to name %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("startGoal = %v; want it to finish", err)
			}
			owners, err := boardengine.ReadOwners(rig.hub.BoardDir())
			if err != nil {
				t.Fatalf("ReadOwners() = %v; want nil", err)
			}
			if entry := owners.Entries[slug]; !entry.Beam || entry.RootDriven || entry.Owner != rig.identity.Machine {
				t.Errorf("startGoal left the entry %+v; want a self-driven beam owned here", entry)
			}
			if got.AutoOn != tt.wantUp || got.BroughtUp != tt.wantUp || got.RootDriven || !got.EndPullRequest {
				t.Errorf("startGoal envelope = %+v; want auto on and brought up %v, self-driven, with an end pull request", got, tt.wantUp)
			}
			if !strings.Contains(got.WayForward, "lym batten status "+slug) || strings.Contains(got.WayForward, "lym adopt") {
				t.Errorf("startGoal way forward = %q; want `lym batten status %s` and no adopt", got.WayForward, slug)
			}
			if !tt.wantUp {
				return
			}
			// An end of the work before the dobby's first tick still turns auto off.
			record, _, err := dobbyengine.ReadState(rig.statePath(t))
			if err != nil || record.GoalWork != "going" {
				t.Errorf("state record goal work = %q, %v after auto came on; want going", record.GoalWork, err)
			}
		})
	}
}
