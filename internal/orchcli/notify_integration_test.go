// notify_integration_test.go proves PrimeOrchStrand over a real hub:
// from a task worktree it names the prime's orch strand, and answers not recorded when the prime records none.
// It also proves that a beam member's notice goes to the beam's orch.

package orchcli

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNotifyPrime_QueuesInThePrimeOnly(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name       string
		strand     string
		reedStrand string
		wantName   string
		wantRec    bool
	}{
		{"a GUID the reed state holds is named by the reed state", "g1", "g1", "tst:orch-held", true},
		{"no GUID recorded is not recorded", "", "", "", false},
		{"a GUID the reed state does not hold takes the fixed orch name", "g2", "g1", "tst:orch", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			hubforge.AddPair(t, h, "notify-task")
			task, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("notify-task"))
			if err != nil {
				t.Fatalf("ResolveWorktree task: %v", err)
			}
			if tt.strand != "" {
				if err := orchengine.SaveState(PrimePaths(h.Location), orchengine.State{Phase: orchengine.PhaseIdle, Strand: tt.strand}); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
			}
			if tt.reedStrand != "" {
				reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: tt.reedStrand, Name: "tst:orch-held"}}}
				if err := reedengine.SaveState(filepath.Join(h.Location.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
					t.Fatalf("reedengine.SaveState: %v", err)
				}
			}

			primeOfTask, err := resolvePrime(task)
			if err != nil {
				t.Fatalf("resolvePrime(task): %v", err)
			}
			gotName, gotRecorded, err := PrimeOrchStrand(primeOfTask)
			if err != nil {
				t.Fatalf("PrimeOrchStrand() error = %v; want nil", err)
			}
			if gotName != tt.wantName || gotRecorded != tt.wantRec {
				t.Errorf("PrimeOrchStrand() = %q, %v; want %q, %v", gotName, gotRecorded, tt.wantName, tt.wantRec)
			}
		})
	}
}

func TestParentOrchStrand(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, "m", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("b"))
	if err != nil {
		t.Fatalf("ResolveWorktree(b): %v", err)
	}
	member, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("m"))
	if err != nil {
		t.Fatalf("ResolveWorktree(m): %v", err)
	}
	if err := orchengine.SaveState(orchPaths(beam), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "beam-guid"}); err != nil {
		t.Fatalf("SaveState(b): %v", err)
	}
	beamOrch := hubforge.TestShortname + ":b:orch"
	beamReed := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "beam-guid", Name: beamOrch}}}
	if err := reedengine.SaveState(filepath.Join(beam.AnchorPath(), lymdirs.DotLymDirName), beamReed); err != nil {
		t.Fatalf("reedengine.SaveState: %v", err)
	}

	parent, err := nearestLiveParent(member, func(*lymcwd.Location) (bool, error) { return true, nil })

	if want := (hubgeom.Parent{Name: beamOrch, Worktree: "b"}); err != nil || parent != want {
		t.Errorf("nearestLiveParent(m) = (%+v, %v); want (%+v, nil)", parent, err, want)
	}
}
