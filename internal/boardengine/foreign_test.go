// foreign_test.go tests the waits on another hub's board entries (foreign.go) and on an operator step (userstep.go).

package boardengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestForeignRecordRefreshed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	boards := map[string]boardengine.ForeignBoard{
		"ten": {Entries: []boardengine.Task{
			{Slug: "open", Handle: "T3"},
			{Slug: "landed", Handle: "T4", Status: strPtr(boardengine.StatusDone)},
			{Slug: "promoted", Handle: "T7"},
			{Slug: "project", Handle: "P2", Kind: boardengine.KindProject},
			{Slug: "member", Handle: "T9", Kind: boardengine.KindTask, Project: "project", Status: strPtr(boardengine.StatusDone)},
			{Slug: "growing", Handle: "P3", Kind: boardengine.KindProject},
			{Slug: "later-member", Handle: "T10", Kind: boardengine.KindTask, Project: "growing"},
			{Slug: "emptied", Handle: "P4", Kind: boardengine.KindProject},
		}},
		"qua": {Err: errors.New("board.json does not parse")},
	}
	open, done, gone := boardengine.ForeignOpen, boardengine.ForeignDone, boardengine.ForeignGone
	tests := []struct {
		name      string
		ref       string
		prior     boardengine.ForeignEntry
		want      boardengine.ForeignEntry
		wantShown string
	}{
		{"OpenEntryTakesItsHandle", "ten:open", boardengine.ForeignEntry{},
			boardengine.ForeignEntry{Handle: "T3", State: open}, "ten:T3"},
		{"DoneEntryEndsTheWait", "ten:landed", boardengine.ForeignEntry{Handle: "T4", State: open},
			boardengine.ForeignEntry{Handle: "T4", State: done}, "ten:T4"},
		{"ProjectWithEveryMemberLandedIsDone", "ten:project", boardengine.ForeignEntry{},
			boardengine.ForeignEntry{Handle: "P2", State: done}, "ten:P2"},
		{"LandedProjectWithALaterMemberReopens", "ten:growing", boardengine.ForeignEntry{Handle: "P3", State: done},
			boardengine.ForeignEntry{Handle: "P3", State: open}, "ten:P3"},
		{"LandedProjectWithItsMembersPrunedStaysDone", "ten:emptied", boardengine.ForeignEntry{Handle: "P4", State: done},
			boardengine.ForeignEntry{Handle: "P4", State: done}, "ten:P4"},
		{"PromotedNoteTakesItsNewHandle", "ten:promoted", boardengine.ForeignEntry{Handle: "E2", State: open},
			boardengine.ForeignEntry{Handle: "T7", State: open}, "ten:T7"},
		{"PrunedAfterSeenDoneStaysDone", "ten:pruned", boardengine.ForeignEntry{Handle: "T1", State: done},
			boardengine.ForeignEntry{Handle: "T1", State: done}, "ten:T1"},
		{"RemovedUnseenDoneIsGone", "ten:dropped", boardengine.ForeignEntry{Handle: "T2", State: open},
			boardengine.ForeignEntry{Handle: "T2", State: gone}, "ten:T2 (gone)"},
		{"UnreadHubKeepsTheLastHandle", "qua:fix", boardengine.ForeignEntry{Handle: "T5", State: open},
			boardengine.ForeignEntry{Handle: "T5", State: open, Unread: "board.json does not parse"}, "qua:T5 (unread)"},
		{"HubNeverReadShowsTheSlug", "qua:never", boardengine.ForeignEntry{},
			boardengine.ForeignEntry{Unread: "board.json does not parse"}, "qua:never (unread)"},
		{"HubTheReadsLeftOut", "zed:entry", boardengine.ForeignEntry{},
			boardengine.ForeignEntry{Unread: "the board of hub zed was not read"}, "zed:entry (unread)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			prior := boardengine.ForeignRecord{Entries: map[string]boardengine.ForeignEntry{tt.ref: tt.prior, "ten:unwaited": {State: open}}}
			got := prior.Refreshed([]string{tt.ref}, boards)
			if diff := cmp.Diff(map[string]boardengine.ForeignEntry{tt.ref: tt.want}, got.Entries); diff != "" {
				t.Errorf("Refreshed(%s) mismatch (-want +got):\n%s", tt.ref, diff)
			}
			if shown := got.Shown(tt.ref); shown != tt.wantShown {
				t.Errorf("Shown(%s) = %q; want %q", tt.ref, shown, tt.wantShown)
			}
		})
	}
}

func TestForeignWaitsOnTheBoard(t *testing.T) {
	// Not parallel: it captures the process-wide logger.
	tiergate.Require(t, 0)
	hubPath := t.TempDir()
	boardPath := fabriclayout.BoardDir(hubPath)
	otherHub := []boardengine.Task{{Slug: "standing-approval", Handle: "T3"}}
	var otherHubErr error
	read := func(string) ([]boardengine.Task, error) { return otherHub, otherHubErr }
	listed := func(hub string) error {
		if hub == "ten" {
			return nil
		}
		return errors.New("no hub of this machine records it")
	}
	b := boardengine.New(boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-",
		Types: testTypes, Labels: testLabels, SkipGit: true, ForeignHub: listed, ForeignEntries: read})
	if _, err := b.UpsertTask(map[string]any{"slug": "waiter", "title": "Waiter", "kind": boardengine.KindTask, "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask: %v", err)
	}
	if err := b.SetStatus("waiter", nil); err != nil {
		t.Fatalf("SetStatus(waiter, released): %v", err)
	}

	unlisted, _ := newTestBoard(t)
	if _, err := unlisted.UpsertTask(map[string]any{"slug": "other", "title": "Other", "kind": boardengine.KindNote, "labels": bugLabels}); err != nil {
		t.Fatalf("UpsertTask on the board with no hub list: %v", err)
	}
	refusals := []struct {
		name  string
		board *boardengine.Board
		slug  string
		dep   string
		want  string
	}{
		{"HubTheListLacks", b, "waiter", "qua:fix", "lym creel hubs"},
		{"NoSlug", b, "waiter", "ten:", "<hub shortname>:<slug>"},
		{"BoardWithNoHubList", unlisted, "other", "ten:fix", "no list of hubs"},
	}
	for _, refusal := range refusals {
		if _, err := refusal.board.SetDeps(refusal.slug, []string{refusal.dep}); err == nil || !strings.Contains(err.Error(), refusal.want) {
			t.Errorf("%s: SetDeps(%s) error = %v; want one naming %q", refusal.name, refusal.dep, err, refusal.want)
		}
	}

	if _, err := b.SetDeps("waiter", []string{"ten:standing-approval"}); err != nil {
		t.Fatalf("SetDeps(ten:standing-approval): %v", err)
	}
	assertWaiter(t, b, []string{"ten:standing-approval"}, []string{"ten:standing-approval"}, "A")

	refresh := func() {
		t.Helper()
		if _, err := b.RefreshForeignWaits(read, boardengine.ForeignRefs); err != nil {
			t.Fatalf("RefreshForeignWaits: %v", err)
		}
	}
	otherHubErr = errors.New("board.json does not parse")
	refresh()
	assertWaiter(t, b, []string{"ten:standing-approval"}, []string{"ten:standing-approval (unread)"}, "A")

	// A directory takes the overview's place, so the overview cannot be written.
	overview := filepath.Join(boardPath, "Home.md")
	if err := os.Remove(overview); err != nil {
		t.Fatalf("Remove(%s): %v", overview, err)
	}
	if err := os.Mkdir(overview, 0o755); err != nil {
		t.Fatalf("Mkdir(%s): %v", overview, err)
	}
	otherHubErr = nil
	otherHub[0].Status = strPtr(boardengine.StatusDone)
	// With no wait named, the refresh must not write the overview, which is still a directory.
	namesNone := func([]boardengine.Task) []string { return nil }
	if _, err := b.RefreshForeignWaits(read, namesNone); err != nil {
		t.Errorf("RefreshForeignWaits naming no wait = %v; want nil", err)
	}
	assertWaiter(t, b, []string{"ten:standing-approval"}, []string{"ten:standing-approval (unread)"}, "A")
	if _, err := b.RefreshForeignWaits(read, boardengine.ForeignRefs); err == nil {
		t.Error("RefreshForeignWaits over an unwritable overview = nil; want the render's error")
	}
	if err := os.Remove(overview); err != nil {
		t.Fatalf("Remove(%s): %v", overview, err)
	}
	refresh()
	if _, err := os.ReadFile(overview); err != nil {
		t.Errorf("the refresh after a failed render wrote no overview: %v", err)
	}
	assertWaiter(t, b, nil, nil, "Ready")

	if err := os.Remove(fabriclayout.ForeignWaitsFile(hubPath)); err != nil {
		t.Fatalf("Remove the marks cache: %v", err)
	}
	otherHub = nil
	refresh()
	assertWaiter(t, b, nil, nil, "Ready")

	hubs := []string{t.TempDir(), t.TempDir()}
	for _, hub := range hubs {
		writeUnparsable(t, fabriclayout.ForeignWaitsFile(hub))
	}
	assertConcurrentReadsWarnOncePerBoard(t, hubs, func(boardDir string) error {
		_, err := boardengine.Read(boardDir)
		return err
	})
	for _, hub := range hubs {
		writeUnparsable(t, filepath.Join(fabriclayout.BoardDir(hub), "board.json"))
	}
	assertConcurrentReadsWarnOncePerBoard(t, hubs, func(boardDir string) error {
		boardengine.New(boardengine.Config{Path: boardDir}).Dependencies(nil)
		return nil
	})
}

// writeUnparsable writes a file at path that is not valid JSON, with the directories above it.
func writeUnparsable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// assertConcurrentReadsWarnOncePerBoard asserts that concurrent, repeated reads log one warning for each hub's board.
// It captures the process-wide logger, so the calling test must not be parallel.
func assertConcurrentReadsWarnOncePerBoard(t *testing.T, hubs []string, read func(boardDir string) error) {
	t.Helper()
	logs := logcapture.Capture(t)
	var readers sync.WaitGroup
	for _, hub := range hubs {
		for range 2 {
			readers.Go(func() {
				for range 20 {
					if err := read(fabriclayout.BoardDir(hub)); err != nil {
						t.Errorf("read the board of %s: %v", hub, err)
						return
					}
				}
			})
		}
	}
	readers.Wait()
	for _, hub := range hubs {
		if got := strings.Count(logs.String(), "board="+fabriclayout.BoardDir(hub)); got != 1 {
			t.Errorf("the reads of the board of %s logged %d warnings; want 1, in:\n%s", hub, got, logs.String())
		}
	}
}

// assertWaiter asserts the pending dependencies, their names and the layer the listing gives the entry waiter.
func assertWaiter(t *testing.T, b *boardengine.Board, wantPending, wantAfter []string, wantLayer string) {
	t.Helper()
	briefs, err := b.ListTasksBrief(nil)
	if err != nil {
		t.Fatalf("ListTasksBrief: %v", err)
	}
	index := slices.IndexFunc(briefs, func(brief boardengine.BriefTask) bool { return brief.Slug == "waiter" })
	if index < 0 {
		t.Fatalf("ListTasksBrief lists no waiter: %v", briefs)
	}
	waiter := briefs[index]
	if !slices.Equal(waiter.Pending, wantPending) || !slices.Equal(waiter.After, wantAfter) || waiter.Layer != wantLayer {
		t.Errorf("waiter lists pending %v, after %v, layer %q; want %v, %v, %q",
			waiter.Pending, waiter.After, waiter.Layer, wantPending, wantAfter, wantLayer)
	}
}

func TestOperatorStep(t *testing.T) {
	tiergate.Require(t, 0)
	b := boardengine.New(boardengine.Config{Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-",
		Types: append(slices.Clone(testTypes), boardengine.Label{Name: boardengine.UserType}), Labels: testLabels, SkipGit: true})
	step, err := b.UpsertTask(map[string]any{"slug": "approve-policy", "title": "Approve the policy", "kind": boardengine.KindNote, "labels": []string{boardengine.UserType}})
	if err != nil {
		t.Fatalf("UpsertTask(approve-policy): %v", err)
	}
	if step.Handle != "U1" {
		t.Errorf("approve-policy has handle %q; want U1", step.Handle)
	}
	if _, err := b.UpsertTask(map[string]any{"slug": "waiter", "title": "Waiter", "kind": boardengine.KindTask, "labels": bugLabels, "depends_on": []string{"approve-policy"}}); err != nil {
		t.Fatalf("UpsertTask(waiter): %v", err)
	}
	if _, err := b.Promote("approve-policy"); err == nil || !strings.Contains(err.Error(), "operator step never runs") {
		t.Errorf("Promote(approve-policy) error = %v; want the operator step refusal", err)
	}
	assertPending(t, b, []string{"approve-policy"})
	if err := b.SetStatus("approve-policy", strPtr(boardengine.StatusDone)); err != nil {
		t.Fatalf("SetStatus(approve-policy, done): %v", err)
	}
	assertPending(t, b, nil)
}

// assertPending asserts the pending dependencies the listing gives the entry waiter.
func assertPending(t *testing.T, b *boardengine.Board, want []string) {
	t.Helper()
	briefs, err := b.ListTasksBrief(nil)
	if err != nil {
		t.Fatalf("ListTasksBrief: %v", err)
	}
	for _, brief := range briefs {
		if brief.Slug == "waiter" && !slices.Equal(brief.Pending, want) {
			t.Errorf("waiter lists pending %v; want %v", brief.Pending, want)
		}
	}
}
