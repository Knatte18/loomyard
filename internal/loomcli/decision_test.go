package loomcli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/samplerengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

const decisionPriorRecord = "# Record\n\n## Decisions\n\n### First\n\nDecision: a.\n"

// TestRestoreRecordReplacesTheFileWhole pins that restoring a record swaps in a new file.
func TestRestoreRecordReplacesTheFileWhole(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "decision-record.md")
	if err := os.WriteFile(path, []byte("written\n"), 0o644); err != nil {
		t.Fatalf("write record: %v", err)
	}
	// A path stat on Windows reads the file ID only when compared, after the swap,
	// so the ID is read through a handle, closed before the swap.
	record, err := os.Open(path)
	if err != nil {
		t.Fatalf("open record: %v", err)
	}
	before, err := record.Stat()
	record.Close()
	if err != nil {
		t.Fatalf("stat record: %v", err)
	}
	if err := restoreRecord(path, []byte(decisionPriorRecord), true); err != nil {
		t.Fatalf("restoreRecord = %v; want nil", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat restored record: %v", err)
	}
	if os.SameFile(before, after) {
		t.Errorf("restoreRecord rewrote the record in place; want a new file swapped in")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != decisionPriorRecord {
		t.Errorf("record = %q, %v; want %q", got, err, decisionPriorRecord)
	}
}

// The live strands of a Weaver run the notice tests use: a batch strand and a verify fixer.
var (
	weaverBatchStrand = "hub:task-a:" + weaverengine.BatchStrandRole
	weaverFixerStrand = "hub:task-a:" + gatefixer.RoleVerifyFixer
)

// weaverSeam returns the active-implementer seam over a temp anchor whose setting names weaver.
// begun plants a Weaver run holding a begun batch, and corruptWebster plants an unreadable Webster state file.
func weaverSeam(t *testing.T, begun, corruptWebster bool) weaverengine.ActiveDeps {
	t.Helper()
	anchor := t.TempDir()
	if begun {
		planted := &weaverengine.State{State: runplan.State{Batches: map[int]*runplan.BatchState{1: {Cards: []string{"01-alpha"}}}}}
		if err := weaverengine.SaveState(weaverengine.Dir(anchor), weaverengine.ScratchDir(anchor), planted); err != nil {
			t.Fatal(err)
		}
	}
	if corruptWebster {
		dir := websterengine.Dir(anchor)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		// Both implementers keep their state under one file name.
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(weaverengine.StateRel())), []byte("{not json"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return weaverengine.ActiveDeps{
		AnchorRoot: anchor,
		Setting:    func() (string, error) { return string(weaverengine.ImplementerWeaver), nil },
	}
}

// decisionBatchJSON is a --from file of two entries, the second with a PATTERN change.
const decisionBatchJSON = `[
	{"title": "Keep the cache", "decision": "Keep it per run.", "rationale": "A shared cache races."},
	{"title": "Drop the flag", "decision": "Drop --fast.", "rationale": "Nobody passes it.", "pattern_entry": "PATTERN-x", "pattern_action": "adds", "pattern_text": "New rule."}
]`

// writeDecisionBatch writes content as a --from file in a temp dir and returns its path.
func writeDecisionBatch(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "decisions.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func goodDecisionInput() decisionInput {
	return decisionInput{by: "parent", title: "Keep the cache", decision: "Keep it per run.", rationale: "A shared cache races."}
}

func readDecisionRecord(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestDecisionVerb_AppendsAndCommits asserts an entry from an unnamed shell or the recorded parent is appended.
// It must follow the prior record, which stays byte-identical, and be committed once with no status file.
// Past the Discussion approval the committed record is copied to the board.
// A failed copy is reported on the envelope.
func TestDecisionVerb_AppendsAndCommits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		by          string
		strandName  string
		parentName  string
		arbiterName string
		samplerName string
		// beamOrch, when set, puts that orch on the run's beam chain below the parent.
		beamOrch string
		// samplerErr makes the read of the run's sampler record fail.
		samplerErr error
		// chainErr makes the read of the run's beam chain fail while the parent still resolves.
		chainErr error
		// recordRow runs the case on a Record-Write record that is committed and unchanged.
		recordRow bool
		// pattern sets the three PATTERN-change flags.
		pattern bool
		// withdraw sets the PATTERN-change flags of a withdrawal.
		withdraw bool
		// fromFile passes the withdrawal in a --from file of one entry instead of the flags.
		fromFile bool
		// programNameFails makes the LOOM program name resolver fail.
		programNameFails bool
		// atRaddleFile puts the run at its RaddleFile row.
		atRaddleFile bool
		// judgeOpen makes the run's drift judge session read as open.
		judgeOpen bool
		// dropsCreate sets the --drops-create targets.
		dropsCreate []string
		// board, when set, places the run against its Discussion approval, and the case checks the record's board copy:
		// wantStored is whether the committed record reaches the board.
		// wantStoreError and notWantStoreError are fragments record_store_error holds and lacks.
		board             func(f *decisionFake)
		wantStored        bool
		wantStoreError    []string
		notWantStoreError []string
	}{
		{name: "a run past its approval copies the committed record to the board", by: "parent", board: func(f *decisionFake) { f.atPastRow("Drift-Baseline") }, wantStored: true},
		{name: "a run not past its approval copies nothing to the board", by: "parent", board: func(f *decisionFake) {
			f.atPastRow("Drift-Baseline").status.CurrentProducer = "Discussion-Burler-Fix"
		}},
		{
			name: "a failed board copy is reported naming the store verb", by: "parent",
			board:          func(f *decisionFake) { f.atPastRow("Drift-Baseline").storeErr = errors.New("board down") },
			wantStoreError: []string{"board down", "way forward:", "lym loom decision store"},
		},
		{
			name: "a landed entry's board copy is reported without the store verb", by: "parent",
			board: func(f *decisionFake) {
				f.atPastRow("Drift-Baseline").storeErr = fmt.Errorf("entry: %w", boardengine.ErrRecordEntryDone)
			},
			wantStoreError:    []string{"has landed", "keeps the record it last stored"},
			notWantStoreError: []string{"lym loom decision store"},
		},
		{name: "parent label dropping two Create targets", by: "parent", dropsCreate: []string{"a.go", "b.go"}},
		{name: "a plain entry while a drift judge session is open", by: "parent", judgeOpen: true},
		{name: "a raddle run at its Raddle-File row before the filing", by: "parent", atRaddleFile: true},
		{name: "parent label withdrawing a PATTERN change through a --from file", by: "parent", withdraw: true, fromFile: true},
		{name: "parent label with the PATTERN-change form", by: "parent", pattern: true},
		{name: "parent label withdrawing a PATTERN change", by: "parent", withdraw: true},
		{name: "Record-Write record from an unnamed shell", by: "parent", recordRow: true},
		{name: "Record-Write record from the recorded parent", by: "parent", strandName: "hub:orch", parentName: "hub:orch", recordRow: true},
		{name: "Record-Write record with the PATTERN-change form", by: "parent", recordRow: true, pattern: true},
		{name: "parent label from an unnamed shell", by: "parent"},
		{name: "operator label from an unnamed shell", by: "operator"},
		{name: "program name unresolvable", by: "parent", programNameFails: true},
		{name: "recorded parent's own name", by: "parent", strandName: "hub:orch", parentName: "hub:orch"},
		{name: "slug-bearing recorded parent's own name", by: "parent", strandName: "hub:other:orch", parentName: "hub:other:orch"},
		{name: "a beam's orch on the run's chain while the prime's orch resolves as the parent", by: "parent", strandName: "hub:beam-b:orch", parentName: "hub:orch", beamOrch: "hub:beam-b:orch"},
		{name: "the resolved parent while the beam chain cannot be read", by: "parent", strandName: "hub:orch", parentName: "hub:orch", chainErr: errors.New("origin record unreadable")},
		{name: "the run's arbiter strand with the arbiter label", by: "arbiter", strandName: "hub:slug:arbiter", parentName: "hub:orch", arbiterName: "hub:slug:arbiter"},
		{name: "the prime's run relay with the answerer label", by: "answerer", strandName: "hub:RELAY", parentName: "hub:orch"},
		{name: "a beam's run relay on the run's chain with the answerer label", by: "answerer", strandName: "hub:beam-b:RELAY", parentName: "hub:orch", beamOrch: "hub:beam-b:orch"},
		{name: "the run's sampler session with the operator label on a Record-Write record", by: "operator", strandName: "hub:slug:sampler", parentName: "hub:orch", samplerName: "hub:slug:sampler", recordRow: true},
		{name: "the recorded parent with an unreadable sampler record", by: "parent", strandName: "hub:orch", parentName: "hub:orch", samplerErr: errors.New("record boom")},
	}
	for _, tc := range tests {
		by := tc.by
		t.Run(tc.name, func(t *testing.T) {
			f := newDecisionFake(t)
			if tc.recordRow {
				f = newDecisionFake(t, recordWrittenRun)
			}
			f.strandName = tc.strandName
			f.arbiterName = tc.arbiterName
			f.samplerName = tc.samplerName
			f.samplerErr = tc.samplerErr
			f.chainErr = tc.chainErr
			f.judgeOpen = tc.judgeOpen
			for _, target := range tc.dropsCreate {
				f.createTargets = append(f.createTargets, runplan.CreateTarget{Card: "1-files", Ref: target})
			}
			if tc.programNameFails {
				f.programNameErr = errors.New("geometry boom")
			}
			if tc.atRaddleFile {
				f.atRaddleFile()
			}
			f.parent = hubgeom.Parent{Name: tc.parentName}
			if tc.beamOrch != "" {
				f.orchChain = []hubgeom.Parent{{Name: tc.beamOrch, Worktree: "beam-b"}, f.parent}
			}
			if tc.board != nil {
				tc.board(f)
			}
			input := goodDecisionInput()
			input.by = by
			input.dropsCreate = tc.dropsCreate
			if tc.pattern {
				input.patternEntry, input.patternAction, input.patternText = "PATTERN-x", "adds", "New rule."
			}
			if tc.withdraw && !tc.fromFile {
				input.patternEntry, input.patternAction = "PATTERN-x", "withdraws"
			}
			if tc.fromFile {
				input = decisionInput{by: by, from: writeDecisionBatch(t, `[{"title": "Keep the cache", "decision": "Keep it per run.", "rationale": "A shared cache races.", "pattern_entry": "PATTERN-x", "pattern_action": "withdraws"}]`)}
			}
			var out bytes.Buffer
			if code := decisionVerb(&out, "task-a", f.deps(), input); code != 0 {
				t.Fatalf("exit = %d, out %s; want 0", code, out.String())
			}

			data := envelope.RequireOK(t, out.String()).Raw
			if !slices.Equal(f.lastAdded.DroppedCreates, tc.dropsCreate) {
				t.Errorf("appended DroppedCreates = %q; want %q", f.lastAdded.DroppedCreates, tc.dropsCreate)
			}
			if tc.withdraw {
				if f.lastAdded.WithdrawnPattern != "PATTERN-x" {
					t.Errorf("appended WithdrawnPattern = %q; want PATTERN-x", f.lastAdded.WithdrawnPattern)
				}
				if got := fmt.Sprint(data["pattern_withdrawn"]); got != "[PATTERN-x]" {
					t.Errorf("envelope pattern_withdrawn = %s; want the entry ID", got)
				}
			}
			if tc.pattern {
				want := discussionparser.PatternChange{ID: "PATTERN-x", Action: "adds", Text: "New rule."}
				if got := f.lastAdded.PatternChange; got == nil || *got != want {
					t.Errorf("appended PatternChange = %v; want %+v", got, want)
				}
				if data["pattern_change"] != "- `PATTERN-x` — adds: New rule." {
					t.Errorf("envelope pattern_change = %v; want the bullet", data["pattern_change"])
				}
			} else {
				if f.lastAdded.PatternChange != nil {
					t.Errorf("appended PatternChange = %+v; want nil without the form", f.lastAdded.PatternChange)
				}
				if _, ok := data["pattern_change"]; ok {
					t.Errorf("envelope = %v; want no pattern_change without the form", data)
				}
			}
			wantHeading := "Added after Discussion (" + by + ", 2026-03-04): Keep the cache"
			if data["slug"] != "task-a" || data["record"] != f.path || data["heading"] != wantHeading {
				t.Fatalf("envelope = %v; want the slug, the record path and heading %q", data, wantHeading)
			}
			got := readDecisionRecord(t, f.path)
			if !strings.HasPrefix(got, decisionPriorRecord) || !strings.Contains(got, "### "+wantHeading) {
				t.Fatalf("record = %q; want the prior text byte-identical, then the entry", got)
			}
			if f.commits != 1 {
				t.Errorf("commits = %d; want exactly 1", f.commits)
			}
			if f.lastAdded.Date.Location() != time.UTC {
				t.Errorf("entry date zone = %v; want UTC", f.lastAdded.Date.Location())
			}
			if tc.board == nil {
				return
			}
			if tc.wantStored {
				if len(f.stored) != 1 || string(f.stored[0]) != decisionEntryRecord {
					t.Errorf("stored = %q; want one copy of the committed record %q", f.stored, decisionEntryRecord)
				}
			} else if len(f.stored) != 0 {
				t.Errorf("stored = %q; want nothing stored", f.stored)
			}
			for _, asked := range f.askedRows {
				if asked != f.status.CurrentProducer {
					t.Errorf("pastApproval asked about row %q; want the run's row %q", asked, f.status.CurrentProducer)
				}
			}
			if len(f.askedRows) == 0 {
				t.Error("pastApproval was never asked; want it asked about the run's current row")
			}
			storeError, hasError := data["record_store_error"].(string)
			if hasError != (len(tc.wantStoreError) > 0) {
				t.Fatalf("record_store_error = %q (present %t); want present %t", storeError, hasError, len(tc.wantStoreError) > 0)
			}
			for _, w := range tc.wantStoreError {
				if !strings.Contains(storeError, w) {
					t.Errorf("record_store_error %q lacks %q", storeError, w)
				}
			}
			for _, w := range tc.notWantStoreError {
				if strings.Contains(storeError, w) {
					t.Errorf("record_store_error %q contains %q", storeError, w)
				}
			}
		})
	}
}

// TestEntryRecordRow pins the row the decision verbs read as the one that writes the record from the board entry.
// Darn's Record-Write row and arras's Record-Seed row write it; tapestry's and motif's Discussion writes it instead.
func TestEntryRecordRow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		recipe      string
		wantRow     string
		wantWritten bool
	}{
		{shedrun.RecipeDarn, loomshed.NameRecordWrite, true},
		{shedrun.RecipeArras, loomshed.NameRecordSeed, true},
		{shedrun.RecipeTapestry, "", false},
		{shedrun.RecipeMotif, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.recipe, func(t *testing.T) {
			t.Parallel()
			row, written, err := entryRecordRow(tt.recipe)
			if err != nil || row != tt.wantRow || written != tt.wantWritten {
				t.Errorf("entryRecordRow(%q) = %q, %v, %v; want %q, %v, nil", tt.recipe, row, written, err, tt.wantRow, tt.wantWritten)
			}
		})
	}
	if _, _, err := entryRecordRow("nope"); err == nil {
		t.Errorf("entryRecordRow(%q) error = nil; want a refusal of the unknown recipe", "nope")
	}
}

func TestDecisionVerb_Refusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type refusalCase struct {
		name string
		// from, when set, is the content of a --from file the call passes in place of the per-entry flags; setup runs after.
		from  string
		setup func(f *decisionFake, in *decisionInput)
		want  []string
		// notWant lists text the message must not contain.
		notWant []string
		// inputRefusal marks a refusal before the append: of the input, the caller or a Record-Write run's record.
		inputRefusal bool
		// noDarnReads marks a refusal that must come before any recipe or record seam is read.
		noDarnReads bool
		// afterCommit marks a refusal that follows the commit, so the record is changed and one commit has run.
		afterCommit bool
	}
	tests := []refusalCase{
		{
			name: "--drops-create target spelled otherwise than its card",
			setup: func(f *decisionFake, in *decisionInput) {
				f.createTargets = []runplan.CreateTarget{
					{Card: "2-other", Ref: "internal/other/other.go"},
					{Card: "3-mapper", Ref: "plan:NORCE.Models.Tests#MapperTests.Maps()"},
				}
				in.dropsCreate = []string{"NORCE.Models.Tests#MapperTests.Maps()"}
			},
			inputRefusal: true,
			want: []string{
				`--drops-create target "NORCE.Models.Tests#MapperTests.Maps()" is no Create target as a card of the run's plan spells it`,
				`the closest is "plan:NORCE.Models.Tests#MapperTests.Maps()" on card 3-mapper`,
				"way forward: pass --drops-create with the Create target as the plan card spells it",
			},
		},
		{
			name:         "--drops-create on a run with no plan",
			setup:        func(f *decisionFake, in *decisionInput) { f.noPlanFile, in.dropsCreate = true, []string{"a.go"} },
			inputRefusal: true,
			want:         []string{"since the run has no plan", "way forward: record the decision without --drops-create"},
		},
		{
			name:         "--drops-create on a plan naming no Create target",
			setup:        func(_ *decisionFake, in *decisionInput) { in.dropsCreate = []string{"a.go"} },
			inputRefusal: true,
			want:         []string{"no card of the run's plan names a Create target", "way forward: record the decision without --drops-create"},
		},
		{
			name: "--drops-create on a plan that does not parse",
			setup: func(f *decisionFake, in *decisionInput) {
				f.createTargetsErr, in.dropsCreate = fmt.Errorf("%w: bad card", errPlanUnparsed), []string{"a.go"}
			},
			inputRefusal: true,
			want:         []string{"loom: decision add: the plan does not parse: bad card; " + `way forward: run "lym loom validate-plan" to show the plan's defect, and pass --drops-create once the plan parses`},
		},
		{
			name:    "no decision record",
			setup:   func(f *decisionFake, _ *decisionInput) { f.appendErr = fmt.Errorf("read: %w", fs.ErrNotExist) },
			want:    []string{"loom: decision add:", "no decision record", "way forward:", "lym loom start", "Discussion-Write has written it"},
			notWant: []string{"never has one"},
		},
		{
			name: "Record-Seed record not committed at HEAD with the current row Drift-Baseline",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow, f.recordRowName = true, loomshed.NameRecordSeed
				f.committedFound = false
				f.found, f.status = true, shedengine.Status{CurrentProducer: loomshed.NameDriftBaseline}
			},
			inputRefusal: true,
			want:         []string{"not committed at HEAD", "way forward:", `"lym loom goto --to Record-Seed", then "lym loom resume"`, "without overwriting them"},
			notWant:      []string{loomshed.NameRecordWrite},
		},
		{
			name: "Record-Write record missing with a committed copy at HEAD",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.readRecordErr = fmt.Errorf("read: %w", fs.ErrNotExist)
				f.found, f.status = true, shedengine.Status{CurrentProducer: loomshed.NameDarnWrite}
				f.committedFound, f.committedCopy = true, []byte(decisionPriorRecord)
			},
			inputRefusal: true,
			want:         []string{"no decision record", "way forward:", "git -C _lym checkout HEAD -- discussion/decision-record.md"},
		},
		{
			name: "Record-Seed record missing with the current row Plan-Write",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow, f.recordRowName = true, loomshed.NameRecordSeed
				f.readRecordErr = fmt.Errorf("read: %w", fs.ErrNotExist)
				f.found, f.status = true, shedengine.Status{CurrentProducer: loomshed.NamePlanWrite}
				f.committedFound, f.committedCopy = false, []byte(decisionPriorRecord)
			},
			inputRefusal: true,
			want:         []string{"no decision record", "way forward:", `"lym loom goto --to Record-Seed", then "lym loom resume"`},
			notWant:      []string{loomshed.NameRecordWrite},
		},
		{
			name: "Record-Write record with a working copy differing otherwise",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.committedFound = true
				f.committedCopy = []byte(decisionPriorRecord + "\nedited after the commit\n")
			},
			inputRefusal: true,
			want:         []string{"differs from its committed copy", "way forward:", "otherwise restore the record to its committed copy", "git -C _lym checkout HEAD -- discussion/decision-record.md"},
		},
		{
			name: "Record-Write record missing an entry its history held",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.committedFound = true
				f.committedCopy = []byte(decisionPriorRecord)
				f.historyVersions = [][]byte{[]byte(decisionPriorRecord + "\n### Added after Discussion (parent, 2026-03-01): Gone entry\n\nDecision: d.\n\nRationale: r.\n")}
			},
			inputRefusal: true,
			want:         []string{"Added after Discussion (parent, 2026-03-01): Gone entry", "way forward:", "restore the entry and commit the record"},
		},
		{
			name:         "recipe read failure",
			setup:        func(f *decisionFake, _ *decisionInput) { f.recipeErr = errors.New("seed boom") },
			inputRefusal: true,
			want:         []string{"read the run's recipe: seed boom", "way forward:", "nothing is appended"},
		},
		{
			name: "Record-Write record read failure",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.readRecordErr = errors.New("read boom")
			},
			inputRefusal: true,
			want:         []string{"read boom", "way forward:", "nothing is appended"},
		},
		{
			name: "Record-Write entry missing from the committed record after the commit",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.committedFound = true
				f.committedCopy = []byte(decisionPriorRecord)
				f.dropEntryOnCommit = true
			},
			afterCommit: true,
			want:        []string{"Added after Discussion (parent, 2026-03-04): Keep the cache", "way forward:", `re-run "lym loom decision add"`},
		},
		{
			name: "Record-Write committed record unparseable after the commit",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.committedFound = true
				f.committedCopy = []byte(decisionPriorRecord)
				f.commitLeaves = []byte("## Decisions\n\n### Added after Discussion (alice): t\n")
			},
			afterCommit: true,
			want:        []string{"could not be read", "way forward:", `re-run "lym loom decision add"`},
		},
		{
			name: "Discussion-Write running",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.status = shedengine.Status{State: shedengine.StateRunning, CurrentProducer: loomshed.NameDiscussionWrite}
				f.found = true
			},
			want: []string{"loom: decision add:", "Discussion-Write is running", "way forward:", "message the Discussion-Write session"},
		},
		{
			name: "raddle run at Raddle-File after the filing",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.atRaddleFile().raddleFiled = []string{"part-a", "part-b"}
			},
			inputRefusal: true,
			want:         []string{"has filed part-a, part-b", "way forward:", "released the part", `"lym loom decision add <part-slug>"`},
			notWant:      []string{"goto"},
		},
		{
			name: "raddle filing read failure",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.atRaddleFile().raddleFiledErr = errors.New("filing boom")
			},
			inputRefusal: true,
			want:         []string{"read the run's raddle filing: filing boom", "way forward:"},
		},
		{
			name:         "invalid by",
			setup:        func(_ *decisionFake, in *decisionInput) { in.by = "agent" },
			inputRefusal: true,
			want:         []string{`--by is "agent"`, "way forward:", "--by parent", "--by operator"},
		},
		{
			name: "ahead-align label through the flags",
			setup: func(f *decisionFake, in *decisionInput) {
				f.planApproved = true
				in.by, in.amendsPlan = decisionByAheadAlign, true
			},
			want: []string{`--by is "ahead-align"; way forward: pass --by parent or --by operator`},
		},
		{
			name: "named caller differing from the recorded parent",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.strandName = "hub:slug:plan"
				f.parent = hubgeom.Parent{Name: "hub:orch"}
			},
			inputRefusal: true,
			noDarnReads:  true,
			want:         []string{`"hub:slug:plan"`, "way forward:", "ask hub:orch to run the verb", "operator's own unnamed shell"},
		},
		{
			name:         "named caller in a run with no recorded parent",
			setup:        func(f *decisionFake, _ *decisionInput) { f.strandName = "hub:slug:plan" },
			inputRefusal: true,
			want:         []string{`"hub:slug:plan"`, "way forward:", "the operator's to record", "operator's own unnamed shell"},
		},
		{
			name: "named caller whose parent cannot be resolved",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.strandName = "hub:slug:plan"
				f.parentErr = errors.New("origin boom")
			},
			inputRefusal: true,
			want:         []string{`"hub:slug:plan"`, "way forward:", "could not be resolved (origin boom)", "operator's own unnamed shell"},
		},
		{
			name:         "arbiter label from the operator's unnamed shell",
			setup:        func(_ *decisionFake, in *decisionInput) { in.by = "arbiter" },
			inputRefusal: true,
			want:         []string{"not the run's arbiter", "way forward:", "--by parent", "--by operator"},
		},
		{
			name: "arbiter label from another task strand",
			setup: func(f *decisionFake, in *decisionInput) {
				in.by = "arbiter"
				f.strandName = "hub:slug:plan"
				f.arbiterName = "hub:slug:arbiter"
			},
			inputRefusal: true,
			want:         []string{`"hub:slug:plan"`, "not the run's arbiter", "way forward:", "--by operator"},
		},
		{
			name:         "answerer label from the operator's unnamed shell",
			setup:        func(_ *decisionFake, in *decisionInput) { in.by = "answerer" },
			inputRefusal: true,
			want:         []string{"not the run relay", "way forward:", "--by parent", "--by operator"},
		},
		{
			name: "answerer label from the relay of a beam off the run's chain",
			setup: func(f *decisionFake, in *decisionInput) {
				in.by = "answerer"
				f.strandName = "hub:beam-c:RELAY"
				f.parent = hubgeom.Parent{Name: "hub:orch"}
			},
			inputRefusal: true,
			want:         []string{`"hub:beam-c:RELAY"`, "not the run relay", "way forward:"},
		},
		{
			name: "answerer label while the beam chain cannot be read",
			setup: func(f *decisionFake, in *decisionInput) {
				in.by = "answerer"
				f.strandName = "hub:RELAY"
				f.chainErr = errors.New("origin record unreadable")
			},
			inputRefusal: true,
			want:         []string{"beam chain could not be read (origin record unreadable)", "way forward: retry the call, or have the run's parent pass --by parent"},
		},
		{
			name: "arbiter strand passing the parent label",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.strandName = "hub:slug:arbiter"
				f.arbiterName = "hub:slug:arbiter"
				f.parent = hubgeom.Parent{Name: "hub:orch"}
			},
			inputRefusal: true,
			want:         []string{`"hub:slug:arbiter"`, "task session", "way forward:", "ask hub:orch to run the verb"},
		},
		{
			name: "sampler session passing the parent label",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.strandName = "hub:slug:sampler"
				f.samplerName = "hub:slug:sampler"
				f.parent = hubgeom.Parent{Name: "hub:orch"}
			},
			inputRefusal: true,
			noDarnReads:  true,
			want:         []string{`"hub:slug:sampler"`, "the run's sampler session", "way forward:", "--by operator"},
		},
		{
			name: "sampler session check failure",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.strandName = "hub:slug:sampler"
				f.samplerErr = errors.New("record boom")
			},
			inputRefusal: true,
			noDarnReads:  true,
			want:         []string{"read the run's sampler session: record boom", "way forward:", "nothing is appended"},
		},
		{
			name: "check finding after the append",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.findings = []discussionparser.Finding{{Check: "sections", Detail: "missing ## Scope"}}
			},
			want: []string{"discussion check flags the record", "sections: missing ## Scope", "way forward:", "the record is restored"},
		},
		{
			name: "PATTERN change while a judge session is open",
			setup: func(f *decisionFake, in *decisionInput) {
				in.patternEntry, in.patternAction, in.patternText = "PATTERN-x", "adds", "New rule."
				f.judgeOpen = true
			},
			inputRefusal: true,
			want:         []string{"a Drift-Verify judge session is open", "PATTERN change", "way forward:", "once Drift-Verify has ended its judge session", "nothing was written"},
		},
		{
			name: "judge session read failure with a PATTERN change",
			setup: func(f *decisionFake, in *decisionInput) {
				in.patternEntry, in.patternAction, in.patternText = "PATTERN-x", "adds", "New rule."
				f.judgeOpenErr = errors.New("scope boom")
			},
			inputRefusal: true,
			want:         []string{"scope boom", "way forward:", "nothing is appended"},
		},
		{
			name: "withdrawal of an entry the record does not declare",
			setup: func(f *decisionFake, in *decisionInput) {
				in.patternEntry, in.patternAction = "PATTERN-x", "withdraws"
				f.appendErr = fmt.Errorf("%w: PATTERN-x", discussionparser.ErrPatternBulletAbsent)
			},
			want: []string{"holds no bullet to withdraw: PATTERN-x", "way forward:", "naming an entry it declares"},
		},
		{
			name: "no Decisions heading",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.appendErr = fmt.Errorf("%s: %w", f.path, discussionparser.ErrNoDecisionsHeading)
			},
			want: []string{"## Decisions", "way forward:", "restore the \"## Decisions\" heading"},
		},
		{
			name: "decision text that would split the record's sections",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.appendErr = fmt.Errorf("decision decision holds the heading line %q, so %w", "## Foo", discussionparser.ErrDecisionTextBreaksRecord)
			},
			want: []string{"holds the heading line \"## Foo\"", "way forward:", "close the fence, or indent, fence or reword the heading line"},
		},
		{
			name:  "status read failure",
			setup: func(f *decisionFake, _ *decisionInput) { f.statusErr = errors.New("boom") },
			want:  []string{"read the run status: boom", "way forward:", "re-run"},
		},
		{
			name:  "append I/O failure",
			setup: func(f *decisionFake, _ *decisionInput) { f.appendErr = errors.New("disk full") },
			want:  []string{"disk full", "way forward:", "re-run"},
		},
		{
			name:         "from beside a per-entry flag",
			from:         decisionBatchJSON,
			setup:        func(_ *decisionFake, in *decisionInput) { in.title = "Keep the cache" },
			inputRefusal: true,
			noDarnReads:  true,
			want:         []string{"--from carries every entry", "way forward:", "drop --title"},
		},
		{
			name:         "entry whose notice passes the line creel delivers",
			setup:        func(_ *decisionFake, in *decisionInput) { in.decision = strings.Repeat("d", 9000) },
			inputRefusal: true,
			want:         []string{"would pass the line creel delivers in one hook field", decisionWayNoticeTooLong},
		},
		{
			name:         "decision lock cannot be taken",
			setup:        func(f *decisionFake, _ *decisionInput) { f.lockErr = errors.New("take the run's decision lock, boom") },
			inputRefusal: true,
			want:         []string{"decision lock", "way forward", "re-run the verb; nothing was written"},
		},
		{
			name: "Record-Write batch entry missing from the committed record after the commit",
			from: decisionBatchJSON,
			setup: func(f *decisionFake, _ *decisionInput) {
				f.recordRow = true
				f.committedFound = true
				f.committedCopy = []byte(decisionPriorRecord)
				f.commitLeaves = []byte(decisionPriorRecord + "\n### Added after Discussion (parent, 2026-03-04): Keep the cache\n\nDecision: d.\n")
			},
			afterCommit: true,
			want:        []string{"no entry under \"Added after Discussion (parent, 2026-03-04): Drop the flag\"", "way forward:", `re-run "lym loom decision add"`},
		},
		{
			name:        "commit failure at a row not past the Discussion approval",
			setup:       func(f *decisionFake, _ *decisionInput) { f.commitErr = errors.New("index locked") },
			afterCommit: true,
			want:        []string{"index locked", decisionWayFabricCommit},
			notWant:     []string{`"lym loom decision store"`},
		},
		{
			name: "commit failure past the Discussion approval",
			setup: func(f *decisionFake, _ *decisionInput) {
				f.atPastRow("Drift-Baseline").commitErr = errors.New("index locked")
			},
			afterCommit: true,
			want:        []string{"index locked", decisionWayFabricCommit + `, then "lym loom decision store" once "lym fabric commit" has landed the record`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := newDecisionFake(t)
			input := goodDecisionInput()
			if tc.from != "" {
				input = decisionInput{by: "parent", from: writeDecisionBatch(t, tc.from)}
			}
			if tc.setup != nil {
				tc.setup(f, &input)
			}

			var out bytes.Buffer
			if code := decisionVerb(&out, "task-a", f.deps(), input); code == 0 {
				t.Fatalf("exit = 0, out %s; want a refusal", out.String())
			}
			msg := envelope.Decode(t, out.String()).Error
			for _, w := range tc.want {
				if !strings.Contains(msg, w) {
					t.Errorf("message %q lacks %q", msg, w)
				}
			}
			for _, w := range append([]string{"Darn-Write"}, tc.notWant...) {
				if strings.Contains(msg, w) {
					t.Errorf("message %q contains %q", msg, w)
				}
			}
			wantCommits := 0
			if tc.afterCommit {
				wantCommits = 1
			} else if got := readDecisionRecord(t, f.path); got != decisionPriorRecord {
				t.Errorf("record = %q; want it untouched", got)
			}
			if f.commits != wantCommits {
				t.Errorf("commits = %d; want %d", f.commits, wantCommits)
			}
			if tc.inputRefusal && f.appends != 0 {
				t.Errorf("appends = %d; want 0 for a refusal before the append", f.appends)
			}
			if tc.noDarnReads && f.darnCalls != 0 {
				t.Errorf("darn seam calls = %d; want 0 for a refusal before any darn read", f.darnCalls)
			}
			if len(f.posts) != 0 {
				t.Errorf("posts = %v; want none for a refusal", f.posts)
			}
		})
	}
}

// TestDecisionVerb_NotifiesLiveAgents asserts a committed entry is announced to each live agent of the run.
// It skips the tackler, the arbiter and the caller.
// A run that is not running holds the notice back from its Webster Master session and its Weaver strands.
// The envelope names them.
// A Weaver run's strands get the notice inline, and each delivery is recorded under the strand's name.
// It also asserts that a failed listing, post or delivery record is reported on a success envelope.
func TestDecisionVerb_NotifiesLiveAgents(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// Two entries whose joined inline notice passes the line cap while each one-entry notice fits.
	oversizedBatch := fmt.Sprintf(`[{"title": "First", "decision": %q, "rationale": "r"}, {"title": "Second", "decision": %q, "rationale": "r"}]`, strings.Repeat("a", 4500), strings.Repeat("b", 4500))
	weaverRun := func(t *testing.T) weaverengine.ActiveDeps { return weaverSeam(t, true, false) }
	corruptWebsterUnderWeaver := func(t *testing.T) weaverengine.ActiveDeps { return weaverSeam(t, false, true) }
	tests := []struct {
		name        string
		strandName  string
		arbiter     bool
		liveStrands []string
		liveErr     error
		notifyErrs  map[string]error
		// from, when set, is the --from file content used instead of the per-entry flags; wantPosts counts the split posts.
		from      string
		failPost  int
		wantPosts int
		want      []string
		// wantErrors are the strands of the reported failures, "" for a failed listing.
		wantErrors []string
		// wantPosted are the receivers of the posts when they differ from want:
		// a strand whose delivery record failed was posted to but is not notified.
		wantPosted []string
		// state is the run's state, empty for a run with no status file.
		state shedengine.State
		// wantHeldBack are the strands the envelope names under notice_held_back.
		wantHeldBack []string
		// seam, when set, builds the active-implementer seam the notice loop reads.
		seam func(t *testing.T) weaverengine.ActiveDeps
		// deliveryErr is what the delivery record returns, and wantDeliveries the strands it was called for.
		deliveryErr    error
		wantDeliveries []string
	}{
		{
			name:         "HaltedRun_HoldsBackTheWebsterSession",
			state:        shedengine.StateBlocked,
			liveStrands:  []string{"hub:task-a:webster", "hub:task-a:darn"},
			want:         []string{"hub:task-a:darn"},
			wantHeldBack: []string{"hub:task-a:webster"},
		},
		{
			name:        "RunningRun_WakesTheWebsterSession",
			state:       shedengine.StateRunning,
			liveStrands: []string{"hub:task-a:webster"},
			want:        []string{"hub:task-a:webster"},
		},
		{
			name:        "Orch_SkipsTacklerArbiterAndUnnamedRun",
			strandName:  "hub:orch",
			liveStrands: []string{"hub:task-a:darn", "hub:task-a:tackler-2", "hub:task-a:arbiter", "0f3a9c", "hub:task-a:plan"},
			want:        []string{"hub:task-a:darn", "hub:task-a:plan"},
		},
		{
			name:        "CallerIsLiveRun_SkipsItself",
			strandName:  "hub:task-a:lead",
			liveStrands: []string{"hub:task-a:lead", "hub:task-a:darn"},
			want:        []string{"hub:task-a:darn"},
		},
		{
			name:        "Arbiter_SkipsItself",
			strandName:  "hub:task-a:arbiter",
			arbiter:     true,
			liveStrands: []string{"hub:task-a:arbiter", "hub:task-a:darn"},
			want:        []string{"hub:task-a:darn"},
		},
		{
			name: "NoLiveRun_SendsNothing",
		},
		{
			name:       "ListingFails_ReportedNotRefused",
			liveErr:    errors.New("run dir unreadable"),
			wantErrors: []string{""},
		},
		{
			name:        "OnePostFails_OthersStillSent",
			liveStrands: []string{"hub:task-a:darn", "hub:task-a:plan"},
			notifyErrs:  map[string]error{"hub:task-a:darn": errors.New("creel down")},
			want:        []string{"hub:task-a:plan"},
			wantErrors:  []string{"hub:task-a:darn"},
		},
		{
			name:        "InlineBatchOverTheCap_SplitsIntoOneNoticePerEntry",
			liveStrands: []string{"hub:task-a:webster"},
			from:        oversizedBatch,
			want:        []string{"hub:task-a:webster"},
			wantPosts:   2,
		},
		{
			name:        "InlineBatchOverTheCap_SecondPostFails_NotReportedNotified",
			liveStrands: []string{"hub:task-a:webster"},
			from:        oversizedBatch,
			failPost:    2,
			wantErrors:  []string{"hub:task-a:webster"},
			wantPosts:   1,
		},
		{
			name:           "WeaverRun_BatchStrandGetsTheNoticeAndItsDeliveryIsRecorded",
			state:          shedengine.StateRunning,
			seam:           weaverRun,
			liveStrands:    []string{weaverBatchStrand},
			want:           []string{weaverBatchStrand},
			wantDeliveries: []string{weaverBatchStrand},
		},
		{
			name:           "WeaverRun_VerifyFixerGetsTheNoticeToo",
			state:          shedengine.StateRunning,
			seam:           weaverRun,
			liveStrands:    []string{weaverFixerStrand},
			want:           []string{weaverFixerStrand},
			wantDeliveries: []string{weaverFixerStrand},
		},
		{
			name:        "WebsterRun_VerifyFixerIsNoWeaverStrand",
			liveStrands: []string{weaverFixerStrand},
			want:        []string{weaverFixerStrand},
		},
		{
			name:         "HaltedWeaverRun_HoldsBackItsStrandAndRecordsNothing",
			state:        shedengine.StateBlocked,
			seam:         weaverRun,
			liveStrands:  []string{weaverBatchStrand, "hub:task-a:darn"},
			want:         []string{"hub:task-a:darn"},
			wantHeldBack: []string{weaverBatchStrand},
		},
		{
			name:           "CorruptWebsterStateUnderAWeaverRun_StillNotifies",
			state:          shedengine.StateRunning,
			seam:           corruptWebsterUnderWeaver,
			liveStrands:    []string{weaverBatchStrand},
			want:           []string{weaverBatchStrand},
			wantDeliveries: []string{weaverBatchStrand},
		},
		{
			name:           "DeliveryRecordFails_ReportedAndTheNextStrandStillNotified",
			seam:           weaverRun,
			liveStrands:    []string{weaverBatchStrand, "hub:task-a:darn"},
			deliveryErr:    errors.New("state locked"),
			want:           []string{"hub:task-a:darn"},
			wantPosted:     []string{weaverBatchStrand, "hub:task-a:darn"},
			wantErrors:     []string{weaverBatchStrand},
			wantDeliveries: []string{weaverBatchStrand},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newDecisionFake(t)
			f.strandName = tt.strandName
			if tt.seam != nil {
				f.implementerSeam = tt.seam(t)
			}
			f.deliveryErr = tt.deliveryErr
			f.parent = hubgeom.Parent{Name: "hub:orch"}
			if tt.strandName != "" && !tt.arbiter {
				f.parent.Name = tt.strandName
			}
			f.liveStrands, f.liveErr, f.notifyErrs = tt.liveStrands, tt.liveErr, tt.notifyErrs
			f.status, f.found = shedengine.Status{State: tt.state}, tt.state != ""
			input := goodDecisionInput()
			if tt.arbiter {
				f.arbiterName = tt.strandName
				input.by = "arbiter"
			}
			if tt.from != "" {
				input = decisionInput{by: "parent", from: writeDecisionBatch(t, tt.from)}
			}
			f.notifyFailAt = tt.failPost
			var out bytes.Buffer
			if code := decisionVerb(&out, "task-a", f.deps(), input); code != 0 {
				t.Fatalf("exit = %d, out %s; want 0", code, out.String())
			}
			if f.commits != 1 {
				t.Errorf("commits = %d; want 1", f.commits)
			}

			data := envelope.RequireOK(t, out.String()).Raw
			if got := fmt.Sprint(data["notified"]); got != fmt.Sprint(tt.want) {
				t.Errorf("envelope notified = %s; want %v", got, tt.want)
			}
			gotErrors := []string{}
			for _, item := range data["notice_errors"].([]any) {
				entry := item.(map[string]any)
				if entry["error"] == "" {
					t.Errorf("notice error %v; want its error text", entry)
				}
				gotErrors = append(gotErrors, entry["strand"].(string))
			}
			if fmt.Sprint(gotErrors) != fmt.Sprint(append([]string{}, tt.wantErrors...)) {
				t.Errorf("envelope notice_errors strands = %v; want %v", gotErrors, tt.wantErrors)
			}
			gotHeldBack := []string{}
			if items, ok := data["notice_held_back"].([]any); ok {
				for _, item := range items {
					entry := item.(map[string]any)
					if reason, _ := entry["reason"].(string); !strings.Contains(reason, "the run is "+string(tt.state)) {
						t.Errorf("held-back reason = %q; want it to name the run's state %q", reason, tt.state)
					}
					gotHeldBack = append(gotHeldBack, entry["strand"].(string))
				}
			}
			if fmt.Sprint(gotHeldBack) != fmt.Sprint(append([]string{}, tt.wantHeldBack...)) {
				t.Errorf("envelope notice_held_back strands = %v; want %v", gotHeldBack, tt.wantHeldBack)
			}
			wantHeadings := make([]string, 0, len(f.lastBatch))
			for _, d := range f.lastBatch {
				wantHeadings = append(wantHeadings, addedDecisionHeading(d))
			}
			gotDeliveries := []string{}
			for _, delivery := range f.deliveries {
				gotDeliveries = append(gotDeliveries, delivery.strand)
				if fmt.Sprint(delivery.headings) != fmt.Sprint(wantHeadings) {
					t.Errorf("delivery to %s headings = %v; want %v", delivery.strand, delivery.headings, wantHeadings)
				}
			}
			if fmt.Sprint(gotDeliveries) != fmt.Sprint(append([]string{}, tt.wantDeliveries...)) {
				t.Errorf("deliveries recorded for %v; want %v", gotDeliveries, tt.wantDeliveries)
			}

			if tt.from != "" {
				if len(f.posts) != tt.wantPosts {
					t.Fatalf("posts = %v; want %d, one per entry in entry order", f.posts, tt.wantPosts)
				}
				for i, post := range f.posts {
					if !strings.HasPrefix(post.line, decisionNoticeOpening) || !strings.Contains(post.line, addedDecisionHeading(f.lastBatch[i])) {
						t.Errorf("post %d line = %q; want the opening and entry %d's heading", i, post.line, i+1)
					}
					if other := addedDecisionHeading(f.lastBatch[1-i]); strings.Contains(post.line, other) {
						t.Errorf("post %d line = %q; want it to carry only entry %d", i, post.line, i+1)
					}
				}
				if tt.failPost != 0 {
					if got := data["notice_errors"].([]any)[0].(map[string]any)["error"]; got != fmt.Sprintf("creel down on post %d", tt.failPost) {
						t.Errorf("notice error = %v; want the failed post's error", got)
					}
				}
				return
			}
			wantPosted := tt.want
			if tt.wantPosted != nil {
				wantPosted = tt.wantPosted
			}
			if len(f.posts) != len(wantPosted) {
				t.Fatalf("posts = %v; want one to each of %v", f.posts, wantPosted)
			}
			heading := addedDecisionHeading(f.lastAdded)
			for i, post := range f.posts {
				if post.receiver != wantPosted[i] {
					t.Errorf("post %d receiver = %q; want %q", i, post.receiver, wantPosted[i])
				}
				if !strings.HasPrefix(post.line, decisionNoticeOpening) {
					t.Errorf("post line = %q; want it to open with %q", post.line, decisionNoticeOpening)
				}
				for _, want := range []string{f.path, heading, input.decision, input.rationale} {
					if !strings.Contains(post.line, want) {
						t.Errorf("post line = %q; want it to carry %q", post.line, want)
					}
				}
			}
		})
	}
}

// TestDecisionVerb_FromFileRecordsBatch asserts a --from batch is appended in one write, in file order.
// It also asserts the batch carries its PATTERN change.
// The batch is committed once with every title in the amendment record.
// Each live agent gets one notice: a short one naming every heading.
// The Webster and Weaver strands' carry every entry's text, and the Weaver strand's delivery is recorded.
func TestDecisionVerb_FromFileRecordsBatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	f := newDecisionFake(t)
	f.planApproved = true
	f.liveStrands = []string{"hub:task-a:plan", "hub:task-a:webster", weaverBatchStrand}
	input := decisionInput{by: "parent", from: writeDecisionBatch(t, decisionBatchJSON), amendsPlan: true}

	var out bytes.Buffer
	if code := decisionVerb(&out, "task-a", f.deps(), input); code != 0 {
		t.Fatalf("exit = %d, out %s; want 0", code, out.String())
	}
	if f.appends != 1 || f.commits != 1 {
		t.Errorf("appends, commits = %d, %d; want 1, 1", f.appends, f.commits)
	}
	wantPattern := discussionparser.PatternChange{ID: "PATTERN-x", Action: "adds", Text: "New rule."}
	if len(f.lastBatch) != 2 || f.lastBatch[0].Title != "Keep the cache" || f.lastBatch[0].PatternChange != nil ||
		f.lastBatch[1].Title != "Drop the flag" || f.lastBatch[1].PatternChange == nil || *f.lastBatch[1].PatternChange != wantPattern {
		t.Errorf("appended batch = %+v; want both entries in file order, the second with %+v", f.lastBatch, wantPattern)
	}
	headings := []string{"Added after Discussion (parent, 2026-03-04): Keep the cache", "Added after Discussion (parent, 2026-03-04): Drop the flag"}

	data := envelope.RequireOK(t, out.String()).Raw
	if got, want := fmt.Sprint(data["headings"]), fmt.Sprint(headings); got != want {
		t.Errorf("envelope headings = %s; want %s", got, want)
	}
	if got := fmt.Sprint(data["pattern_changes"]); got != "[- `PATTERN-x` — adds: New rule.]" {
		t.Errorf("envelope pattern_changes = %s; want the second entry's bullet", got)
	}
	for _, key := range []string{"heading", "pattern_change"} {
		if _, ok := data[key]; ok {
			t.Errorf("envelope = %v; want no %s for a batch", data, key)
		}
	}
	amendment, _, err := loomshed.ReadAmendment(f.amendmentPath)
	if err != nil || !reflect.DeepEqual(amendment.Titles, []string{"Keep the cache", "Drop the flag"}) {
		t.Errorf("amendment titles = %v, %v; want both titles in order", amendment.Titles, err)
	}

	if len(f.posts) != 3 {
		t.Fatalf("posts = %v; want one to each live agent", f.posts)
	}
	if len(f.deliveries) != 1 || f.deliveries[0].strand != weaverBatchStrand || fmt.Sprint(f.deliveries[0].headings) != fmt.Sprint(headings) {
		t.Errorf("deliveries = %v; want one for the weaver strand naming both headings", f.deliveries)
	}
	texts := []string{"Keep it per run.", "A shared cache races.", "Drop --fast.", "Nobody passes it."}
	for _, post := range f.posts {
		if !strings.HasPrefix(post.line, decisionNoticeOpening) || !strings.Contains(post.line, f.path) {
			t.Errorf("post line = %q; want the opening and the record path", post.line)
		}
		for _, heading := range headings {
			if !strings.Contains(post.line, heading) {
				t.Errorf("post line to %s = %q; want heading %q", post.receiver, post.line, heading)
			}
		}
		inline := post.receiver == "hub:task-a:webster" || post.receiver == weaverBatchStrand
		for _, text := range texts {
			if strings.Contains(post.line, text) != inline {
				t.Errorf("post line to %s = %q; carrying %q is %v, want %v", post.receiver, post.line, text, !inline, inline)
			}
		}
	}
}

// recordingNoticePoster records its kind on every post and answers every post with err.
type recordingNoticePoster struct {
	kind  string
	err   error
	posts *[]string
}

func (p recordingNoticePoster) Post(receiver, body string) (int64, error) {
	*p.posts = append(*p.posts, p.kind)
	return 0, p.err
}

func TestPostDecisionNotice_SignsByCaller(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		caller    string
		strandErr error
		want      []string
		wantErr   bool
	}{
		{name: "Orch_PostsAsProgram", caller: "hub:orch", want: []string{"program"}},
		{name: "Unnamed_PostsAsProgram", caller: "", want: []string{"program"}},
		{name: "Unparsable_PostsAsProgram", caller: "0f3a9c", want: []string{"program"}},
		{name: "Arbiter_PostsAsStrand", caller: "hub:task-a:arbiter", want: []string{"strand"}},
		{
			name:      "StrandOutsidePane_FallsBackToProgramOnce",
			caller:    "hub:task-a:arbiter",
			strandErr: fmt.Errorf("refused: %w", creelengine.ErrStrandClaimOutsidePane),
			want:      []string{"strand", "program"},
		},
		{
			name:      "StrandOtherFailure_IsNotRetried",
			caller:    "hub:task-a:arbiter",
			strandErr: errors.New("creel down"),
			want:      []string{"strand"},
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var posts []string
			clients := noticeClients{
				strand: func(string) (noticePoster, error) {
					return recordingNoticePoster{kind: "strand", err: tt.strandErr, posts: &posts}, nil
				},
				program: func() (noticePoster, error) {
					return recordingNoticePoster{kind: "program", posts: &posts}, nil
				},
			}
			err := postDecisionNotice(clients, tt.caller, "hub:task-a:darn", "line")
			if (err != nil) != tt.wantErr {
				t.Errorf("postDecisionNotice() error = %v; want error %t", err, tt.wantErr)
			}
			if fmt.Sprint(posts) != fmt.Sprint(tt.want) {
				t.Errorf("postDecisionNotice() posted as %v; want %v", posts, tt.want)
			}
		})
	}
}

// TestDecisionStoreVerb asserts the store verb copies the committed record for each admitted caller.
// It copies only past the approval, and refuses every other caller and run with a way forward.
func TestDecisionStoreVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		pastRow   = "Drift-Baseline"
		storeVerb = `"lym loom decision store"`
	)
	// reachStore makes f a run past its approval whose HEAD holds the record with the new entry.
	reachStore := func(f *decisionFake) *decisionFake {
		f.hasApprovalRow = true
		f.committedCopy, f.committedFound = []byte(decisionEntryRecord), true
		return f.atPastRow(pastRow)
	}
	tests := []struct {
		name  string
		darn  bool
		setup func(f *decisionFake)
		// want lists the fragments of a refusal; empty means the verb stores the committed record and exits 0.
		want    []string
		notWant []string
		// wantRecordPath is whether a refusal must name the fake's record path.
		wantRecordPath bool
	}{
		{name: "PastApproval_UnnamedShellStoresCommittedRecord", setup: func(f *decisionFake) { reachStore(f) }},
		{name: "DarnRun_RefusedNamingRecordPath", darn: true, want: []string{"no Discussion approval", "way forward:"}, wantRecordPath: true},
		{
			name: "InsideDiscussionReview_RefusedNamingResumeAndCircling",
			setup: func(f *decisionFake) {
				reachStore(f).status.CurrentProducer = "Discussion-Burler-Fix"
			},
			want: []string{"has not passed its Discussion approval", "way forward:", "lym loom resume", "lym loom circling"},
		},
		{
			name: "DoneEntry_RefusedKeepingItsLastRecord",
			setup: func(f *decisionFake) {
				reachStore(f).storeErr = fmt.Errorf("entry: %w", boardengine.ErrRecordEntryDone)
			},
			want: []string{"keeps the record it last stored", "nothing to store"},
		},
		{
			name:  "CommittedRecordMissing_RefusedNamingFabricCommit",
			setup: func(f *decisionFake) { reachStore(f).committedFound = false },
			want:  []string{"no committed decision record", "way forward:", "lym fabric commit", storeVerb},
		},
		{
			name:  "StatusReadError_RefusedNamingRerun",
			setup: func(f *decisionFake) { reachStore(f).statusErr = errors.New("status boom") },
			want:  []string{"read the run status: status boom", "way forward:", storeVerb},
		},
		{
			name:  "StoreFails_RefusedNamingRerun",
			setup: func(f *decisionFake) { reachStore(f).storeErr = errors.New("board down") },
			want:  []string{"board down", "way forward:", storeVerb},
		},
		{
			name: "NamedTaskSession_RefusedNamingTheParent",
			setup: func(f *decisionFake) {
				reachStore(f).strandName, f.parent = "hub:task-a:darn", hubgeom.Parent{Name: "hub:orch"}
			},
			want: []string{`the caller "hub:task-a:darn" is a task session`, "ask hub:orch to run", storeVerb, "unnamed shell"},
		},
		{
			name: "NamedTaskSessionWithEmptyParentName_NamesOnlyTheUnnamedShell",
			setup: func(f *decisionFake) {
				reachStore(f).strandName = "hub:task-a:darn"
			},
			want:    []string{"is a task session", "unnamed shell may always run", storeVerb},
			notWant: []string{"way forward: ask"},
		},
		{
			name: "NamedSessionWithParentError_RefusedNamingTheError",
			setup: func(f *decisionFake) {
				reachStore(f).strandName, f.parentErr = "hub:task-a:darn", errors.New("no orch")
			},
			want: []string{"is a named session", "could not be resolved (no orch)", "unnamed shell may still run the verb"},
		},
		{
			name: "ArbiterStrand_Stores",
			setup: func(f *decisionFake) {
				reachStore(f).strandName, f.arbiterName = "hub:task-a:arbiter", "hub:task-a:arbiter"
			},
		},
		{
			name: "ParentOrch_Stores",
			setup: func(f *decisionFake) {
				reachStore(f).strandName, f.parent = "hub:orch", hubgeom.Parent{Name: "hub:orch"}
			},
		},
		{
			name: "BeamOrchOnTheChain_StoresWhileThePrimeResolvesAsTheParent",
			setup: func(f *decisionFake) {
				reachStore(f).strandName, f.parent = "hub:beam-b:orch", hubgeom.Parent{Name: "hub:orch"}
				f.orchChain = []hubgeom.Parent{{Name: "hub:beam-b:orch", Worktree: "beam-b"}, f.parent}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newDecisionFake(t)
			if tt.darn {
				f = newDecisionFake(t, recordWrittenRun)
			}
			if tt.setup != nil {
				tt.setup(f)
			}

			var out bytes.Buffer
			code := decisionStoreVerb(&out, "task-a", f.deps())
			if len(tt.want) == 0 {
				if code != 0 {
					t.Fatalf("exit = %d, out %s; want 0", code, out.String())
				}
				data := envelope.RequireOK(t, out.String()).Raw
				if data["stored"] != true || data["slug"] != "task-a" || data["record"] != f.path {
					t.Errorf("envelope = %v; want slug task-a, record %s and stored true", data, f.path)
				}
				if len(f.stored) != 1 || string(f.stored[0]) != decisionEntryRecord {
					t.Errorf("stored = %q; want one copy of the committed record", f.stored)
				}
				return
			}
			if code == 0 {
				t.Fatalf("exit = 0, out %s; want a refusal", out.String())
			}
			msg := envelope.Decode(t, out.String()).Error
			for _, w := range tt.want {
				if !strings.Contains(msg, w) {
					t.Errorf("message %q lacks %q", msg, w)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(msg, w) {
					t.Errorf("message %q contains %q", msg, w)
				}
			}
			if tt.wantRecordPath && !strings.Contains(msg, f.path) {
				t.Errorf("message %q lacks the record path %q", msg, f.path)
			}
			if len(f.stored) != 0 {
				t.Errorf("stored = %q; want nothing stored on a refusal", f.stored)
			}
		})
	}
}

// decisionEntryRecord is the decision record a successful call leaves: the prior record plus one appended entry.
const decisionEntryRecord = decisionPriorRecord + "\n### Added after Discussion (parent, 2026-03-04): Keep the cache\n\nDecision: Keep it per run.\n"

// seedAmendment writes an amendment record of titles at the fake's amendment path, as earlier --amends-plan calls do.
func seedAmendment(t *testing.T, f *decisionFake, titles ...string) {
	t.Helper()
	for _, title := range titles {
		if err := loomshed.AppendAmendment(f.amendmentPath, title, f.clock.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
}

// amendmentBytesAfterCall returns the bytes of an amendment record holding titles, appended on the fake's clock.
func amendmentBytesAfterCall(t *testing.T, f *decisionFake, titles ...string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "amendment.yaml")
	for _, title := range titles {
		if err := loomshed.AppendAmendment(path, title, f.clock); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestDecisionVerb_AmendsPlan asserts a call with --amends-plan records the entry and the amendment title together.
// It refuses where there is no plan to amend.
// When an append or commit fails before it lands, it leaves both records as they were.
// It also asserts the approved-plan reader's answers over a plan directory.
func TestDecisionVerb_AmendsPlan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const title = "Keep the cache"
	tests := []struct {
		name string
		// from, when set, is the content of a --from file the call passes in place of the per-entry flags.
		from  string
		setup func(t *testing.T, f *decisionFake)
		// want lists the fragments of a refusal; empty means the call succeeds.
		want    []string
		notWant []string
		// wantTitles are the amendment record's titles afterwards, nil when no record exists.
		wantTitles []string
		// entry reports whether the decision record holds the entry afterwards; decisionAbsent that it does not exist.
		entry          bool
		decisionAbsent bool
		// wantCommits and wantAmendCommits are the record commits and the amendment-only commits.
		wantCommits      int
		wantAmendCommits int
		wantCommitError  bool
		// wantStores is how many times the committed record is copied onto the board entry.
		wantStores int
	}{
		{
			name:       "ApprovedPlan_LandsEntryAndTitleInOneCommit",
			wantTitles: []string{title}, entry: true, wantCommits: 1,
		},
		{
			name:       "SecondCall_AppendsItsTitle",
			setup:      func(t *testing.T, f *decisionFake) { seedAmendment(t, f, "First") },
			wantTitles: []string{"First", title}, entry: true, wantCommits: 1,
		},
		{
			name:  "NoPlanWriteRow_Refused",
			setup: func(_ *testing.T, f *decisionFake) { f.noPlan = true },
			want:  []string{"--amends-plan has no plan to amend on this run's recipe, which has no Plan-Write row", "way forward:", "without --amends-plan"},
		},
		{
			name:  "UnapprovedPlan_Refused",
			setup: func(_ *testing.T, f *decisionFake) { f.planApproved = false },
			want:  []string{"no approved plan to amend", "way forward:", "without --amends-plan", "Plan-Write and Plan-Review read the decision record"},
		},
		{
			name:  "JudgeSessionOpen_Refused",
			setup: func(_ *testing.T, f *decisionFake) { f.judgeOpen = true },
			want:  []string{"a Drift-Verify judge session is open", "--amends-plan", "way forward:", "once Drift-Verify has ended its judge session"},
		},
		{
			name:  "PlanReadError_RefusedWithRetry",
			setup: func(_ *testing.T, f *decisionFake) { f.planErr = errors.New("stat boom") },
			want:  []string{"read the plan: stat boom", "way forward:", "nothing is appended"},
		},
		{
			name:  "PlanUnparsed_RefusedNamingValidatePlan",
			setup: func(_ *testing.T, f *decisionFake) { f.planErr = fmt.Errorf("%w: bad frontmatter", errPlanUnparsed) },
			want:  []string{"bad frontmatter", "way forward:", "lym loom validate-plan", "without --amends-plan"},
		},
		{
			name: "AbsentDecisionRecord_RefusedLeavingBothAbsent",
			setup: func(t *testing.T, f *decisionFake) {
				if err := os.Remove(f.path); err != nil {
					t.Fatal(err)
				}
				f.appendErr = fmt.Errorf("read: %w", fs.ErrNotExist)
			},
			want:           []string{"no decision record", "way forward:", "lym loom start"},
			decisionAbsent: true,
		},
		{
			name: "AmendmentAppendFails_RefusedLeavingBothRecords",
			setup: func(t *testing.T, f *decisionFake) {
				seedAmendment(t, f, "First")
				f.amendErr = errors.New("disk boom")
			},
			want:       []string{"write the amendment record: disk boom", "way forward:", "nothing is appended"},
			wantTitles: []string{"First"},
		},
		{
			name: "BatchSecondTitleFails_RestoresTheAmendmentRecord",
			from: decisionBatchJSON,
			setup: func(t *testing.T, f *decisionFake) {
				seedAmendment(t, f, "First")
				f.amendErrTitle = "Drop the flag"
			},
			want:       []string{"write the amendment record: disk boom", "way forward:", "nothing is appended"},
			wantTitles: []string{"First"},
		},
		{
			name: "CheckFindings_KeepsTheFirstTitle",
			setup: func(t *testing.T, f *decisionFake) {
				seedAmendment(t, f, "First")
				f.findings = []discussionparser.Finding{{Check: "sections", Detail: "missing ## Scope"}}
			},
			want:       []string{"discussion check flags the record", "sections: missing ## Scope", "the record is restored"},
			wantTitles: []string{"First"},
		},
		{
			name: "AppendError_RestoresBothRecords",
			setup: func(t *testing.T, f *decisionFake) {
				seedAmendment(t, f, "First")
				f.appendErr, f.appendClobbers = errors.New("disk full"), true
			},
			want:       []string{"disk full", "way forward:", "nothing is appended"},
			wantTitles: []string{"First"},
		},
		{
			name: "FindingsAfterStatusCommit_CommitsTheRestoredRecord",
			setup: func(_ *testing.T, f *decisionFake) {
				f.statusCommitLanded = true
				f.findings = []discussionparser.Finding{{Check: "sections", Detail: "missing ## Scope"}}
			},
			want:             []string{"discussion check flags the record"},
			wantAmendCommits: 1,
		},
		{
			name: "FindingsAfterStatusCommit_CommitFailureNamesFabricCommit",
			setup: func(_ *testing.T, f *decisionFake) {
				f.statusCommitLanded = true
				f.amendCommitErr = errors.New("index locked")
				f.findings = []discussionparser.Finding{{Check: "sections", Detail: "missing ## Scope"}}
			},
			want:             []string{"index locked", "way forward:", "lym fabric commit"},
			wantAmendCommits: 1,
		},
		{
			name: "CommitErrorWithHeadHoldingBoth_SucceedsWithCommitError",
			setup: func(t *testing.T, f *decisionFake) {
				f.commitErr = errors.New("index locked")
				f.committedCopy, f.committedFound = []byte(decisionEntryRecord), true
				f.amendCommittedCopy, f.amendCommittedFound = amendmentBytesAfterCall(t, f, title), true
			},
			wantTitles: []string{title}, entry: true, wantCommits: 1, wantCommitError: true,
		},
		{
			name: "CommitErrorWithHeadHoldingRecordAlone_KeepsBothAndNamesFabricCommit",
			setup: func(t *testing.T, f *decisionFake) {
				f.commitErr = errors.New("index locked")
				f.committedCopy, f.committedFound = []byte(decisionPriorRecord), true
				f.amendCommittedCopy, f.amendCommittedFound = amendmentBytesAfterCall(t, f, title), true
			},
			want:       []string{"index locked", "without the entry", "way forward:", "lym fabric commit"},
			wantTitles: []string{title}, entry: true, wantCommits: 1,
		},
		{
			name: "CommitErrorWithHeadDiffering_RestoresBothAndNamesTheRerun",
			setup: func(t *testing.T, f *decisionFake) {
				seedAmendment(t, f, "First")
				f.commitErr = errors.New("index locked")
				f.amendCommittedCopy, f.amendCommittedFound = amendmentBytesAfterCall(t, f, "First"), true
			},
			want:       []string{"index locked", "way forward:", "re-run \"lym loom decision add ... --amends-plan\""},
			notWant:    []string{"lym fabric commit"},
			wantTitles: []string{"First"}, wantCommits: 1,
		},
		{
			name: "CommitErrorWithUnreadableHead_KeepsBothAndNamesFabricCommit",
			setup: func(_ *testing.T, f *decisionFake) {
				f.commitErr = errors.New("index locked")
				f.amendCommittedErr = errors.New("head boom")
			},
			want:       []string{"index locked", "head boom", "way forward:", "lym fabric commit"},
			wantTitles: []string{title}, entry: true, wantCommits: 1,
		},
		{
			name: "CommitErrorWithHeadHoldingBothAtPastRow_StoresTheCommittedRecord",
			setup: func(t *testing.T, f *decisionFake) {
				f.atPastRow("Drift-Baseline")
				f.commitErr = errors.New("index locked")
				f.committedCopy, f.committedFound = []byte(decisionEntryRecord), true
				f.amendCommittedCopy, f.amendCommittedFound = amendmentBytesAfterCall(t, f, title), true
			},
			wantTitles: []string{title}, entry: true, wantCommits: 1, wantCommitError: true, wantStores: 1,
		},
		{
			name: "StatusCommitLandedAmendmentWithoutEntryAtPastRow_NamesStoreAfterFabricCommit",
			setup: func(_ *testing.T, f *decisionFake) {
				f.atPastRow("Drift-Baseline")
				f.commitErr = errors.New("index locked")
				f.statusCommitLanded = true
				f.committedCopy, f.committedFound = []byte(decisionPriorRecord), true
			},
			want:       []string{"without the entry", "lym fabric commit", `then "lym loom decision store" once`},
			wantTitles: []string{title}, entry: true, wantCommits: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newDecisionFake(t)
			f.planApproved = true
			if tt.setup != nil {
				tt.setup(t, f)
			}
			input := goodDecisionInput()
			if tt.from != "" {
				input = decisionInput{by: "parent", from: writeDecisionBatch(t, tt.from)}
			}
			input.amendsPlan = true

			var out bytes.Buffer
			code := decisionVerb(&out, "task-a", f.deps(), input)
			if len(tt.want) == 0 {
				if code != 0 {
					t.Fatalf("exit = %d, out %s; want 0", code, out.String())
				}
				_, hasCommitError := envelope.RequireOK(t, out.String()).Raw["commit_error"]
				if hasCommitError != tt.wantCommitError {
					t.Errorf("envelope has commit_error = %t; want %t", hasCommitError, tt.wantCommitError)
				}
			} else {
				if code == 0 {
					t.Fatalf("exit = 0, out %s; want a refusal", out.String())
				}
				msg := envelope.Decode(t, out.String()).Error
				for _, w := range tt.want {
					if !strings.Contains(msg, w) {
						t.Errorf("message %q lacks %q", msg, w)
					}
				}
				for _, w := range tt.notWant {
					if strings.Contains(msg, w) {
						t.Errorf("message %q contains %q", msg, w)
					}
				}
			}

			record, found, err := loomshed.ReadAmendment(f.amendmentPath)
			if err != nil {
				t.Fatal(err)
			}
			if found != (tt.wantTitles != nil) || !reflect.DeepEqual(record.Titles, tt.wantTitles) {
				t.Errorf("amendment record titles = %v (found %t); want %v", record.Titles, found, tt.wantTitles)
			}
			switch data, err := os.ReadFile(f.path); {
			case tt.decisionAbsent:
				if !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("decision record read error = %v; want it absent", err)
				}
			case err != nil:
				t.Fatal(err)
			case tt.entry:
				if !strings.HasPrefix(string(data), decisionPriorRecord) || !strings.Contains(string(data), "### Added after Discussion (parent, 2026-03-04): Keep the cache") {
					t.Errorf("decision record = %q; want the prior text and the entry", data)
				}
			default:
				if string(data) != decisionPriorRecord {
					t.Errorf("decision record = %q; want it as before", data)
				}
			}
			if f.commits != tt.wantCommits || f.amendCommits != tt.wantAmendCommits {
				t.Errorf("record commits = %d, amendment commits = %d; want %d and %d", f.commits, f.amendCommits, tt.wantCommits, tt.wantAmendCommits)
			}
			if len(f.stored) != tt.wantStores || (tt.wantStores > 0 && string(f.stored[0]) != string(f.committedCopy)) {
				t.Errorf("stored = %q; want %d copies of the committed record", f.stored, tt.wantStores)
			}
		})
	}

	readerTests := []struct {
		name    string
		write   func(t *testing.T, anchor string)
		want    bool
		wantErr error
	}{
		{name: "AbsentOverview_AnswersFalse", write: func(*testing.T, string) {}},
		{
			name:  "ApprovedPlan_AnswersTrue",
			write: func(t *testing.T, anchor string) { writeDecisionPlan(t, anchor, true) },
			want:  true,
		},
		{
			name:  "UnapprovedPlan_AnswersFalse",
			write: func(t *testing.T, anchor string) { writeDecisionPlan(t, anchor, false) },
		},
		{
			name: "PlanThatDoesNotParse_WrapsErrPlanUnparsed",
			write: func(t *testing.T, anchor string) {
				plankit.WriteTree(t, anchor, map[string]string{"_lym/plan/00-overview.md": "not a plan\n"})
			},
			wantErr: errPlanUnparsed,
		},
	}
	for _, tt := range readerTests {
		t.Run("PlanApprovedReader_"+tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			tt.write(t, anchor)
			got, err := planApprovedReader(anchor)()
			if !errors.Is(err, tt.wantErr) || got != tt.want {
				t.Errorf("planApprovedReader() = %t, %v; want %t, %v", got, err, tt.want, tt.wantErr)
			}
		})
	}

	writeCreatePlan := func(t *testing.T, anchor string) {
		plankit.Write(t, planparser.PlanDir(anchor), plankit.Plan{Approved: true, Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
			Number: 1, Slug: "only", Summary: "summary", Intent: "intent.",
			Groups: []plankit.Group{{Label: "Create", Targets: []string{"a.go"}}},
		}}})
	}
	targetTests := []struct {
		name      string
		write     func(t *testing.T, anchor string)
		want      []runplan.CreateTarget
		wantFound bool
		wantErr   error
	}{
		{name: "AbsentOverview_AnswersNotFound", write: func(*testing.T, string) {}},
		{
			name:      "Plan_ListsEachCreateTargetWithItsCard",
			write:     writeCreatePlan,
			want:      []runplan.CreateTarget{{Card: "1-only", Ref: "a.go"}},
			wantFound: true,
		},
		{
			name: "MalformedCard_WrapsErrPlanUnparsed",
			write: func(t *testing.T, anchor string) {
				writeCreatePlan(t, anchor)
				plankit.WriteTree(t, anchor, map[string]string{"_lym/plan/01-only.md": "not a card\n"})
			},
			wantErr: errPlanUnparsed,
		},
	}
	for _, tt := range targetTests {
		t.Run("PlanCreateTargetsReader_"+tt.name, func(t *testing.T) {
			t.Parallel()
			anchor := t.TempDir()
			tt.write(t, anchor)
			got, found, err := planCreateTargetsReader(anchor)()
			if !errors.Is(err, tt.wantErr) || found != tt.wantFound || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("planCreateTargetsReader() = %+v, %t, %v; want %+v, %t, %v", got, found, err, tt.want, tt.wantFound, tt.wantErr)
			}
		})
	}
}

// writeDecisionPlan writes a one-card plan under the plan directory of the worktree anchored at anchor.
func writeDecisionPlan(t *testing.T, anchor string, approved bool) {
	t.Helper()
	plankit.Write(t, planparser.PlanDir(anchor), plankit.Plan{
		Approved: approved,
		Language: "none",
		Cards: []plankit.Card{{
			Number:        1,
			Slug:          "first-card",
			Summary:       "the first card",
			Groups:        []plankit.Group{{Label: "Edit", Targets: []string{"docs/a.md"}}},
			Intent:        "change the doc.",
			ImpactSummary: "none",
		}},
	})
}

// TestSamplerStrandReader pins which strand the sampler session check admits.
// It admits only the strand the Sampler-Session row recorded, while the run stands at that row, running or halted.
// It does not admit a darn run's strand.
func TestSamplerStrandReader(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const sampler = "hub:slug:sampler"
	type ask struct {
		name string
		want bool
	}
	tests := []struct {
		name   string
		recipe string
		// status is the run's status file, absent when nil, and record the sampler record, absent when nil.
		status *shedengine.Status
		record *samplerengine.Record
		// rerecord, when set, replaces the record's strand name before the asks, as a resume under a new strand does.
		rerecord string
		asks     []ask
	}{
		{name: "the recorded strand at a running session row is admitted", recipe: shedrun.RecipeSampler,
			status: &shedengine.Status{CurrentProducer: loomshed.NameSamplerSession, State: shedengine.StateRunning},
			record: &samplerengine.Record{StrandName: sampler}, asks: []ask{{sampler, true}}},
		{name: "the recorded strand at a blocked session row stays admitted", recipe: shedrun.RecipeSampler,
			status: &shedengine.Status{CurrentProducer: loomshed.NameSamplerSession, State: shedengine.StateBlocked},
			record: &samplerengine.Record{StrandName: sampler}, asks: []ask{{sampler, true}}},
		{name: "the strand is refused once the current row is Code-Bouncer", recipe: shedrun.RecipeSampler,
			status: &shedengine.Status{CurrentProducer: loomshed.NameCodeBouncer, State: shedengine.StateRunning},
			record: &samplerengine.Record{StrandName: sampler}, asks: []ask{{sampler, false}}},
		{name: "a different name is refused", recipe: shedrun.RecipeSampler,
			status: &shedengine.Status{CurrentProducer: loomshed.NameSamplerSession, State: shedengine.StateRunning},
			record: &samplerengine.Record{StrandName: sampler}, asks: []ask{{"hub:slug:plan", false}}},
		{name: "a new recorded strand is admitted and the old one is refused", recipe: shedrun.RecipeSampler,
			status: &shedengine.Status{CurrentProducer: loomshed.NameSamplerSession, State: shedengine.StateRunning},
			record: &samplerengine.Record{StrandName: sampler}, rerecord: "hub:slug:sampler-2", asks: []ask{{"hub:slug:sampler-2", true}, {sampler, false}}},
		{name: "an absent record admits nobody", recipe: shedrun.RecipeSampler,
			status: &shedengine.Status{CurrentProducer: loomshed.NameSamplerSession, State: shedengine.StateRunning}, asks: []ask{{sampler, false}}},
		{name: "an absent status file admits nobody", recipe: shedrun.RecipeSampler,
			record: &samplerengine.Record{StrandName: sampler}, asks: []ask{{sampler, false}}},
		{name: "a darn run admits nobody", recipe: shedrun.RecipeDarn,
			status: &shedengine.Status{CurrentProducer: loomshed.NameDarnWrite, State: shedengine.StateRunning},
			record: &samplerengine.Record{StrandName: sampler}, asks: []ask{{sampler, false}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			loc := hubLocation(t, "pair", ".")
			if tt.status != nil {
				statusPath, statusLock := shedrun.StatusFile(loc, shedrun.SelfRunID), shedrun.StatusLock(loc, shedrun.SelfRunID)
				if err := os.MkdirAll(filepath.Dir(statusLock), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := state.WriteJSON(statusPath, statusLock, *tt.status); err != nil {
					t.Fatalf("state.WriteJSON() = %v; want nil", err)
				}
			}
			recordPath, recordLock := shedrun.SamplerRecord(loc, shedrun.SelfRunID), shedrun.SamplerRecordLock(loc, shedrun.SelfRunID)
			if tt.record != nil {
				seed := *tt.record
				if err := samplerengine.UpdateRecord(recordPath, recordLock, func(stored *samplerengine.Record) { *stored = seed }); err != nil {
					t.Fatalf("seed the record: %v", err)
				}
			}
			if tt.rerecord != "" {
				if err := samplerengine.UpdateRecord(recordPath, recordLock, func(stored *samplerengine.Record) { stored.StrandName = tt.rerecord }); err != nil {
					t.Fatalf("rewrite the record: %v", err)
				}
			}

			admits := samplerStrandReader(loc, tt.recipe)
			for _, a := range tt.asks {
				if got, err := admits(a.name); err != nil || got != a.want {
					t.Errorf("samplerStrandReader(%q)(%q) = %v, %v; want %v, nil", tt.recipe, a.name, got, err, a.want)
				}
			}
		})
	}
}
