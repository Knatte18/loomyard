// drift_test.go covers DetectDrift and RemovedTargets with hand-built inputs.
// The tests need no git repository, only plain fixture files, so they stay in the untagged tier;
// delta_integration_test.go drives a real git repository.

package planglyph

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

func TestDetectDrift_RenameAutoRepairsAndAmends(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	exactOldToNew := []quarry.RenamedPair{{From: quarry.Symbol{ID: "sub#Old"}, To: quarry.Symbol{ID: "sub#New"}}}
	tests := []struct {
		name     string
		delta    quarry.DeltaAnswer
		reported []planindex.Rename
		wantTier string
	}{
		{"ExactTier", quarry.DeltaAnswer{Renamed: exactOldToNew}, nil, "exact"},
		// A reported rename's old glyph is typically in the delta's Deleted, since quarry could not pair it.
		// It must not come back as a deleted-symbol finding beside its repair.
		{
			"Reported_OldGlyphDeleted",
			quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "sub#Old"}}},
			[]planindex.Rename{{Old: "sub#Old", New: "sub#New"}},
			"reported",
		},
		{
			"Reported_OldGlyphHasRenameCandidates",
			quarry.DeltaAnswer{
				Deleted:          []quarry.Symbol{{ID: "sub#Old"}},
				RenameCandidates: []quarry.RenameCandidateEntry{{ID: "sub#Old", Candidates: []quarry.RenameCandidate{{ID: "sub#New", File: "sub/a.go"}}}},
			},
			[]planindex.Rename{{Old: "sub#Old", New: "sub#New"}},
			"reported",
		},
		{
			"ExactTierWinsOverReported",
			quarry.DeltaAnswer{Renamed: exactOldToNew},
			[]planindex.Rename{{Old: "sub#Old", New: "sub#Other"}},
			"exact",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			worktree := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc New() {}\n"})
			dir, plan := writeLanguagePlan(t, "go", []string{
				"**Uses:**\n- `sub#Old`\n\n**Edit:**\n- `sub/other.go`\n\n**Intent:** one\n"})

			findings, err := DetectDrift(plan, plan, dir, worktree, quarry.GitDeltaAnswer{DeltaAnswer: tt.delta}, tt.reported, "deadbeef", driftTestTimestamp)
			if err != nil {
				t.Fatalf("DetectDrift(...) returned error: %v", err)
			}
			if len(findings) != 0 {
				t.Fatalf("findings = %+v; want none for an auto-repaired rename", findings)
			}

			requireExactTierRepair(t, dir, []string{driftTestTimestamp, "1-card1", "sub#Old", "sub#New", "Tier: " + tt.wantTier, "deadbeef"})
		})
	}
}

func TestDetectDrift_HandBuiltDelta(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type wantFinding struct {
		check    string
		severity Severity
	}
	const editOther = "**Edit:**\n- `sub/other.go`\n\n**Intent:** one\n"
	const usesGoneEditOther = "**Uses:**\n- `sub#Gone`\n\n" + editOther
	newOnly := map[string]string{"sub/a.go": "package sub\n\nfunc New() {}\n"}
	emptyOnly := map[string]string{"sub/a.go": "package sub\n"}

	cases := []struct {
		name string
		// language is the plan's language, go when empty.
		language string
		files    map[string]string
		cards    []string
		// pendingFirstCard drops every card but card 1 from the pending view, as recording card 1's batch does.
		pendingFirstCard bool
		delta            quarry.DeltaAnswer
		reported         []planindex.Rename
		wantFindings     []wantFinding
		// detailContains are substrings of the first finding's detail.
		detailContains []string
		// unchangedCard, when set, is the card whose file must stay byte-identical.
		unchangedCard int
		// card1Holds is what card 1's file must hold afterwards.
		card1Holds string
		// noAmendment requires that no amendments file exists afterwards.
		noAmendment bool
	}{
		{
			name:       "the handle of a pending rename follows its old side to a renamed type",
			files:      map[string]string{"sub/a.go": "package sub\n\ntype Gauge struct{}\n\nfunc (Gauge) Count() {}\n"},
			cards:      []string{"**Rename:**\n- `sub#Counter.Count` -> `plan:sub#Counter.Tally`\n\n**Intent:** one\n\n## Rename mechanic\n"},
			delta:      quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{From: quarry.Symbol{ID: "sub#Counter.Count"}, To: quarry.Symbol{ID: "sub#Gauge.Count"}}}},
			card1Holds: "`sub#Gauge.Count` -> `plan:sub#Gauge.Tally`",
		},
		{
			name:       "the handle under a renamed inner owner follows a renamed outer one",
			language:   "python",
			files:      map[string]string{"shop.py": "class Z:\n    class L:\n        def M(self):\n            pass\n"},
			cards:      []string{"**Rename:**\n- `shop#A.L.M` -> `plan:shop#A.E.N`\n\n**Intent:** one\n\n## Rename mechanic\n"},
			delta:      quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{From: quarry.Symbol{ID: "shop#A.L.M"}, To: quarry.Symbol{ID: "shop#Z.L.M"}}}},
			card1Holds: "`shop#Z.L.M` -> `plan:shop#Z.E.N`",
		},
		{
			name:       "a handle written with a renamed type follows a later change of another parameter",
			language:   "csharp",
			files:      map[string]string{"shop/Order.cs": "namespace Shop;\n\npublic class Order\n{\n    public void Merge(Order other, Levy levy) { }\n}\n\npublic class Levy\n{\n}\n"},
			cards:      []string{"**Rename:**\n- `Shop#Order.Merge(Order,Tax)` -> `plan:Shop#Purchase.Join(Purchase,Tax)`\n\n**Intent:** one\n\n## Rename mechanic\n"},
			delta:      quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{From: quarry.Symbol{ID: "Shop#Order.Merge(Order,Tax)"}, To: quarry.Symbol{ID: "Shop#Order.Merge(Order,Levy)"}}}},
			card1Holds: "`Shop#Order.Merge(Order,Levy)` -> `plan:Shop#Purchase.Join(Purchase,Levy)`",
		},
		// Gate one must read the full plan's declared Rename pairs, not the pending view:
		// recording a batch leaves its own card out of the pending view,
		// so that card's declared rename would be repaired as exact-tier drift,
		// rewriting the plan and appending an amendment.
		// The New side of a symbol Rename pair is a plan: handle, as the plan format requires (`rename-to-not-handle`);
		// a bare-glyph fixture would test a shape no real plan can carry.
		{
			name:  "gate one sees the recording batch's own pair",
			files: nil,
			cards: []string{
				"**Rename:**\n- `sub#Foo` -> `plan:sub#Bar`\n\n**Intent:** rename Foo\n",
				"**Edit:**\n- `sub#Foo`\n\n**Intent:** two\n\n**ImpactSummary:** none\n"},
			pendingFirstCard: true,
			delta: quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{
				{From: quarry.Symbol{ID: "sub#Foo"}, To: quarry.Symbol{ID: "sub#Bar"}},
			}},
			unchangedCard: 2,
			noAmendment:   true,
		},
		// Two cards declaring a rename of the same old symbol are legal under every plan-format check.
		// Gate one must recognize either card's own declared destination.
		{
			name:  "gate one sees every declared destination for one old side",
			files: nil,
			cards: []string{
				"**Rename:**\n- `sub#Foo` -> `plan:sub#Bar`\n\n**Intent:** rename Foo to Bar\n",
				"**Rename:**\n- `sub#Foo` -> `plan:sub#Baz`\n\n**Intent:** rename Foo to Baz\n",
				"**Edit:**\n- `sub#Foo`\n\n**Intent:** three\n\n**ImpactSummary:** none\n"},
			pendingFirstCard: true,
			delta: quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{
				{From: quarry.Symbol{ID: "sub#Foo"}, To: quarry.Symbol{ID: "sub#Bar"}},
			}},
			unchangedCard: 3,
			noAmendment:   true,
		},
		{
			name:  "rename matching a card's own pair produces no finding and no amendment",
			files: newOnly,
			cards: []string{
				"**Rename:**\n- `sub#Old` -> `plan:sub#New`\n\n**Intent:** one\n\n## Rename mechanic\n"},
			delta: quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{
				{From: quarry.Symbol{ID: "sub#Old"}, To: quarry.Symbol{ID: "sub#New"}},
			}},
			unchangedCard: 1,
			noAmendment:   true,
		},
		{
			name:  "reported rename matching a card's own pair produces no finding and no amendment",
			files: newOnly,
			cards: []string{
				"**Rename:**\n- `sub#Old` -> `plan:sub#New`\n\n**Intent:** one\n\n## Rename mechanic\n"},
			reported:      []planindex.Rename{{Old: "sub#Old", New: "sub#New"}},
			unchangedCard: 1,
			noAmendment:   true,
		},
		{
			name:  "renamed symbol nothing references is logged only",
			files: newOnly,
			cards: []string{editOther},
			delta: quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{
				{From: quarry.Symbol{ID: "sub#Old"}, To: quarry.Symbol{ID: "sub#New"}},
			}},
			unchangedCard: 1,
		},
		{
			name:          "reported rename nothing references is logged only",
			files:         newOnly,
			cards:         []string{editOther},
			reported:      []planindex.Rename{{Old: "sub#Old", New: "sub#New"}},
			unchangedCard: 1,
			noAmendment:   true,
		},
		{
			// A reported rename of another glyph accounts for nothing but its own old glyph.
			name:         "deleted and still referenced with no reported replacement is blocking",
			files:        newOnly,
			cards:        []string{usesGoneEditOther},
			delta:        quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "sub#Gone"}}},
			reported:     []planindex.Rename{{Old: "sub#Old", New: "sub#New"}},
			wantFindings: []wantFinding{{"plan-references-deleted-symbol", SeverityBlocking}},
		},
		{
			name:         "deleted and still referenced is blocking",
			files:        emptyOnly,
			cards:        []string{usesGoneEditOther},
			delta:        quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "sub#Gone"}}},
			wantFindings: []wantFinding{{"plan-references-deleted-symbol", SeverityBlocking}},
		},
		{
			name:  "evidence-tier candidate is informational with its signals",
			files: emptyOnly,
			cards: []string{usesGoneEditOther},
			delta: quarry.DeltaAnswer{RenameCandidates: []quarry.RenameCandidateEntry{{
				ID: "sub#Gone",
				Candidates: []quarry.RenameCandidate{{
					ID:   "sub#Renamed",
					File: "sub/b.go",
					Signals: quarry.RenameSignals{
						SignatureIdenticalModuloName: true,
						BodyTokenSimilarity:          0.875,
						BodyTokensBefore:             10,
						BodyTokensAfter:              11,
						DocIdentical:                 false,
					},
				}},
			}}},
			wantFindings:   []wantFinding{{"rename-candidate", SeverityInformational}},
			detailContains: []string{"sub#Renamed", "sub/b.go", "signature_identical_modulo_name=true", "body_token_similarity=0.8750", "body_tokens_before=10", "body_tokens_after=11", "doc_identical=false"},
			unchangedCard:  1,
			noAmendment:    true,
		},
		{
			// The same ID in both arrays, as quarry emits it for an unresolved candidate.
			// A blocking deleted-symbol finding would contradict the informational candidate
			// and stop the batch before any reviewer sees the evidence.
			name:  "evidence-tier candidate suppresses the deleted-symbol finding",
			files: emptyOnly,
			cards: []string{usesGoneEditOther},
			delta: quarry.DeltaAnswer{
				Deleted: []quarry.Symbol{{ID: "sub#Gone"}},
				RenameCandidates: []quarry.RenameCandidateEntry{
					{ID: "sub#Gone", Candidates: []quarry.RenameCandidate{{ID: "sub#Renamed", File: "sub/b.go"}}},
				},
			},
			wantFindings: []wantFinding{{"rename-candidate", SeverityInformational}},
		},
		{
			// Gate two applies to the evidence tier too: a candidate for a symbol nothing references is silent.
			name:  "evidence-tier candidate nothing references produces no finding",
			files: emptyOnly,
			cards: []string{editOther},
			delta: quarry.DeltaAnswer{RenameCandidates: []quarry.RenameCandidateEntry{
				{ID: "sub#Gone", Candidates: []quarry.RenameCandidate{{ID: "sub#Renamed", File: "sub/b.go"}}},
			}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			worktree := writeFixtureRepo(t, tc.files)
			dir, fullPlan := writeLanguagePlan(t, cmp.Or(tc.language, "go"), tc.cards)
			pending := fullPlan
			if tc.pendingFirstCard {
				pending = PendingPlan(fullPlan, []planparser.Card{fullPlan.Cards[0]})
			}
			var before string
			if tc.unchangedCard != 0 {
				before = readCardFile(t, dir, tc.unchangedCard, fmt.Sprintf("card%d", tc.unchangedCard))
			}

			findings, err := DetectDrift(fullPlan, pending, dir, worktree, quarry.GitDeltaAnswer{DeltaAnswer: tc.delta}, tc.reported, "deadbeef", driftTestTimestamp)
			if err != nil {
				t.Fatalf("DetectDrift(...) returned error: %v", err)
			}

			if len(findings) != len(tc.wantFindings) {
				t.Fatalf("findings = %+v; want %v", findings, tc.wantFindings)
			}
			for i, want := range tc.wantFindings {
				if findings[i].Check != want.check || findings[i].Severity != want.severity {
					t.Errorf("findings[%d] = %+v; want %s at severity %s", i, findings[i], want.check, want.severity)
				}
			}
			for _, want := range tc.detailContains {
				if !strings.Contains(findings[0].Detail, want) {
					t.Errorf("finding detail = %q; want it to contain %q", findings[0].Detail, want)
				}
			}
			if tc.unchangedCard != 0 {
				if got := readCardFile(t, dir, tc.unchangedCard, fmt.Sprintf("card%d", tc.unchangedCard)); got != before {
					t.Errorf("card %d was rewritten:\nbefore: %q\nafter:  %q", tc.unchangedCard, before, got)
				}
			}
			if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, tc.card1Holds) {
				t.Errorf("card 1 = %q; want it to hold %q", got, tc.card1Holds)
			}
			if _, statErr := os.Stat(filepath.Join(dir, planparser.AmendmentsFileName)); tc.noAmendment && !os.IsNotExist(statErr) {
				t.Errorf("amendments file exists (stat err = %v); want none — no repair happened", statErr)
			}
		})
	}
}

func TestRemovedTargets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const pendingNamesGone = "**Edit:**\n- `sub#Gone`\n\n**Intent:** two\n\n**ImpactSummary:** none\n"
	const pendingUsesGone = "**Uses:**\n- `sub#Gone`\n\n**Edit:**\n- `sub/other.go`\n\n**Intent:** three\n\n**ImpactSummary:** none\n"
	const ownEdit = "**Edit:**\n- `sub/a.go`\n\n**Intent:** one\n\n**ImpactSummary:** none\n"
	gone := quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "sub#Gone"}}}

	tests := []struct {
		name           string
		ownCard        string
		delta          quarry.DeltaAnswer
		reported       []planindex.Rename
		wantCards      []string
		detailContains string
	}{
		{"a removed target of later cards", ownEdit, gone, nil, []string{"2-card2", "3-card3"}, `"sub#Gone"`},
		{
			"a removed target with rename candidates names them", ownEdit,
			quarry.DeltaAnswer{
				Deleted:          []quarry.Symbol{{ID: "sub#Gone"}},
				RenameCandidates: []quarry.RenameCandidateEntry{{ID: "sub#Gone", Candidates: []quarry.RenameCandidate{{ID: "sub#Moved"}}}},
			},
			nil, []string{"2-card2", "3-card3"}, "sub#Moved",
		},
		{"a reported rename", ownEdit, gone, []planindex.Rename{{Old: "sub#Gone", New: "sub#Moved"}}, nil, ""},
		{"a declared delete of the batch's own card", "**Delete:**\n- `sub#Gone`\n\n**Intent:** one\n\n**ImpactSummary:** none\n", gone, nil, nil, ""},
		{"a declared rename of the batch's own card", "**Rename:**\n- `sub#Gone` -> `plan:sub#Moved`\n\n**Intent:** one\n", gone, nil, nil, ""},
		{"a removed symbol no later card names", ownEdit, quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "sub#Unnamed"}}}, nil, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, plan := writeLanguagePlan(t, "go", []string{tt.ownCard, pendingNamesGone, pendingUsesGone})
			// Card 1 is the recorded batch's own card, out of the pending view.
			own := plan.Cards[:1]

			findings := RemovedTargets(PendingPlan(plan, own), own, quarry.GitDeltaAnswer{DeltaAnswer: tt.delta}, tt.reported)

			var cards []string
			for _, f := range findings {
				cards = append(cards, f.Card)
				if f.Check != "later-target-removed" || f.Severity != SeverityBlocking {
					t.Errorf("RemovedTargets() finding = %+v; want a blocking later-target-removed", f)
				}
				if !strings.Contains(f.Detail, tt.detailContains) {
					t.Errorf("RemovedTargets() detail = %q; want it to contain %q", f.Detail, tt.detailContains)
				}
			}
			if strings.Join(cards, ",") != strings.Join(tt.wantCards, ",") {
				t.Errorf("RemovedTargets() cards = %v; want %v", cards, tt.wantCards)
			}
		})
	}
}

func TestDetectDrift_RepairIntoAnUnresolvableGlyphIsReported(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		delta    quarry.DeltaAnswer
		reported []planindex.Rename
	}{
		{"ExactTier", quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{From: quarry.Symbol{ID: "sub#Old"}, To: quarry.Symbol{ID: "sub#Gone"}}}}, nil},
		{"Reported", quarry.DeltaAnswer{Deleted: []quarry.Symbol{{ID: "sub#Old"}}}, []planindex.Rename{{Old: "sub#Old", New: "sub#Gone"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// The fixture repo carries neither sub#Old nor sub#Gone,
			// so the rename's destination does not exist in the tree the repair is validated against.
			worktree := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Kept() {}\n"})
			dir, plan := writeLanguagePlan(t, "go", []string{
				"**Uses:**\n- `sub#Old`\n\n**Edit:**\n- `sub#Kept`\n\n**Intent:** one\n"})

			findings, err := DetectDrift(plan, plan, dir, worktree, quarry.GitDeltaAnswer{DeltaAnswer: tt.delta}, tt.reported, "deadbeef", driftTestTimestamp)
			if err != nil {
				t.Fatalf("DetectDrift(...) returned error: %v", err)
			}

			var reported bool
			for _, f := range findings {
				if f.Check == "glyph-not-found" && f.Severity == SeverityBlocking && strings.Contains(f.Detail, "sub#Gone") {
					reported = true
				}
			}
			if !reported {
				t.Errorf("findings = %+v; want a blocking glyph-not-found naming sub#Gone — the repair rewrote the plan to a symbol that is not in the tree", findings)
			}
		})
	}
}
