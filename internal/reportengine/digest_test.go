// digest_test.go tests ComputeDigest over a fixture span of the event record and a fixture board.

package reportengine

import (
	"reflect"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestComputeDigest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	since := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	at := func(hour, minute int) time.Time { return time.Date(2026, 12, 3, hour, minute, 0, 0, time.UTC) }
	status := func(s string) *string { return &s }
	board := []boardengine.Task{
		{Handle: "T1", Slug: "alpha", Title: "Alpha", Status: status("halted · Darn-Write")},
		{Handle: "T2", Slug: "beta", Title: "Beta", Status: status("done")},
		{Handle: "T3", Slug: "gamma", Title: "Gamma", Status: status("running · Weave")},
		{Handle: "T4", Slug: "delta", Title: "Delta"},
		{Handle: "T5", Slug: "epsilon", Title: "Epsilon"},
	}
	alpha := hubevents.Entry{Handle: "T1", Slug: "alpha"}
	beta := hubevents.Entry{Handle: "T2", Slug: "beta"}
	events := []hubevents.Event{
		{Time: at(8, 0), Actor: "ly:DOBBY", Entry: alpha, Kind: hubevents.KindHalt, What: "halted at Darn-Write"},
		{Time: at(8, 5), Actor: "ly:orch", Entry: alpha, Kind: hubevents.KindSlackPost, What: "[operator] severe halt alpha gate: first"},
		{Time: at(8, 10), Actor: "ly:orch", Entry: alpha, Kind: hubevents.KindSlackPost, What: "[operator] severe halt alpha gate: second"},
		{Time: at(8, 20), Actor: "ly:orch", Entry: alpha, Kind: hubevents.KindSettle, What: "circling continue", Why: "the finding is in scope"},
		{Time: at(9, 0), Actor: "ly:DOBBY", Entry: beta, Kind: hubevents.KindLanding, What: "landed on main"},
		{Time: at(9, 1), Actor: "ly:orch", Entry: hubevents.Entry{Slug: "beta:"}, Kind: hubevents.KindSlackPost, What: "[operator] merge ready beta: the pull request"},
		{Time: at(9, 30), Actor: "ly:orch", Entry: hubevents.Entry{Handle: "T4"}, Kind: hubevents.KindBoardWrite, What: "changed delta", Why: "bundle the notes"},
		{Time: at(10, 0), Actor: "operator", Kind: hubevents.KindConfigChange, What: "report.event_retention_days 14 to 7", Why: "a shorter record"},
		{Time: at(10, 5), Actor: "operator", Kind: hubevents.KindBoardWrite, What: "created a note"},
		{Time: at(10, 10), Actor: "ly:DOBBY", Entry: hubevents.Entry{Slug: "gone"}, Kind: hubevents.KindRunStart, What: "started"},
		{Time: at(10, 15), Actor: "operator", Entry: hubevents.Entry{Handle: "T1", Slug: "alpha-old"}, Kind: hubevents.KindBoardWrite, What: "changed alpha-old"},
		{Time: at(10, 20), Actor: "ly:orch", Entry: hubevents.Entry{Slug: "alpha-old:"}, Kind: hubevents.KindSlackPost, What: "[operator] held alpha-old: findings open"},
		{Time: at(10, 25), Actor: "operator", Entry: hubevents.Entry{Handle: "T3", Slug: "gone"}, Kind: hubevents.KindBoardWrite, What: "removed T3 gone"},
		{Time: at(10, 30), Actor: "operator", Entry: alpha, Kind: hubevents.KindBoardWrite, What: "renamed alpha-old to alpha"},
		{Time: at(10, 35), Actor: "ly:orch", Entry: hubevents.Entry{Handle: "B1", Slug: "note-a"}, Kind: hubevents.KindBoardWrite, What: "created B1 note-a (note)", Why: "a bug seen"},
		{Time: at(10, 40), Actor: "ly:orch", Entry: hubevents.Entry{Handle: "T5", Slug: "epsilon"}, Kind: hubevents.KindBoardWrite, What: "created T5 epsilon (task); merged B1 note-a into epsilon", Why: "bundle the note"},
	}
	shown := func(event hubevents.Event) DigestEvent {
		return DigestEvent{Time: event.Time, Kind: event.Kind, Actor: event.Actor, What: event.What, Why: event.Why}
	}
	group := func(handle, slug, title string, run *DigestRun) DigestGroup {
		return DigestGroup{Handle: handle, Slug: slug, Title: title, Run: run, Landed: []DigestEvent{}, Halted: []DigestEvent{}, Chosen: []DigestEvent{}, Waiting: []DigestWait{}}
	}
	alphaRun, gammaRun := &DigestRun{State: "halted", Row: "Darn-Write"}, &DigestRun{State: "running", Row: "Weave"}

	wantAlpha := group("T1", "alpha", "Alpha", alphaRun)
	wantAlpha.Halted = []DigestEvent{shown(events[0])}
	wantAlpha.Waiting = []DigestWait{{Wait: "severe halt", DigestEvent: shown(events[2])}, {Wait: "held", DigestEvent: shown(events[11])}}
	wantAlpha.Chosen = []DigestEvent{shown(events[3])}
	wantAlpha.Other = 3
	// A done entry is headed by its slug alone, as a removed one is.
	wantBeta := group("", "beta", "Beta", nil)
	wantBeta.Landed = []DigestEvent{shown(events[4])}
	wantBeta.Other = 1
	wantDelta := group("T4", "delta", "Delta", nil)
	wantDelta.Chosen = []DigestEvent{shown(events[6])}
	// The merged note's events join the entry it was folded into.
	wantEpsilon := group("T5", "epsilon", "Epsilon", nil)
	wantEpsilon.Chosen = []DigestEvent{shown(events[14]), shown(events[15])}
	// The removed entry's handle is gamma's by now, so its group shows none.
	wantGone := group("", "gone", "", nil)
	wantGone.Other = 2
	wantNoEntry := group("", "", "", nil)
	wantNoEntry.Chosen = []DigestEvent{shown(events[7])}
	wantNoEntry.Other = 1

	recordStart := time.Date(2026, 12, 2, 22, 0, 0, 0, time.UTC)
	lateStart := at(6, 0)
	tests := []struct {
		name  string
		span  hubevents.Span
		board []boardengine.Task
		want  Digest
	}{
		{
			"a span inside the record groups by entry into landed, halted, chosen and waiting parts",
			hubevents.Span{Events: events, Start: recordStart},
			board,
			Digest{Since: since, RecordStart: recordStart, Entries: []DigestGroup{
				wantAlpha, wantBeta, wantDelta, wantEpsilon, group("T3", "gamma", "Gamma", gammaRun), wantGone,
			}, NoEntry: wantNoEntry},
		},
		{
			"a span reaching back before the record notes where the record starts and shows the board's runs",
			hubevents.Span{Start: lateStart},
			board,
			Digest{Since: since, RecordStart: lateStart, PredatesRecord: true, Entries: []DigestGroup{
				group("T1", "alpha", "Alpha", alphaRun), group("T3", "gamma", "Gamma", gammaRun),
			}, NoEntry: group("", "", "", nil)},
		},
		{
			"an empty record predates every span",
			hubevents.Span{},
			nil,
			Digest{Since: since, PredatesRecord: true, Entries: []DigestGroup{}, NoEntry: group("", "", "", nil)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := ComputeDigest(tt.span, tt.board, since); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ComputeDigest() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
