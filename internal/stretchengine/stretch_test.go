// stretch_test.go computes one stretch from every kind of record and checks each figure, and one from no record at all.
// It also reads the flags that name a stretch.

package stretchengine_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stretchengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// at returns the given time of day of the tested day.
func at(hour, minute int) time.Time { return time.Date(2026, 11, 16, hour, minute, 0, 0, time.UTC) }

// ptr returns a pointer to value.
func ptr[T any](value T) *T { return &value }

// userEntry returns the user entry of text that starts a turn at when.
func userEntry(when time.Time, text string) shuttleengine.TranscriptEntry {
	return shuttleengine.TranscriptEntry{At: when, Role: shuttleengine.EntryUser, StartsTurn: true, UserTexts: []string{text}}
}

// endEntry returns the assistant entry that ends a turn at when.
func endEntry(when time.Time) shuttleengine.TranscriptEntry {
	return shuttleengine.TranscriptEntry{At: when, Role: shuttleengine.EntryAssistant, EndsTurn: true}
}

// fullInput returns records of every kind over 08:00 to 16:00.
func fullInput() stretchengine.Input {
	mail := creelengine.MessageLine(creelengine.Message{ID: 1, From: "ly:AUTONOMY", Body: "[autonomy] draft-offer: read the report"})
	slack := creelengine.MessageLine(creelengine.Message{ID: 2, From: "ly:SLACK", Body: "[a secret] plan: the operator's message"})
	notice := userEntry(at(9, 30), "<notice> "+mail)
	notice.FromEngine = true
	background := userEntry(at(10, 0), "<notice> a task ended")
	background.FromEngine = true
	cycle := userEntry(at(15, 0), "a command that compacts the context")
	cycle.ContextCycle = true
	firstLoad := userEntry(at(11, 40), "a request to load skills")
	firstLoad.SkillLoad = true
	cycleLoad := userEntry(at(15, 10), "a request to load skills again")
	cycleLoad.SkillLoad = true
	// A command that no assistant entry and no end follows.
	reload := userEntry(at(15, 20), "a command that reloads the plugins")
	reload.ContextCycle = true
	// The commands and the skill load of one cycle, only the load answered.
	clearing := userEntry(at(15, 12), "a command that clears the context")
	clearing.ContextCycle = true
	reloading := userEntry(at(15, 13), "a command that reloads the plugins after it")
	reloading.ContextCycle = true
	loading := userEntry(at(15, 14), "a request to load skills after both")
	loading.SkillLoad = true
	// The line written before a later command, which starts no turn.
	caveat := shuttleengine.TranscriptEntry{At: at(15, 30), Role: shuttleengine.EntryUser}
	working := shuttleengine.TranscriptEntry{At: at(9, 31), Role: shuttleengine.EntryAssistant, ToolCalls: make([]shuttleengine.ToolCall, 2)}

	// Eight heartbeats, one an hour: four runs each, but none at 12:30.
	var log []dobbyengine.LogEntry
	for hour := 8; hour < 16; hour++ {
		runs := []dobbyengine.LoggedRun{{Slug: "a", State: "running"}, {Slug: "b", State: "running"}, {Slug: "c", State: "landing"}, {Slug: "d", State: "halted"}, {Slug: "e", State: "parked"}}
		if hour == 12 {
			runs = nil
		}
		log = append(log, dobbyengine.LogEntry{At: at(hour, 30), Kind: dobbyengine.LogHeartbeat, Runs: runs})
	}
	log = append(log,
		dobbyengine.LogEntry{At: at(7, 0), Kind: dobbyengine.LogStartRefused, Slug: "early", Detail: "before the stretch"},
		dobbyengine.LogEntry{At: at(7, 50), Kind: dobbyengine.LogCatchUpFailed, Detail: "origin: no answer"},
		// A second failure, for another reason, ends the first.
		dobbyengine.LogEntry{At: at(8, 5), Kind: dobbyengine.LogCatchUpFailed, Detail: "refused: denied"},
		dobbyengine.LogEntry{At: at(8, 10), Kind: dobbyengine.LogCatchUpSucceeded},
		dobbyengine.LogEntry{At: at(12, 5), Kind: dobbyengine.LogStartsHeld, Detail: "4 runs in flight"},
		dobbyengine.LogEntry{At: at(12, 40), Kind: dobbyengine.LogRestarted, Build: "abc", BuildModified: true},
		dobbyengine.LogEntry{At: at(17, 0), Kind: dobbyengine.LogRestarted, Build: "installed after the stretch"},
	)

	return stretchengine.Input{
		Span: reportengine.Interval{From: at(8, 0), To: at(16, 0)},
		Host: "home",
		Timing: reportengine.TimingReport{Runs: []reportengine.TimingRun{
			{Slug: "a", Recipe: "darn", State: reportengine.RunStateInFlight, Start: at(7, 0), End: at(17, 0), Stops: []reportengine.TimingStop{
				{Kind: reportengine.StopKindStop, Class: "awaiting", Producer: "Plan", State: "awaiting", At: ptr(at(7, 30)), HoldSeconds: ptr(int64(3600)), Settler: "orch"},
				{Kind: reportengine.StopKindStop, Class: "awaiting", Producer: "Plan", State: "awaiting", At: ptr(at(9, 0)), HoldSeconds: ptr(int64(600)), Settler: "lym"},
				{Kind: reportengine.StopKindStop, Class: "no-note", Producer: "Weave", State: "blocked", Settler: "unknown"},
				{Kind: reportengine.StopKindBounce, Producer: "Review", State: "stuck", At: ptr(at(9, 5)), Settler: "judge"},
				{Kind: reportengine.StopKindBattenHalt, Producer: "Land", State: "blocked", At: ptr(at(16, 30)), HoldSeconds: ptr(int64(60)), Settler: "orch"},
			}},
			{Slug: "over", Recipe: "darn", State: reportengine.RunStateLanded, Start: at(5, 0), End: at(6, 0), Stops: []reportengine.TimingStop{
				{Kind: reportengine.StopKindStop, Class: "no-note", Producer: "Weave", State: "blocked", Settler: "unknown"},
			}},
		}},
		Landings: []reportengine.Landing{
			{Commit: "f1", Committed: at(9, 0), Kind: reportengine.LandingKindFix, Slug: "a-fix"},
			{Commit: "f2", Committed: at(13, 0), Kind: reportengine.LandingKindFix, Slug: "late-fix"},
			{Commit: "f3", Committed: at(9, 0), Kind: reportengine.LandingKindFeature, Slug: "a-feature"},
		},
		Build: stretchengine.Build{Label: "abc", Holds: map[string]bool{"f1": true}},
		Digest: reportengine.Digest{
			RecordStart: at(0, 0),
			Deliveries:  []reportengine.DigestDelivery{{Class: "landing", Wakes: 1}},
			NoEntry:     reportengine.DigestGroup{Chosen: []reportengine.DigestEvent{{Time: at(10, 0), Kind: "settle", Actor: "ly:orch", What: "a secret"}}},
			Entries: []reportengine.DigestGroup{{Slug: "a", Chosen: []reportengine.DigestEvent{
				{Time: at(9, 0), Kind: "triage", Actor: "ly:orch", What: "a secret", Why: "a secret"},
				{Time: at(9, 0), Kind: "settle", Actor: "lym", What: "settled alone"},
			}}},
		},
		Gate: []gateslot.RunRecord{
			{Slots: 4, WaitStart: at(9, 0), SlotsHeld: at(9, 30), Start: at(9, 30), End: at(10, 30)},
			{Slots: 9, Start: at(9, 0), End: at(10, 0), Carried: true},
		},
		Places: stretchengine.Places{Dobby: 5, Hub: 20},
		// The second dobby's starts were held before the stretch opened, and no line ends it.
		Dobbies: []stretchengine.DobbyLog{
			{Worktree: "prime", Entries: log},
			{Worktree: "beam", Entries: []dobbyengine.LogEntry{
				{At: at(7, 0), Kind: dobbyengine.LogStartsHeld, Detail: "no room"},
				{At: at(15, 30), Kind: dobbyengine.LogOther},
			}},
		},
		Orchs: []stretchengine.OrchSession{
			{Worktree: "prime", Read: shuttleengine.TranscriptRead{ID: "s", Started: at(6, 0), Entries: []shuttleengine.TranscriptEntry{
				userEntry(at(7, 0), "before the stretch"), endEntry(at(7, 1)),
				notice, working, userEntry(at(9, 32), "a line that came during the turn"), endEntry(at(9, 33)),
				background, endEntry(at(10, 1)),
				userEntry(at(11, 0), "a secret the operator typed"), endEntry(at(11, 2)),
				userEntry(at(11, 30), slack), endEntry(at(11, 31)),
				firstLoad, endEntry(at(11, 41)),
			}}},
			// A session killed in a turn and resumed later.
			{Worktree: "prime", Read: shuttleengine.TranscriptRead{ID: "k", Started: at(13, 0), Entries: []shuttleengine.TranscriptEntry{
				userEntry(at(13, 0), "typed before the kill"), {At: at(13, 1), Role: shuttleengine.EntryAssistant},
				userEntry(at(14, 0), "[lym] Carry on."), endEntry(at(14, 2)),
				cycle, endEntry(at(15, 1)),
				cycleLoad, endEntry(at(15, 11)),
				clearing, reloading, loading, endEntry(at(15, 15)),
				reload, caveat, userEntry(at(15, 30), "typed after the reload"), endEntry(at(15, 31)),
			}}},
		},
	}
}

func TestCompute_GivesEachFigureOfAStretch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := stretchengine.Compute(fullInput())

	check := func(name string, want, got any) {
		t.Helper()
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s mismatch (-want +got):\n%s", name, diff)
		}
	}
	check("Classes", []stretchengine.StopClass{
		{Class: "awaiting", Stops: 2, HeldSeconds: 2400, LongestSeconds: 1800, Settlers: map[string]int{"orch": 1, "lym": 1}},
		{Class: "no-note", Stops: 1, Untimed: 1, Settlers: map[string]int{"unknown": 1}},
	}, got.Classes)
	if first := got.Stops[0]; first.HoldSeconds != 3600 || first.HeldSeconds != 1800 {
		t.Errorf("the stop that began before the stretch = %+v; want 3600 seconds in all and 1800 in the stretch", first)
	}
	check("Runs", []stretchengine.Run{{Slug: "a", Recipe: "darn", State: reportengine.RunStateInFlight, Start: at(7, 0), End: at(17, 0)}}, got.Runs)
	check("Turns", []stretchengine.Turn{
		{Worktree: "prime", Session: "s", Starter: "mail from AUTONOMY: autonomy draft-offer", Start: at(9, 30), Seconds: 180, ToolCalls: 2},
		{Worktree: "prime", Session: "k", Starter: stretchengine.StarterCycle, Start: at(15, 12), Seconds: 180},
		{Worktree: "prime", Session: "s", Starter: stretchengine.StarterTyped, Start: at(11, 0), Seconds: 120},
		{Worktree: "prime", Session: "k", Starter: stretchengine.StarterLym, Start: at(14, 0), Seconds: 120},
		{Worktree: "prime", Session: "s", Starter: stretchengine.StarterBackground, Start: at(10, 0), Seconds: 60},
		{Worktree: "prime", Session: "s", Starter: "mail from SLACK", Start: at(11, 30), Seconds: 60},
		{Worktree: "prime", Session: "s", Starter: stretchengine.StarterSession, Start: at(11, 40), Seconds: 60},
		{Worktree: "prime", Session: "k", Starter: stretchengine.StarterTyped, Start: at(13, 0), Seconds: 60},
		{Worktree: "prime", Session: "k", Starter: stretchengine.StarterCycle, Start: at(15, 0), Seconds: 60},
		{Worktree: "prime", Session: "k", Starter: stretchengine.StarterCycle, Start: at(15, 10), Seconds: 60},
		{Worktree: "prime", Session: "k", Starter: stretchengine.StarterTyped, Start: at(15, 30), Seconds: 60},
		{Worktree: "prime", Session: "k", Starter: stretchengine.StarterCycle, Start: at(15, 20)},
	}, got.Turns)
	check("Holds", []stretchengine.StartHold{
		{Worktree: "beam", Kind: dobbyengine.LogStartsHeld, At: at(7, 0), HeldSeconds: 27000, Detail: "no room"},
		{Worktree: "prime", Kind: dobbyengine.LogStartsHeld, At: at(12, 5), Until: ptr(at(12, 40)), HeldSeconds: 2100, Detail: "4 runs in flight"},
		{Worktree: "prime", Kind: dobbyengine.LogCatchUpFailed, At: at(7, 50), Until: ptr(at(8, 5)), HeldSeconds: 300, Detail: "origin: no answer"},
		{Worktree: "prime", Kind: dobbyengine.LogCatchUpFailed, At: at(8, 5), Until: ptr(at(8, 10)), HeldSeconds: 300, Detail: "refused: denied"},
	}, got.Holds)
	check("HoldKinds", []stretchengine.HoldTally{
		{Kind: dobbyengine.LogStartsHeld, Times: 2, Seconds: 29100},
		{Kind: dobbyengine.LogCatchUpFailed, Times: 2, Seconds: 600},
	}, got.HoldKinds)
	check("Calls", []stretchengine.Call{{Time: at(9, 0), Kind: "triage", Slug: "a"}, {Time: at(10, 0), Kind: "settle"}}, got.Calls)
	check("Fixes", []stretchengine.Fix{
		{Slug: "a-fix", Commit: "f1", Landed: at(9, 0), InBuild: ptr(true), NextRestart: ptr(at(12, 40))},
		{Slug: "late-fix", Commit: "f2", Landed: at(13, 0), InBuild: ptr(false), NextRestart: ptr(at(17, 0))},
	}, got.Fixes)
	check("LastBuild", buildvcs.Identity{Revision: "abc", Modified: true}, stretchengine.LastBuild(fullInput().Dobbies, at(16, 0)))
	check("Hours[1]", stretchengine.Hour{Start: at(9, 0), Whole: true, RunsInFlight: ptr(4.0), RunsHalted: ptr(1.0), Stops: 1, OrchTurns: ptr(1), OrchSeconds: ptr(int64(180)),
		Gate: []stretchengine.GateHost{{Host: "home", Runs: 1, QueueSeconds: 1800, SlotsHeld: 2}}}, got.Hours[1])
	check("StandOut", []stretchengine.Outlier{
		{Hour: at(9, 0), Figure: "gate queue minutes on home", Value: 30},
		{Hour: at(9, 0), Figure: "gate slots held on home", Value: 2},
		{Hour: at(10, 0), Figure: "gate slots held on home", Value: 2},
		{Hour: at(12, 0), Figure: "runs in flight", Value: 0, Around: 4},
	}, got.StandOut)
	check("Notes", []string{"Gate runs: the record starts at 2026-11-16T09:00:00Z, so the hours before it say nothing.",
		"Dobby log of prime: the record starts at 2026-11-16T08:30:00Z, so the hours before it say nothing."}, got.Notes)

	if markdown := stretchengine.RenderMarkdown(got); strings.Contains(markdown, "secret") || !strings.Contains(markdown, "mail from AUTONOMY: autonomy draft-offer") {
		t.Errorf("the markdown quotes the operator or lacks a starter:\n%s", markdown)
	}
}

func TestCompute_ReportsAHubWithNoRecordsAsUnknown(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := stretchengine.Compute(stretchengine.Input{
		Span:  reportengine.Interval{From: at(8, 30), To: at(10, 0)},
		Notes: []string{"a note"},
		// The landing before the stretch counts toward neither figure of the note.
		Landings: []reportengine.Landing{
			{Commit: "u0", Committed: at(8, 0), Kind: reportengine.LandingKindUnmapped},
			{Commit: "u1", Committed: at(9, 0), Kind: reportengine.LandingKindUnmapped},
			{Commit: "m1", Committed: at(9, 30), Kind: reportengine.LandingKindFeature, Slug: "a-feature"},
		},
	})

	if len(got.Hours) != 2 || got.Hours[0].Whole || !got.Hours[1].Whole || got.Hours[1].RunsInFlight != nil || len(got.StandOut) != 0 {
		t.Errorf("Hours, StandOut = %+v, %+v; want a part hour and a whole one with no run figure, and none standing out", got.Hours, got.StandOut)
	}
	notes := strings.Join(got.Notes, "\n")
	for _, want := range []string{"a note", "Events: there is no record", "Gate runs: there is no record", "Orch turns: there is no record", "Dobby log: there is no record", "Fixes: no dobby log names the lym build", "Fixes: 1 of the 2 landings"} {
		if !strings.Contains(notes, want) {
			t.Errorf("Notes = %q; want one opening %q", got.Notes, want)
		}
	}
	if hour := got.Hours[1]; hour.OrchTurns != nil || hour.OrchSeconds != nil {
		t.Errorf("Hours[1] = %+v; want no orch figure without a transcript", hour)
	}
	markdown := stretchengine.RenderMarkdown(got)
	if !strings.Contains(markdown, stretchengine.HeadingFixes+"\n\nunknown\n") {
		t.Errorf("the markdown does not call the fixes unknown while half the landings have no run:\n%s", markdown)
	}
	for _, heading := range []string{stretchengine.HeadingTurns, stretchengine.HeadingGate, stretchengine.HeadingStarts, stretchengine.HeadingDeliveries} {
		if !strings.Contains(markdown, heading+"\n\nno data\n") {
			t.Errorf("the markdown gives %q a figure with no record:\n%s", heading, markdown)
		}
	}
}

func TestParseSpan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		since, until string
		want         reportengine.Interval
		wantErr      string
	}{
		{name: "DurationsBackFromNow", since: "8h", until: "2h", want: reportengine.Interval{From: at(4, 0), To: at(10, 0)}},
		{name: "TimesWithAnOffset", since: "2026-11-16T03:00:00+02:00", until: "2026-11-16T05:00:00Z", want: reportengine.Interval{From: at(1, 0), To: at(5, 0)}},
		{name: "NoUntilIsNow", since: "1h", want: reportengine.Interval{From: at(11, 0), To: at(12, 0)}},
		{name: "NoSince", wantErr: "--since is needed"},
		{name: "BadUntil", since: "8h", until: "noon", wantErr: "--until \"noon\""},
		{name: "UntilAfterNow", since: "8h", until: "2026-11-16T13:00:00Z", wantErr: "after now"},
		{name: "SinceAfterUntil", since: "1h", until: "2h", wantErr: "--since before --until"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := stretchengine.ParseSpan(tt.since, tt.until, at(12, 0))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ParseSpan() error = %v; want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("ParseSpan() = %v, %v; want %v", got, err, tt.want)
			}
		})
	}
}
