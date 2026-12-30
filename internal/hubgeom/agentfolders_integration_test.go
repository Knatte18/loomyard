// agentfolders_integration_test.go settles a run of an earlier build over one real hub pair and its records repository.

package hubgeom_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSettleAgentFolders_CarriesARunOfAnEarlierBuildOver(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, geometryHub)
	l, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(templatePrimeTaskA))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	anchor, planDir := l.AnchorPath(), planparser.PlanDir(l.AnchorPath())
	approved := func() bool {
		t.Helper()
		plan, err := planparser.ParsePlan(langtable.HubWithLanguages, planDir)
		if err != nil {
			t.Fatalf("ParsePlan() = %v; want nil", err)
		}
		return plan.Approved
	}

	const verdict = "_lym/reviews/plan/round-1-bouncer-verdict.md"
	earlier := map[string]string{verdict: "a verdict\n", "_lym/landing/beam-ready.json": "{}\n"}
	for name, data := range plankit.Render(plankit.Plan{Approved: true, Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
		Number: 1, Slug: "only", Summary: "summary", Intent: "intent.",
		Groups: []plankit.Group{{Label: "Edit", Targets: []string{"README.md"}}},
	}}}) {
		earlier["_lym/plan/"+name] = string(data)
	}
	filekit.WriteTree(t, anchor, earlier)
	rels := []string{"_lym/plan", "_lym/reviews", "_lym/landing/beam-ready.json"}
	if _, committed, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), l, rels, "test: an earlier build's run", fabricengine.SyncOptions{SkipPush: true}); err != nil || !committed {
		t.Fatalf("commit the earlier run: committed=%v err=%v", committed, err)
	}
	if approved() {
		t.Fatal("the plan is approved by the flag in its overview; want no approval before the run is settled")
	}
	if got, err := planparser.ApprovedOrFlagged(planDir); err != nil || !got {
		t.Errorf("ApprovedOrFlagged() before the settle = %t, %v; want true, nil", got, err)
	}

	// A settle whose commit fails leaves what it moved to the next one.
	// A lock on the branch lets the commit stage and then fail.
	records := fabricengine.RecordsWorktree(l)
	branch := strings.TrimSpace(gitkit.Git(t, records, "symbolic-ref", "HEAD"))
	refLock := strings.TrimSpace(gitkit.Git(t, records, "rev-parse", "--path-format=absolute", "--git-path", branch+".lock"))
	filekit.Write(t, refLock, "")
	if err := hubgeom.SettleAgentFolders(l); err == nil {
		t.Fatal("SettleAgentFolders() over a locked records branch = nil; want an error")
	}
	if err := os.Remove(refLock); err != nil {
		t.Fatal(err)
	}
	if err := hubgeom.SettleAgentFolders(l); err != nil {
		t.Fatalf("SettleAgentFolders() = %v; want nil", err)
	}
	if !approved() {
		t.Error("the plan an earlier build approved is not approved after the settle")
	}
	if want := filepath.Join(anchor, "_lym", "beam", "beam-ready.json"); loomengine.BeamReadyPath(l) != want {
		t.Errorf("BeamReadyPath() = %q; want %q", loomengine.BeamReadyPath(l), want)
	}
	// The index shows a removal that was staged and never committed as done, so read what HEAD holds.
	tracked := gitkit.Git(t, records, "ls-tree", "-r", "--name-only", "HEAD")
	for _, want := range []string{"_lym/reviews/plan/round-1/judge/round-1-bouncer-verdict.md", "_lym/beam/beam-ready.json", "_lym/plan-approval.yaml", "_lym/agent-folders.json"} {
		if !strings.Contains(tracked, want) {
			t.Errorf("the records repository does not track %s, so another machine would not get it; it tracks:\n%s", want, tracked)
		}
	}
	for _, gone := range []string{verdict, "_lym/landing/beam-ready.json"} {
		if strings.Contains(tracked, gone) {
			t.Errorf("the records repository still tracks %s", gone)
		}
	}

	// What an agent writes in the plan and in the old place of lym's record has no effect on a settled run.
	card := filepath.Join(planDir, "01-only.md")
	content, err := os.ReadFile(card)
	if err != nil {
		t.Fatal(err)
	}
	filekit.Write(t, card, strings.Replace(string(content), "intent.", "another intent.", 1))
	filekit.WriteTree(t, anchor, map[string]string{"_lym/landing/beam-landing.json": "{}\n"})
	if err := hubgeom.SettleAgentFolders(l); err != nil {
		t.Fatalf("second SettleAgentFolders() = %v; want nil", err)
	}
	if approved() {
		t.Error("a plan changed after its approval is still approved")
	}
	if _, err := os.Stat(loomengine.BeamLandingPath(l)); err == nil {
		t.Error("a landing record written in the old place of a settled run was taken over")
	}
}
