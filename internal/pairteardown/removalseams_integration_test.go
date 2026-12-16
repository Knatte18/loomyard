//go:build !windows

// removalseams_integration_test.go drives the single calls of a pair's removal over one hub:
// the deletion of a run's record, and the pull request close that names the task branch.
// Its flow is not parallel, since one step captures the process-global logger.

package pairteardown_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRemovalSeams drives the removal's single calls over one hub, one step after another.
// The record steps pin that only a cancelled record is deleted unless any state is asked for.
// They also pin that a tracked record's removal is committed.
// The pull request step runs last, since it seeds the fabric config with a branch prefix.
// It is not parallel, because the pull request step captures the process-global logger.
func TestRemovalSeams(t *testing.T) {
	tiergate.Require(t, 1)

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	td, err := pairteardown.New(h.Location)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	cancelledRecordTests := []struct {
		name        string
		slug        string
		state       shedengine.State
		tracked     bool
		anyState    bool
		wantRemoved bool
	}{
		{"CancelledRecordTheRecordsHeadDoesNotTrackIsDeletedWithNoCommit", "cancelled-untracked", shedengine.StateCancelled, false, false, true},
		{"CancelledRecordTheRecordsHeadTracksIsDeletedAndTheRemovalCommitted", "cancelled-tracked", shedengine.StateCancelled, true, false, true},
		{"RunningRecordStays", "running-tracked", shedengine.StateRunning, true, false, false},
		{"RunningRecordIsDeletedAndTheRemovalCommittedWhenAnyStateIsAsked", "running-any-state", shedengine.StateRunning, true, true, true},
	}
	for _, tt := range cancelledRecordTests {
		t.Run("RemoveRecord_"+tt.name, func(t *testing.T) {
			writeStatus(t, h.Location, tt.slug, shedengine.Status{State: tt.state, CurrentProducer: "Run-Shed"})
			if tt.tracked {
				if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), h.Location, []string{shedrun.RunDirRel(h.Location, tt.slug)}, "seed the run record", fabricengine.EnvSyncOptions()); err != nil || !committed {
					t.Fatalf("seed commit = committed %v, error %v; want a commit", committed, err)
				}
			}

			removed, err := td.RemoveRecordForTest(tt.slug, tt.anyState)

			if err != nil || removed != tt.wantRemoved {
				t.Fatalf("removeRecord(%q, %v) = %v, %v; want %v, nil", tt.slug, tt.anyState, removed, err, tt.wantRemoved)
			}
			if _, statErr := os.Stat(shedrun.RunDir(h.Location, tt.slug)); os.IsNotExist(statErr) != tt.wantRemoved {
				t.Errorf("stat of the run directory = %v; want it gone: %v", statErr, tt.wantRemoved)
			}
			if tt.tracked {
				if _, found, err := fabricengine.CommittedAnchoredFile(h.Location, shedrun.StatusRel(h.Location, tt.slug)); err != nil || found == tt.wantRemoved {
					t.Errorf("the records HEAD tracks the status = %v, %v; want tracked: %v", found, err, !tt.wantRemoved)
				}
			}
		})
	}

	// The close names the pair's bare slug when fabric.branch_prefix is set over a pair made under the empty prefix.
	t.Run("ClosePairPullRequest_NamesTheBareSlugBranchOfAPairMadeBeforeAPrefix", func(t *testing.T) {
		const slug = "pr-bare"
		hubforge.AddPair(t, h, slug)
		hubforge.SeedFabricConfig(t, h, "branch_prefix: hanf/\npathspec: \"\"\n")
		td, err := pairteardown.New(h.Location)
		if err != nil {
			t.Fatalf("New() error = %v", err)
		}
		logs := logcapture.CaptureVerbose(t)

		pairteardown.ClosePairPullRequestForTest(td, slug)

		if !strings.Contains(logs.String(), "branch="+slug) || strings.Contains(logs.String(), "hanf/") {
			t.Errorf("log does not name the bare slug %q as the task branch, or names the prefixed branch:\n%s", slug, logs.String())
		}
	})
}
