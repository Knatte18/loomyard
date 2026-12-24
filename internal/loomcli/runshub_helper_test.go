// runshub_helper_test.go builds a parent fixture that holds runs,
// over a copy of a hub template that holds the runs' pairs.

package loomcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
)

// newRunsFixture returns a parent fixture holding a run per slug under the prime, over a copy of the queue hub template.
// Each slug must be one of the template's runs, whose work the template holds committed.
// Each run gets a pushed board entry: a task titled with its slug and labelled bug.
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
