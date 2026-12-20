// gates_test.go covers the outcome mapping of NewDiscussionGate and NewPlanGate.
// It also covers the fail-closed severity predicate that both gates key on.
//
// It reuses three fixture helpers: validDecisionRecord, writeDiscussionFixture and seedPlanFormatFixture.
// They live in fixture_test.go, since each builds the on-disk shape these cases need.
//
// All of it is untagged and offline, per the Test Tier Purity Invariant; the quarry-unavailable case
// asserts on the error path rather than requiring a resolvable fixture, which is what keeps the
// Quarry CGO Requirement Invariant from making this tier depend on a resolvable repository.

package loomshed

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

func TestNewDiscussionGate(t *testing.T) {
	tiergate.Require(t, 0)
	index := planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil)
	// gateOf builds the gate over a fixture directory holding record, with the citation checks on, and an empty history.
	gateOf := func(t *testing.T, dir, record string) (DiscussionCheck, string) {
		t.Helper()
		decisionRecordPath, supportLogPath := writeDiscussionFixture(t, dir, record, "support log")
		return DiscussionCheck{
			RecordPath:     decisionRecordPath,
			SupportLogPath: supportLogPath,
			RelevantPath:   filepath.Join(dir, "relevant.md"),
			WorktreeRoot:   dir,
			Index:          index,
			History:        func() ([][]byte, error) { return nil, nil },
			Citations:      true,
		}, decisionRecordPath
	}

	t.Run("Pass", func(t *testing.T) {
		check, _ := gateOf(t, t.TempDir(), validDecisionRecord)

		result, err := NewDiscussionGate(check)()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if !result.Passed {
			t.Errorf("gate() Passed = %v; want true", result.Passed)
		}
		if result.Findings != "" {
			t.Errorf("gate() Findings = %q; want empty on a pass", result.Findings)
		}
	})

	t.Run("FindingsSurfaceAsAFailedGateAndAWarnLine", func(t *testing.T) {
		withoutGoal := strings.Replace(validDecisionRecord, "## Goal\n\nGoal text.\n\n", "", 1)
		check, _ := gateOf(t, t.TempDir(), withoutGoal)

		buf := logcapture.Capture(t)
		result, err := NewDiscussionGate(check)()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if result.Passed {
			t.Fatalf("gate() Passed = true; want false for a decision record missing a required heading")
		}
		if !strings.Contains(result.Findings, "discussion-section-missing") {
			t.Errorf("gate() Findings = %q; want it to name the check that fired", result.Findings)
		}

		// The warn line is the only durable record of the refusal.
		// The findings file lives in the ephemeral run directory that finalize deletes on the Done cleanup,
		// so this assertion checks the closure itself, not only the producer that writes the file.
		logged := buf.String()
		if !strings.Contains(logged, result.Findings) {
			t.Errorf("log = %q; want it to carry the same formatted findings as GateResult.Findings", logged)
		}
		if !strings.Contains(logged, "discussion gate failed validation") {
			t.Errorf("log = %q; want it to report the gate refusal", logged)
		}
	})

	// One validator serves every loom record, so each case drives it over a told history.
	const addedEntry = "\n### Added after Discussion (parent, 2026-03-04): Keep the cache\n\nDecision: Keep the cache per run.\n\nRationale: A shared cache races.\n"
	const addedHeading = "### Added after Discussion (parent, 2026-03-04): Keep the cache"
	dupIDRecord := strings.Replace(strings.Replace(validDecisionRecord, "Decisions text.", "### D1 — a\n\nDecision: a.\n\n### D1 — b\n\nDecision: b.", 1), "Criteria text.", "- D1 holds.", 1)
	historyError := errors.New("history unavailable")

	tests := []struct {
		name          string
		record        string
		history       [][]byte
		historyErr    error
		wantPassed    bool
		wantFindings  string
		wantErr       error
		wantHistoryOn bool
	}{
		{name: "a Record-Write record passes", record: string(BoardRecord("Do the task.")), history: [][]byte{BoardRecord("Do the task.")}, wantPassed: true, wantHistoryOn: true},
		{name: "a record that keeps its added entry passes", record: validDecisionRecord + addedEntry, history: [][]byte{[]byte(validDecisionRecord + addedEntry)}, wantPassed: true, wantHistoryOn: true},
		{name: "a dropped added entry fails naming its heading", record: validDecisionRecord, history: [][]byte{[]byte(validDecisionRecord + addedEntry)}, wantFindings: addedHeading, wantHistoryOn: true},
		// A `lym fabric commit` of the overwrite leaves the dropping copy as the newest version,
		// so the check must read the whole history.
		{name: "a dropped entry fails when the newest version is the dropping copy", record: validDecisionRecord, history: [][]byte{[]byte(validDecisionRecord), []byte(validDecisionRecord + addedEntry)}, wantFindings: addedHeading, wantHistoryOn: true},
		{name: "a record missing a section never reads the history", record: strings.Replace(validDecisionRecord, "## Goal\n\nGoal text.\n\n", "", 1), history: [][]byte{[]byte(validDecisionRecord + addedEntry)}, wantFindings: "discussion-section-missing"},
		{name: "a repeated id fails and reads the history once", record: dupIDRecord, wantFindings: "decision-id-duplicate", wantHistoryOn: true},
		{name: "a history error comes back as the gate's error", record: validDecisionRecord, historyErr: historyError, wantErr: historyError, wantHistoryOn: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			check, _ := gateOf(t, t.TempDir(), tt.record)
			historyCalls := 0
			check.History = func() ([][]byte, error) {
				historyCalls++
				return tt.history, tt.historyErr
			}

			result, err := NewDiscussionGate(check)()
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("gate() error = %v; want %v", err, tt.wantErr)
			}
			if result.Passed != tt.wantPassed {
				t.Errorf("gate() Passed = %v; want %v; findings %q", result.Passed, tt.wantPassed, result.Findings)
			}
			if tt.wantFindings != "" && !strings.Contains(result.Findings, tt.wantFindings) {
				t.Errorf("gate() Findings = %q; want it to contain %q", result.Findings, tt.wantFindings)
			}
			if (historyCalls > 0) != tt.wantHistoryOn {
				t.Errorf("history calls = %d; want history read = %v", historyCalls, tt.wantHistoryOn)
			}
		})
	}
}

func TestNewPlanGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("Pass", func(t *testing.T) {
		anchorPath := t.TempDir()
		worktreeRoot := t.TempDir()
		seedPlanFormatFixture(t, anchorPath, false)

		gate := NewPlanGate(anchorPath, worktreeRoot, "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})
		result, err := gate()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if !result.Passed {
			t.Errorf("gate() Passed = %v; want true", result.Passed)
		}
	})

	t.Run("LensReviewGateRequiresARecordedLensReview", func(t *testing.T) {
		for _, tt := range []struct {
			name       string
			write      bool
			content    string
			wantPassed bool
		}{
			{name: "no lens review file"},
			{name: "whitespace-only file", write: true, content: " \n\t\n"},
			{name: "one line of text", write: true, content: "The lens review.\n", wantPassed: true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				anchorPath := t.TempDir()
				seedPlanFormatFixture(t, anchorPath, false)
				lensReviewPath := filepath.Join(planparser.PlanDir(anchorPath), planparser.LensReviewFileName)
				if tt.write {
					if err := os.WriteFile(lensReviewPath, []byte(tt.content), 0o644); err != nil {
						t.Fatalf("write lens review: %v", err)
					}
				}

				gate := NewLensReviewPlanGate(anchorPath, t.TempDir(), "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})
				result, err := gate()
				if err != nil {
					t.Fatalf("gate() error = %v; want nil", err)
				}
				if result.Passed != tt.wantPassed {
					t.Fatalf("gate() Passed = %v; want %v (findings %q)", result.Passed, tt.wantPassed, result.Findings)
				}
				if tt.wantPassed {
					return
				}
				for _, want := range []string{"lens-review-missing", lensReviewPath} {
					if !strings.Contains(result.Findings, want) {
						t.Errorf("gate() Findings = %q; want it to contain %q", result.Findings, want)
					}
				}
			})
		}
	})

	t.Run("FindingsSurfaceAsAFailedGateAndAWarnLine", func(t *testing.T) {
		anchorPath := t.TempDir()
		worktreeRoot := t.TempDir()
		seedFormatInvalidPlanFixture(t, anchorPath)

		buf := logcapture.Capture(t)
		gate := NewPlanGate(anchorPath, worktreeRoot, "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})
		result, err := gate()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if result.Passed {
			t.Fatalf("gate() Passed = true; want false for an unrecognized plan format")
		}
		if !strings.Contains(result.Findings, "format-unrecognized") {
			t.Errorf("gate() Findings = %q; want it to name the check that fired", result.Findings)
		}
		logged := buf.String()
		if !strings.Contains(logged, result.Findings) {
			t.Errorf("log = %q; want it to carry the same formatted findings as GateResult.Findings", logged)
		}
		if !strings.Contains(logged, "plan gate failed validation") {
			t.Errorf("log = %q; want it to report the gate refusal", logged)
		}
	})

	t.Run("PlanglyphErrorReturnsRatherThanAFailedGate", func(t *testing.T) {
		anchorPath := t.TempDir()
		seedGlyphPlanFixture(t, anchorPath, true, "sub#Foo", "")
		// A go plan whose worktreeRoot does not exist fails to open its repository,
		// so the gate must return an error rather than report GateResult{Passed: false}.
		worktreeRoot := filepath.Join(t.TempDir(), "does-not-exist")

		gate := NewPlanGate(anchorPath, worktreeRoot, "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})
		result, err := gate()
		if err == nil {
			t.Fatalf("gate() error = nil; want a non-nil error for a quarry-unavailable worktreeRoot")
		}
		if !errors.Is(err, planglyph.ErrQuarryUnavailable) {
			t.Errorf("gate() error = %v; want it to wrap planglyph.ErrQuarryUnavailable", err)
		}
		if result.Passed || result.Findings != "" {
			t.Errorf("gate() result = %+v; want the zero GateResult alongside a returned error", result)
		}
	})

	t.Run("InformationalOnlyFindingsPassWithAWarnLine", func(t *testing.T) {
		anchorPath := t.TempDir()
		worktreeRoot := plankit.Repo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})
		// "newpkg#Bar" resolves not_found with unit: not_found.
		// createFindings reports that as the informational create-new-unit finding, so this plan has no blocking finding.
		seedGlyphPlanFixture(t, anchorPath, true, "newpkg#Bar", "")

		told := t.TempDir()
		// A scratch directory that cannot be created: its parent is a regular file.
		blocker := filepath.Join(t.TempDir(), "blocker")
		if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
			t.Fatalf("write the blocking file: %v", err)
		}
		cases := []struct {
			name       string
			scratchDir string
			// wantFile is the path the log must carry and the file that must hold the finding;
			// empty means the finding stays inline.
			wantFile string
		}{
			{name: "told directory records a file and logs its count and path", scratchDir: told, wantFile: filepath.Join(told, "Plan-Gate-informational-findings.txt")},
			{name: "empty directory keeps the findings inline", scratchDir: ""},
			{name: "unwritable directory falls back to the findings inline", scratchDir: filepath.Join(blocker, "scratch")},
		}
		for _, tc := range cases {
			buf := logcapture.Capture(t)
			gate := NewPlanGate(anchorPath, worktreeRoot, tc.scratchDir, planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})
			result, err := gate()
			if err != nil {
				t.Fatalf("%s: gate() error = %v; want nil", tc.name, err)
			}
			if !result.Passed {
				t.Fatalf("%s: gate() Passed = false; want true for an informational-only findings set", tc.name)
			}
			logged := buf.String()
			if tc.wantFile == "" {
				if !strings.Contains(logged, "create-new-unit") {
					t.Errorf("%s: log = %q; want it to carry the informational finding inline", tc.name, logged)
				}
				continue
			}
			if strings.Contains(logged, "create-new-unit") || !strings.Contains(logged, "count=1") || !strings.Contains(logged, tc.wantFile) {
				t.Errorf("%s: log = %q; want the count and the file path, and not the finding text", tc.name, logged)
			}
			recorded, err := os.ReadFile(tc.wantFile)
			if err != nil || !strings.Contains(string(recorded), "create-new-unit") {
				t.Errorf("%s: file %s = %q, %v; want it to hold the finding", tc.name, tc.wantFile, recorded, err)
			}
		}
	})

	t.Run("MixedBlockingAndInformationalFailsTheGate", func(t *testing.T) {
		anchorPath := t.TempDir()
		worktreeRoot := plankit.Repo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})
		// "newpkg#Bar" is informational (create-new-unit);
		// "sub#Missing" resolves not_found with unit: found.
		// statusFindings reports that as the blocking glyph-not-found finding.
		// One blocking finding is enough to fail the gate.
		seedGlyphPlanFixture(t, anchorPath, true, "newpkg#Bar", "sub#Missing")

		gate := NewPlanGate(anchorPath, worktreeRoot, "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})
		result, err := gate()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if result.Passed {
			t.Fatalf("gate() Passed = true; want false for a set carrying one blocking finding")
		}
	})

	// The cards that the Webster run record holds as done are history:
	// a run moved back to the plan review after Webster built card 1 must not wedge on card 1's own landed Create.
	builtRepo := map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"}
	doneBatchOne := &websterengine.State{State: runplan.State{Batches: map[int]*websterengine.BatchState{
		1: {Slug: "first-card", Cards: []string{"01-first-card"}, Terminal: true, Status: websterengine.DigestStatusDone},
	}}}
	saveState := func(t *testing.T, anchorPath string, st *websterengine.State) {
		t.Helper()
		if err := websterengine.SaveState(websterengine.Dir(anchorPath), websterengine.ScratchDir(anchorPath), st); err != nil {
			t.Fatalf("SaveState: %v", err)
		}
	}

	t.Run("DoneCardCreateThatExistsPasses", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		worktreeRoot := plankit.Repo(t, builtRepo)
		seedGlyphPlanFixture(t, anchorPath, true, "sub#Foo", "")
		saveState(t, anchorPath, doneBatchOne)

		result, err := NewPlanGate(anchorPath, worktreeRoot, "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if !result.Passed {
			t.Errorf("gate() = %+v; want a pass, card 1's batch is done", result)
		}
	})

	t.Run("NoRunRecordFailsCreateAlreadyExists", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		worktreeRoot := plankit.Repo(t, builtRepo)
		seedGlyphPlanFixture(t, anchorPath, true, "sub#Foo", "")

		result, err := NewPlanGate(anchorPath, worktreeRoot, "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if result.Passed || !strings.Contains(result.Findings, "create-already-exists") {
			t.Errorf("gate() = %+v; want a create-already-exists failure", result)
		}
	})

	t.Run("PendingCardIsStillChecked", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		worktreeRoot := plankit.Repo(t, builtRepo)
		plan := firstCardPlan(true, "go", "sub#Foo", "")
		plan.Cards = append(plan.Cards, plankit.Card{
			Number: 2,
			Slug:   "second-card",
			Groups: []plankit.Group{{Label: "Edit", Targets: []string{"sub#Missing"}}},
		})
		plankit.Write(t, planparser.PlanDir(anchorPath), plan)
		saveState(t, anchorPath, doneBatchOne)

		result, err := NewPlanGate(anchorPath, worktreeRoot, "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if result.Passed || !strings.Contains(result.Findings, "glyph-not-found") {
			t.Errorf("gate() = %+v; want card 2's glyph-not-found failure", result)
		}
		if strings.Contains(result.Findings, "create-already-exists") {
			t.Errorf("gate() Findings = %q; want no finding on done card 1", result.Findings)
		}
	})

	// A done card is frozen: its batch recorded the card file's hash at begin, and an edit since fails the gate.
	cardPath := func(anchorPath string) string {
		return filepath.Join(planparser.PlanDir(anchorPath), "01-first-card.md")
	}
	cardHash := func(t *testing.T, anchorPath string) string {
		t.Helper()
		data, err := os.ReadFile(cardPath(anchorPath))
		if err != nil {
			t.Fatalf("read card file: %v", err)
		}
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	appendToCard := func(t *testing.T, anchorPath string) {
		t.Helper()
		f, err := os.OpenFile(cardPath(anchorPath), os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatalf("open card file: %v", err)
		}
		defer f.Close()
		if _, err := f.WriteString("\nan edit after the batch began\n"); err != nil {
			t.Fatalf("append to card file: %v", err)
		}
	}
	batchOne := func(terminal bool, status string, hashes map[string]string) *websterengine.State {
		return &websterengine.State{State: runplan.State{Batches: map[int]*websterengine.BatchState{
			1: {Slug: "first-card", Cards: []string{"01-first-card"}, Terminal: terminal, Status: status, CardHashes: hashes},
		}}}
	}

	for _, tt := range []struct {
		name string
		// record builds the run record from the card file's hash before any edit.
		record      func(hash string) *websterengine.State
		edit        bool
		wantEdited  bool
		wantPassing bool
	}{
		{"EditedDoneCardFails", func(h string) *websterengine.State {
			return batchOne(true, websterengine.DigestStatusDone, map[string]string{"01-first-card": h})
		}, true, true, false},
		{"UneditedDoneCardReportsNothing", func(h string) *websterengine.State {
			return batchOne(true, websterengine.DigestStatusDone, map[string]string{"01-first-card": h})
		}, false, false, true},
		{"EditedInFlightCardReportsNothing", func(h string) *websterengine.State {
			return batchOne(false, "", map[string]string{"01-first-card": h})
		}, true, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath := t.TempDir()
			seedPlanFormatFixture(t, anchorPath, true)
			saveState(t, anchorPath, tt.record(cardHash(t, anchorPath)))
			if tt.edit {
				appendToCard(t, anchorPath)
			}

			result, err := NewPlanGate(anchorPath, t.TempDir(), "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
			if err != nil {
				t.Fatalf("gate() error = %v; want nil", err)
			}
			if result.Passed != tt.wantPassing {
				t.Errorf("gate() = %+v; want Passed %v", result, tt.wantPassing)
			}
			if got := strings.Contains(result.Findings, "done-card-edited/01-first-card"); got != tt.wantEdited {
				t.Errorf("gate() Findings = %q; want done-card-edited on card 1: %v", result.Findings, tt.wantEdited)
			}
		})
	}

	t.Run("WeaversEditedDoneCardFails", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		seedPlanFormatFixture(t, anchorPath, true)
		st := &weaverengine.State{State: runplan.State{Batches: map[int]*runplan.BatchState{
			1: {Slug: "first-card", Cards: []string{"01-first-card"}, Terminal: true, Status: runplan.DigestStatusDone, CardHashes: map[string]string{"01-first-card": cardHash(t, anchorPath)}},
		}}}
		if err := weaverengine.SaveState(weaverengine.Dir(anchorPath), weaverengine.ScratchDir(anchorPath), st); err != nil {
			t.Fatalf("SaveState: %v", err)
		}
		appendToCard(t, anchorPath)

		result, err := NewPlanGate(anchorPath, t.TempDir(), "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
		if err != nil {
			t.Fatalf("gate() error = %v; want nil", err)
		}
		if result.Passed || !strings.Contains(result.Findings, "done-card-edited/01-first-card") {
			t.Errorf("gate() = %+v; want a done-card-edited failure on card 1 from Weaver's record", result)
		}
	})

	// Once a batch has begun, the overview outside its Card Index is frozen: an edit there fails the gate.
	// The frame comes from the record or, without it, from the run directory's baseline copy of the recorded overview.
	const (
		recordFrame       = "frame"
		recordHashAndCopy = "hash and baseline copy, no frame"
		recordHashNoCopy  = "hash without a baseline copy"
		recordNoOverview  = "no overview hash"
	)
	for _, tt := range []struct {
		name string
		// batches is whether the record holds a begun batch; record is what the record and run directory hold of the overview.
		batches bool
		record  string
		// edit rewrites the framing; editCardIndex rewrites a Card Index line only.
		edit, editCardIndex bool
		wantPassing         bool
	}{
		{"OverviewEditedOutsideTheCardIndexAfterABegunBatchFails", true, recordFrame, true, false, false},
		{"UneditedOverviewAfterABegunBatchReportsNothing", true, recordFrame, false, false, true},
		{"CardIndexEditedAfterABegunBatchReportsNothing", true, recordFrame, false, true, true},
		{"OverviewEditedBeforeAnyBatchBeganReportsNothing", false, recordFrame, true, false, true},
		{"RecordWithoutAnOverviewHashReportsNothing", true, recordNoOverview, true, false, true},
		{"FrameFromTheBaselineCopyFailsOnAnEditOutsideTheCardIndex", true, recordHashAndCopy, true, false, false},
		{"FrameFromTheBaselineCopyAllowsACardIndexEdit", true, recordHashAndCopy, false, true, true},
		{"MissingBaselineCopyFailsOnAnyOverviewEdit", true, recordHashNoCopy, true, false, false},
		{"MissingBaselineCopyFailsOnACardIndexEdit", true, recordHashNoCopy, false, true, false},
		{"MissingBaselineCopyWithAnUneditedOverviewReportsNothing", true, recordHashNoCopy, false, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath := t.TempDir()
			seedPlanFormatFixture(t, anchorPath, true)
			planDir := planparser.PlanDir(anchorPath)
			st := &websterengine.State{State: runplan.State{Batches: map[int]*websterengine.BatchState{}}}
			if tt.batches {
				st = batchOne(false, "", nil)
			}
			if tt.record == recordFrame {
				frame, err := runplan.OverviewFrameHash(planDir)
				if err != nil {
					t.Fatalf("OverviewFrameHash: %v", err)
				}
				st.PlanOverviewFrameHash = frame
			}
			if tt.record == recordHashAndCopy || tt.record == recordHashNoCopy {
				hashes, err := runplan.PlanFileHashes(planDir)
				if err != nil {
					t.Fatalf("PlanFileHashes: %v", err)
				}
				st.PlanFileHashes = hashes
				if tt.record == recordHashAndCopy {
					if err := runplan.StorePlanBaseline(websterengine.Dir(anchorPath), planDir, hashes); err != nil {
						t.Fatalf("StorePlanBaseline: %v", err)
					}
				}
			}
			saveState(t, anchorPath, st)
			for _, edit := range []struct {
				wanted        bool
				old, replaced string
			}{
				{tt.edit, "Framing.", "Framing, amended by a decision."},
				{tt.editCardIndex, "placeholder card 1", "a reworded card 1"},
			} {
				if !edit.wanted {
					continue
				}
				overviewPath := filepath.Join(planDir, runplan.PlanOverviewFile)
				overview, err := os.ReadFile(overviewPath)
				if err != nil {
					t.Fatalf("read overview: %v", err)
				}
				if !strings.Contains(string(overview), edit.old) {
					t.Fatalf("overview %q holds no %q to edit", overview, edit.old)
				}
				if err := os.WriteFile(overviewPath, []byte(strings.Replace(string(overview), edit.old, edit.replaced, 1)), 0o644); err != nil {
					t.Fatalf("write overview: %v", err)
				}
			}

			result, err := NewPlanGate(anchorPath, t.TempDir(), "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
			if err != nil {
				t.Fatalf("gate() error = %v; want nil", err)
			}
			if result.Passed != tt.wantPassing {
				t.Errorf("gate() = %+v; want Passed %v", result, tt.wantPassing)
			}
			if got := strings.Contains(result.Findings, "overview-frame-edited"); got != !tt.wantPassing {
				t.Errorf("gate() Findings = %q; want overview-frame-edited: %v", result.Findings, !tt.wantPassing)
			}
		})
	}

	t.Run("AbsentOverviewIsFindings", func(t *testing.T) {
		result, err := NewPlanGate(t.TempDir(), t.TempDir(), "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
		if err != nil || result.Passed || result.Findings == "" {
			t.Errorf("gate() = %+v, %v; want a failed gate carrying the parse error", result, err)
		}
	})

	t.Run("OverviewReadFaultIsAReturnedError", func(t *testing.T) {
		anchorPath := t.TempDir()
		// A directory at the overview's path fails the read with an error other than not-exist.
		if err := os.MkdirAll(filepath.Join(planparser.PlanDir(anchorPath), runplan.PlanOverviewFile), 0o755); err != nil {
			t.Fatalf("mkdir overview path: %v", err)
		}

		result, err := NewPlanGate(anchorPath, t.TempDir(), "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
		var pathErr *os.PathError
		if !errors.As(err, &pathErr) || result.Passed || result.Findings != "" {
			t.Errorf("gate() = %+v, %v; want the zero GateResult and the read's error", result, err)
		}
	})

	t.Run("BothImplementersBegunIsAReturnedError", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		seedPlanFormatFixture(t, anchorPath, true)
		plantWebsterBegun(t, anchorPath)
		plantWeaverBegun(t, anchorPath)

		result, err := NewPlanGate(anchorPath, t.TempDir(), "", planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{})()
		if err == nil || !errors.Is(err, weaverengine.ErrImplementerConflict) {
			t.Errorf("gate() error = %v; want one wrapping ErrImplementerConflict", err)
		}
		if result.Passed || result.Findings != "" {
			t.Errorf("gate() result = %+v; want the zero GateResult alongside a returned error", result)
		}
	})

	// The context checks count their own check IDs, so the other findings of the fixture plan do not matter.
	const (
		symbolPair = "`sub#Foo` -> `plan:sub#Bar`"
		filePair   = "`old/a.go` -> `new/a.go`"
		bullet     = "- `PATTERN-cwd-resolution` — adds: the new text"
	)
	countCheck := func(findings []planindex.Finding, check string) int {
		n := 0
		for _, f := range findings {
			if f.Check == check {
				n++
			}
		}
		return n
	}
	// The PATTERN rows build overviews around the headroom line with overviewOf.
	const (
		entryB      = "- `PATTERN-b` — b."
		shortEntryA = "- `PATTERN-a` — short."
		sameSizeA   = "- `PATTERN-a` — other."
		removesA    = "- `PATTERN-a` — removes"
		removesB    = "- `PATTERN-b` — removes"
	)
	longEntryA := "- `PATTERN-a` — " + strings.Repeat("l", 200)
	bigEntryB := "- `PATTERN-b` — " + strings.Repeat("b", 150)
	underLine := overviewOf(pattern.HeadroomBytes-100, shortEntryA, entryB)
	// removableUnderLine grows past the line when longEntryA replaces shortEntryA;
	// it falls back under the line once bigEntryB is removed too.
	removableUnderLine := overviewOf(pattern.HeadroomBytes-100, shortEntryA, bigEntryB)
	const (
		namesB  = "Delete the `PATTERN-b` bullet from PATTERN.md."
		cardOne = "1-first-card"
		cardTwo = "2-first-card"
	)
	smallOverview := "# PATTERN\n\n- `PATTERN-other` — o.\n"
	const (
		headroomWayForward     = "lym loom decision add"
		removesWayForward      = "drop the fenced line"
		unprescribedWayForward = "lym loom insert-card"
	)

	for _, tt := range []struct {
		name                       string
		renamePair                 string
		planSection, recordSection string
		tools                      []string
		doneCard                   bool
		wantRename, wantMismatch   int
		// verify is the card's Verify line and overview the overview's retired verify section; both are set on the parsed plan.
		verify, overview string
		refuseRaw        []string
		wantRaw          int
		wantNoWait       int
		wantRetired      int
		// patternOverview is the worktree's PATTERN.md, absent when empty, and patternBase the overview the fixed PatternBase closure returns, or patternBaseErr the error it returns instead.
		// A row setting neither leaves PatternBase nil.
		patternOverview string
		patternBase     string
		patternBaseErr  bool
		// patternLocal is the worktree's rendered local PATTERN file, absent when empty.
		patternLocal string
		// patternMerged is the size the closure says merges of the parent left the overview at.
		patternMerged int
		// cardFence is fenced text on the sole card, secondFence the Text of a second card added to the parsed plan, and noRecordPath clears the context's decision record path.
		cardFence, secondFence string
		noRecordPath           bool
		// wantDetail is a fragment every finding of the PATTERN checks must hold, the way forward its message names.
		wantDetail                                  string
		wantHeadroom, wantRemoves, wantUnprescribed int
		// wantCardHeadroom counts the pattern-card-headroom findings, each of which must name the card wantCardHeadroomOn.
		wantCardHeadroom   int
		wantCardHeadroomOn string
		wantErr            bool
	}{
		{name: "PatternLinesGrowingPastTheLineFromABaseUnderIt", recordSection: "absent", patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(longEntryA), wantHeadroom: 1, wantCardHeadroom: 1, wantCardHeadroomOn: cardOne, wantDetail: headroomWayForward},
		{name: "PatternLinesReplacingBulletsAtEqualSizePass", recordSection: "absent", patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(sameSizeA)},
		{name: "PatternOverviewPastTheLineWithNoRemovesIsFlagged", recordSection: "absent", patternOverview: overviewOf(pattern.HeadroomBytes+20, shortEntryA, bigEntryB), patternBase: underLine, wantHeadroom: 1, wantDetail: headroomWayForward},
		{name: "PatternOverviewAParentMergeLeftPastTheLinePasses", recordSection: "absent", patternOverview: overviewOf(pattern.HeadroomBytes+20, shortEntryA, entryB), patternBase: underLine, patternMerged: pattern.HeadroomBytes + 20, cardFence: fenceOf(sameSizeA)},
		{name: "PatternLinesGrowingPastTheSizeAParentMergeLeftAreFlagged", recordSection: "absent", patternOverview: overviewOf(pattern.HeadroomBytes+20, shortEntryA, entryB), patternBase: underLine, patternMerged: pattern.HeadroomBytes + 20, cardFence: fenceOf(longEntryA), wantHeadroom: 1, wantCardHeadroom: 1, wantCardHeadroomOn: cardOne, wantDetail: headroomWayForward},
		{name: "PatternRemovesWithNoFencedLineShrinksTheProjection", planSection: removesB, recordSection: "absent", patternOverview: overviewOf(pattern.HeadroomBytes+20, shortEntryA, bigEntryB), patternBase: underLine},
		{name: "PatternRemovesFencedLineIsFlagged", planSection: removesA, recordSection: "absent", patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(sameSizeA), wantRemoves: 1, wantDetail: removesWayForward},
		{name: "PatternRemovesFencedByADoneCardPasses", planSection: removesA, recordSection: "absent", doneCard: true, patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(sameSizeA)},
		{name: "TwoCardsFencingOneIDWhereTheLaterFitsFlagsOnlyTheEarlierCard", recordSection: "absent", patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(longEntryA), secondFence: fenceOf(sameSizeA), wantCardHeadroom: 1, wantCardHeadroomOn: cardOne, wantDetail: headroomWayForward},
		{name: "TwoCardsFencingOneIDWhereTheLaterOverflowsIsFlagged", recordSection: "absent", patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(sameSizeA), secondFence: fenceOf(longEntryA), wantHeadroom: 1, wantCardHeadroom: 1, wantCardHeadroomOn: cardTwo, wantDetail: headroomWayForward},
		{name: "RemovalNamedByTheGrowingCardOffsetsItsGrowth", planSection: removesB, recordSection: "absent", patternOverview: removableUnderLine, patternBase: removableUnderLine, cardFence: namesB + "\n\n" + fenceOf(longEntryA)},
		{name: "RemovalNamedByTwoCardsIsCreditedToTheFirstNotTheLast", planSection: removesB, recordSection: "absent", patternOverview: removableUnderLine, patternBase: removableUnderLine, cardFence: namesB + "\n\n" + fenceOf(longEntryA), secondFence: namesB},
		{name: "RemovalNamedByALaterCardFlagsTheEarlierGrowingCard", planSection: removesB, recordSection: "absent", patternOverview: removableUnderLine, patternBase: removableUnderLine, cardFence: fenceOf(longEntryA), secondFence: namesB, wantCardHeadroom: 1, wantCardHeadroomOn: cardOne, wantDetail: headroomWayForward},
		{name: "RemovalNoCardNamesShrinksTheProjectionBeforeTheFirstCard", planSection: removesB, recordSection: "absent", patternOverview: removableUnderLine, patternBase: removableUnderLine, cardFence: fenceOf(longEntryA)},
		{name: "DoneCardIsNeverProjected", recordSection: "absent", doneCard: true, patternOverview: underLine, patternBase: overviewOf(pattern.HeadroomBytes+200, shortEntryA, entryB), cardFence: fenceOf(longEntryA)},
		{name: "TwoLinesOfOneCardWhereTheLaterFitsPass", recordSection: "absent", patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(longEntryA, sameSizeA)},
		{name: "TwoLinesOfOneCardWhereTheLaterOverflowsIsFlagged", recordSection: "absent", patternOverview: underLine, patternBase: underLine, cardFence: fenceOf(sameSizeA, longEntryA), wantHeadroom: 1, wantCardHeadroom: 1, wantCardHeadroomOn: cardOne, wantDetail: headroomWayForward},
		{name: "OverviewAlreadyHoldingTheLinesProjectsTheBaseSize", recordSection: "absent", patternOverview: overviewOf(pattern.HeadroomBytes+50, longEntryA, entryB), patternBase: overviewOf(pattern.HeadroomBytes+50, longEntryA, entryB), cardFence: fenceOf(longEntryA)},
		{name: "DeclaredEntryWithNoFencedLineAndAnUnchangedBulletIsFlagged", planSection: bullet, recordSection: bullet, patternOverview: smallOverview, patternBase: smallOverview, wantUnprescribed: 1, wantDetail: unprescribedWayForward},
		{name: "DeclaredEntryWithAFencedLinePasses", planSection: bullet, recordSection: bullet, patternOverview: smallOverview, patternBase: smallOverview, cardFence: fenceOf("- `PATTERN-cwd-resolution` — the new text")},
		{name: "DeclaredEntryAnEarlierGenerationBuiltPasses", planSection: bullet, recordSection: bullet, patternOverview: smallOverview + "- `PATTERN-cwd-resolution` — built.\n", patternBase: smallOverview},
		{name: "DeclaredEntryOnlyTheLocalFormHoldsPasses", planSection: bullet, recordSection: bullet, patternOverview: smallOverview, patternBase: smallOverview, patternLocal: "# L\n\n- `PATTERN-cwd-resolution` — local.\n"},
		{name: "DeclaredEntryWithNoDecisionRecordPathPasses", planSection: bullet, noRecordPath: true, patternOverview: smallOverview, patternBase: smallOverview},
		{name: "NoWorktreePatternSkipsTheBaseRead", recordSection: "absent", patternBaseErr: true, cardFence: fenceOf(longEntryA)},
		{name: "PatternBaseErrorIsReturned", recordSection: "absent", patternOverview: underLine, patternBaseErr: true, wantErr: true},
		{name: "RawTestVerifyIsRefused", recordSection: "absent", verify: "go test ./internal/x", refuseRaw: []string{"go test"}, wantRaw: 1},
		{name: "RawTestAfterAChainIsRefused", recordSection: "absent", verify: "cd x && go test ./...", refuseRaw: []string{"go test"}, wantRaw: 1},
		{name: "RawTestPastALauncherIsRefused", recordSection: "absent", verify: "env go test ./x", refuseRaw: []string{"go test"}, wantRaw: 1},
		{name: "RawTestPastAnEnvironmentAssignmentIsRefused", recordSection: "absent", verify: "GOFLAGS=-count=1 go test ./x", refuseRaw: []string{"go test"}, wantRaw: 1},
		{name: "RawTestWithNoRefuseListPasses", recordSection: "absent", verify: "go test ./internal/x"},
		{name: "RawTestInAnArgumentPasses", recordSection: "absent", verify: "echo go test", refuseRaw: []string{"go test"}},
		{name: "RawTestOfADoneCardIsNotReported", recordSection: "absent", doneCard: true, verify: "go test ./internal/x", refuseRaw: []string{"go test"}},
		{name: "GateCallWithNoWaitIsRefused", recordSection: "absent", verify: "lym gate test ./internal/x", refuseRaw: []string{"go test"}, wantNoWait: 1},
		{name: "GateCallWithWaitPasses", recordSection: "absent", verify: "lym gate test --wait --tier 0 --card 3", refuseRaw: []string{"go test"}},
		{name: "GateCallWithNoWaitOfADoneCardIsNotReported", recordSection: "absent", doneCard: true, verify: "lym gate test ./internal/x"},
		{name: "OverviewVerifySectionIsInformational", recordSection: "absent", overview: "go build ./...", refuseRaw: []string{"go test"}, wantRetired: 1},
		{name: "SymbolPairWithNoRenameToolIsFlagged", renamePair: symbolPair, recordSection: "absent", wantRename: 1},
		{name: "SymbolPairWithARenameToolPasses", renamePair: symbolPair, recordSection: "absent", tools: []string{"gopls rename"}},
		{name: "FilePairWithNoRenameToolPasses", renamePair: filePair, recordSection: "absent"},
		{name: "SymbolPairOfADoneCardPasses", renamePair: symbolPair, recordSection: "absent", doneCard: true},
		{name: "RecordSectionThePlanLacksIsFlagged", recordSection: bullet, wantMismatch: 1},
		{name: "PlanSectionTheRecordLacksIsFlagged", planSection: bullet, wantMismatch: 1},
		{name: "DifferingTextIsFlaggedOnBothSides", planSection: bullet, recordSection: "- `PATTERN-cwd-resolution` — adds: other text", wantMismatch: 2},
		{name: "DifferingActionIsFlaggedOnBothSides", planSection: "- `PATTERN-cwd-resolution` — changes: the new text", recordSection: bullet, wantMismatch: 2},
		{name: "PlanLineFittingNoBulletShapeIsFlagged", planSection: "not a bullet", wantMismatch: 1},
		{name: "MatchingSectionsPass", planSection: bullet, recordSection: bullet},
		{name: "TwoAbsentSectionsPass", recordSection: ""},
		{name: "RecordPathWithNoFilePasses", planSection: bullet, recordSection: "absent"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath := t.TempDir()
			pc := seedPlanContextFixture(t, anchorPath, tt.renamePair, tt.planSection, tt.recordSection, tt.cardFence)
			pc.RenameTools = tt.tools
			pc.RefuseRaw = tt.refuseRaw
			if tt.noRecordPath {
				pc.DecisionRecordPath = ""
			}
			worktreeRoot := t.TempDir()
			if tt.patternOverview != "" {
				if err := os.WriteFile(pattern.File(worktreeRoot), []byte(tt.patternOverview), 0o644); err != nil {
					t.Fatalf("write PATTERN.md: %v", err)
				}
			}
			if tt.patternLocal != "" {
				if err := os.WriteFile(filepath.Join(worktreeRoot, pattern.LocalFileName), []byte(tt.patternLocal), 0o644); err != nil {
					t.Fatalf("write %s: %v", pattern.LocalFileName, err)
				}
			}
			if tt.patternOverview != "" || tt.patternBaseErr {
				base := patternlint.Base{MergedBytes: tt.patternMerged}
				if tt.patternBase != "" {
					base.Overview = []byte(tt.patternBase)
				}
				var baseErr error
				if tt.patternBaseErr {
					baseErr = errors.New("base unavailable")
				}
				pc.PatternBase = func() (patternlint.Base, error) { return base, baseErr }
			}
			if tt.doneCard {
				saveState(t, anchorPath, doneBatchOne)
			}
			plan, err := planparser.ParsePlan(planparser.PlanDir(anchorPath))
			if err != nil {
				t.Fatalf("ParsePlan: %v", err)
			}
			plan.Cards[0].Verify = tt.verify
			plan.Verify = tt.overview
			if tt.secondFence != "" {
				second := plan.Cards[0]
				second.Number = 2
				second.Text = tt.secondFence
				plan.Cards = append(plan.Cards, second)
			}

			findings, err := ValidatePlan(plan, anchorPath, worktreeRoot, planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), pc)
			if tt.wantErr {
				if err == nil || findings != nil {
					t.Errorf("ValidatePlan() = %v, %v; want a returned error and no findings", findings, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidatePlan() error = %v; want nil", err)
			}
			for check, want := range map[string]int{patternHeadroomCheck: tt.wantHeadroom, patternCardHeadroomCheck: tt.wantCardHeadroom, patternRemovesPrescribedCheck: tt.wantRemoves, patternLineUnprescribedCheck: tt.wantUnprescribed} {
				if got := countCheck(findings, check); got != want {
					t.Errorf("ValidatePlan() %s findings = %d; want %d (%v)", check, got, want, findings)
				}
			}
			for _, f := range findings {
				isPatternCheck := f.Check == patternHeadroomCheck || f.Check == patternCardHeadroomCheck || f.Check == patternRemovesPrescribedCheck || f.Check == patternLineUnprescribedCheck
				if isPatternCheck && (f.Severity != planindex.SeverityBlocking || !strings.Contains(f.Detail, tt.wantDetail)) {
					t.Errorf("ValidatePlan() %s finding = %+v; want a blocking finding whose detail holds %q", f.Check, f, tt.wantDetail)
				}
				if f.Check == patternCardHeadroomCheck && f.Card != tt.wantCardHeadroomOn {
					t.Errorf("ValidatePlan() %s finding Card = %q; want %q", f.Check, f.Card, tt.wantCardHeadroomOn)
				}
			}
			if got := countCheck(findings, renameToolMissingCheck); got != tt.wantRename {
				t.Errorf("ValidatePlan() %s findings = %d; want %d (%v)", renameToolMissingCheck, got, tt.wantRename, findings)
			}
			if got := countCheck(findings, patternChangesMismatchCheck); got != tt.wantMismatch {
				t.Errorf("ValidatePlan() %s findings = %d; want %d (%v)", patternChangesMismatchCheck, got, tt.wantMismatch, findings)
			}
			for check, want := range map[string]int{verifyRawCommandCheck: tt.wantRaw, verifyGateNoWaitCheck: tt.wantNoWait, planVerifyRetiredCheck: tt.wantRetired} {
				if got := countCheck(findings, check); got != want {
					t.Errorf("ValidatePlan() %s findings = %d; want %d (%v)", check, got, want, findings)
				}
			}
			for _, f := range findings {
				if f.Check == planVerifyRetiredCheck && f.Severity != planindex.SeverityInformational {
					t.Errorf("ValidatePlan() %s severity = %v; want informational", f.Check, f.Severity)
				}
				if (f.Check == verifyRawCommandCheck || f.Check == verifyGateNoWaitCheck) && f.Severity != planindex.SeverityBlocking {
					t.Errorf("ValidatePlan() %s severity = %v; want blocking", f.Check, f.Severity)
				}
			}
		})
	}

	t.Run("MalformedRecordSectionIsAReturnedError", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		pc := seedPlanContextFixture(t, anchorPath, "", "", "not a bullet", "")
		plan, err := planparser.ParsePlan(planparser.PlanDir(anchorPath))
		if err != nil {
			t.Fatalf("ParsePlan: %v", err)
		}

		findings, err := ValidatePlan(plan, anchorPath, t.TempDir(), planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), pc)
		if err == nil || !strings.Contains(err.Error(), "lym loom validate-discussion") || findings != nil {
			t.Errorf("ValidatePlan() = %v, %v; want a returned error naming lym loom validate-discussion and no findings", findings, err)
		}
	})
}

// TestHasBlockingFinding_AgainstTheGate exercises the same fail-closed severity table planvalidate_test.go's TestHasBlockingFinding_UnrecognizedSeverityFailsClosed pins, asserted here against the exact predicate NewPlanGate's own pass/fail split calls: an unrecognized or zero-value Severity fails the gate closed rather than silently passing, because planindex.Severity is an open string type and neither shape can occur through a real resolve-backed findings set -- only a hand-built Finding, or a future producer that forgets to stamp one, can carry either.
//
//testtiming:keep pins that an unrecognized or zero severity fails the plan gate closed, which TestNewPlanGate never asserts
func TestLensReviewOnly(t *testing.T) {
	tiergate.Require(t, 0)
	lensMissing := planindex.Finding{Check: "lens-review-missing", Detail: "no lens review is recorded; record it", Severity: planindex.SeverityBlocking}
	other := planindex.Finding{Check: "glyph-not-found", Card: "1-first", Detail: "no such symbol", Severity: planindex.SeverityBlocking}
	informational := planindex.Finding{Check: "create-new-unit", Card: "2-second", Detail: "new unit", Severity: planindex.SeverityInformational}
	for _, tt := range []struct {
		name     string
		findings []planindex.Finding
		want     bool
	}{
		{"only the lens review blocking", []planindex.Finding{lensMissing}, true},
		{"another blocking finding beside it", []planindex.Finding{other, lensMissing}, false},
		{"an informational finding beside it", []planindex.Finding{informational, lensMissing}, true},
		{"no blocking finding", []planindex.Finding{informational}, false},
		{"no finding", nil, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			text := formatPlanFindings(tt.findings)
			if got := LensReviewOnly(text); got != tt.want {
				t.Errorf("LensReviewOnly(%q) = %v; want %v", text, got, tt.want)
			}
		})
	}
}

func TestHasBlockingFinding_AgainstTheGate(t *testing.T) {
	tiergate.Require(t, 0)
	for _, tt := range []struct {
		name     string
		severity planindex.Severity
		want     bool
	}{
		{"blocking blocks the gate", planindex.SeverityBlocking, true},
		{"informational passes the gate", planindex.SeverityInformational, false},
		{"the zero value blocks the gate", planindex.Severity(""), true},
		{"an unrecognized severity blocks the gate", planindex.Severity("advisory"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := hasBlockingFinding([]planindex.Finding{{Check: "some-check", Severity: tt.severity}})
			if got != tt.want {
				t.Errorf("hasBlockingFinding(severity %q) = %v; want %v", tt.severity, got, tt.want)
			}
		})
	}
}

// TestValidatePlan_CardChecks drives ValidatePlan over a language: go plan whose single card creates test files, and counts the findings of the card checks.
// It is a table apart from TestNewPlanGate's context table because that table's plan is language: none, which the card checks skip.
func TestValidatePlan_CardChecks(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		ownLineClause  = "on a line that names no other test file"
		untaggedClause = "or the word `untagged`"
		keepOneClause  = "several tiers, keep one"
		dropClause     = "drop untagged or the tier"
	)
	tierTags := []string{"tier0", "tier1", "tier2", "tier3"}
	doneBatchOne := &websterengine.State{State: runplan.State{Batches: map[int]*websterengine.BatchState{
		1: {Slug: "first-card", Cards: []string{"01-first-card"}, Terminal: true, Status: websterengine.DigestStatusDone},
	}}}

	type cardCheckCase struct {
		name     string
		language string
		noTags   bool
		done     bool
		creates  []string
		intent   string
		// seam makes the worktree hold a marked test for internal/s#Deps and tells the context the seam reader, unless noSeamReader.
		seam bool
		// docs makes the worktree hold the package internal/d with a doc.go, and internal/n without one.
		docs         bool
		noSeamReader bool
		// groups replaces the Create group of creates; uses and later add a Uses list to card 1 and a second card holding the told groups.
		groups []plankit.Group
		uses   []string
		later  []plankit.Group
		// laterIntent and laterAfter replace the second card's Intent and set its After list.
		laterIntent string
		laterAfter  []string
		// check is the check counted, test-tier-unstated by default.
		check string
		// wantGlyphNotFound, when positive, is how many glyph-not-found findings the run must hold.
		wantGlyphNotFound int
		// wantFiles are the entries that must each draw one finding of the check, whose Detail holds the entry and every wantDetail.
		wantFiles   []string
		wantDetails []string
	}
	tests := []cardCheckCase{
		{name: "NoStatementFails", creates: []string{"internal/x/new_test.go"}, intent: "Add the behavior.",
			wantFiles: []string{"internal/x/new_test.go"}, wantDetails: []string{"card 1", untaggedClause}},
		{name: "FullPathTierPasses", creates: []string{"internal/x/new_test.go"}, intent: "internal/x/new_test.go carries `//go:build tier1`."},
		{name: "BaseNameTierPasses", creates: []string{"internal/x/new_test.go"}, intent: "new_test.go carries `//go:build tier1`."},
		{name: "SameTagOnTwoLinesPasses", creates: []string{"internal/x/new_test.go"},
			intent: "internal/x/new_test.go carries `//go:build tier1`.\nnew_test.go also pins the behavior under `//go:build tier1`."},
		{name: "TwoTagsFail", creates: []string{"internal/x/new_test.go"}, intent: "new_test.go carries tier0 tier1.",
			wantFiles: []string{"internal/x/new_test.go"}, wantDetails: []string{"tier0", "tier1", keepOneClause}},
		{name: "TagsJoinedByOrPass", creates: []string{"internal/x/new_test.go"}, intent: "new_test.go carries `//go:build tier0 || tier1`."},
		{name: "UntaggedPasses", creates: []string{"internal/x/new_test.go"}, intent: "new_test.go is untagged support."},
		{name: "UntaggedWithTagFails", creates: []string{"internal/x/new_test.go"}, intent: "new_test.go is untagged and carries tier0.",
			wantFiles: []string{"internal/x/new_test.go"}, wantDetails: []string{"tier0", dropClause}},
		{name: "TwoFilesOnOneLineFailBoth", creates: []string{"internal/x/a_test.go", "internal/x/b_test.go"},
			intent:    "internal/x/a_test.go and internal/x/b_test.go carry tier0 and tier1.",
			wantFiles: []string{"internal/x/a_test.go", "internal/x/b_test.go"}, wantDetails: []string{"tier0", "tier1", ownLineClause}},
		{name: "TwoFilesOnTwoLinesPass", creates: []string{"internal/x/a_test.go", "internal/x/b_test.go"},
			intent: "internal/x/a_test.go carries tier0.\ninternal/x/b_test.go carries tier1."},
		{name: "TagAndUntaggedOnOneLineFailBoth", creates: []string{"internal/x/x_test.go", "internal/x/helper_test.go"},
			intent:    "x_test.go carries tier0 and helper_test.go is untagged.",
			wantFiles: []string{"internal/x/x_test.go", "internal/x/helper_test.go"}, wantDetails: []string{"tier0", ownLineClause}},
		{name: "TagAndUntaggedOnTwoLinesPass", creates: []string{"internal/x/x_test.go", "internal/x/helper_test.go"},
			intent: "x_test.go carries tier0.\nhelper_test.go is untagged."},
		{name: "SameBaseNameInTwoDirectoriesPasses", creates: []string{"internal/x/a_test.go", "internal/y/a_test.go"},
			intent: "internal/x/a_test.go carries tier0.\ninternal/y/a_test.go carries tier1."},
		{name: "NilTierTagsSkipsTheCheck", noTags: true, creates: []string{"internal/x/new_test.go"}, intent: "Add the behavior."},
		{name: "CsharpPlanSkipsTheCheck", language: "csharp", creates: []string{"internal/x/new_test.go"}, intent: "Add the behavior."},
		{name: "DoneCardSkipsTheCheck", done: true, creates: []string{"internal/x/new_test.go"}, intent: "Add the behavior."},
	}

	edit := func(targets ...string) []plankit.Group { return []plankit.Group{{Label: "Edit", Targets: targets}} }
	touchRows := []struct {
		name   string
		groups []plankit.Group
	}{
		{"EditingTheStruct", edit("internal/s#Deps")},
		{"EditingAStructMember", edit("internal/s#Deps.Field")},
		{"CreatingAMethodHandle", []plankit.Group{{Label: "Create", Targets: []string{"plan:internal/s#Deps.Run` -> `func (d Deps) Run()"}}}},
		{"EditingTheDeclaringFile", edit("internal/s/s.go")},
		{"EditingThePackage", edit("internal/s#")},
		{"ExtendingTheStruct", []plankit.Group{{Label: "Extends", Targets: []string{"internal/s#Deps"}}}},
		{"DeletingAStructMember", []plankit.Group{{Label: "Delete", Targets: []string{"internal/s#Deps.Field"}}}},
		{"RenamingAStructMember", []plankit.Group{{Label: "Rename", Targets: []string{"`internal/s#Deps.Field` -> `plan:internal/s#Deps.Other`"}}}},
	}
	for _, row := range touchRows {
		tests = append(tests, cardCheckCase{name: "SeamTest" + row.name + "Fails", seam: true, groups: row.groups, check: seamTestUnlistedCheck,
			wantFiles: []string{"internal/s#Deps"}, wantDetails: []string{"card 1", "internal/c#TestDeps", "else list it under Edit"}})
	}
	for _, row := range []struct {
		name  string
		uses  []string
		later []plankit.Group
	}{
		{"UsesListingPasses", []string{"internal/c#TestDeps"}, nil},
		{"LaterEditPasses", nil, edit("internal/c#TestDeps")},
		{"LaterExtendsPasses", nil, []plankit.Group{{Label: "Extends", Targets: []string{"internal/c#TestDeps"}}}},
		{"TestFileUsesPasses", []string{"internal/c/c_test.go"}, nil},
		{"PackageUsesPasses", []string{"internal/c#"}, nil},
	} {
		tests = append(tests, cardCheckCase{name: "SeamTest" + row.name, seam: true, groups: edit("internal/s#Deps"), uses: row.uses, later: row.later, check: seamTestUnlistedCheck})
	}
	editsTheTest := append(edit("internal/s#Deps"), plankit.Group{Label: "Edit", Targets: []string{"internal/c#TestDeps"}})
	tests = append(tests,
		cardCheckCase{name: "SeamTestCounterpartUsesPasses", seam: true, groups: edit("internal/s#Deps"), uses: []string{"internal/c_test#TestDeps"}, check: seamTestUnlistedCheck, wantGlyphNotFound: 1},
		cardCheckCase{name: "SeamTestCounterpartPackageUsesPasses", seam: true, groups: edit("internal/s#Deps"), uses: []string{"internal/c_test#"}, check: seamTestUnlistedCheck, wantGlyphNotFound: 1},
		cardCheckCase{name: "SeamTestEditingTheTestFileFails", seam: true, groups: append(edit("internal/s#Deps"), plankit.Group{Label: "Edit", Targets: []string{"internal/c/c_test.go"}}), check: seamTestUnlistedCheck,
			wantFiles: []string{"internal/s#Deps"}, wantDetails: []string{"card 1", "internal/c#TestDeps", "else list it under Edit"}},
		cardCheckCase{name: "SeamTestEditingTheTestToo", seam: true, groups: editsTheTest, check: seamTestUnlistedCheck},
		cardCheckCase{name: "SeamTestUnrelatedCardPasses", seam: true, groups: edit("internal/x#Other"), check: seamTestUnlistedCheck},
		cardCheckCase{name: "SeamTestDoneCardPasses", seam: true, done: true, groups: edit("internal/s#Deps"), check: seamTestUnlistedCheck},
		cardCheckCase{name: "SeamTestCsharpPlanPasses", seam: true, language: "csharp", groups: edit("internal/s#Deps"), check: seamTestUnlistedCheck},
		cardCheckCase{name: "SeamTestNilReaderPasses", seam: true, noSeamReader: true, groups: edit("internal/s#Deps"), check: seamTestUnlistedCheck},
	)

	genericCreate := func(handle, head string) []plankit.Group {
		return []plankit.Group{{Label: "Create", Targets: []string{"plan:" + handle + "` -> `" + head}}}
	}
	for _, row := range []struct {
		name   string
		groups []plankit.Group
		uses   []string
		later  []plankit.Group
		fails  bool
	}{
		{"EditingAFunctionFails", edit("internal/d#Do"), nil, nil, true},
		{"EditingAnAmbiguousMemberFails", edit("internal/d#Twice"), nil, nil, true},
		{"CreatingAHelperHandleFails", genericCreate("internal/d#newFixture", "func newFixture()"), nil, nil, true},
		{"UsesListingPasses", edit("internal/d#Do"), []string{"internal/d/doc.go"}, nil, false},
		{"LaterEditPasses", edit("internal/d#Do"), nil, edit("internal/d/doc.go"), false},
		{"LaterExtendsPasses", edit("internal/d#Do"), nil, []plankit.Group{{Label: "Extends", Targets: []string{"internal/d/doc.go"}}}, false},
		{"PackageSelfGlyphPasses", edit("internal/d#"), nil, nil, false},
		{"DeletingDocGoPasses", []plankit.Group{{Label: "Delete", Targets: []string{"internal/d/doc.go"}}}, nil, nil, false},
		{"EditingATestPasses", edit("internal/d#TestDo"), nil, nil, false},
		{"EditingATestHelperPasses", edit("internal/d#fixture"), nil, nil, false},
		{"CreatingATestFilePasses", []plankit.Group{{Label: "Create", Targets: []string{"internal/d/new_test.go"}}}, nil, nil, false},
		{"CreatingAnExternalTestHandlePasses", genericCreate("internal/d_test#TestNew", "func TestNew(t *testing.T)"), nil, nil, false},
		{"CreatingATestNamedHandlePasses", genericCreate("internal/d#TestNew", "func TestNew(t *testing.T)"), nil, nil, false},
		{"RenamingATestHelperPasses", []plankit.Group{{Label: "Rename", Targets: []string{"`internal/d#fixture` -> `plan:internal/d#fixture2`"}}}, nil, nil, false},
		{"RenamingATestPasses", []plankit.Group{{Label: "Rename", Targets: []string{"`internal/d#TestDo` -> `plan:internal/d#TestDoes`"}}}, nil, nil, false},
		{"ProsaGroupPasses", []plankit.Group{{Label: "Prosa", Targets: []string{"internal/d/d.go"}}}, nil, nil, false},
		{"CustomGroupPasses", []plankit.Group{{Label: "Custom", Targets: []string{"internal/d/d.go"}}}, nil, nil, false},
		{"PackageWithNoDocGoPasses", genericCreate("internal/n#New", "func New()"), nil, nil, false},
		{"NonGoFilePasses", edit("internal/d/template.yaml"), nil, nil, false},
	} {
		c := cardCheckCase{name: "DocGo" + row.name, docs: true, groups: row.groups, uses: row.uses, later: row.later, check: docGoUnlistedCheck}
		if row.fails {
			c.wantFiles = []string{"internal/d"}
			c.wantDetails = []string{"card 1", "internal/d/doc.go", "else list it under Edit"}
		}
		tests = append(tests, c)
	}
	tests = append(tests,
		cardCheckCase{name: "DocGoDoneCardPasses", docs: true, done: true, groups: edit("internal/d#Do"), check: docGoUnlistedCheck},
		cardCheckCase{name: "DocGoCsharpPlanPasses", docs: true, language: "csharp", groups: edit("internal/d#Do"), check: docGoUnlistedCheck},
		cardCheckCase{name: "DependencyUndeclaredFails", groups: edit("internal/x/x.go"), later: edit("internal/x/x.go"),
			laterIntent: "Reads the figures card 1 measured.", check: dependencyUndeclaredCheck,
			wantFiles: []string{"1-first-card"}, wantDetails: []string{"card 2", "**After:**"}},
		cardCheckCase{name: "DependencyDeclaredPasses", groups: edit("internal/x/x.go"), later: edit("internal/x/x.go"),
			laterIntent: "Reads the figures card 1 measured.", laterAfter: []string{"1-first-card"}, check: dependencyUndeclaredCheck},
		cardCheckCase{name: "DependencyOnDoneCardPasses", done: true, groups: edit("internal/x/x.go"), later: edit("internal/x/x.go"),
			laterIntent: "Reads the figures card 1 measured.", check: dependencyUndeclaredCheck},
	)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath := t.TempDir()
			files := map[string]string{"internal/x/x.go": "package x\n"}
			if tt.seam {
				files["internal/s/s.go"] = "package s\n\ntype Deps struct{ Field int }\n"
				files["internal/s/doc.go"] = "package s\n"
				files["internal/c/c_test.go"] = "package c\n\nimport \"testing\"\n\n//lym:seam internal/s#Deps\nfunc TestDeps(t *testing.T) {}\n"
			}
			if tt.docs {
				files["internal/d/doc.go"] = "package d\n"
				files["internal/d/d.go"] = "package d\n\nfunc Do() {}\n"
				files["internal/d/template.yaml"] = "key: value\n"
				files["internal/d/twice_a.go"] = "package d\n\nfunc Twice() {}\n"
				files["internal/d/twice_b.go"] = "package d\n\nfunc Twice() {}\n"
				files["internal/d/d_test.go"] = "package d\n\nimport \"testing\"\n\nfunc TestDo(t *testing.T) {}\n\nfunc fixture() {}\n"
				files["internal/n/n.go"] = "package n\n"
			}
			worktreeRoot := plankit.Repo(t, files)
			language := tt.language
			if language == "" {
				language = "go"
			}
			groups := tt.groups
			if groups == nil {
				groups = []plankit.Group{{Label: "Create", Targets: tt.creates}}
			}
			cards := []plankit.Card{{
				Number: 1, Slug: "first-card", Summary: "placeholder card 1",
				Groups: groups, Uses: tt.uses,
				Intent:        tt.intent,
				ImpactSummary: "Touches the listed targets.",
			}}
			if tt.later != nil {
				laterIntent := tt.laterIntent
				if laterIntent == "" {
					laterIntent = "later card."
				}
				cards = append(cards, plankit.Card{
					Number: 2, Slug: "second-card", Summary: "placeholder card 2",
					Groups: tt.later, After: tt.laterAfter, Intent: laterIntent, ImpactSummary: "Touches the listed targets.",
				})
			}
			plan := plankit.Plan{Approved: true, Language: language, Framing: "Framing.", Cards: cards}
			plankit.Write(t, planparser.PlanDir(anchorPath), plan)
			if tt.done {
				if err := websterengine.SaveState(websterengine.Dir(anchorPath), websterengine.ScratchDir(anchorPath), doneBatchOne); err != nil {
					t.Fatalf("SaveState: %v", err)
				}
			}
			parsed, err := planparser.ParsePlan(planparser.PlanDir(anchorPath))
			if err != nil {
				t.Fatalf("ParsePlan: %v", err)
			}
			pc := PlanContext{TierTags: tierTags}
			if tt.noTags {
				pc.TierTags = nil
			}
			if tt.seam && !tt.noSeamReader {
				pc.SeamTests = SeamTestReader(worktreeRoot)
			}
			check := tt.check
			if check == "" {
				check = testTierUnstatedCheck
			}
			index := planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil)

			findings, err := ValidatePlan(parsed, anchorPath, worktreeRoot, index, pc)
			if err != nil {
				t.Fatalf("ValidatePlan error = %v; want nil", err)
			}
			var got []planindex.Finding
			for _, f := range findings {
				if f.Check == check {
					got = append(got, f)
				}
			}
			if tt.wantGlyphNotFound > 0 {
				notFound := 0
				for _, f := range findings {
					if f.Check == "glyph-not-found" {
						notFound++
					}
				}
				if notFound != tt.wantGlyphNotFound {
					t.Errorf("glyph-not-found findings = %d; want %d (%+v)", notFound, tt.wantGlyphNotFound, findings)
				}
			}
			if len(got) != len(tt.wantFiles) {
				t.Fatalf("%s findings = %+v; want one per entry of %v", check, got, tt.wantFiles)
			}
			for i, file := range tt.wantFiles {
				if !strings.Contains(got[i].Detail, file) {
					t.Errorf("finding %d Detail = %q; want it to name %q", i, got[i].Detail, file)
				}
				for _, want := range tt.wantDetails {
					if !strings.Contains(got[i].Detail, want) {
						t.Errorf("finding %d Detail = %q; want it to contain %q", i, got[i].Detail, want)
					}
				}
			}

			// Webster's dispatch runs only the index, which never reads a PlanContext.
			if len(tt.wantFiles) == 0 {
				return
			}
			dispatch, err := index.ValidateDispatch(parsed, worktreeRoot, nil, parsed.Cards)
			if err != nil {
				t.Fatalf("ValidateDispatch error = %v; want nil", err)
			}
			for _, f := range dispatch {
				if f.Check == check {
					t.Errorf("ValidateDispatch reported %+v; want no %s", f, check)
				}
			}
		})
	}

	t.Run("SeamTestMarkerTheParserRejectsIsAReturnedError", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		worktreeRoot := plankit.Repo(t, map[string]string{
			"internal/s/s.go":      "package s\n\ntype Deps struct{}\n",
			"internal/c/c_test.go": "package c\n\n//lym:seam internal/s#Deps\nvar misplaced int\n",
		})
		plankit.Write(t, planparser.PlanDir(anchorPath), plankit.Plan{Approved: true, Language: "go", Framing: "Framing.", Cards: []plankit.Card{{
			Number: 1, Slug: "first-card", Summary: "placeholder card 1",
			Groups:        []plankit.Group{{Label: "Edit", Targets: []string{"internal/s#Deps"}}},
			ImpactSummary: "Touches the listed targets.",
		}}})
		parsed, err := planparser.ParsePlan(planparser.PlanDir(anchorPath))
		if err != nil {
			t.Fatalf("ParsePlan: %v", err)
		}

		_, err = ValidatePlan(parsed, anchorPath, worktreeRoot, planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), PlanContext{SeamTests: SeamTestReader(worktreeRoot)})
		var scanErr *impactset.GuardScanError
		if !errors.As(err, &scanErr) || scanErr.Kind != impactset.GuardMisplaced {
			t.Fatalf("ValidatePlan error = %v; want a GuardMisplaced scan error", err)
		}
	})
}
