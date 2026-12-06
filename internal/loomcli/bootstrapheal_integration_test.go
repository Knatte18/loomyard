// bootstrapheal_integration_test.go pins that the session bootstrap commits an origin record a crash left untracked.
// It runs git over a real wired pair and drives the bootstrap's own sequence in process, so it needs no tmux server.

package loomcli

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestSeedAndCommitBootstrap_CommitsAnOriginRecordLeftUntracked asserts that the origin record self-heals after a crash.
// The pair has the record written to disk by the bootstrap's first step but not committed by its third.
// The process died in between.
// The next bootstrap finds the record already on disk with a matching value and needs no write of its own,
// and it still commits the untracked record, as the status file already self-heals.
// Left untracked, the record would permanently fail `fabricengine.Clean`'s first Preflight precondition row.
func TestSeedAndCommitBootstrap_CommitsAnOriginRecordLeftUntracked(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	_, loc, worktree, slug := newWiredPairFixture(t)
	waitForFixtureProcessesToExit(t, fixtureProcessPatience)
	seedGoDriverRun(t, loc)
	c := &loomCLI{runID: shedrun.SelfRunID}
	if err := c.wire(loc, worktree); err != nil {
		t.Fatalf("wire: %v", err)
	}

	recordsDir := fabricengine.RecordsWorktree(loc)
	originRel := filepath.Join(loc.AnchorRel, fabriclayout.OriginRecordRel())

	// Roll the pair back to a legacy shape.
	// The pair then tracks no origin record at all, as if it had been created before the record existed.
	gitkit.Git(t, recordsDir, "rm", "-q", "--", originRel)
	gitkit.Git(t, recordsDir, "commit", "-m", "test: simulate legacy pair with no origin record")

	// Simulate the crash: write the record to disk through the production primitive the bootstrap's first step uses.
	// The write is not committed.
	if err := fabricengine.WriteOrigin(fabricengine.NewMutations(""), loc, slug, fabriclayout.Origin{ParentBranch: "main"}); err != nil {
		t.Fatalf("WriteOrigin (simulated crash write): %v", err)
	}
	if status := recordsPathspecStatus(t, recordsDir, originRel); status == "" {
		t.Fatalf("origin record status before the healing bootstrap = clean; want the simulated crash to leave it uncommitted")
	}

	// The bootstrap needs no --parent: ReadOrigin finds the record on disk with a matching value.
	if _, _, stage, err := c.seedAndCommitBootstrap(slug, ""); err != nil {
		t.Fatalf("healing seedAndCommitBootstrap() = stage %d, %v; want success", stage, err)
	}

	if status := recordsPathspecStatus(t, recordsDir, originRel); status != "" {
		t.Errorf("origin record status after the healing bootstrap = %q; want it committed and clean", status)
	}
}
