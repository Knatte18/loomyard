// seed_test.go covers CardSeeds: the files and names a plan's card targets seed for the test scoper of a language row.

package planparser_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCardSeeds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	edit := func(refs ...string) []planparser.Card {
		return []planparser.Card{{Number: 1, TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeEdit, Refs: refs}}}}
	}
	rename := planparser.TargetGroup{
		Type:  planparser.CardTypeRename,
		Refs:  []string{"NORCE.Models#Old.Run", "NORCE.Models#New.Run"},
		Pairs: []planparser.MovePair{{Old: "NORCE.Models#Old.Run", New: "NORCE.Models#New.Run"}},
	}
	tests := []struct {
		name string
		// hub names the shipped row of the hub whose scoper reads the seeds.
		hub string
		// language is the plan's language;
		// empty means the absent plan language.
		language string
		cards    []planparser.Card
		want     []planparser.Seed
		unseeded bool
	}{
		{
			name: "AGoPlanSeedsADotnetScoperTheFilesItNamesAndItsLanguageForASymbol", hub: "dotnet", language: "go",
			cards: edit("internal/x/x.go", "src/Models/Circle.cs", "internal/x#Run", "plan:internal/x#Stop", "Makefile#"),
			want: []planparser.Seed{
				{Ref: "internal/x/x.go", File: "internal/x/x.go"},
				{Ref: "src/Models/Circle.cs", File: "src/Models/Circle.cs"},
				{Ref: "internal/x#Run", Language: "go"},
				{Ref: "plan:internal/x#Stop", Language: "go"},
				{Ref: "Makefile#"},
			},
		},
		{
			name: "APlanWithNoLanguageSeedsADotnetScoperTheDefaultLanguageForASymbol", hub: "dotnet",
			cards: edit("internal/x#Run"),
			want:  []planparser.Seed{{Ref: "internal/x#Run", Language: "go"}},
		},
		{
			name: "ACSharpPlanSeedsAPythonScoperItsLanguageForASymbol", hub: "python", language: "csharp",
			cards: edit("NORCE.Models#Foo.Bar"),
			want:  []planparser.Seed{{Ref: "NORCE.Models#Foo.Bar", Language: "dotnet"}},
		},
		{
			name: "ATypeScriptPlanSeedsAPythonScoperTheFileOfAGlyph", hub: "python", language: "typescript",
			cards: edit("src/lib/math.ts#Calculator.add"),
			want:  []planparser.Seed{{Ref: "src/lib/math.ts#Calculator.add", File: "src/lib/math.ts"}},
		},
		{name: "ANonePlanSeedsNothingOnAGoHub", hub: "go", language: "none", cards: edit("internal/x/x.go"), unseeded: true},
		{
			name: "ANonePlanOnADotnetHubSeedsTheFilesItsPathsName", hub: "dotnet", language: "none",
			cards: edit("src/Models/Circle.cs", "src/Models"),
			want:  []planparser.Seed{{Ref: "src/Models/Circle.cs", File: "src/Models/Circle.cs"}, {Ref: "src/Models"}},
		},
		{
			name: "ANonePlanOnAPythonHubSeedsTheFilesItsPathsName", hub: "python", language: "none",
			cards: edit("src/shapes/circle.py", "src/shapes/"),
			want:  []planparser.Seed{{Ref: "src/shapes/circle.py", File: "src/shapes/circle.py"}, {Ref: "src/shapes/"}},
		},
		{
			name: "CSharp_APathAndAFileSelfGlyphSeedTheirFile", hub: "dotnet", language: "csharp",
			cards: edit("src/Models/Circle.cs", "src/Models/Square.cs#"),
			want: []planparser.Seed{
				{Ref: "src/Models/Circle.cs", File: "src/Models/Circle.cs"},
				{Ref: "src/Models/Square.cs#", File: "src/Models/Square.cs"},
			},
		},
		{
			name: "CSharp_AMemberGlyphSeedsItsOwnersOutermostFirst", hub: "dotnet", language: "csharp",
			cards: edit("NORCE.Models#Foo.Bar", "NORCE.Models#Outer.Inner.M"),
			want: []planparser.Seed{
				{Ref: "NORCE.Models#Foo.Bar", Names: []string{"Foo"}},
				{Ref: "NORCE.Models#Outer.Inner.M", Names: []string{"Outer", "Inner"}},
			},
		},
		{
			name: "CSharp_ATypeGlyphSeedsItsOwnName", hub: "dotnet", language: "csharp",
			cards: edit("NORCE.Models#Circle"),
			want:  []planparser.Seed{{Ref: "NORCE.Models#Circle", Names: []string{"Circle"}}},
		},
		{
			name: "CSharp_GenericAndAritySuffixesAndALeadingAtDrop", hub: "dotnet", language: "csharp",
			cards: edit("NORCE.Models#Box<T>", "NORCE.Models#Pair<,>.Swap", "NORCE.Models#@event.Raise"),
			want: []planparser.Seed{
				{Ref: "NORCE.Models#Box<T>", Names: []string{"Box"}},
				{Ref: "NORCE.Models#Pair<,>.Swap", Names: []string{"Pair"}},
				{Ref: "NORCE.Models#@event.Raise", Names: []string{"event"}},
			},
		},
		{
			name: "CSharp_APlanHandleSeedsLikeItsGlyph", hub: "dotnet", language: "csharp",
			cards: []planparser.Card{{Number: 1, TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeCreate, Refs: []string{"plan:NORCE.Models#Foo.Bar"}}}}},
			want:  []planparser.Seed{{Ref: "plan:NORCE.Models#Foo.Bar", Names: []string{"Foo"}}},
		},
		{
			name: "CSharp_ARenamePairContributesBothSides", hub: "dotnet", language: "csharp",
			cards: []planparser.Card{{Number: 1, TargetGroups: []planparser.TargetGroup{rename}}},
			want: []planparser.Seed{
				{Ref: "NORCE.Models#Old.Run", Names: []string{"Old"}},
				{Ref: "NORCE.Models#New.Run", Names: []string{"New"}},
			},
		},
		{
			name: "CSharp_AUsesEntryIsLeftOut", hub: "dotnet", language: "csharp",
			cards: []planparser.Card{{
				Number: 1, Uses: []string{"NORCE.Models#Read.Only"}, HasUses: true,
				TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeEdit, Refs: []string{"NORCE.Models#Foo.Bar"}}},
			}},
			want: []planparser.Seed{{Ref: "NORCE.Models#Foo.Bar", Names: []string{"Foo"}}},
		},
		{
			name: "CSharp_ADirectoryPathAndANamespaceSelfGlyphSeedNothing", hub: "dotnet", language: "csharp",
			cards: edit("src/Models", "NORCE.Models#"),
			want:  []planparser.Seed{{Ref: "src/Models"}, {Ref: "NORCE.Models#"}},
		},
		{
			name: "CSharp_SeedsFollowCardAndGroupOrder", hub: "dotnet", language: "csharp",
			cards: []planparser.Card{
				{Number: 1, TargetGroups: []planparser.TargetGroup{
					{Type: planparser.CardTypeEdit, Refs: []string{"NORCE.Models#A.M"}},
					{Type: planparser.CardTypeDelete, Refs: []string{"NORCE.Models#B.M"}},
				}},
				{Number: 2, TargetGroups: []planparser.TargetGroup{{Type: planparser.CardTypeCreate, Refs: []string{"NORCE.Models#C.M"}}}},
			},
			want: []planparser.Seed{
				{Ref: "NORCE.Models#A.M", Names: []string{"A"}},
				{Ref: "NORCE.Models#B.M", Names: []string{"B"}},
				{Ref: "NORCE.Models#C.M", Names: []string{"C"}},
			},
		},
		{
			name: "Python_APathAndAFileSelfGlyphSeedTheirFile", hub: "python", language: "python",
			cards: edit("src/shapes/circle.py", "src/shapes/square.py#"),
			want: []planparser.Seed{
				{Ref: "src/shapes/circle.py", File: "src/shapes/circle.py"},
				{Ref: "src/shapes/square.py#", File: "src/shapes/square.py"},
			},
		},
		{
			name: "Python_AMemberAModuleSelfGlyphAndAHandleSeedTheirModule", hub: "python", language: "python",
			cards: edit("shapes.circle#Circle.area", "shapes.circle#", "plan:shapes.circle#radius"),
			want: []planparser.Seed{
				{Ref: "shapes.circle#Circle.area", Names: []string{"shapes.circle"}},
				{Ref: "shapes.circle#", Names: []string{"shapes.circle"}},
				{Ref: "plan:shapes.circle#radius", Names: []string{"shapes.circle"}},
			},
		},
		{
			name: "Python_ADirectoryPathSeedsNothing", hub: "python", language: "python",
			cards: edit("src/shapes/"),
			want:  []planparser.Seed{{Ref: "src/shapes/"}},
		},
		{
			name: "ANonePlanOnATypeScriptHubSeedsEveryFileItsPathsName", hub: "typescript", language: "none",
			cards: edit("src/lib/math.ts", "src/view.tsx", "package.json", "src/lib"),
			want: []planparser.Seed{
				{Ref: "src/lib/math.ts", File: "src/lib/math.ts"},
				{Ref: "src/view.tsx", File: "src/view.tsx"},
				{Ref: "package.json", File: "package.json"},
				{Ref: "src/lib"},
			},
		},
		{
			name: "ATypeScriptPlanSeedsTheFileOfAPathOrAGlyphOnATypeScriptHub", hub: "typescript", language: "typescript",
			cards: edit("src/lib/math.ts", "src/lib/math.ts#Calculator.add", "src/view.tsx#", "plan:src/lib/math.ts#draft", "src/lib#"),
			want: []planparser.Seed{
				{Ref: "src/lib/math.ts", File: "src/lib/math.ts"},
				{Ref: "src/lib/math.ts#Calculator.add", File: "src/lib/math.ts"},
				{Ref: "src/view.tsx#", File: "src/view.tsx"},
				{Ref: "plan:src/lib/math.ts#draft", File: "src/lib/math.ts"},
				{Ref: "src/lib#"},
			},
		},
		{
			name: "ARustPlanSeedsTheFileOfAPathOrAGlyphOnARustHub", hub: "rust", language: "rust",
			cards: edit("src/ring.rs", "src/ring.rs#Ring.push", "src/token.rs#Token.Display.fmt", "src/lib.rs#", "plan:src/ring.rs#draft", "crates/ring/src#"),
			want: []planparser.Seed{
				{Ref: "src/ring.rs", File: "src/ring.rs"},
				{Ref: "src/ring.rs#Ring.push", File: "src/ring.rs"},
				{Ref: "src/token.rs#Token.Display.fmt", File: "src/token.rs"},
				{Ref: "src/lib.rs#", File: "src/lib.rs"},
				{Ref: "plan:src/ring.rs#draft", File: "src/ring.rs"},
				{Ref: "crates/ring/src#"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub, ok := langtable.Shipped().Lookup(tt.hub)
			if !ok {
				t.Fatalf("Shipped().Lookup(%q) found no row; want one", tt.hub)
			}
			got, seeded := planparser.CardSeeds(&planparser.Plan{Language: tt.language}, tt.cards, hub)
			if seeded == tt.unseeded {
				t.Errorf("CardSeeds() seeded = %t; want %t", seeded, !tt.unseeded)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("CardSeeds() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
