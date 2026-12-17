// intakeguard_test.go covers the intake strand's board guard and the outsider mark, driven through the Board facade.
// The intake record is read through Config.IntakeListing, which each test answers from a fixed listing.

package boardengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// intakeStrand is the agent name the intake strand writes under in these tests.
const intakeStrand = "ly:intake"

// newGuardedBoard seeds a board with a task, two notes and a draft task as the operator.
// The board also holds marked-note, a note carrying the outsider mark as an older build left it.
// It returns the board.json path and a config that writes as an intake strand reading listing.
// A nil listing reads as no record standing.
func newGuardedBoard(t *testing.T, listing *boardengine.IntakeListing) (boardengine.Config, string) {
	t.Helper()
	boardPath := t.TempDir()
	config := boardengine.Config{Path: boardPath, Readme: "Home.md", DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true}
	// No board write sets the outsider mark, so the marked note is in the board file before the writers run.
	seedBoardJSON(t, boardPath, `{"id":0,"slug":"marked-note","title":"Marked note","kind":"note","labels":["bug"],"outsider_text":true}`)
	seeder := boardengine.New(config)
	for _, seed := range []map[string]any{
		{"slug": "existing", "title": "Existing", "kind": "task", "labels": []string{"bug"}},
		{"slug": "idea", "title": "Idea", "kind": "note", "labels": []string{"bug"}},
		{"slug": "other-idea", "title": "Other idea", "kind": "note", "labels": []string{"bug"}},
		{"slug": "waiting", "title": "Waiting", "kind": "task", "labels": []string{"bug"}},
	} {
		if _, err := seeder.UpsertTask(seed); err != nil {
			t.Fatalf("seed %v: %v", seed["slug"], err)
		}
	}
	config.StrandName = intakeStrand
	config.IntakeListing = func() (boardengine.IntakeListing, bool, error) {
		if listing == nil {
			return boardengine.IntakeListing{}, false, nil
		}
		return *listing, true, nil
	}
	return config, filepath.Join(boardPath, "board.json")
}

// TestIntakeStrandGuard pins which writes the intake strand may make while its record names it.
// It also pins that the strand makes none after.
// A refused row leaves board.json byte-identical and names its way forward.
func TestIntakeStrandGuard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	trusted := &boardengine.IntakeListing{AgentName: intakeStrand, Untrusted: map[int]bool{1: false, 2: false}}
	mixed := &boardengine.IntakeListing{AgentName: intakeStrand, Untrusted: map[int]bool{1: false, 2: true}}
	importIssue := func(number int, slug, into string) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			issue := boardengine.InboxIssue{Number: number, Title: "Issue", Body: "Body.", URL: "https://example.test/issues/1", Labels: []string{"bug"}, Open: true}
			_, err := b.ImportIssue(boardengine.ImportRequest{Issue: issue, Slug: slug, Into: into})
			return err
		}
	}
	upsert := func(fields map[string]any) func(b *boardengine.Board) error {
		return func(b *boardengine.Board) error {
			_, err := b.UpsertTask(fields)
			return err
		}
	}

	tests := []struct {
		name string
		// listing is the record's listing; nil reads the trusted listing naming the strand.
		listing *boardengine.IntakeListing
		// noRecord reads as no record standing.
		noRecord bool
		act      func(b *boardengine.Board) error
		// wayForward is a fragment the refusal must hold; empty means the write passes.
		wayForward string
	}{
		{name: "NewNoteNamingAListedIssue", act: upsert(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{1}})},
		{name: "ModuleLabelAdd", act: upsert(map[string]any{"slug": "idea", "labels": []string{"bug", "undecided"}})},
		{name: "ImportAsNewNote", act: importIssue(1, "from-issue", "")},
		{name: "ImportFoldedIntoANote", act: importIssue(2, "", "idea")},

		{name: "TaskCreation", act: upsert(map[string]any{"slug": "follow-up", "title": "Follow-up", "kind": "task", "labels": []string{"bug"}}), wayForward: `"kind":"note"`},
		{name: "NewNoteNamingNoListedIssue", act: upsert(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{9}}), wayForward: "#1, #2"},
		{name: "Release", act: func(b *boardengine.Board) error { return b.SetStatus("waiting", nil) }, wayForward: "lym board intake close"},
		{name: "Merge", act: func(b *boardengine.Board) error {
			_, _, err := b.MergeTasks([]string{"other-idea"}, map[string]any{"slug": "idea", "body": "both"}, nil)
			return err
		}, wayForward: "lym board intake close"},
		{name: "FoldIntoATask", act: importIssue(1, "", "existing"), wayForward: "lym board intake import"},
		{name: "TypeLabelAddOnANote", act: upsert(map[string]any{"slug": "idea", "labels": []string{"enhancement"}}), wayForward: `"kind":"note"`},
		{name: "NewNoteWithPlacementFields", act: upsert(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{1}, "priority": "high"}),
			wayForward: "priority"},
		{name: "NewNoteWithAMotifReason", act: upsert(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{1}, "motif_reason": "needs a new store"}),
			wayForward: "motif_reason"},
		{name: "BodyEdit", act: upsert(map[string]any{"slug": "idea", "body": "rewritten"}), wayForward: "lym board intake close"},
		{name: "ImportOutsideTheListing", act: importIssue(9, "stray", ""), wayForward: "only an issue of the listing"},
		{name: "ImportOfAnIssueWaitingForVetting", listing: mixed, act: importIssue(2, "theirs", ""), wayForward: "report it `waiting`"},
		{name: "FoldOfAnIssueWaitingForVetting", listing: mixed, act: importIssue(2, "", "idea"), wayForward: "report it `waiting`"},
		{name: "NewNoteNamingAnIssueWaitingForVetting", listing: mixed, act: upsert(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{1, 2}}),
			wayForward: "report it `waiting`"},
		{name: "RecordGone", noRecord: true, act: upsert(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{1}}),
			wayForward: "end this strand"},
		{name: "RecordNamesAnotherStrand", listing: &boardengine.IntakeListing{AgentName: "ly:intake-2", Untrusted: map[int]bool{1: false}},
			act: upsert(map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{1}}), wayForward: "end this strand"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			listing := tt.listing
			if listing == nil && !tt.noRecord {
				listing = trusted
			}
			config, boardFile := newGuardedBoard(t, listing)
			before, err := os.ReadFile(boardFile)
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}

			err = tt.act(boardengine.New(config))

			if tt.wayForward == "" {
				if err != nil {
					t.Fatalf("write refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wayForward) {
				t.Fatalf("write error = %v; want a refusal naming %q", err, tt.wayForward)
			}
			after, err := os.ReadFile(boardFile)
			if err != nil {
				t.Fatalf("read board.json: %v", err)
			}
			if string(after) != string(before) {
				t.Error("board.json changed on a refused write")
			}
		})
	}
}

// TestOutsiderTextMark pins that no intake write sets the outsider mark:
// neither the import of a vetted issue nor a strand's write beside an issue that waits for vetting.
// A merge carries it to the kept entry when a merged entry holds it, and no payload sets it.
func TestOutsiderTextMark(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	mixed := &boardengine.IntakeListing{AgentName: intakeStrand, Untrusted: map[int]bool{1: false, 2: true}}
	issue := boardengine.InboxIssue{Number: 1, Title: "Issue", Body: "Body.", URL: "https://example.test/issues/1", Labels: []string{"bug"}, Open: true}
	trustedNote := map[string]any{"slug": "finding", "title": "Finding", "kind": "note", "labels": []string{"bug"}, "issues": []int{1}}

	tests := []struct {
		name string
		// listing is the intake strand's listing; nil writes as the operator.
		listing *boardengine.IntakeListing
		act     func(t *testing.T, b *boardengine.Board)
		// marked is the slug that must carry the mark; every other slug must not.
		marked string
	}{
		{name: "VettedImportByTheOperator", act: func(t *testing.T, b *boardengine.Board) {
			mustImport(t, b, boardengine.ImportRequest{Issue: issue, Slug: "from-issue", Untrusted: true, VettedComments: new(0)})
		}, marked: "marked-note"},
		{name: "VettedFoldByTheOperator", act: func(t *testing.T, b *boardengine.Board) {
			mustImport(t, b, boardengine.ImportRequest{Issue: issue, Into: "idea", Untrusted: true, VettedComments: new(0)})
		}, marked: "marked-note"},
		{name: "StrandOverAMixedListingNamingOnlyTheTrustedIssue", listing: mixed, act: func(t *testing.T, b *boardengine.Board) {
			mustUpsert(t, b, trustedNote)
		}, marked: "marked-note"},
		{name: "MergeCarriesTheMarkToTheKeptEntry", act: func(t *testing.T, b *boardengine.Board) {
			if _, _, err := b.MergeTasks([]string{"marked-note"}, map[string]any{"slug": "idea", "body": "both"}, nil); err != nil {
				t.Fatalf("MergeTasks: %v", err)
			}
		}, marked: "idea"},
		{name: "NoPayloadSetsTheMark", act: func(t *testing.T, b *boardengine.Board) {
			_, err := b.UpsertTask(map[string]any{"slug": "idea", "outsider_text": true})
			if err == nil || !strings.Contains(err.Error(), `unknown field: "outsider_text"`) {
				t.Fatalf("UpsertTask naming outsider_text error = %v; want an unknown-field refusal", err)
			}
		}, marked: "marked-note"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			config, _ := newGuardedBoard(t, tt.listing)
			if tt.listing == nil {
				config.StrandName, config.IntakeListing = "", nil
			}
			b := boardengine.New(config)

			tt.act(t, b)

			tasks, err := b.ListTasksFull()
			if err != nil {
				t.Fatalf("ListTasksFull: %v", err)
			}
			for _, task := range tasks {
				if want := task.Slug == tt.marked; task.OutsiderText != want {
					t.Errorf("entry %q outsider_text = %v; want %v", task.Slug, task.OutsiderText, want)
				}
			}
		})
	}
}

// mustImport imports req through b and fails the test on an error.
func mustImport(t *testing.T, b *boardengine.Board, req boardengine.ImportRequest) {
	t.Helper()
	if _, err := b.ImportIssue(req); err != nil {
		t.Fatalf("ImportIssue(%+v): %v", req, err)
	}
}
