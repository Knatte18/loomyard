// codetipsettle_integration_test.go covers the refusals of the reads that settle a code tip, judge a run record or pull:
// a records store that lost its layout and a process lacking a required seam.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOneRepositoryPairTips_RefuseARecordsStoreThatLostItsFetchRefspecs covers a records store with no layout.
// The settle and a pull each read the layout first.
// With the records store's origin fetch refspecs unset, a fetch moves no tracking ref of the records side.
// Each read refuses naming the refspecs to restore, and leaves the tracking refs and the records branch where they were.
func TestOneRepositoryPairTips_RefuseARecordsStoreThatLostItsFetchRefspecs(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "tips-layout"
	tests := []struct {
		name string
		read func(pair *lymcwd.Location) error
	}{
		{"FetchPairTips", func(pair *lymcwd.Location) error { return fabricengine.FetchPairTips(pair) }},
		{"FetchRecords", func(pair *lymcwd.Location) error { return fabricengine.FetchRecords(pair) }},
		{"ReturnToPreviousTransition", func(pair *lymcwd.Location) error {
			_, err := fabricengine.ReturnToPreviousTransition(pair, slug)
			return err
		}},
		{"Pull", func(pair *lymcwd.Location) error {
			f, err := fabricengine.Open(pair)
			if err != nil {
				return err
			}
			_, err = f.Pull(fabricengine.SyncOptions{})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			h := hubforge.NewOneRepoHub(t, hubforge.OneRepoOptions{})
			recordsBranch := fabriclayout.RecordsBranchName(hubforge.AddPair(t, h, slug).Branch)
			sibling := h.PairRecordsSibling(slug)
			want := "`git -C " + sibling + " config --replace-all remote.origin.fetch"
			before := gitkit.RevParse(t, sibling, "HEAD")
			gitkit.CommitFile(t, sibling, "ahead.txt", "ahead\n", "origin's next records commit")
			oneRepoPushNamespaced(t, sibling, recordsBranch)
			gitkit.Git(t, sibling, "reset", "--hard", before)
			trackingBefore := gitkit.Git(t, sibling, "for-each-ref", "--format=%(refname) %(objectname)", "refs/remotes/")
			gitkit.Git(t, sibling, "config", "--unset-all", "remote.origin.fetch")
			fabricengine.ForgetOriginNamespaceForTest(sibling)
			pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
			if err != nil {
				t.Fatalf("ResolveWorktree(%s): %v", slug, err)
			}

			err = tt.read(pair)

			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s error = %v; want one naming %q", tt.name, err, want)
			}
			if got := gitkit.Git(t, sibling, "for-each-ref", "--format=%(refname) %(objectname)", "refs/remotes/"); got != trackingBefore {
				t.Errorf("tracking refs = %q after the refused read; want them left as %q", got, trackingBefore)
			}
			if got := gitkit.RevParse(t, sibling, "HEAD"); got != before {
				t.Errorf("records store HEAD = %s after the refused read; want it left at %s", got, before)
			}
		})
	}
}

// TestRunRecordVerbs_RefuseAnUnsuppliedSeam is not parallel: it unsets a process-global seam.
func TestRunRecordVerbs_RefuseAnUnsuppliedSeam(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = "unsupplied"
	p := newPairFixture(t, slug)
	// Origin's records branch moves, so a verb that fetched would move the tracking ref.
	p.originCommit(p.weftBranch, "moved.txt", "moved\n", "another machine's commit")
	refs := func() string {
		return gitkit.RevParse(t, p.weftPath, "refs/remotes/origin/"+p.weftBranch) + " " +
			gitkit.RevParse(t, p.weftPath, "refs/heads/"+p.weftBranch)
	}
	before := refs()
	t.Cleanup(fabricengine.SetStatusCodec(nil))

	tests := []struct {
		name string
		call func() error
	}{
		{"UpstreamRunUnfinished", func() error {
			_, err := fabricengine.UpstreamRunUnfinished(p.location, nil)
			return err
		}},
		{"ReturnToPreviousTransition", func() error {
			_, err := fabricengine.ReturnToPreviousTransition(p.location, slug)
			return err
		}},
	}
	for _, tt := range tests {
		err := tt.call()
		if err == nil || !strings.Contains(err.Error(), string(fabriccore.SeamStatusCodec)) {
			t.Errorf("%s error = %v; want a refusal naming %s", tt.name, err, fabriccore.SeamStatusCodec)
		}
		if got := refs(); got != before {
			t.Errorf("%s left the tracking ref and the branch at %q; want %q", tt.name, got, before)
		}
	}

	// A pull needs the run-records paths, and refuses before either side moves.
	fabric, err := fabricengine.Open(p.location)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	heads := func() string {
		return gitkit.RevParse(t, p.location.WorktreePath(), "HEAD") + " " + gitkit.RevParse(t, p.weftPath, "HEAD")
	}
	headsBefore := heads()
	restore := fabricengine.SetRunRecordPaths(nil)
	result, err := fabric.Pull(fabricengine.SyncOptions{})
	restore()
	if err == nil || !strings.Contains(err.Error(), string(fabriccore.SeamRunRecordPaths)) {
		t.Errorf("Pull error = %v; want a refusal naming %s", err, fabriccore.SeamRunRecordPaths)
	}
	if got := heads(); got != headsBefore || result.Mutations.Len() != 0 {
		t.Errorf("Pull left the heads at %q with mutations %v; want %q and none", got, result.Mutations.Entries(), headsBefore)
	}

	// An add needs them too, and refuses before it creates even its lock file.
	const unmade = "unmade"
	restore = fabricengine.SetRunRecordPaths(nil)
	added, err := fabricengine.NewTopology(fabricengine.Config{}).Add(p.location, unmade, fabricengine.AddOptions{})
	restore()
	if err == nil || !strings.Contains(err.Error(), string(fabriccore.SeamRunRecordPaths)) {
		t.Errorf("Add error = %v; want a refusal naming %s", err, fabriccore.SeamRunRecordPaths)
	}
	if added.Mutations.Len() != 0 || gitkit.BranchExists(t, p.location.WorktreePath(), unmade) {
		t.Errorf("a refused Add recorded %v or made its branch; want neither", added.Mutations.Entries())
	}
	for _, path := range []string{fabricengine.WorktreePath(p.location, unmade), fabriclayout.TeardownLockPath(p.location.HubPath, unmade)} {
		if _, statErr := os.Lstat(path); !os.IsNotExist(statErr) {
			t.Errorf("%s stands after a refused Add (stat error = %v)", path, statErr)
		}
	}
}
