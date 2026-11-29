// removeremote_integration_test.go covers Remove's remote branch deletion under --remote.
// It covers the opt-in deletion of the pair's weft branch on the remote, and the lease on that delete.
//
// Every hub here is built through hubforge, per the hubforge Fabric-Fixture Invariant.
// The assertions read the weft remote from the hub's RecordsBare field, and every one goes through exported API.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRemove_LeasedWeftDelete asserts the lease on Remove's delete of the weft branch on origin:
// an origin lacking the local tip is pushed it, and the delete is leased on the pushed tip.
// It also asserts that an origin tip ahead of the local one is reported as the second archive tag.
// A row sets a package-level hook, so neither the test nor its rows are parallel.
func TestRemove_LeasedWeftDelete(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("OriginLackingTheLocalTipIsPushedThenDeletedUnderALeaseOnThePushedTip", func(t *testing.T) {
		const slug = "leased-pushed-tip"
		weftBranch := fabriclayout.RecordsBranchName(slug)
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
		tip := gitkit.CommitFile(t, h.PairRecordsSibling(slug), "_lym/record.txt", "run record\n", "record")
		var originAtDelete string
		fabricengine.SetRemoveBeforeWeftDeleteHookForTest(t, func() {
			originAtDelete = gitkit.RevParse(t, h.RecordsBare, weftBranch)
		})

		res, err := h.Topology.Remove(h.Location, slug, false, true, "")
		if err != nil {
			t.Fatalf("Remove error = %v", err)
		}
		if originAtDelete != tip {
			t.Errorf("origin weft branch right before the delete = %q; want the pushed local tip %s", originAtDelete, tip)
		}
		if !res.RemoteBranchDeleted || res.RemoteBranchError != "" || res.RemoteBranchKeptReason != "" {
			t.Errorf("RemoteBranchDeleted = %v, RemoteBranchError = %q, RemoteBranchKeptReason = %q; want the pushed branch deleted", res.RemoteBranchDeleted, res.RemoteBranchError, res.RemoteBranchKeptReason)
		}
		if gitkit.BranchExists(t, h.RecordsBare, weftBranch) {
			t.Errorf("weft branch %q still on origin", weftBranch)
		}
	})

	t.Run("AMovedOriginTipIsReportedAsTheOriginArchiveTag", func(t *testing.T) {
		const slug = "leased-origin-ahead"
		weftBranch := fabriclayout.RecordsBranchName(slug)
		h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
		hubforge.AddPairWith(t, h, slug, fabricengine.AddOptions{})
		pushCommitToOrigin(t, h.RecordsBare, weftBranch)
		originTip := gitkit.RevParse(t, h.RecordsBare, weftBranch)

		res, err := h.Topology.Remove(h.Location, slug, false, false, "")
		if err != nil {
			t.Fatalf("Remove error = %v", err)
		}
		if want := fabriclayout.ArchiveTagName(slug, originTip); res.OriginArchiveTag != want {
			t.Errorf("OriginArchiveTag = %q; want %q", res.OriginArchiveTag, want)
		}
	})
}
