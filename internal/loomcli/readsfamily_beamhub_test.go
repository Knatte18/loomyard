// readsfamily_beamhub_test.go holds the reads family's test over the beam hub.
// It covers the decision seams and the project record commit.
// It also declares the beam hub's registration, shared with other tests of the package.

package loomcli

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	testBeam  = "the-beam"
	testShort = "tst"
)

// beamHubRegistration is the template of a hub holding the beam pair testBeam and two pairs forked from it.
// Its board file lists the beam, a member with a pair and a member with none.
// Its board holds the shortname testShort.
// Both board files stay uncommitted.
var beamHubRegistration = &hubforge.Registration{
	Key:  "loomcli-beam-hub",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, hub *hubforge.Hub) {
		hubforge.AddPair(tb, hub, testBeam)
		hubforge.AddPairWith(tb, hub, "member-with-pair", fabricengine.AddOptions{Parent: testBeam})
		hubforge.AddPairWith(tb, hub, "forked-child", fabricengine.AddOptions{Parent: testBeam})

		// A board write cannot make a beam, so the entries are written to the board file directly.
		board := `{"version":1,"entries":[` +
			`{"id":1,"slug":"` + testBeam + `","title":"Beam","kind":"project","labels":["bug"],"beam":true},` +
			`{"id":2,"slug":"member-with-pair","title":"With pair","kind":"task","labels":["bug"],"project":"` + testBeam + `"},` +
			`{"id":3,"slug":"member-no-pair","title":"No pair","kind":"task","labels":["bug"],"project":"` + testBeam + `"}]}`
		if err := os.WriteFile(filepath.Join(hub.BoardDir(), "board.json"), []byte(board), 0o644); err != nil {
			tb.Fatalf("write board.json: %v", err)
		}
		if err := os.WriteFile(filepath.Join(hub.BoardDir(), fabriclayout.ShortnameFileName), []byte(testShort+"\n"), 0o644); err != nil {
			tb.Fatalf("write the shortname record: %v", err)
		}
	},
}

// beamHub copies the beam hub template into the test's own temp directory.
// It returns the hub and a location lookup by worktree name.
func beamHub(t *testing.T) (hub *hubforge.Hub, location func(name string) *lymcwd.Location) {
	t.Helper()
	hub = hubforge.CopyRegistered(t, beamHubRegistration)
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

// TestReadsFamily_OverTheBeamHub drives the decision seams and the project record commit over one copy of the beam hub.
// The orch chain of a record follows the origin records:
// a project record keeps the beam's own orch, and a task record leaves out the pair's own.
// The member pairs are the beam's local pairs, the member with a pair and the forked one, and not the member with none.
// A project record reaches the beam and every member pair, and a discussion record only the target's own runs.
// The beam's own live orch is the parent of a project record.
// A project record commit stages the project directory and leaves the discussion directory unstaged.
// The hub's shortname is removed last, so the parent read is refused naming the way forward.
// The steps share the hub in order, so they are not parallel.
func TestReadsFamily_OverTheBeamHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	hub, location := beamHub(t)
	beam := location(testBeam)

	t.Run("DecisionOrchChain", func(t *testing.T) {
		beamOrch, rootOrch := testShort+":"+testBeam+":orch", testShort+":orch"
		for _, tt := range []struct {
			name   string
			slug   string
			record runRecord
			want   []string
		}{
			{"ABeamsProjectRecordKeepsTheBeamsOwnOrch", testBeam, runRecord{project: true}, []string{beamOrch, rootOrch}},
			{"ATaskRecordLeavesOutThePairsOwnOrch", "member-with-pair", runRecord{}, []string{beamOrch, rootOrch}},
			{"ABeamsTaskRecordIsItsParentsAlone", testBeam, runRecord{}, []string{rootOrch}},
		} {
			chain, err := decisionOrchChain(location(tt.slug), tt.record)
			if err != nil {
				t.Fatalf("%s: decisionOrchChain(%s) = _, %v; want nil error", tt.name, tt.slug, err)
			}
			var got []string
			for _, orch := range chain {
				got = append(got, orch.Name)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("%s: decisionOrchChain(%s) = %q; want %q", tt.name, tt.slug, got, tt.want)
			}
		}
	})

	t.Run("DecisionSeamsAndTheProjectRecordCommit", func(t *testing.T) {
		pairs, err := memberPairs(beam, testBeam)
		if err != nil {
			t.Fatalf("memberPairs(%s) error = %v; want nil", testBeam, err)
		}
		var got []string
		for _, pair := range pairs {
			got = append(got, pair.WorktreeName)
		}
		slices.Sort(got)
		if want := []string{"forked-child", "member-with-pair"}; !slices.Equal(got, want) {
			t.Errorf("memberPairs(%s) = %v; want %v, the member with a pair and the forked pair, and not the member with no pair", testBeam, got, want)
		}

		strandsOf := func(worktree *lymcwd.Location) ([]string, error) {
			return []string{"strand-of-" + worktree.WorktreeName}, nil
		}
		for _, tt := range []struct {
			record runRecord
			want   []string
		}{
			{runRecord{project: true}, []string{"strand-of-forked-child", "strand-of-member-with-pair", "strand-of-" + testBeam}},
			{runRecord{}, []string{"strand-of-" + testBeam}},
		} {
			got, err := decisionReceivers(beam, tt.record, strandsOf)
			if err != nil {
				t.Fatalf("decisionReceivers(project %v) error = %v; want nil", tt.record.project, err)
			}
			slices.Sort(got)
			if !slices.Equal(got, tt.want) {
				t.Errorf("decisionReceivers(project %v) = %v; want %v", tt.record.project, got, tt.want)
			}
		}

		live := func(*lymcwd.Location) (bool, error) { return true, nil }
		beamOrch, err := agentname.Format(testShort, testBeam, agentname.RoleOrch)
		if err != nil {
			t.Fatalf("Format() error = %v; want nil", err)
		}
		if parent, err := decisionParent(beam, runRecord{project: true}, live); err != nil || parent.Name != beamOrch {
			t.Errorf("decisionParent() = %q, %v; want the beam's own orch %q", parent.Name, err, beamOrch)
		}

		requireProjectRecordCommitted(t, beam)

		if err := os.Remove(filepath.Join(hub.BoardDir(), fabriclayout.ShortnameFileName)); err != nil {
			t.Fatalf("remove the shortname record: %v", err)
		}
		if _, err := decisionParent(beam, runRecord{project: true}, live); err == nil || !strings.Contains(err.Error(), "lym fabric shortname") {
			t.Errorf("decisionParent() with no shortname error = %v; want a refusal naming `lym fabric shortname`", err)
		}
	})
}

// requireProjectRecordCommitted commits the project record of the beam and fails unless it reads back from HEAD.
// The discussion record beside it is left uncommitted.
func requireProjectRecordCommitted(t *testing.T, beam *lymcwd.Location) {
	t.Helper()
	record := runRecordOf(beam, "pawl")
	if !record.project {
		t.Fatalf("runRecordOf(%s, pawl).project = false; want a project record", testBeam)
	}
	for path, content := range map[string]string{record.path: "## Goal\n", loomengine.DiscussionDecisionRecord(beam): "# discussion\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s) error = %v; want nil", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v; want nil", path, err)
		}
	}

	if err := commitRunRecord(beam, record); err != nil {
		t.Fatalf("commitRunRecord() error = %v; want nil", err)
	}

	got, found, err := fabricengine.CommittedAnchoredFile(beam, record.rel)
	if err != nil || !found || string(got) != "## Goal\n" {
		t.Errorf("CommittedAnchoredFile(%s) = %q, %v, %v; want the project record committed", record.rel, got, found, err)
	}
	if _, found, err := fabricengine.CommittedAnchoredFile(beam, loomengine.DiscussionDecisionRecordRel()); err != nil || found {
		t.Errorf("CommittedAnchoredFile(discussion record) found = %v, %v; want the discussion record left uncommitted", found, err)
	}
}
