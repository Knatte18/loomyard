// runshub_helper_test.go builds the landing tests' parent fixture from hub templates that hold their runs' pairs.
// A template is built once per test binary and per start state, so a test copies its pairs instead of adding them.

package loomcli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
)

// runsHubKey names the start state of a runs hub template:
// its run slugs in the order their pairs are added, and whether each run's work is committed.
type runsHubKey struct {
	slugs  string
	worked bool
}

// leftOutMemberSlugs are the batch members, after the leader and `three`, that the leave-out batch test leaves out.
var leftOutMemberSlugs = []string{
	"ended", "foreign", "fixed", "ruled", "unjudged", "paused", "moved", "orphan", "homeless", "behind", "requested",
}

// runsHubStartStates lists every start state a landing test copies; add a new one here.
var runsHubStartStates = []struct {
	slugs  []string
	worked bool
}{
	{[]string{"one"}, true},
	{[]string{"one", "two"}, true},
	{[]string{"one", "two", "three"}, true},
	{[]string{"one", "two", "three", "four"}, true},
	{[]string{"one", "three"}, true},
	{[]string{"one", "paused", "moved", "decided", "five", "six"}, true},
	{append([]string{"one", "three"}, leftOutMemberSlugs...), true},
	{[]string{"one"}, false},
	{[]string{"one", "two"}, false},
	{[]string{"one", "other"}, false},
	{[]string{"one", "two", "three"}, false},
}

// runsHubRegistrations holds the one registration of each start state in runsHubStartStates.
var runsHubRegistrations = func() map[runsHubKey]*hubforge.Registration {
	registrations := map[runsHubKey]*hubforge.Registration{}
	for _, state := range runsHubStartStates {
		pairs, worked := state.slugs, state.worked
		key := runsHubKey{slugs: strings.Join(pairs, ","), worked: worked}
		registrations[key] = &hubforge.Registration{
			Key:  fmt.Sprintf("loomcli-runs-%s-worked-%v", key.slugs, worked),
			Base: hubforge.Shape{Anchor: "."},
			Build: func(tb testing.TB, h *hubforge.Hub) {
				gitkit.Git(tb, h.PrimeWorktree(), "push", "-q", "-u", "origin", "HEAD")
				for _, slug := range pairs {
					hubforge.AddPair(tb, h, slug)
					if worked {
						gitkit.CommitFile(tb, h.PairCodeWorktree(slug), slug+".txt", slug+"\n", "the work of "+slug)
					}
				}
			},
		}
	}
	return registrations
}()

// runsHubRegistration returns the registration of the hub whose prime branch is on origin, with a pair per slug.
// With worked, each pair also holds its run's work commit, the one parentFixture.work makes.
// It fails the test when the start state is not in runsHubStartStates.
func runsHubRegistration(tb testing.TB, slugs []string, worked bool) *hubforge.Registration {
	tb.Helper()
	key := runsHubKey{slugs: strings.Join(slugs, ","), worked: worked}
	registration, found := runsHubRegistrations[key]
	if !found {
		tb.Fatalf("no runs hub template for slugs %q, worked %v; add the start state to runsHubStartStates", key.slugs, worked)
	}
	return registration
}

// newRunsFixture returns a parent fixture holding a run per slug under the prime.
// Each run has the pair and the pushed board entry parentFixture.addRun gives it.
// With worked, each run's work is committed as parentFixture.work commits it.
func newRunsFixture(t *testing.T, worked bool, slugs ...string) *parentFixture {
	t.Helper()
	boardkit.InstallReplay(t)
	h := hubforge.CopyRegistered(t, runsHubRegistration(t, slugs, worked))
	f := &parentFixture{t: t, h: h, branch: gitkit.CurrentBranch(t, h.PrimeWorktree()), branches: map[string]string{}}
	board := f.board()
	for _, slug := range slugs {
		f.branches[slug] = gitkit.CurrentBranch(t, h.PairCodeWorktree(slug))
		if _, err := board.UpsertTask(map[string]any{"slug": slug, "kind": "task", "title": slug, "labels": []string{"bug"}}); err != nil {
			t.Fatalf("seed the board entry %s: %v", slug, err)
		}
	}
	if err := board.PusherSync(); err != nil {
		t.Fatalf("push the board: %v", err)
	}
	return f
}
