// runshub_helper_test.go builds the landing tests' parent fixture.
// The fixture is a copy of a hub template that holds the runs' pairs.
// The template is built once per test binary, so a test copies its pairs instead of adding them.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
)

// newRunsFixture returns a parent fixture holding a run per slug under the prime, over a copy of the queue hub template.
// Each slug must be a run of queueRuns, whose work the template holds committed.
// Each run gets the pushed board entry parentFixture.addRun gives it.
func newRunsFixture(t *testing.T, slugs ...string) *parentFixture {
	t.Helper()
	boardkit.InstallReplay(t)
	h := copyHubTemplate(t, queueHubRegistration)
	f := &parentFixture{t: t, h: h, branch: gitkit.CurrentBranch(t, h.PrimeWorktree()), branches: map[string]string{}}
	board := f.board()
	for _, slug := range slugs {
		f.branches[slug] = gitkit.CurrentBranch(t, h.PairCodeWorktree(slug))
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "kind": "task", "title": slug, "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed the board entry %s: %v", slug, err)
		}
	}
	if err := board.PusherSync(t.Context()); err != nil {
		t.Fatalf("push the board: %v", err)
	}
	return f
}
