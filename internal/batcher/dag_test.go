// dag_test.go verifies the dependency-graph batchifier's grouping, dependency order, cover separation and limits.
// Every expected batch is a hand-worked example over a fake size source.
// The tests are pure logic, with no git and no spawn.

package batcher_test

import (
	"cmp"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// dagSizes gives every file the cards below name a line count; internal/c/c2.go is absent on purpose.
var dagSizes = fakeSizes{lines: map[string]int{
	"internal/a/a.go":   20,
	"internal/a/x.go":   20,
	"internal/b/b.go":   20,
	"internal/c/c.go":   40,
	"internal/d/d.go":   10,
	"internal/big/b.go": 100,
}}

// dagCard returns the card numbered number that edits targets, lists them under Targets, and uses uses.
func dagCard(number int, targets []string, uses ...string) planparser.Card {
	card := editCard(number, targets, uses...)
	card.Targets = targets
	return card
}

// dagCase is one batching scenario: its cards, its limits, and the card numbers each batch must hold.
type dagCase struct {
	name string
	// language is the plan's language, go when empty.
	language string
	params   batcher.CostParams
	cards    []planparser.Card
	// before is the number of batches the run executes ahead of cards.
	before int
	// wantBatches lists the card numbers of each batch, in batch order and card order.
	wantBatches [][]int
	// wantEstimate lists each batch's Estimate; nil skips the check.
	wantEstimate []float64
}

// runDAGCases batches each case's cards with the dag batchifier and compares the card numbers per batch.
func runDAGCases(t *testing.T, tests []dagCase) {
	t.Helper()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := &planparser.Plan{Language: cmp.Or(tt.language, "go")}
			under := batcher.NewDAG("dag", tt.params)
			if under.Name() != "dag" {
				t.Errorf("Name = %q; want %q", under.Name(), "dag")
			}
			batches, err := under.Batch(plan, tt.cards, dagSizes, tt.before, batcher.StartBase{})
			if err != nil {
				t.Fatalf("Batch: %v", err)
			}
			if got := batchNumbers(batches); !reflect.DeepEqual(got, tt.wantBatches) {
				t.Errorf("batches = %v; want %v", got, tt.wantBatches)
			}
			if tt.wantEstimate == nil {
				return
			}
			for i, want := range tt.wantEstimate {
				if batches[i].Estimate != want {
					t.Errorf("batch %d Estimate = %v; want %v", i, batches[i].Estimate, want)
				}
			}
		})
	}
}

// batchNumbers returns the card numbers of each batch, in order.
func batchNumbers(batches []batcher.Batch) [][]int {
	numbers := make([][]int, len(batches))
	for i, batch := range batches {
		for _, card := range batch.Cards {
			numbers[i] = append(numbers[i], card.Number)
		}
	}
	return numbers
}

// TestDAGBatchifier_GroupsCardsThatShareCode asserts a batch pulls in a card sharing a file or package.
// Such a card joins ahead of a nearer card with nothing in common, and an unrelated card still joins when it fits.
// An edit of a 20-line file peaks at 32 alone, and two such files at 53.
func TestDAGBatchifier_GroupsCardsThatShareCode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []dagCase{
		{
			// Cards 1 and 3 edit files in internal/a; 1 with 3 peaks at 53, and adding card 2 (40 lines) reaches 94.
			name:        "a card in the same package joins ahead of an unrelated card between them",
			params:      batcher.CostParams{Budget: 60, MaxCards: 6, Weights: costWeights},
			cards:       []planparser.Card{dagCard(1, []string{"internal/a/a.go"}), dagCard(2, []string{"internal/c/c.go"}), dagCard(3, []string{"internal/a/x.go"})},
			wantBatches: [][]int{{1, 3}, {2}},
		},
		{
			// Cards 1 and 3 both edit a.go: 1 with 3 peaks at 33, and adding card 2 reaches 74.
			name:        "a card sharing a file joins ahead of an unrelated card between them",
			params:      batcher.CostParams{Budget: 60, MaxCards: 6, Weights: costWeights},
			cards:       []planparser.Card{dagCard(1, []string{"internal/a/a.go"}), dagCard(2, []string{"internal/c/c.go"}), dagCard(3, []string{"internal/a/a.go"})},
			wantBatches: [][]int{{1, 3}, {2}},
		},
		{
			name:        "cards with nothing in common share one batch when it fits",
			params:      batcher.CostParams{Budget: 1e9, MaxCards: 6, Weights: costWeights},
			cards:       []planparser.Card{dagCard(1, []string{"internal/a/a.go"}), dagCard(2, []string{"internal/c/c.go"}), dagCard(3, []string{"internal/a/x.go"})},
			wantBatches: [][]int{{1, 2, 3}},
		},
		{
			// Cards 1 and 3 only use d.go; with room for two cards, 3 joins 1 ahead of card 2.
			name:        "a card using a file an earlier card uses joins ahead of an unrelated card between them",
			params:      batcher.CostParams{Budget: 1e9, MaxCards: 2, Weights: costWeights},
			cards:       []planparser.Card{dagCard(1, []string{"internal/a/a.go"}, "internal/d/d.go"), dagCard(2, []string{"internal/c/c.go"}), dagCard(3, []string{"internal/b/b.go"}, "internal/d/d.go")},
			wantBatches: [][]int{{1, 3}, {2}},
		},
		{
			// Selection order is 1, 3, 2 (card 3 shares a package with card 1); the batch is listed 1, 2, 3.
			name:        "cards inside a batch keep plan order whatever order they were picked in",
			params:      batcher.CostParams{Budget: 80, MaxCards: 3, Weights: costWeights},
			cards:       []planparser.Card{dagCard(1, []string{"internal/a/a.go"}), dagCard(2, []string{"internal/b/b.go"}), dagCard(3, []string{"internal/a/x.go"}), dagCard(4, []string{"internal/c/c.go"})},
			wantBatches: [][]int{{1, 2, 3}, {4}},
		},
	}
	runDAGCases(t, tests)
}

// TestDAGBatchifier_KeepsDependenciesInOrder asserts a card never joins a batch ahead of a card it depends on.
// This holds whichever rule makes the dependency, and a dependency inside a batch precedes its dependant.
// In each blocked row the dependant would fit the first batch within 80 were it not for the dependency,
// and the card it waits for is over 80 alone.
func TestDAGBatchifier_KeepsDependenciesInOrder(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	params := batcher.CostParams{Budget: 80, MaxCards: 6, Weights: costWeights}
	creating := dagCard(2, []string{"internal/a/new.go#"}, "internal/big/b.go")
	creating.TargetGroups[0].Type = planparser.CardTypeCreate
	deleting := dagCard(3, []string{"internal/c/c2.go#Old"})
	deleting.TargetGroups[0].Type = planparser.CardTypeDelete
	measuring := dagCard(2, []string{"internal/a/a.go"}, "internal/big/b.go")
	measuring.Slug = "measure"
	declaring := dagCard(3, []string{"internal/c/c2.go"})
	declaring.After = []string{"2-measure"}
	tests := []dagCase{
		{
			name:        "a card whose After field names an earlier card it shares no ref with waits for it",
			params:      params,
			cards:       []planparser.Card{dagCard(1, []string{"internal/c/c.go"}), measuring, declaring},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:        "a card editing a member of the package an earlier card creates a file in waits for it",
			params:      params,
			cards:       []planparser.Card{dagCard(1, []string{"internal/c/c.go"}), creating, dagCard(3, []string{"internal/a#Foo", "internal/c/c2.go"})},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:   "a card editing a method of a type an earlier card targets waits for it",
			params: params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/c/c.go"}),
				dagCard(2, []string{"internal/a/a.go#T"}, "internal/big/b.go"),
				dagCard(3, []string{"internal/a/a.go#T.M", "internal/c/c2.go"}),
			},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:        "a delete waits for every earlier card, one it shares no ref with included",
			params:      params,
			cards:       []planparser.Card{dagCard(1, []string{"internal/c/c.go"}), dagCard(2, []string{"internal/a/a.go"}, "internal/big/b.go"), deleting},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:   "a card that uses an earlier card's target waits for it",
			params: params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/c/c.go"}),
				dagCard(2, []string{"internal/a/a.go"}, "internal/big/b.go"),
				dagCard(3, []string{"internal/c/c2.go"}, "internal/a/a.go"),
			},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:   "a card that targets what an earlier card uses waits for it",
			params: params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/c/c.go"}),
				dagCard(2, []string{"internal/big/b.go"}, "internal/a/a.go#Foo"),
				dagCard(3, []string{"internal/a/a.go#Foo", "internal/c/c2.go"}),
			},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:   "a card sharing a target with an earlier card waits for it",
			params: params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/c/c.go"}),
				dagCard(2, []string{"internal/a/a.go"}, "internal/big/b.go"),
				dagCard(3, []string{"internal/a/a.go", "internal/c/c2.go"}),
			},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:     "a card using a code symbol the plan's language cannot parse waits for every earlier card",
			language: "none",
			params:   params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/c/c.go"}),
				dagCard(2, []string{"src/Core#Casing"}, "internal/big/b.go"),
				dagCard(3, []string{"internal/c/c2.go"}, "src/Core#Casing.Configure(double)"),
			},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			name:     "a card after one using a code symbol the plan's language cannot parse waits for it",
			language: "none",
			params:   params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/c/c.go"}),
				dagCard(2, []string{"internal/big/b.go"}, "src/Core#Casing"),
				dagCard(3, []string{"src/Core/Casing.cs"}),
			},
			wantBatches: [][]int{{1}, {2}, {3}},
		},
		{
			// Card 3 depends on card 2, which joins card 1 first; then card 3, at 74 within 100, joins them.
			name:   "a dependant joins the batch of the card it depends on and follows it",
			params: batcher.CostParams{Budget: 100, MaxCards: 6, Weights: costWeights},
			cards: []planparser.Card{
				dagCard(1, []string{"internal/a/x.go"}),
				dagCard(2, []string{"internal/b/b.go"}),
				dagCard(3, []string{"internal/a/a.go"}, "internal/b/b.go"),
			},
			wantBatches: [][]int{{1, 2, 3}},
		},
	}
	runDAGCases(t, tests)
}

// TestDAGBatchifier_SeparatesCoveringCards asserts two kinds of card never share an earlier card's batch:
// one covering the earlier card's target, and one naming a C# member the earlier card re-signs.
// An unrelated card between them moves up into the first batch.
func TestDAGBatchifier_SeparatesCoveringCards(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	params := batcher.CostParams{Budget: 1e9, MaxCards: 6, Weights: costWeights}
	const drawGlyph = "Glyphchain.Sharp#Renderer.Draw(int)"
	resignCard := groupCard(1, planparser.TargetGroup{
		Type:    planparser.CardTypeEdit,
		Refs:    []string{drawGlyph},
		Resigns: []planparser.CardResign{{Target: drawGlyph, Decl: "public void Draw(long count)"}},
	})
	namingCard := editCard(2, nil)
	namingCard.Uses = []string{drawGlyph}
	tests := []dagCase{
		{
			name:   "a delete of a file an earlier card edits starts a new batch",
			params: params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/a/a.go#Run"}),
				groupCard(2, planparser.TargetGroup{Type: planparser.CardTypeDelete, Refs: []string{"internal/a/a.go#"}}),
				dagCard(3, []string{"internal/b/b.go"}),
			},
			wantBatches: [][]int{{1, 3}, {2}},
		},
		{
			name:   "a rename of a file an earlier card edits starts a new batch",
			params: params,
			cards: []planparser.Card{
				dagCard(1, []string{"internal/a/a.go#Run"}),
				groupCard(2, renameGroup("internal/a/a.go#", "internal/n/a.go#")),
				dagCard(3, []string{"internal/b/b.go"}),
			},
			wantBatches: [][]int{{1, 3}, {2}},
		},
		{
			name:        "a card using a C# member an earlier card re-signs starts a new batch",
			language:    "csharp",
			params:      params,
			cards:       []planparser.Card{resignCard, namingCard, dagCard(3, []string{"internal/b/b.go"})},
			wantBatches: [][]int{{1, 3}, {2}},
		},
	}
	runDAGCases(t, tests)
}

// TestDAGBatchifier_BoundsBatches asserts MaxCards and Budget bound a batch of two or more cards.
// It also asserts a card over Budget runs alone, and a batch's Estimate is priced at its own position.
func TestDAGBatchifier_BoundsBatches(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	sameFile := func(n int) []planparser.Card {
		cards := make([]planparser.Card, n)
		for i := range cards {
			cards[i] = dagCard(i+1, []string{"internal/a/a.go"})
		}
		return cards
	}
	abc := []planparser.Card{
		dagCard(1, []string{"internal/a/a.go"}),
		dagCard(2, []string{"internal/b/b.go"}),
		dagCard(3, []string{"internal/c/c.go"}),
	}
	tests := []dagCase{
		{
			name:        "no batch holds more than MaxCards",
			params:      batcher.CostParams{Budget: 1e9, MaxCards: 2, Weights: costWeights},
			cards:       sameFile(5),
			wantBatches: [][]int{{1, 2}, {3, 4}, {5}},
		},
		{
			// a with b peaks at 53 and all three at 94; c alone peaks at 52.
			name:         "a card that would push the batch over Budget goes to the next batch",
			params:       batcher.CostParams{Budget: 60, MaxCards: 6, Weights: costWeights},
			cards:        abc,
			wantBatches:  [][]int{{1, 2}, {3}},
			wantEstimate: []float64{53, 52},
		},
		{
			// Card 1 with card 2 is over 60; card 1 with card 3 peaks at 53.
			name:   "a later card that fits joins after a candidate over Budget is skipped",
			params: batcher.CostParams{Budget: 60, MaxCards: 6, Weights: costWeights},
			cards: []planparser.Card{
				dagCard(1, []string{"internal/a/a.go"}),
				dagCard(2, []string{"internal/c/c.go"}),
				dagCard(3, []string{"internal/b/b.go"}),
			},
			wantBatches: [][]int{{1, 3}, {2}},
		},
		{
			// Each card alone peaks at 32, and any pair at 53 or more.
			name:         "cards over Budget each run alone with their own estimate",
			params:       batcher.CostParams{Budget: 30, MaxCards: 6, Weights: costWeights},
			cards:        abc[:2],
			wantBatches:  [][]int{{1}, {2}},
			wantEstimate: []float64{32, 32},
		},
		{
			// Card 3 alone at position 2 peaks at 52 + 10, over Budget, and still runs.
			name:         "a card whose peak at its position exceeds Budget runs alone with that estimate",
			params:       batcher.CostParams{Budget: 60, MaxCards: 6, Weights: costGrowthWeights},
			cards:        abc,
			wantBatches:  [][]int{{1, 2}, {3}},
			wantEstimate: []float64{53, 62},
		},
		{
			// a with b peaks at 63 at position 2, over Budget; card 1 alone at position 2 peaks at 42, card 2 at position 3 at 52.
			name:         "batches are priced after the batches the run executes ahead of them",
			params:       batcher.CostParams{Budget: 60, MaxCards: 6, Weights: costGrowthWeights},
			cards:        abc[:2],
			before:       1,
			wantBatches:  [][]int{{1}, {2}},
			wantEstimate: []float64{42, 52},
		},
	}
	runDAGCases(t, tests)
}

// TestDAGBatchifier_ReturnsEveryCardOnceWithItsEstimate asserts every input card lands in exactly one batch,
// and each batch carries the profile name, its estimate and a breakdown at its own position.
// Batch 1 holds cards 1, 3 and 2: 11 start + 3 messages + 80 lines = 94; batch 2 holds 4 and 5: 11 + 2 + 30 = 43.
func TestDAGBatchifier_ReturnsEveryCardOnceWithItsEstimate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	plan := &planparser.Plan{Language: "go"}
	cards := []planparser.Card{
		dagCard(1, []string{"internal/a/a.go"}),
		dagCard(2, []string{"internal/c/c.go"}),
		dagCard(3, []string{"internal/a/x.go"}),
		dagCard(4, []string{"internal/b/b.go"}),
		dagCard(5, []string{"internal/d/d.go"}),
	}
	params := batcher.CostParams{Budget: 100, MaxCards: 3, Weights: costWeights}

	batches, err := batcher.NewDAG("tuned", params).Batch(plan, cards, dagSizes, 0, batcher.StartBase{})
	if err != nil {
		t.Fatalf("Batch: %v", err)
	}
	wantBatches := [][]int{{1, 2, 3}, {4, 5}}
	if got := batchNumbers(batches); !reflect.DeepEqual(got, wantBatches) {
		t.Fatalf("batches = %v; want %v", got, wantBatches)
	}
	wantEstimates := []float64{94, 43}
	for i, batch := range batches {
		if batch.Profile != "tuned" {
			t.Errorf("batch %d Profile = %q; want %q", i, batch.Profile, "tuned")
		}
		if batch.Estimate != wantEstimates[i] {
			t.Errorf("batch %d Estimate = %v; want %v", i, batch.Estimate, wantEstimates[i])
		}
		if breakdown := batch.Breakdown; breakdown == nil || breakdown.Position != i+1 || len(breakdown.Cards) != len(batch.Cards) {
			t.Errorf("batch %d Breakdown = %+v; want position %d over its %d cards", i, breakdown, i+1, len(batch.Cards))
		} else {
			for j, card := range batch.Cards {
				if breakdown.Cards[j].Card != card.Number {
					t.Errorf("batch %d Breakdown card %d = %d; want %d", i, j, breakdown.Cards[j].Card, card.Number)
				}
			}
		}
	}
}
