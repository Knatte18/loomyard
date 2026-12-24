// reviewclass_test.go tests which plans ReviewExempt reports as exempt from review.

package planparser_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// reviewClassCard returns card 1, with slug "a", holding groups.
func reviewClassCard(groups ...planparser.TargetGroup) planparser.Card {
	return planparser.Card{Number: 1, Slug: "a", TargetGroups: groups}
}

// reviewClassGroup returns a target group of type t over refs.
func reviewClassGroup(t planparser.CardType, refs ...string) planparser.TargetGroup {
	return planparser.TargetGroup{Type: t, Refs: refs}
}

func TestReviewExempt(t *testing.T) {
	tiergate.Require(t, 0)
	prosa := planparser.CardTypeProsa
	tests := []struct {
		name string
		plan planparser.Plan
		want bool
	}{
		{"md and yaml prosa", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "docs/a.md#", "conf/b.yaml#")),
		}}, true},
		{"edit card", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(planparser.CardTypeEdit, "docs/a.md#")),
		}}, false},
		{"create card", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(planparser.CardTypeCreate, "docs/a.md#")),
		}}, false},
		{"delete card", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(planparser.CardTypeDelete, "docs/a.md#")),
		}}, false},
		{"rename card", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(planparser.CardTypeRename, "docs/a.md#")),
		}}, false},
		{"move card", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(planparser.CardTypeMove, "docs/a.md#")),
		}}, false},
		{"custom card", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(planparser.CardTypeCustom, "docs/a.md#")),
		}}, false},
		{"prosa plus edit", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "docs/a.md#"), reviewClassGroup(planparser.CardTypeEdit, "docs/b.md#")),
		}}, false},
		{"prosa on go file", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "internal/foo/a.go#")),
		}}, false},
		{"prosa on whole package", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "internal/foo#")),
		}}, false},
		{"prosa on unparseable ref", planparser.Plan{Language: "go", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "not a glyph")),
		}}, false},
		{"csharp: prosa on cs file", planparser.Plan{Language: "csharp", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "src/Foo.cs#")),
		}}, false},
		{"csharp: prosa on md file", planparser.Plan{Language: "csharp", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "docs/a.md#")),
		}}, true},
		{"none: directory", planparser.Plan{Language: "none", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "docs/sub")),
		}}, false},
		{"none: file", planparser.Plan{Language: "none", Cards: []planparser.Card{
			reviewClassCard(reviewClassGroup(prosa, "docs/a.md")),
		}}, true},
		{"no cards", planparser.Plan{Language: "go"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := planparser.ReviewExempt(&tt.plan); got != tt.want {
				t.Errorf("ReviewExempt = %v, want %v", got, tt.want)
			}
		})
	}
}
