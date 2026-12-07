// pythonseed_test.go covers CardPythonSeeds: the files and modules a Python plan's card targets seed.

package planparser_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCardPythonSeeds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	edit := func(refs ...string) []planparser.Card {
		return []planparser.Card{{Number: 1, TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeEdit, Refs: refs}}}}
	}
	tests := []struct {
		name string
		// language is the plan's language; empty means python.
		language string
		cards    []planparser.Card
		want     []planparser.PythonSeed
		unseeded bool
	}{
		{name: "a go plan seeds nothing", language: "go", cards: edit("internal/x/x.go"), unseeded: true},
		{name: "a csharp plan seeds nothing", language: "csharp", cards: edit("NORCE.Models#Foo.Bar"), unseeded: true},
		{
			name:     "a plan with no glyph alphabet seeds the files its paths name",
			language: "none",
			cards:    edit("src/shapes/circle.py", "src/shapes/"),
			want:     []planparser.PythonSeed{{Ref: "src/shapes/circle.py", File: "src/shapes/circle.py"}, {Ref: "src/shapes/"}},
		},
		{
			name:  "a .py path seeds that file",
			cards: edit("src/shapes/circle.py"),
			want:  []planparser.PythonSeed{{Ref: "src/shapes/circle.py", File: "src/shapes/circle.py"}},
		},
		{
			name:  "a file self glyph seeds that file",
			cards: edit("src/shapes/circle.py#"),
			want:  []planparser.PythonSeed{{Ref: "src/shapes/circle.py#", File: "src/shapes/circle.py"}},
		},
		{
			name:  "a member glyph seeds its module",
			cards: edit("shapes.circle#Circle.area"),
			want:  []planparser.PythonSeed{{Ref: "shapes.circle#Circle.area", Module: "shapes.circle"}},
		},
		{
			name:  "a module self glyph seeds that module",
			cards: edit("shapes.circle#"),
			want:  []planparser.PythonSeed{{Ref: "shapes.circle#", Module: "shapes.circle"}},
		},
		{
			name:  "a handle seeds its module",
			cards: edit("plan:shapes.circle#radius"),
			want:  []planparser.PythonSeed{{Ref: "plan:shapes.circle#radius", Module: "shapes.circle"}},
		},
		{
			name:  "a directory path seeds nothing",
			cards: edit("src/shapes/"),
			want:  []planparser.PythonSeed{{Ref: "src/shapes/"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			language := tt.language
			if language == "" {
				language = "python"
			}
			got, seeded := planparser.CardPythonSeeds(&planparser.Plan{Language: language}, tt.cards)
			if seeded == tt.unseeded {
				t.Errorf("CardPythonSeeds() seeded = %v; want %v", seeded, !tt.unseeded)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CardPythonSeeds() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
