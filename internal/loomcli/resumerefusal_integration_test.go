// resumerefusal_integration_test.go pins what `loom resume` does past the reed config load, after a hub reconcile.
// It also pins that the session bootstrap commits an origin record a crash left untracked.
// It runs git and the built lym but no tmux server: a resume with no live driver refuses before it brings reed up.
// The reconcile half, which refuses at reed's config load, is pinned by TestLoomVerbsOverABadReedPair.

package loomcli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoomResumeRefusesWithoutLiveDriverAndBootstrapHealsAnOriginRecord runs two steps over one wired pair, in order.
// `loom resume` reconciles a hub with no build stamp.
// It then gets past the reed config load.
// The stamp exists afterwards, and the verb reaches the run's own state.
// It refuses over the missing driver with the way forward, never over a config.
// A refused resume brings no reed session up, so reed's state file for the pair is never written.
// The bootstrap then commits an origin record a crash left untracked.
// The crash wrote the record to disk in the bootstrap's first step and died before its third committed it.
// The next bootstrap finds the record already on disk with a matching value and needs no write of its own,
// and it still commits the untracked record, as the status file already self-heals.
// Left untracked, the record would permanently fail `fabricengine.Clean`'s first Preflight precondition row.
func TestLoomResumeRefusesWithoutLiveDriverAndBootstrapHealsAnOriginRecord(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	exe := lymbin.Build(t)
	_, loc, worktree, slug := newWiredPairFixture(t)

	t.Run("resume reconciles then refuses without a live driver", func(t *testing.T) {
		seedGoDriverRun(t, loc)
		seedAndCommitStatus(t, loc, slug)
		deleteBoardLensesDefault(t, loc)

		out, exit, err := runLoomCLIWithEnvNoFatal(exe, worktree, skipWalkPush, 60*time.Second, "loom", "resume")
		if err != nil {
			t.Fatalf("loom resume: %v; output: %s", err, out)
		}

		if _, err := os.Stat(hubStampPath(loc)); err != nil {
			t.Errorf("hub build stamp after loom resume: %v; want it written", err)
		}
		if exit != 1 || !strings.Contains(out, "no live driver") || !strings.Contains(out, "lym loom start") {
			t.Errorf("loom resume exit = %d, output %s; want the no-live-driver refusal naming lym loom start", exit, out)
		}
		reedGeom, err := hubgeom.ReedGeometry(loc)
		if err != nil {
			t.Fatalf("reed geometry: %v", err)
		}
		reedStatePath := filepath.Join(reedGeom.AnchorPath, lymdirs.DotLymDirName, "reed.json")
		if _, statErr := os.Stat(reedStatePath); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("reed state file %s after loom resume: stat error = %v; want it absent: a refused resume never brings reed up", reedStatePath, statErr)
		}
	})

	t.Run("bootstrap commits an origin record left untracked", func(t *testing.T) {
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
	})
}
