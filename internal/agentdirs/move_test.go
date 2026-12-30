// move_test.go covers the move of an earlier build's files, over one run directory tree per test.

package agentdirs_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentdirs"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMoveAgentFiles_MovesEachAgentFileOnceAndLeavesLymsFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	anchor := t.TempDir()
	places := map[string]string{
		"_lym/reviews/code/round-2-review.md":                   "_lym/reviews/code/round-2/reviewer/round-2-review.md",
		"_lym/reviews/code/round-2-review.lens-tests.md":        "_lym/reviews/code/round-2/reviewer/round-2-review.lens-tests.md",
		"_lym/reviews/code/round-2-review-20260820T101500Z.md":  "_lym/reviews/code/round-2/reviewer/round-2-review-20260820T101500Z.md",
		"_lym/reviews/code/round-2-fixer-report.md":             "_lym/reviews/code/round-2/fixer/round-2-fixer-report.md",
		"_lym/reviews/code/round-2-bouncer-verdict.md":          "_lym/reviews/code/round-2/judge/round-2-bouncer-verdict.md",
		"_lym/reviews/code/round-2-bouncer-ledger.md":           "_lym/reviews/code/round-2/judge/round-2-bouncer-ledger.md",
		"_lym/reviews/code/round-2-verification.md":             "_lym/reviews/code/round-2/verifier/round-2-verification.md",
		"_lym/reviews/code/round-3-focus.md":                    "_lym/reviews/code/round-3/focus/round-3-focus.md",
		"_lym/reviews/code-20260820T101500Z/round-12-review.md": "_lym/reviews/code-20260820T101500Z/round-12/reviewer/round-12-review.md",
		"_lym/shed/self/stop-marker":                            "_lym/shed/self/writer/stop-marker",
		"_lym/shed/self/condition-stop-marker":                  "_lym/shed/self/writer/condition-stop-marker",
		"_lym/shed/self/arbiter/attempt-1/verdict.yaml":         "_lym/shed/self/arbiter/attempt-1/agent/verdict.yaml",
		"_lym/shed/self/tackler/attempt-2/verdict.yaml":         "_lym/shed/self/tackler/attempt-2/agent/verdict.yaml",
		"_lym/shed/self/tackler/attempt-2/case-brief.md":        "_lym/shed/self/tackler/attempt-2/agent/case-brief.md",
		"_lym/drift/expected.yaml":                              "_lym/drift/expect/expected.yaml",
		"_lym/drift/judgement.yaml":                             "_lym/drift/judge/judgement.yaml",
		"_lym/raddle/proposal.yaml":                             "_lym/raddle/agent/proposal.yaml",
	}
	lyms := []string{
		"_lym/reviews/code/round-2-acceptance.md", "_lym/reviews/code/round-2-facts.md", "_lym/reviews/code/round-2-snapshot.json",
		"_lym/reviews/code/round-2-escalation.md", "_lym/reviews/code/round-2-circling-decision.md", "_lym/reviews/code/settle-record.json",
		"_lym/reviews/code/round-2-review.assist-assist.md", "_lym/reviews/code/round-2-review.parent.yaml",
		"_lym/shed/self/status.json", "_lym/shed/self/seed.json", "_lym/shed/self/arbiter/attempt-1/prompt.md",
		"_lym/drift/scope.json", "_lym/drift/judged.json", "_lym/raddle/approval.json", "_lym/raddle/state.json",
	}
	files := map[string]string{}
	for earlier := range places {
		files[earlier] = earlier
	}
	for _, path := range lyms {
		files[path] = path
	}
	filekit.WriteTree(t, anchor, files)

	if err := agentdirs.MoveAgentFiles(anchor); err != nil {
		t.Fatalf("MoveAgentFiles() = %v; want nil", err)
	}
	if moves, _, err := agentdirs.PendingMoves(anchor); err != nil || len(moves) != len(places) {
		t.Errorf("PendingMoves() = %d moves, %v; want %d, nil", len(moves), err, len(places))
	}
	for earlier, present := range places {
		requireFile(t, anchor, present, earlier)
		if _, err := os.Stat(filepath.Join(anchor, earlier)); err == nil {
			t.Errorf("%s still exists after the move", earlier)
		}
	}
	for _, path := range lyms {
		requireFile(t, anchor, path, path)
	}

	if err := agentdirs.ForgetPendingMoves(anchor); err != nil {
		t.Fatalf("ForgetPendingMoves() = %v; want nil", err)
	}
	if err := agentdirs.MoveAgentFiles(anchor); err != nil {
		t.Fatalf("second MoveAgentFiles() = %v; want nil", err)
	}
	if moves, owed, err := agentdirs.PendingMoves(anchor); err != nil || owed {
		t.Errorf("PendingMoves() after a second move = %v, %v, %v; want nothing pending", moves, owed, err)
	}
}

func TestAdopt_TakesTheLaterOfTwoVerdicts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const earlier, present = "_lym/reviews/plan/round-1-bouncer-verdict.md", "_lym/reviews/plan/round-1/judge/round-1-bouncer-verdict.md"
	written := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		earlierAge time.Duration
		want       string
	}{
		{"AnAgentOfAnEarlierBuildWroteItsFileAgain", time.Minute, "earlier"},
		{"ALeftoverIsOlder", -time.Minute, "present"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			filekit.WriteTree(t, anchor, map[string]string{earlier: "earlier", present: "present"})
			for path, at := range map[string]time.Time{earlier: written.Add(tt.earlierAge), present: written} {
				if err := os.Chtimes(filepath.Join(anchor, path), at, at); err != nil {
					t.Fatal(err)
				}
			}
			if err := agentdirs.Adopt(filepath.Join(anchor, present)); err != nil {
				t.Fatalf("Adopt() = %v; want nil", err)
			}
			requireFile(t, anchor, present, tt.want)
		})
	}
}

// requireFile fails t unless the file at rel under anchor holds want.
func requireFile(t *testing.T, anchor, rel, want string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(anchor, rel))
	if err != nil || string(got) != want {
		t.Errorf("ReadFile(%s) = %q, %v; want %q", rel, got, err, want)
	}
}
