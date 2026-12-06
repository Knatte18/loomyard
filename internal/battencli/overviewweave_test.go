// overviewweave_test.go pins how the overview attributes sessions to the implementer row's batches and agents.
// Each implementer's state is written by its own engine and read back before the attribution runs.

package battencli

import (
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// weaveTranscript is a transcript's figures: its span in minutes ago and the tokens it used.
func weaveTranscript(id, name string, started, last int, fresh, cacheRead int64) transcriptFigures {
	return transcriptFigures{
		ID: id, Name: name, Started: minutesAgo(started), Last: minutesAgo(last),
		Tokens: weaveTokens{Known: true, Fresh: fresh, CacheRead: cacheRead},
	}
}

// weaveTokensOf is the known tokens of fresh and cacheRead.
func weaveTokensOf(fresh, cacheRead int64) weaveTokens {
	return weaveTokens{Known: true, Fresh: fresh, CacheRead: cacheRead}
}

// agentsOfRun attributes sessions to the agents of one run, reading the implementer's state back from disk.
type agentsOfRun func(t *testing.T, sessions []sessionFigures) (map[int][]weaveAgent, *weaveAgent)

// weaverRun returns the attribution of a Weaver run whose state holds attempts.
func weaverRun(attempts []*weaverengine.AttemptState) agentsOfRun {
	return func(t *testing.T, sessions []sessionFigures) (map[int][]weaveAgent, *weaveAgent) {
		t.Helper()
		dir := t.TempDir()
		scratch := filepath.Join(dir, "scratch")
		if err := weaverengine.SaveState(dir, scratch, &weaverengine.State{Attempts: attempts}); err != nil {
			t.Fatalf("SaveState() error = %v; want nil", err)
		}
		loaded, err := weaverengine.LoadState(dir, scratch)
		if err != nil || loaded == nil {
			t.Fatalf("LoadState() = %v, %v; want the saved state", loaded, err)
		}
		return weaverAgents(loaded.Attempts, sessions), nil
	}
}

// websterRun returns the attribution of a webster run whose state is st.
func websterRun(st *websterengine.State) agentsOfRun {
	return func(t *testing.T, sessions []sessionFigures) (map[int][]weaveAgent, *weaveAgent) {
		t.Helper()
		dir := t.TempDir()
		scratch := filepath.Join(dir, "scratch")
		if err := websterengine.SaveState(dir, scratch, st); err != nil {
			t.Fatalf("SaveState() error = %v; want nil", err)
		}
		loaded, err := websterengine.LoadState(dir, scratch)
		if err != nil || loaded == nil {
			t.Fatalf("LoadState() = %v, %v; want the saved state", loaded, err)
		}
		return websterAgents(loaded, sessions)
	}
}

func TestImplementerAgents(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const reusedName = "ly:t:weaver"
	weaverSessions := []sessionFigures{
		// Every session below carries one strand name, as reed gives it to each attempt once the last is gone.
		// This one started before the first attempt and fits no window.
		{Main: weaveTranscript("s0", reusedName, 70, 66, 7, 0)},
		{
			Main:  weaveTranscript("s1", reusedName, 50, 44, 2000, 5000),
			Forks: []transcriptFigures{weaveTranscript("agent-a.jsonl", "", 46, 45, 100, 100)},
		},
		{Main: weaveTranscript("s2", reusedName, 30, 25, 300, 10)},
		{Main: weaveTranscript("s3", reusedName, 10, 6, 40, 0)},
		// A session with no strand name matches no attempt, not even an attempt with no strand name.
		{Main: weaveTranscript("s4", "", 4, 3, 9, 0)},
	}
	weaverAttempts := []*weaverengine.AttemptState{
		{Batch: 1, Number: 1, Rung: 1, BeganAt: stamp(minutesAgo(52)), StrandName: reusedName, Outcome: "failed"},
		{Batch: 1, Number: 2, Rung: 2, BeganAt: stamp(minutesAgo(40)), StrandName: reusedName, Outcome: "done"},
		{Batch: 3, Number: 1, Rung: 1, BeganAt: stamp(minutesAgo(20)), StrandName: reusedName, Outcome: "failed"},
		// No session started in this attempt's window.
		{Batch: 3, Number: 2, Rung: 1, BeganAt: stamp(minutesAgo(5)), StrandName: reusedName},
		{Batch: 4, Number: 1, Rung: 1, BeganAt: stamp(minutesAgo(3))},
	}

	websterSessions := []sessionFigures{
		{
			Main: weaveTranscript("m", "", 90, 10, 1000, 0),
			Forks: []transcriptFigures{
				weaveTranscript("agent-1.jsonl", "", 80, 70, 500, 0),
				weaveTranscript("agent-2.jsonl", "", 15, 12, 200, 0),
				weaveTranscript("agent-3.jsonl", "", 40, 35, 150, 0),
			},
		},
		{
			Main:  weaveTranscript("old", "", 120, 118, 25, 0),
			Forks: []transcriptFigures{weaveTranscript("agent-0.jsonl", "", 100, 95, 50, 0)},
		},
		{Main: weaveTranscript("r1", "", 60, 55, 300, 0)},
		{Main: weaveTranscript("r3", "", 70, 65, 80, 0)},
	}
	websterState := &websterengine.State{
		MasterSessionID: "m",
		CurrentBatch:    3,
		SeenForkTranscripts: []string{
			"/projects/x/old/subagents/agent-0.jsonl", "/projects/x/m/subagents/agent-1.jsonl", "/projects/x/m/subagents/agent-3.jsonl",
		},
		State: runplan.State{Batches: map[int]*runplan.BatchState{
			1: {Kind: "fork", Terminal: true, Status: "done", SessionID: "m", ForkTranscripts: []string{"/projects/x/m/subagents/agent-1.jsonl"}},
			// A batch an earlier master forked, then two recoveries finished.
			2: {
				Kind: "recovery", Terminal: true, Status: "done", SessionID: "old",
				ForkTranscripts: []string{"/projects/x/old/subagents/agent-0.jsonl"}, RecoverySessions: []string{"r1", "r2"},
			},
			// The batch in flight holds the master's fork no batch has been given yet.
			3: {Kind: "fork", SessionID: "m"},
			// A batch begun again as a fork after a recovery: the later fork finished it.
			4: {
				Kind: "fork", Terminal: true, Status: "done", SessionID: "m",
				ForkTranscripts: []string{"/projects/x/m/subagents/agent-3.jsonl"}, RecoverySessions: []string{"r3"},
			},
			// A recovery runs after a fork whose transcript is not found.
			5: {
				Kind: "recovery", SessionID: "m",
				ForkTranscripts: []string{"/projects/x/m/subagents/agent-9.jsonl"}, RecoverySessions: []string{"r1"},
			},
		}},
	}
	goneMasterState := &websterengine.State{
		MasterSessionID: "gone",
		State: runplan.State{Batches: map[int]*runplan.BatchState{
			1: {Kind: "fork", Terminal: true, Status: "done", ForkTranscripts: []string{"/projects/x/m/subagents/agent-1.jsonl"}},
		}},
	}

	tests := []struct {
		name       string
		sessions   []sessionFigures
		run        agentsOfRun
		wantAgents map[int][]weaveAgent
		wantMaster *weaveAgent
	}{
		{
			name:     "Weaver attempts that reuse one strand name each take the session that started in their window",
			sessions: weaverSessions,
			run:      weaverRun(weaverAttempts),
			wantAgents: map[int][]weaveAgent{
				1: {
					{Label: "attempt 1, rung 1", Outcome: "failed", Start: minutesAgo(52), Last: minutesAgo(44), Tokens: weaveTokensOf(2100, 5100)},
					{Label: "attempt 2, rung 2", Outcome: "done", Start: minutesAgo(40), Last: minutesAgo(25), Tokens: weaveTokensOf(300, 10)},
				},
				3: {
					{Label: "attempt 1, rung 1", Outcome: "failed", Start: minutesAgo(20), Last: minutesAgo(6), Tokens: weaveTokensOf(40, 0)},
					{Label: "attempt 2, rung 1", Start: minutesAgo(5)},
				},
				4: {{Label: "attempt 1, rung 1", Start: minutesAgo(3)}},
			},
		},
		{
			name:     "webster batches list forks and recoveries in the order they began, and the master counts its earlier masters",
			sessions: websterSessions,
			run:      websterRun(websterState),
			wantAgents: map[int][]weaveAgent{
				1: {{Label: "fork 1", Outcome: "done", Start: minutesAgo(80), Last: minutesAgo(70), Tokens: weaveTokensOf(500, 0)}},
				2: {
					{Label: "fork 1", Outcome: "ended", Start: minutesAgo(100), Last: minutesAgo(95), Tokens: weaveTokensOf(50, 0)},
					{Label: "recovery 1", Outcome: "ended", Start: minutesAgo(60), Last: minutesAgo(55), Tokens: weaveTokensOf(300, 0)},
					{Label: "recovery 2", Outcome: "done"},
				},
				3: {{Label: "fork 1", Start: minutesAgo(15), Last: minutesAgo(12), Tokens: weaveTokensOf(200, 0)}},
				4: {
					{Label: "recovery 1", Outcome: "ended", Start: minutesAgo(70), Last: minutesAgo(65), Tokens: weaveTokensOf(80, 0)},
					{Label: "fork 1", Outcome: "done", Start: minutesAgo(40), Last: minutesAgo(35), Tokens: weaveTokensOf(150, 0)},
				},
				5: {
					{Label: "fork 1", Outcome: "ended"},
					{Label: "recovery 1", Start: minutesAgo(60), Last: minutesAgo(55), Tokens: weaveTokensOf(300, 0)},
				},
			},
			wantMaster: &weaveAgent{Label: "master", Start: minutesAgo(120), Last: minutesAgo(10), Tokens: weaveTokensOf(1025, 0)},
		},
		{
			name:     "webster has no master line when the master's transcript is not found",
			sessions: websterSessions,
			run:      websterRun(goneMasterState),
			wantAgents: map[int][]weaveAgent{
				1: {{Label: "fork 1", Outcome: "done", Start: minutesAgo(80), Last: minutesAgo(70), Tokens: weaveTokensOf(500, 0)}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			agents, master := tt.run(t, tt.sessions)
			if diff := cmp.Diff(tt.wantAgents, agents); diff != "" {
				t.Errorf("agents mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tt.wantMaster, master); diff != "" {
				t.Errorf("master mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
