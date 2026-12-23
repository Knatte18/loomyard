// overviewweave_test.go pins how the overview attributes sessions to the implementer row's batches and agents.
// The implementer's state is written by its own engine and read back before the attribution runs.

package battencli

import (
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// weaveTranscript is a transcript's figures: its span in minutes ago and the tokens it used.
func weaveTranscript(name string, started, last int, fresh, cacheRead int64) transcriptFigures {
	return transcriptFigures{
		Name: name, Started: minutesAgo(started), Last: minutesAgo(last),
		Tokens: weaveTokensOf(fresh, cacheRead),
	}
}

// weaveTokensOf is the known tokens of fresh and cacheRead.
func weaveTokensOf(fresh, cacheRead int64) weaveTokens {
	return weaveTokens{Known: true, Fresh: fresh, CacheRead: cacheRead}
}

// TestImplementerAgents pins which session an attempt takes when several attempts reuse one strand name:
// the one that started in its window.
func TestImplementerAgents(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const reusedName = "ly:t:weaver"
	sessions := []sessionFigures{
		// Every session below carries one strand name, as reed gives it to each attempt once the last is gone.
		// This one started before the first attempt and fits no window.
		{Main: weaveTranscript(reusedName, 70, 66, 7, 0)},
		{
			Main:  weaveTranscript(reusedName, 50, 44, 2000, 5000),
			Forks: []transcriptFigures{weaveTranscript("", 46, 45, 100, 100)},
		},
		{Main: weaveTranscript(reusedName, 30, 25, 300, 10)},
		{Main: weaveTranscript(reusedName, 10, 6, 40, 0)},
		// A session with no strand name matches no attempt, not even an attempt with no strand name.
		{Main: weaveTranscript("", 4, 3, 9, 0)},
	}
	attempts := []*weaverengine.AttemptState{
		{Batch: 1, Number: 1, Rung: 1, BeganAt: stamp(minutesAgo(52)), StrandName: reusedName, Outcome: "failed"},
		{Batch: 1, Number: 2, Rung: 2, BeganAt: stamp(minutesAgo(40)), StrandName: reusedName, Outcome: "done"},
		{Batch: 3, Number: 1, Rung: 1, BeganAt: stamp(minutesAgo(20)), StrandName: reusedName, Outcome: "failed"},
		// No session started in this attempt's window.
		{Batch: 3, Number: 2, Rung: 1, BeganAt: stamp(minutesAgo(5)), StrandName: reusedName},
		{Batch: 4, Number: 1, Rung: 1, BeganAt: stamp(minutesAgo(3))},
	}

	dir := t.TempDir()
	scratch := filepath.Join(dir, "scratch")
	if err := weaverengine.SaveState(dir, scratch, &weaverengine.State{Attempts: attempts}); err != nil {
		t.Fatalf("SaveState() error = %v; want nil", err)
	}
	loaded, err := weaverengine.LoadState(dir, scratch)
	if err != nil || loaded == nil {
		t.Fatalf("LoadState() = %v, %v; want the saved state", loaded, err)
	}

	want := map[int][]weaveAgent{
		1: {
			{Label: "attempt 1, rung 1", Outcome: "failed", Start: minutesAgo(52), Last: minutesAgo(44), Tokens: weaveTokensOf(2100, 5100)},
			{Label: "attempt 2, rung 2", Outcome: "done", Start: minutesAgo(40), Last: minutesAgo(25), Tokens: weaveTokensOf(300, 10)},
		},
		3: {
			{Label: "attempt 1, rung 1", Outcome: "failed", Start: minutesAgo(20), Last: minutesAgo(6), Tokens: weaveTokensOf(40, 0)},
			{Label: "attempt 2, rung 1", Start: minutesAgo(5)},
		},
		4: {{Label: "attempt 1, rung 1", Start: minutesAgo(3)}},
	}
	if diff := cmp.Diff(want, weaverAgents(loaded.Attempts, sessions)); diff != "" {
		t.Errorf("weaverAgents() mismatch (-want +got):\n%s", diff)
	}
}
