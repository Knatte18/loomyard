// broadrescue_test.go drives PushRescue on a real hub: a pair's tips reach origin on rescue branches, never on its own.

package fabricengine_test

import (
	"errors"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPushRescue_KeepsARescueBranchCurrentAndOpensANewOneOverARewrite drives PushRescue over one pushed pair.
// The first push opens a rescue branch named from the code branch and the time, holding the local tip.
// Origin's code branch stays where it was.
// A later commit moves the named rescue branch on.
// A rewrite of the local tip, as an amend makes, is rejected with ErrRescueMoved and leaves the rescue branch as it was;
// a push with no name then opens a new rescue branch.
// The records side rescues the records branch's tip.
func TestPushRescue_KeepsARescueBranchCurrentAndOpensANewOneOverARewrite(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	p := newSyncPair(t)
	originTip := refAt(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch)
	opened := time.Date(2026, 12, 7, 10, 15, 0, 0, time.UTC)
	first := commitFile(t, p.code, "work.txt", "work\n")

	rescue, err := fabricengine.PushRescue(t.Context(), p.location, p.slug, fabriclayout.RepoCode, "", opened)

	want := fabriclayout.Rescue{Repo: fabriclayout.RepoCode, Branch: p.codeBranch, Name: "rescue/" + p.codeBranch + "/20261207T101500Z", Tip: first}
	if err != nil || rescue != want {
		t.Fatalf("PushRescue(code, no name) = %+v, %v; want %+v, nil", rescue, err, want)
	}
	requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+want.Name, first)
	requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+p.codeBranch, originTip)

	second := commitFile(t, p.code, "more.txt", "more\n")
	if _, err := fabricengine.PushRescue(t.Context(), p.location, p.slug, fabriclayout.RepoCode, want.Name, opened.Add(time.Hour)); err != nil {
		t.Fatalf("PushRescue(code, %s) after a commit = %v; want nil", want.Name, err)
	}
	requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+want.Name, second)

	syncGit(t, p.code, "commit", "--quiet", "--amend", "-m", "amended")
	amended := refAt(t, p.code, "HEAD")
	if _, err := fabricengine.PushRescue(t.Context(), p.location, p.slug, fabriclayout.RepoCode, want.Name, opened.Add(2*time.Hour)); !errors.Is(err, fabricengine.ErrRescueMoved) {
		t.Errorf("PushRescue(code, %s) after an amend = %v; want ErrRescueMoved", want.Name, err)
	}
	requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+want.Name, second)
	reopened, err := fabricengine.PushRescue(t.Context(), p.location, p.slug, fabriclayout.RepoCode, "", opened.Add(2*time.Hour))
	wantReopened := "rescue/" + p.codeBranch + "/20261207T121500Z"
	if err != nil || reopened.Name != wantReopened || reopened.Tip != amended {
		t.Errorf("PushRescue(code, no name) after an amend = %+v, %v; want %s at %s", reopened, err, wantReopened, amended)
	}
	requireSyncTip(t, p.hub.CodeBare, "refs/heads/"+wantReopened, amended)

	recordsTip := commitFile(t, p.records, "notes.md", "notes\n")
	records, err := fabricengine.PushRescue(t.Context(), p.location, p.slug, fabriclayout.RepoRecords, "", opened)
	wantRecords := fabriclayout.Rescue{Repo: fabriclayout.RepoRecords, Branch: p.recordsBranch, Name: "rescue/" + p.recordsBranch + "/20261207T101500Z", Tip: recordsTip}
	if err != nil || records != wantRecords {
		t.Fatalf("PushRescue(records, no name) = %+v, %v; want %+v, nil", records, err, wantRecords)
	}
	requireSyncTip(t, p.hub.RecordsBare, "refs/heads/"+wantRecords.Name, recordsTip)
}
