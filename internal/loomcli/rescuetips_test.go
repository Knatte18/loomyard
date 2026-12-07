// rescuetips_test.go drives the pusher's rescue seam over a real pair: which rescue branch each attempt pushes.

package loomcli

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRescueRunTips_KeepsOneRescueBranchUntilTheTipIsRewritten(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, pairHubShape)
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree(%s) = %v; want nil", hubforge.TemplatePairSlug, err)
	}
	code := pair.WorktreePath()
	now := time.Date(2026, 12, 7, 10, 15, 0, 0, time.UTC)
	rescue := rescueRunTips(pair, func() time.Time { return now })
	attempt := func() rescued {
		t.Helper()
		pushed, err := rescue([]string{fabriclayout.RepoCode})
		if err != nil || len(pushed) != 1 {
			t.Fatalf("rescue(code) = %+v, %v; want one rescue branch", pushed, err)
		}
		now = now.Add(time.Hour)
		return pushed[0]
	}

	gitkit.CommitFile(t, code, "work.txt", "work\n", "work")
	first := attempt()
	gitkit.CommitFile(t, code, "more.txt", "more\n", "more")
	second := attempt()
	gitkit.Git(t, code, "commit", "--quiet", "--amend", "-m", "amended")
	third := attempt()

	if !first.opened || second.opened || !third.opened {
		t.Errorf("opened = %t, %t, %t; want true, false, true", first.opened, second.opened, third.opened)
	}
	if second.Name != first.Name || third.Name == first.Name {
		t.Errorf("rescue branches = %s, %s, %s; want the first kept and a new one over the rewrite", first.Name, second.Name, third.Name)
	}
	entry, _, err := pushledger.Read(pair.HubPath, pushledger.RecordsKey(fabricengine.RecordsWorktree(pair)))
	if err != nil || len(entry.Rescues) != 1 || entry.Rescues[0] != third.Rescue {
		t.Errorf("ledger rescues = %+v, %v; want %+v alone", entry.Rescues, err, third.Rescue)
	}
}
