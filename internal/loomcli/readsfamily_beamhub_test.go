// readsfamily_beamhub_test.go holds the reads family's test over the beam hub.
// It covers the beam landing seams, the decision verb's orch chain, parent and receivers, and the project record commit.
// It also declares the beam hub's registration, shared with other tests of the package.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shuttlefake"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	testBeam  = "the-beam"
	testShort = "tst"
	// beamMember is the slug of a pair forked from testBeam, which a test that reads a member adds to its copy.
	beamMember = "member-with-pair"
)

// beamHubRegistration is the template of the beam hub: the board's beam.yaml and the beam pair testBeam.
// The beam is marked as a beam, sees a hub with no beam config of its own, and has no pair forked from it.
// The board holds no entry and no shortname.
// A test adds to its copy what its steps read: a member, the board's entries, a hub beam config or more pairs.
// A hub beam config is written, and committed, before the pairs that must fork holding it are added.
var beamHubRegistration = &hubforge.Registration{
	Key:  "loomcli-beam-hub",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, hub *hubforge.Hub) {
		boardLayer := configengine.ConfigFile(hub.BoardDir(), "beam")
		if err := os.MkdirAll(filepath.Dir(boardLayer), 0o755); err != nil {
			tb.Fatalf("create the board's beam config directory: %v", err)
		}
		if err := os.WriteFile(boardLayer, []byte(dobbyengine.ConfigTemplate()), 0o644); err != nil {
			tb.Fatalf("write the board's beam.yaml: %v", err)
		}
		hubforge.AddPairWith(tb, hub, testBeam, fabricengine.AddOptions{Beam: true})
	},
}

// beamHub copies the beam hub template into the test's own temp directory.
// It adds a pair per member, forked from testBeam.
// The copy's board file lists the beam testBeam, the member beamMember and a member with no pair.
// Its board also holds the shortname testShort.
// Both files stay uncommitted.
// It returns the hub and a location lookup by worktree name.
func beamHub(t *testing.T, members ...string) (hub *hubforge.Hub, location func(name string) *lymcwd.Location) {
	t.Helper()
	hub = copyHubTemplate(t, beamHubRegistration)
	for _, member := range members {
		hubforge.AddPairWith(t, hub, member, fabricengine.AddOptions{Parent: testBeam})
	}
	// A board write cannot make a beam, so the entries are written to the board file directly.
	board := `{"version":1,"entries":[` +
		`{"id":1,"slug":"` + testBeam + `","title":"Beam","kind":"project","labels":["bug"],"beam":true},` +
		`{"id":2,"slug":"` + beamMember + `","title":"With pair","kind":"task","labels":["bug"],"project":"` + testBeam + `"},` +
		`{"id":3,"slug":"member-no-pair","title":"No pair","kind":"task","labels":["bug"],"project":"` + testBeam + `"}]}`
	writeConfigFile(t, filepath.Join(hub.BoardDir(), "board.json"), board)
	writeConfigFile(t, filepath.Join(hub.BoardDir(), fabriclayout.ShortnameFileName), testShort+"\n")
	location = func(name string) *lymcwd.Location {
		t.Helper()
		loc, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(name))
		if err != nil {
			t.Fatalf("ResolveWorktree(%s) error = %v; want nil", name, err)
		}
		return loc
	}
	return hub, location
}

// TestReadsFamily_OverTheBeamHub drives the beam landing seams and the decision verb's seams over one beam hub copy.
// The landing steps run first, in order; they are described with readsLandingBeamSteps.
// The decision steps read the deps the decision verb builds.
// The orch chain of a record follows the origin records:
// a project record keeps the beam's own orch, and a task record leaves out the pair's own.
// A project record reaches the live runs of the beam and its member, and a task record only the target's own.
// A project record commit stages the project directory and leaves the discussion directory unstaged.
// The hub's shortname is removed last, so the parent read is refused naming the way forward.
// The steps share the hub in order, so they are not parallel.
func TestReadsFamily_OverTheBeamHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	hub, location := beamHub(t, beamMember)

	t.Run("LandingSeams", func(t *testing.T) { readsLandingBeamSteps(t, hub, location) })

	t.Run("DecisionSeamsAndTheProjectRecordCommit", func(t *testing.T) {
		beam := location(testBeam)
		beamDeps, err := newDecisionDeps(beam, shedrun.RecipePawl, "")
		if err != nil {
			t.Fatalf("newDecisionDeps(%s, pawl) error = %v; want nil", testBeam, err)
		}
		memberDeps, err := newDecisionDeps(location(beamMember), shedrun.RecipeTapestry, "")
		if err != nil {
			t.Fatalf("newDecisionDeps(beamMember, tapestry) error = %v; want nil", err)
		}

		beamOrch, rootOrch := testShort+":"+testBeam+":orch", testShort+":orch"
		for _, tt := range []struct {
			name string
			deps decisionDeps
			want []string
		}{
			{"ABeamsProjectRecordKeepsTheBeamsOwnOrch", beamDeps, []string{beamOrch, rootOrch}},
			{"ATaskRecordLeavesOutThePairsOwnOrch", memberDeps, []string{beamOrch, rootOrch}},
		} {
			chain, err := tt.deps.orchChain()
			if err != nil {
				t.Fatalf("%s: orchChain() = _, %v; want nil error", tt.name, err)
			}
			var got []string
			for _, orch := range chain {
				got = append(got, orch.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("%s: orchChain() = %q; want %q", tt.name, got, tt.want)
			}
		}

		// A project record reaches the beam and every member pair, and a task record only the target's own runs.
		startLiveRun(t, beam, "beam-run")
		startLiveRun(t, location(beamMember), "member-run")
		for _, tt := range []struct {
			name string
			deps decisionDeps
			want []string
		}{
			{"AProjectRecordReachesTheBeamAndItsMember", beamDeps, []string{"beam-run", "member-run"}},
			{"ATaskRecordReachesItsOwnRunsAlone", memberDeps, []string{"member-run"}},
		} {
			got, err := tt.deps.liveStrands()
			slices.Sort(got)
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("%s: liveStrands() = %q, %v; want %q, nil", tt.name, got, err, tt.want)
			}
		}

		requireProjectRecordCommitted(t, beam, beamDeps)

		if err := os.Remove(filepath.Join(hub.BoardDir(), fabriclayout.ShortnameFileName)); err != nil {
			t.Fatalf("remove the shortname record: %v", err)
		}
		if _, err := beamDeps.parent(); err == nil || !strings.Contains(err.Error(), "lym fabric shortname") {
			t.Errorf("parent() with no shortname error = %v; want a refusal naming `lym fabric shortname`", err)
		}
	})
}

// startLiveRun records a running shuttle run of role in the worktree at location, on the default engine's name.
func startLiveRun(t *testing.T, location *lymcwd.Location, role string) {
	t.Helper()
	engines := shuttleengine.NewEngineSet("claude", map[string]shuttleengine.Engine{"claude": &shuttlefake.Engine{}})
	runner := shuttleengine.NewRunner(&shuttlefake.Reed{}, engines, location.AnchorPath(), location.WorktreePath(),
		shuttleengine.Config{RunTimeoutMin: 60, StartupTimeoutS: 30, Agents: shuttlefake.Agents(t)})
	spec := shuttleengine.Spec{Prompt: "work", Role: role, OutputFiles: []string{filepath.Join(location.AnchorPath(), "_lym", "landing", "summary.md")}}
	if _, err := runner.Start(spec); err != nil {
		t.Fatalf("Start(%s) = %v; want nil", role, err)
	}
}

// requireProjectRecordCommitted commits the beam's project record through deps and fails unless HEAD holds it.
// The discussion record beside it is left uncommitted.
func requireProjectRecordCommitted(t *testing.T, beam *lymcwd.Location, deps decisionDeps) {
	t.Helper()
	for path, content := range map[string]string{deps.recordPath: "## Goal\n", loomengine.DiscussionDecisionRecord(beam): "# discussion\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s) error = %v; want nil", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v; want nil", path, err)
		}
	}

	if err := deps.commit(); err != nil {
		t.Fatalf("commit() error = %v; want nil", err)
	}

	got, found, err := fabricengine.CommittedAnchoredFile(beam, deps.recordRel)
	if err != nil || !found || string(got) != "## Goal\n" {
		t.Errorf("CommittedAnchoredFile(%s) = %q, %v, %v; want the project record committed", deps.recordRel, got, found, err)
	}
	if _, found, err := fabricengine.CommittedAnchoredFile(beam, loomengine.DiscussionDecisionRecordRel()); err != nil || found {
		t.Errorf("CommittedAnchoredFile(discussion record) found = %v, %v; want the discussion record left uncommitted", found, err)
	}
}
