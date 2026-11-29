// rejectedtakeover_integration_test.go holds the diverged pair, a pair whose records branch origin moved past.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
)

// divergedPair is a pushed pair with a local transition on each side.
// Another machine moved its records branch on origin with a commit of its own.
type divergedPair struct {
	*pairFixture
	slug string
	// recordsOrigin is origin's records tip, the other machine's commit.
	recordsOrigin string
	// codeOrigin is origin's code tip.
	codeOrigin string
	// localRecords is the local records tip before any push.
	localRecords string
}

// newDivergedPair builds the pair slug with another machine's commit planted on origin's records branch.
func newDivergedPair(t *testing.T, slug string) *divergedPair {
	t.Helper()

	p := newPairFixture(t, slug)
	d := &divergedPair{pairFixture: p, slug: slug}
	d.codeOrigin = bareBranchTip(t, p.hub.CodeBare, p.warpBranch)
	gitkit.CommitFile(t, p.warpPath, "warp-file.txt", "warp\n", "code transition")
	d.localRecords = gitkit.CommitFile(t, p.weftPath, "weft-file.txt", "weft\n", "records transition")
	d.recordsOrigin = p.originCommit(p.weftBranch, "origin-file.txt", "origin\n", "another machine's commit")
	return d
}

// requireNothingPushed fails the test unless both origin tips and the local records tip are as before the push.
// It also fails when a failed-push record or a mail stands.
func (d *divergedPair) requireNothingPushed(t *testing.T) {
	t.Helper()

	if got := bareBranchTip(t, d.hub.RecordsBare, d.weftBranch); got != d.recordsOrigin {
		t.Errorf("origin records tip = %s; want it unchanged at %s", got, d.recordsOrigin)
	}
	if got := bareBranchTip(t, d.hub.CodeBare, d.warpBranch); got != d.codeOrigin {
		t.Errorf("origin code tip = %s; want it unchanged at %s", got, d.codeOrigin)
	}
	if got := gitkit.RevParse(t, d.weftPath, "HEAD"); got != d.localRecords {
		t.Errorf("local records tip = %s; want no replay, so %s", got, d.localRecords)
	}
	requireNoFailedPush(t, d.hub.Location.HubPath)
	if len(d.fake.lines) != 0 {
		t.Errorf("mails = %q; want none", d.fake.lines)
	}
}
