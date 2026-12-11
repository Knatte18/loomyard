// queue_test.go — the release queue: the stamp a release writes, the queue's order and places, and MoveInQueue.

package boardengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// queueStart is the clock time the queue tests start from.
var queueStart = time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)

// newQueueBoard returns a board over a fresh directory whose writes stamp *now and run as the session strandName.
func newQueueBoard(t *testing.T, now *time.Time, strandName string) (*boardengine.Board, string) {
	t.Helper()
	path := t.TempDir()
	return boardengine.New(boardengine.Config{Path: path, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true,
		Clock: func() time.Time { return *now }, StrandName: strandName}), path
}

// releasedAt reads the release stamp of slug on b.
func releasedAt(t *testing.T, b *boardengine.Board, slug string) time.Time {
	t.Helper()
	task, found, err := b.GetTask(slug)
	if err != nil || !found {
		t.Fatalf("GetTask(%q) = %+v, %v, %v; want the entry", slug, task, found, err)
	}
	return task.Released
}

func TestReleaseStamp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := queueStart
	b, _ := newQueueBoard(t, &now, "")
	empty, running := "", "running · Darn-Write"

	steps := []struct {
		name  string
		write func() error
		want  time.Time
	}{
		{"a new task is a draft with no stamp", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "a", "title": "A", "kind": "task", "labels": bugLabels})
			return err
		}, time.Time{}},
		{"the release stamps it", func() error { return b.SetStatus("a", nil) }, queueStart.Add(time.Hour)},
		{"an edit keeps the stamp", func() error {
			_, err := b.UpsertTask(map[string]any{"slug": "a", "brief": "changed"})
			return err
		}, queueStart.Add(time.Hour)},
		{"a run claim keeps the stamp", func() error { return b.SetStatus("a", &running) }, queueStart.Add(time.Hour)},
		{"an empty status after a run keeps the stamp and the place", func() error { return b.SetStatus("a", nil) }, queueStart.Add(time.Hour)},
		{"a draft again keeps the old stamp", func() error { return b.SetStatus("a", &empty) }, queueStart.Add(time.Hour)},
		{"a release of the draft stamps it again", func() error { return b.SetStatus("a", nil) }, queueStart.Add(6 * time.Hour)},
		{"done keeps the stamp", func() error { return b.SetStatus("a", strPtr(boardengine.StatusDone)) }, queueStart.Add(6 * time.Hour)},
		{"a reopened done task is stamped as released again", func() error { return b.SetStatus("a", nil) }, queueStart.Add(8 * time.Hour)},
	}
	for i, step := range steps {
		now = queueStart.Add(time.Duration(i) * time.Hour)
		if err := step.write(); err != nil {
			t.Fatalf("%s: write = %v; want nil", step.name, err)
		}
		if got := releasedAt(t, b, "a"); !got.Equal(step.want) {
			t.Errorf("%s: released = %v; want %v", step.name, got, step.want)
		}
	}

	if _, err := b.UpsertTask(map[string]any{"slug": "a", "released": queueStart.Format(time.RFC3339)}); err == nil || !strings.Contains(err.Error(), `"released"`) {
		t.Errorf("upsert naming released = %v; want the unknown-field refusal naming it", err)
	}

	// The stamp of the reopened step, which the merge and the rename below leave alone.
	reopened := queueStart.Add(8 * time.Hour)
	now = queueStart.Add(20 * time.Hour)
	if _, _, err := b.MergeTasks([]string{"a"}, map[string]any{"slug": "a", "title": "A", "kind": "task", "labels": bugLabels}, nil); err != nil {
		t.Fatalf("MergeTasks(a into itself) = %v; want nil", err)
	}
	if got := releasedAt(t, b, "a"); !got.Equal(reopened) {
		t.Errorf("released after a merge into the same slug = %v; want %v", got, reopened)
	}
	if _, err := b.Rename("a", "renamed"); err != nil {
		t.Fatalf("Rename(a, renamed) = %v; want nil", err)
	}
	if got := releasedAt(t, b, "renamed"); !got.Equal(reopened) {
		t.Errorf("released after a rename = %v; want %v", got, reopened)
	}

	// A Sketch's promote releases the task in the write that makes it one.
	sketches := boardengine.New(boardengine.Config{Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-",
		Types: append(slices.Clone(testTypes), boardengine.Label{Name: boardengine.SketchType}), Labels: testLabels, SkipGit: true,
		Clock: func() time.Time { return now }})
	if _, err := sketches.UpsertTask(map[string]any{"slug": "plan", "title": "Plan", "kind": "note", "labels": []string{boardengine.SketchType, "undecided"}}); err != nil {
		t.Fatalf("UpsertTask(plan) = %v; want nil", err)
	}
	if err := sketches.StoreDecisionRecord("plan", []byte("sketch record\n")); err != nil {
		t.Fatalf("StoreDecisionRecord(plan) = %v; want nil", err)
	}
	now = queueStart.Add(30 * time.Hour)
	if _, err := sketches.PromoteTo("plan", shedrun.RecipeRaddle, "", nil); err != nil {
		t.Fatalf("PromoteTo(plan) = %v; want nil", err)
	}
	if got := releasedAt(t, sketches, "plan"); !got.Equal(now) {
		t.Errorf("released of the promoted Sketch = %v; want %v", got, now)
	}
}

func TestQueueOrderAndPositions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	day := func(month time.Month, d int) time.Time { return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC) }
	draft := boardengine.StatusDraft
	task := func(slug string, released time.Time) boardengine.Task {
		return boardengine.Task{Slug: slug, Kind: boardengine.KindTask, Released: released}
	}
	legacy := task("legacy", time.Time{})
	legacy.Created = day(1, 1)
	front := task("front", day(4, 1))
	front.Front = true
	member := task("member", day(1, 15))
	member.Project = "beam"
	drafted := task("drafted", day(1, 2))
	drafted.Status = &draft
	tasks := []boardengine.Task{
		task("newer", day(3, 1)),
		drafted,
		task("tie-a", day(5, 1)),
		{Slug: "beam", Kind: boardengine.KindProject, Beam: true},
		member,
		task("older", day(2, 1)),
		front,
		task("undated", time.Time{}),
		legacy,
		task("tie-b", day(5, 1)),
	}

	var order []string
	for _, t := range boardengine.QueueOrder(tasks) {
		order = append(order, t.Slug)
	}
	if want := []string{"front", "legacy", "member", "older", "newer", "tie-a", "tie-b", "undated", "drafted", "beam"}; !slices.Equal(order, want) {
		t.Errorf("QueueOrder() = %v; want %v", order, want)
	}

	got := boardengine.QueuePositions(tasks)
	want := map[string]int{"front": 1, "legacy": 2, "older": 3, "newer": 4, "tie-a": 5, "tie-b": 6, "undated": 7, "member": 1}
	if len(got) != len(want) {
		t.Errorf("QueuePositions() = %v; want %v", got, want)
	}
	for slug, position := range want {
		if got[slug] != position {
			t.Errorf("QueuePositions()[%q] = %d; want %d", slug, got[slug], position)
		}
	}
}

func TestMoveInQueue(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	at := func(seconds int) time.Time { return queueStart.Add(time.Duration(seconds) * time.Second) }
	// seed files a, b, c and d released at the seconds given, then the draft e, the note n and a released front task.
	releases := []struct {
		slug    string
		seconds int
	}{{"a", 0}, {"b", 10}, {"c", 11}, {"d", 20}}
	seed := func(t *testing.T, b *boardengine.Board, now *time.Time) {
		t.Helper()
		for _, release := range releases {
			if _, err := b.UpsertTask(map[string]any{"slug": release.slug, "title": release.slug, "kind": "task", "labels": bugLabels}); err != nil {
				t.Fatalf("seed UpsertTask(%q) = %v; want nil", release.slug, err)
			}
		}
		if _, err := b.UpsertTask(map[string]any{"slug": "e", "title": "e", "kind": "task", "labels": bugLabels}); err != nil {
			t.Fatalf("seed UpsertTask(e) = %v; want nil", err)
		}
		if _, err := b.UpsertTask(map[string]any{"slug": "n", "title": "n", "kind": "note", "labels": bugLabels}); err != nil {
			t.Fatalf("seed UpsertTask(n) = %v; want nil", err)
		}
		if _, err := b.FileFrontTask(map[string]any{"slug": "front", "title": "front", "kind": "task", "labels": bugLabels}, "adopt-check"); err != nil {
			t.Fatalf("seed FileFrontTask() = %v; want nil", err)
		}
		for _, release := range releases {
			*now = at(release.seconds)
			if err := b.SetStatus(release.slug, nil); err != nil {
				t.Fatalf("seed release of %q = %v; want nil", release.slug, err)
			}
		}
		*now = at(30)
		if err := b.SetStatus("front", nil); err != nil {
			t.Fatalf("seed release of the front task = %v; want nil", err)
		}
		*now = at(3600)
	}

	tests := []struct {
		name       string
		strandName string
		selector   any
		place      boardengine.QueuePlace
		// moveAt is the second the move runs at, an hour after the start when zero.
		moveAt    int
		wantQueue []string
		// wantStamps holds the release stamp each rewritten task must carry, by slug.
		wantStamps map[string]time.Time
		// wantErr is a part of the refusal; a refused or unchanged move writes nothing.
		wantErr string
	}{
		{name: "FirstTakesASecondBeforeTheHead", selector: "d", place: boardengine.QueuePlace{},
			wantQueue: []string{"front", "d", "a", "b", "c"}, wantStamps: map[string]time.Time{"d": at(-1)}},
		{name: "LastTakesTheMoveTimeWhenLater", selector: "a", place: boardengine.QueuePlace{After: true},
			wantQueue: []string{"front", "b", "c", "d", "a"}, wantStamps: map[string]time.Time{"a": at(3600)}},
		{name: "BeforeTakesTheMiddleSecondOfAGap", selector: "d", place: boardengine.QueuePlace{Anchor: "b"},
			wantQueue: []string{"front", "a", "d", "b", "c"}, wantStamps: map[string]time.Time{"d": at(5), "b": at(10)}},
		{name: "AfterWithNoSecondToSpareShiftsTheLaterTasks", selector: "a", place: boardengine.QueuePlace{Anchor: "b", After: true},
			wantQueue: []string{"front", "b", "a", "c", "d"}, wantStamps: map[string]time.Time{"a": at(11), "c": at(12), "d": at(20)}},
		{name: "AnAnchorByHandle", selector: boardengine.Handle("T3"), place: boardengine.QueuePlace{Anchor: boardengine.Handle("T1")},
			wantQueue: []string{"front", "c", "a", "b", "d"}, wantStamps: map[string]time.Time{"c": at(-1)}},
		{name: "AMoveToTheSamePlaceWritesNothing", selector: "b", place: boardengine.QueuePlace{Anchor: "a", After: true},
			wantQueue: []string{"front", "a", "b", "c", "d"}},
		{name: "ADraftIsRefused", selector: "e", place: boardengine.QueuePlace{}, wantErr: `"status":null`},
		{name: "AFrontTaskIsRefused", selector: "front", place: boardengine.QueuePlace{After: true}, wantErr: "front task"},
		{name: "AFrontAnchorIsRefused", selector: "a", place: boardengine.QueuePlace{Anchor: "front"}, wantErr: "does not stand in the release queue"},
		{name: "ADraftAnchorIsRefused", selector: "a", place: boardengine.QueuePlace{Anchor: "e"}, wantErr: "does not stand in the release queue"},
		{name: "TheTaskAsItsOwnAnchorIsRefused", selector: "a", place: boardengine.QueuePlace{Anchor: "a"}, wantErr: "next to itself"},
		{name: "AnAbsentEntryIsRefused", selector: "gone", place: boardengine.QueuePlace{}, wantErr: "no entry gone"},
		{name: "ARunAgentSessionIsRefused", strandName: "ly:task-a:loom", selector: "d", place: boardengine.QueuePlace{}, wantErr: "ly:task-a:loom"},
		{name: "APrimeAgentSessionIsRefused", strandName: "ly:board-tidy", selector: "d", place: boardengine.QueuePlace{}, wantErr: "ly:board-tidy"},
		{name: "AnOrchSessionMoves", strandName: "ly:orch", selector: "d", place: boardengine.QueuePlace{},
			wantQueue: []string{"front", "d", "a", "b", "c"}, wantStamps: map[string]time.Time{"d": at(-1)}},
		{name: "LastAfterAStampPastTheMoveTimeTakesASecondMore", selector: "a", place: boardengine.QueuePlace{After: true}, moveAt: 5,
			wantQueue: []string{"front", "b", "c", "d", "a"}, wantStamps: map[string]time.Time{"a": at(21)}},
		{name: "AnAbsentAnchorIsRefused", selector: "a", place: boardengine.QueuePlace{Anchor: "gone"}, wantErr: "no anchor entry"},
		{name: "ANoteIsRefused", selector: "n", place: boardengine.QueuePlace{}, wantErr: "lym board promote"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			now := queueStart
			seeder, path := newQueueBoard(t, &now, "")
			seed(t, seeder, &now)
			if tt.moveAt != 0 {
				now = at(tt.moveAt)
			}
			b := boardengine.New(boardengine.Config{Path: path, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true,
				Clock: func() time.Time { return now }, StrandName: tt.strandName})
			revisedBefore, _, _ := b.GetTask("a")
			stored, err := os.ReadFile(filepath.Join(path, "board.json"))
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}

			slots, _, err := b.MoveInQueue(tt.selector, tt.place)

			unchanged := func() {
				t.Helper()
				after, err := os.ReadFile(filepath.Join(path, "board.json"))
				if err != nil || string(after) != string(stored) {
					t.Errorf("board.json changed, or read %v; want it untouched", err)
				}
			}
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("MoveInQueue(%v, %+v) = %v; want a refusal containing %q", tt.selector, tt.place, err, tt.wantErr)
				}
				unchanged()
				return
			}
			if err != nil {
				t.Fatalf("MoveInQueue(%v, %+v) = %v; want nil", tt.selector, tt.place, err)
			}
			var queue []string
			for i, slot := range slots {
				queue = append(queue, slot.Slug)
				if slot.Position != i+1 {
					t.Errorf("slot %d = %+v; want position %d", i, slot, i+1)
				}
			}
			if !slices.Equal(queue, tt.wantQueue) {
				t.Errorf("MoveInQueue() queue = %v; want %v", queue, tt.wantQueue)
			}
			if len(tt.wantStamps) == 0 {
				unchanged()
			}
			for slug, want := range tt.wantStamps {
				if got := releasedAt(t, b, slug); !got.Equal(want) {
					t.Errorf("released of %q = %v; want %v", slug, got, want)
				}
			}
			if revisedAfter, _, _ := b.GetTask("a"); !revisedAfter.Revised.Equal(revisedBefore.Revised) {
				t.Errorf("revised of a = %v; want %v, since a move is no revision", revisedAfter.Revised, revisedBefore.Revised)
			}
			listed, err := b.ListTasksBrief(nil)
			if err != nil {
				t.Fatalf("ListTasksBrief() = %v; want nil", err)
			}
			for _, brief := range listed {
				if want := slices.Index(tt.wantQueue, brief.Slug) + 1; brief.Queue != want {
					t.Errorf("ListTasksBrief() queue of %q = %d; want %d", brief.Slug, brief.Queue, want)
				}
			}
		})
	}

	// stored returns a board over a board.json holding entries, whose writes run an hour after the start.
	stored := func(t *testing.T, entries ...string) *boardengine.Board {
		t.Helper()
		now := at(3600)
		b, path := newQueueBoard(t, &now, "")
		content := `{"version":1,"draft_status":true,"entries":[` + strings.Join(entries, ",") + `]}`
		if err := os.WriteFile(filepath.Join(path, "board.json"), []byte(content), 0o644); err != nil {
			t.Fatalf("seed board.json: %v", err)
		}
		return b
	}
	slugsOf := func(slots []boardengine.QueueSlot) []string {
		var slugs []string
		for _, slot := range slots {
			slugs = append(slugs, slot.Slug)
		}
		return slugs
	}

	t.Run("ABeamsQueueHoldsItsOwnTasksAlone", func(t *testing.T) {
		t.Parallel()
		b := stored(t,
			`{"id":0,"slug":"beam","title":"Beam","kind":"project","labels":["bug"],"beam":true}`,
			`{"id":1,"slug":"prime","title":"P","kind":"task","labels":["bug"],"released":"2026-11-02T08:00:00Z"}`,
			`{"id":2,"slug":"m1","title":"M1","kind":"task","labels":["bug"],"project":"beam","released":"2026-11-02T08:00:01Z"}`,
			`{"id":3,"slug":"m2","title":"M2","kind":"task","labels":["bug"],"project":"beam","released":"2026-11-02T08:00:02Z"}`,
		)
		slots, _, err := b.MoveInQueue("m2", boardengine.QueuePlace{})
		if want := []string{"m2", "m1"}; err != nil || !slices.Equal(slugsOf(slots), want) {
			t.Errorf("MoveInQueue(m2, first) = %v, %v; want %v", slugsOf(slots), err, want)
		}
		if _, _, err := b.MoveInQueue("prime", boardengine.QueuePlace{Anchor: "m1"}); err == nil || !strings.Contains(err.Error(), "does not stand in the release queue") {
			t.Errorf("MoveInQueue(prime, before m1) = %v; want the refusal of an anchor outside the queue", err)
		}
	})

	t.Run("AMoveAfterAnUndatedTaskStampsTheUndatedAheadOfIt", func(t *testing.T) {
		t.Parallel()
		b := stored(t,
			`{"id":0,"slug":"dated","title":"D","kind":"task","labels":["bug"],"released":"2026-11-02T08:00:00Z"}`,
			`{"id":1,"slug":"u1","title":"U1","kind":"task","labels":["bug"]}`,
			`{"id":2,"slug":"u2","title":"U2","kind":"task","labels":["bug"]}`,
		)
		slots, _, err := b.MoveInQueue("dated", boardengine.QueuePlace{Anchor: "u1", After: true})
		if want := []string{"u1", "dated", "u2"}; err != nil || !slices.Equal(slugsOf(slots), want) {
			t.Fatalf("MoveInQueue(dated, after u1) = %v, %v; want %v", slugsOf(slots), err, want)
		}
		for slug, want := range map[string]time.Time{"u1": at(3600), "dated": at(3601), "u2": at(3602)} {
			if got := releasedAt(t, b, slug); !got.Equal(want) {
				t.Errorf("released of %q = %v; want %v", slug, got, want)
			}
		}
	})
}
