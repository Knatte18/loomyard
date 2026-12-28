// cardorder_test.go covers UndeclaredDependencies: which earlier cards a card's Intent names without an After entry.

package planparser_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUndeclaredDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		intent string
		after  []string
		want   []int
	}{
		{name: "a card id names its card", intent: "Reads the figures 2-second measured.", want: []int{2}},
		{name: "a bare reference names its card", intent: "Reuses card 1's fixture.", want: []int{1}},
		{name: "a list names each card in it", intent: "Builds on cards 1 and 3.", want: []int{1, 3}},
		{name: "a range names every card in it", intent: "Follows Cards 1–3.", want: []int{1, 2, 3}},
		{name: "a range written in words names every card in it", intent: "Follows cards 1 to 3.", want: []int{1, 2, 3}},
		{name: "a count after a singular card is no range", intent: "Extends card 1 to 3 more packages.", want: []int{1}},
		{name: "a list wrapped across lines names each card in it", intent: "Builds on cards 1 and\n3.", want: []int{1, 3}},
		{name: "a list bullet on the next line extends no reference", intent: "Builds on card 1\n- 3 rows change.", want: []int{1}},
		{name: "references on two lines both count", intent: "Reuses card 1's fixture.\nReads the figures card 3 measured.", want: []int{1, 3}},
		{name: "a card the After field lists is declared", intent: "Reuses card 1's fixture and card 3's table.", after: []string{"1-first"}, want: []int{3}},
		{name: "the card itself and a later card are no dependency", intent: "Card 4 leaves the rest to card 5."},
		{name: "a reference glued to a hyphen names no card", intent: "Run insert-card 2 if the order changes."},
		{name: "an Intent naming no card names none", intent: "Adds the flag."},
		{name: "a line in a code block names no card", intent: "```\n# Card 1 — first\n2-second\n```\nBuilds on card 3.", want: []int{3}},
		{name: "a fence that is never closed hides no card", intent: "- ```go\nx := 1\n```\nBuilds on card 3.", want: []int{3}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			fourth := planparser.Card{Number: 4, Slug: "fourth", Intent: tt.intent, After: tt.after}
			plan := &planparser.Plan{Cards: []planparser.Card{
				{Number: 1, Slug: "first"},
				{Number: 2, Slug: "second"},
				{Number: 3, Slug: "third"},
				fourth,
				{Number: 5, Slug: "fifth"},
			}}

			var got []int
			for _, c := range planparser.UndeclaredDependencies(plan, fourth) {
				got = append(got, c.Number)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("UndeclaredDependencies(card 4 with Intent %q) = %v; want %v", tt.intent, got, tt.want)
			}
		})
	}
}
