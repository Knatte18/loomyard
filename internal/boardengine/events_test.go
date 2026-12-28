// events_test.go covers the events the board's writes and replay losses record in the hub's event record.
// Its tests run with git skipped.

package boardengine_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestAppendReplayLossesNamesABoardEntryForTheBoardsFindingsAlone(t *testing.T) {
	tiergate.Require(t, 0)
	// Not parallel: the environment is shared by every test in the process.
	t.Setenv("BOARD_SKIP_GIT", "1")
	b, dir := newTestBoard(t)
	if _, err := b.UpsertTask(map[string]any{"slug": "my-task", "title": "Mine", "kind": "task", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask() = %v; want nil", err)
	}

	boardengine.AppendReplayLosses(dir, "loom:orch", []fabricengine.ReplayLoss{
		{Finding: fabriclayout.ReplayFinding{Replayer: "board", Entry: "my-task", Field: "title", Reason: "origin changed it too"}},
		{Refused: true, Finding: fabriclayout.ReplayFinding{Replayer: "heddle", Entry: "my-task", Reason: "no target"}},
	})

	span, err := hubevents.ReadSpan(dir, time.Time{})
	if err != nil {
		t.Fatalf("ReadSpan() = %v; want nil", err)
	}
	got := map[string]hubevents.Event{}
	for _, e := range span.Events {
		got[e.Kind] = e
	}
	tests := []struct {
		kind  string
		entry hubevents.Entry
		what  string
	}{
		{hubevents.KindReplayLost, hubevents.Entry{Handle: "T1", Slug: "my-task"}, "the board replay lost the local change to title of my-task to origin's: origin changed it too"},
		{hubevents.KindReplayRefused, hubevents.Entry{}, "the heddle replay refused the local change to my-task: no target"},
	}
	for _, tt := range tests {
		if e := got[tt.kind]; e.Entry != tt.entry || e.What != tt.what {
			t.Errorf("%s event entry, what = %+v, %q; want %+v, %q", tt.kind, e.Entry, e.What, tt.entry, tt.what)
		}
	}
}

func TestBoardWritesRecordEvents(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	b, dir := newTestBoard(t, withStudyTypes)

	if _, err := b.WithWhy("the operator asked for it").UpsertTask(map[string]any{"slug": "my-task", "title": "Mine", "kind": "task", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask() = %v; want nil", err)
	}
	if err := b.SetRunStatus("my-task", "running"); err != nil {
		t.Fatalf("SetRunStatus() = %v; want nil", err)
	}
	if err := b.SetStatus("my-task", nil); err != nil {
		t.Fatalf("SetStatus() = %v; want nil", err)
	}
	if _, err := b.UpsertTask(map[string]any{"slug": "my-note", "title": "Note", "kind": "note", "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask() = %v; want nil", err)
	}
	if _, _, err := b.MergeTasks([]string{"my-note"}, map[string]any{"slug": "merged-task", "title": "Merged", "kind": "task", "labels": bugLabels}, nil); err != nil {
		t.Fatalf("MergeTasks() = %v; want nil", err)
	}
	if _, err := b.UpsertTask(map[string]any{"slug": "study", "title": "Study", "kind": "task", "labels": studyLabels}); err != nil {
		t.Fatalf("UpsertTask() = %v; want nil", err)
	}
	if err := b.SetStatus("study", nil); err != nil {
		t.Fatalf("SetStatus() = %v; want nil", err)
	}

	span, err := hubevents.ReadSpan(dir, time.Time{})
	if err != nil {
		t.Fatalf("ReadSpan() = %v; want nil", err)
	}
	type event struct{ kind, actor, handle, slug, what, why string }
	want := []event{
		{hubevents.KindBoardWrite, hubevents.ActorOperator, "T1", "my-task", "created T1 my-task (task)", "the operator asked for it"},
		{hubevents.KindBoardWrite, hubevents.ActorOperator, "T1", "my-task", "changed T1 my-task: status running → none", ""},
		{hubevents.KindBoardWrite, hubevents.ActorOperator, "B1", "my-note", "created B1 my-note (note)", ""},
		{hubevents.KindBoardWrite, hubevents.ActorOperator, "T2", "merged-task", "created T2 merged-task (task); merged B1 my-note into merged-task", ""},
		{hubevents.KindBoardWrite, hubevents.ActorOperator, "T3", "study", "created T3 study (task)", ""},
		{hubevents.KindBoardWrite, hubevents.ActorOperator, "T3", "study", "changed T3 study: released, status draft → none; created U1 study-decisions (note)", ""},
	}
	var got []event
	for _, e := range span.Events {
		got = append(got, event{e.Kind, e.Actor, e.Entry.Handle, e.Entry.Slug, e.What, e.Why})
	}
	if len(got) != len(want) {
		t.Fatalf("recorded events = %+v; want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %+v; want %+v", i, got[i], want[i])
		}
	}
	if merged, into := boardengine.MergesInWriteText(want[3].what); len(merged) != 1 || merged[0] != "my-note" || into != "merged-task" {
		t.Errorf("MergesInWriteText(%q) = %v, %q; want [my-note], %q", want[3].what, merged, into, "merged-task")
	}
}
