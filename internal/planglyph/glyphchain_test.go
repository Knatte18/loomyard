// glyphchain_test.go drives every member shape class real plans name through the glyph chain's plan gate.
// It covers parse, the resolve status policy, the Create inversion, handle canonicalization and the on-disk rewrite.
// Its legs read files and spawn no process; those needing a real commit's delta live in glyphchain_integration_test.go.

package planglyph

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"golang.org/x/tools/go/packages"
)

func TestGlyphChain_PlanGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, row := range shapeRows() {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if row.gap != "" {
				t.Logf("known gap: %s", row.gap)
			}

			t.Run("edit", func(t *testing.T) {
				t.Parallel()
				_, plan := writeLanguagePlan(t, "go", []string{editCard(row.glyph)})
				assertPlanGate(t, plan, copyGlyphChainFixture(t), row.editFindings)
			})

			if row.create != nil {
				t.Run("create", func(t *testing.T) {
					t.Parallel()
					root := copyGlyphChainFixture(t)
					dir, plan := writeLanguagePlan(t, "go", []string{createCard(row.create), editCard(row.create.draft)})
					assertPlanGate(t, plan, root, nil)

					for n := 1; n <= 2; n++ {
						got := readCardFile(t, dir, n, fmt.Sprintf("card%d", n))
						if !strings.Contains(got, row.create.canonical) {
							t.Errorf("card %d lacks the canonical handle %q: %s", n, row.create.canonical, got)
						}
					}

					first := []string{readCardFile(t, dir, 1, "card1"), readCardFile(t, dir, 2, "card2")}
					reparsed, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
					if err != nil {
						t.Fatalf("ParsePlan(%q) after canonicalization returned error: %v", dir, err)
					}
					assertPlanGate(t, reparsed, root, nil)
					for n := 1; n <= 2; n++ {
						if got := readCardFile(t, dir, n, fmt.Sprintf("card%d", n)); got != first[n-1] {
							t.Errorf("second ValidateFormat rewrote card %d:\nbefore: %s\nafter: %s", n, first[n-1], got)
						}
					}
				})
			}

			if row.rename != "" {
				t.Run("rename", func(t *testing.T) {
					t.Parallel()
					dir, plan := writeLanguagePlan(t, "go", []string{renameCard(row.glyph, row.rename)}, renameMechanic)
					assertPlanGate(t, plan, copyGlyphChainFixture(t), nil)
					if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "`"+row.rename+"`") {
						t.Errorf("card 1 lacks the canonical handle %q: %s", row.rename, got)
					}
				})
			}

			if row.deleteGlyphs != nil {
				t.Run("delete", func(t *testing.T) {
					t.Parallel()
					_, plan := writeLanguagePlan(t, "go", []string{deleteCard(row.deleteGlyphs...)})
					assertPlanGate(t, plan, copyGlyphChainFixture(t), nil)
				})
			}

			if row.resigns != nil {
				t.Run("resign", func(t *testing.T) {
					t.Parallel()
					root := copyGlyphChainFixture(t)
					_, plan := writeLanguagePlan(t, "go", []string{resignCard(row.resigns...)})
					assertPlanGate(t, plan, root, row.resignFindings)

					// Only the interface-method check reads the tree, so only it stays out of dispatch.
					var dispatch []findingKey
					for _, key := range row.resignFindings {
						if key.check != "resign-interface-method" {
							dispatch = append(dispatch, key)
						}
					}
					assertDispatch(t, plan, root, dispatch)
				})
			}
		})
	}
}

func TestGlyphChain_CrossCard(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cases := []struct {
		name  string
		cards []string
	}{
		{
			name:  "member on one card and its file on another",
			cards: []string{editCard("shapes#Func"), editCard("shapes/shapes.go")},
		},
		{
			name:  "member on one card and its package self glyph on another",
			cards: []string{editCard("shapes#Func"), editCard("shapes#")},
		},
		{
			name:  "file on one card and its package self glyph on another",
			cards: []string{editCard("shapes/shapes.go"), editCard("shapes#")},
		},
		{
			name:  "same file on two cards",
			cards: []string{editCard("shapes/shapes.go"), editCard("shapes/shapes.go")},
		},
		{
			name:  "create handle no other card references",
			cards: []string{createCard(&createLeg{"plan:shapes#draft", "func NewFunc() int", ""})},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, plan := writeLanguagePlan(t, "go", tc.cards)
			assertPlanGate(t, plan, copyGlyphChainFixture(t), nil)
		})
	}
}

func TestGlyphChain_CSharp(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// No Go unit of csharp/Renderer.cs spells this namespace,
	// so that file in the fixture adds no finding to the Go rows of the other chain tests.
	const namespace = "Glyphchain.Sharp"
	mismatch := []findingKey{{"plan-language-mismatch", "", SeverityBlocking}}
	notARenameKeys := []findingKey{{"rename-not-a-rename", "1-card1", SeverityBlocking}}
	// Each branch of the second #if opens a brace that one brace closes, so the file parses only without its directives.
	splitStatement := map[string]string{"shop/Till.cs": "namespace Shop;\n\npublic class Till\n{\n" +
		"#if NET8_0\n    public void Twin() { }\n#else\n    public void Twin() { }\n#endif\n" +
		"    public void Count(int x)\n    {\n        if (x == 1) { }\n#if NET8_0\n        else if (x == 2) { }\n#endif\n        else { }\n" +
		"#if NET8_0\n        if (x == 3)\n        {\n#else\n        {\n#endif\n        }\n    }\n\n    public void After() { }\n}\n"}
	formerlySpelled := map[string]string{"shop/Box.cs": "namespace Shop;\n\npublic class Box\n{\n    public void Take(Single<int> value) { }\n" +
		"    static Box IAdd<Box>.operator +(Box a, Box b) => a;\n    public void operator -=(int x) { }\n" +
		"    void IAdd<Box>.operator +=(Box other) { }\n}\n"}
	orderService := map[string]string{
		"shop/IPriced.cs": "namespace Shop;\n\npublic interface IPriced\n{\n    int Price { get; }\n}\n",
		"shop/OrderService.cs": "namespace Shop;\n\npublic class OrderService\n{\n    public void PlaceOrder(int count) { }\n\n" +
			"    public class Line : IPriced\n    {\n        int IPriced.Price { get { return 0; } }\n    }\n}\n",
	}
	orderTypePair := [2]string{"Shop#OrderService", "plan:Shop#PurchaseService"}
	mergingOrder := map[string]string{"shop/Order.cs": "namespace Shop;\n\npublic interface IStore<T>\n{\n    void Add(T item);\n}\n\n" +
		"public class Order\n{\n    public void Merge(Order other) { }\n\n    public void Paint(System.Drawing.Color tint) { }\n}\n\n" +
		"public class Color\n{\n}\n\n" +
		"public class Shelf : IStore<Order>\n{\n    void IStore<Order>.Add(Order item) { }\n}\n"}
	mergeTypePair := [2]string{"Shop#Order", "plan:Shop#Purchase"}
	tests := []struct {
		name string
		// language is the plan's language, csharp when empty.
		language string
		// noLanguageKey writes the plan without a language key at all.
		noLanguageKey bool
		cards         []string
		sections      []plankit.Section
		// files are written into the fixture copy before the plan is checked.
		files        map[string]string
		planFindings []findingKey
		dispatch     []findingKey
		// completed is how many leading cards ValidateDispatch treats as already built.
		completed int
		// details are substrings the single plan-gate finding's detail must hold.
		// When doneCheck is set, the done-check finding's detail must hold them too.
		details []string
		// doneCheck is the one finding DoneChecks over every card must report, when set.
		doneCheck *findingKey
		// canonical is the handle card 1's file must hold once the plan gate has canonicalized it, when set.
		canonical string
	}{
		{
			name:         "a go plan editing a C# member that resolves into a .cs file only is a language mismatch",
			language:     "go",
			cards:        []string{editCard(namespace + "#Renderer.Title")},
			planFindings: mismatch,
			dispatch:     mismatch,
			details:      []string{"language:"},
		},
		{
			name:     "a go plan beside a Go member is no mismatch, and creates members of both languages",
			language: "go",
			cards: []string{
				createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.Paint(int)", head: "public void Paint(int count)"}),
				createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.Name", head: "public string Name { get; }"}),
				createCard(&createLeg{draft: "plan:shapes#NewThing", head: "func NewThing()"}),
				editCard(namespace+"#Renderer.Title", "shapes#Func"),
				editCard("csharp/Renderer.cs"),
			},
			canonical: "plan:" + namespace + "#Renderer.Paint(int)",
		},
		{
			name:     "a go plan deleting a C# member beside a Go file path is no mismatch",
			language: "go",
			cards:    []string{deleteCard(namespace + "#Renderer.Title"), editCard("shapes/shapes.go")},
		},
		{
			name:     "a go plan beside a package self glyph listing a Go file is no mismatch",
			language: "go",
			cards:    []string{editCard(namespace+"#Renderer.Title", "shapes#")},
		},
		{
			name:         "a go plan editing a directory self glyph listing only a .cs file is a language mismatch",
			language:     "go",
			cards:        []string{editCard("csharp#")},
			planFindings: mismatch,
			dispatch:     mismatch,
		},
		{
			name:         "a go plan with an unresolved Go member beside a .cs path reports only the member's glyph-not-found",
			language:     "go",
			cards:        []string{editCard("shapes#Missing", "csharp/Renderer.cs")},
			planFindings: []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}},
		},
		{
			name:     "a go plan creating a Go file beside a .cs path is no mismatch",
			language: "go",
			cards:    []string{"**Create:**\n- `shapes/fresh.go`\n\n**Intent:** create\n", editCard("csharp/Renderer.cs")},
			// The created file opens a unit, which is reported and blocks nothing.
			planFindings: []findingKey{{"create-new-unit", "1-card1", SeverityInformational}},
			dispatch:     []findingKey{{"create-new-unit", "1-card1", SeverityInformational}},
		},
		{
			name:     "a go plan creating a Go declaration beside a .cs path is no mismatch",
			language: "go",
			cards: []string{
				createCard(&createLeg{draft: "plan:shapes#NewThing", head: "func NewThing()"}),
				editCard("csharp/Renderer.cs"),
			},
		},
		{
			name:          "a plan with no language key creating a C# member beside a C# edit is a language mismatch",
			noLanguageKey: true,
			cards: []string{
				editCard(namespace + "#Renderer.Title"),
				createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.Name", head: "public string Name { get; }"}),
			},
			// The Go alphabet cannot name the C# handle, which is one more finding of the same wrong language.
			planFindings: []findingKey{{"handle-name-failed", "2-card2", SeverityBlocking}, mismatch[0]},
			dispatch:     []findingKey{{"handle-name-failed", "2-card2", SeverityBlocking}, mismatch[0]},
		},
		{
			name:         "a go plan renaming a C# member whose old side resolves into a .cs file is a language mismatch",
			language:     "go",
			cards:        []string{renameCard(namespace+"#Renderer.Title", "plan:"+namespace+"#Renderer.Name")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: mismatch,
			dispatch:     mismatch,
		},
		{
			name:      "a go plan with the Go card done judges no mismatch at dispatch",
			language:  "go",
			cards:     []string{editCard("shapes#Func"), editCard(namespace + "#Renderer.Title")},
			completed: 1,
		},
		{
			name:  "a member and the namespace self glyph parse as C# and resolve found",
			cards: []string{editCard(namespace+"#Renderer.Draw(int)", namespace+"#")},
		},
		{
			name:  "a C# file path resolves found as a path self glyph",
			cards: []string{editCard("csharp/Renderer.cs")},
		},
		{
			name:  "a non-source file canonicalizes to its path self glyph and resolves found",
			cards: []string{editCard("README.md")},
			files: map[string]string{"README.md": "# fixture\n"},
		},
		{
			name:         "a Create handle body the C# alphabet rejects names the C# handle spelling and asks quarry nothing",
			cards:        []string{createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.Bad(Int32)", head: "public void Bad(int count)"})},
			planFindings: []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
			details:      []string{"plan:<namespace>#<owner.member>"},
		},
		{
			name:      "a Create handle whose parameter list holds a dotted type is not cut at its last dot",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.Paint(System.Text.Rune)", head: "public void Paint(System.Text.Rune glyph)"})},
			canonical: "plan:" + namespace + "#Renderer.Paint(System.Text.Rune)",
		},
		{
			name:      "a Create handle whose draft name the head does not write binds the head's own explicit-interface member",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.IProvider<int>.draft", head: "int IProvider<int>.Count { get; }"})},
			canonical: "plan:" + namespace + "#Renderer.IProvider<int>.Count",
		},
		{
			name:      "a Create head spelling its qualifier with a space binds the canonical qualifier",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.IPair<string,int>.First", head: "int IPair<string, int>.First { get; }"})},
			canonical: "plan:" + namespace + "#Renderer.IPair<string,int>.First",
		},
		{
			name:      "a two-component explicit-interface qualifier leaves the owner Renderer",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.System.IDisposable.Close()", head: "void System.IDisposable.Close()"})},
			canonical: "plan:" + namespace + "#Renderer.System.IDisposable.Close()",
		},
		{
			name:      "an explicit-interface indexer binds with no fixture member",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.IProvider<int>.this[int]", head: "int IProvider<int>.this[int index] { get; }"})},
			canonical: "plan:" + namespace + "#Renderer.IProvider<int>.this[int]",
		},
		{
			name:      "an attribute list before the head does not hide the declared name",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.Mark()", head: "[Obsolete] public void Mark()"})},
			canonical: "plan:" + namespace + "#Renderer.Mark()",
		},
		{
			name:      "a generic method's name is found before its type parameter list",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Box<>.Wrap<>(T)", head: "public void Wrap<U>(T item) where U : class"})},
			canonical: "plan:" + namespace + "#Box<>.Wrap<>(T)",
		},
		{
			name:      "a dotted return type is no qualifier, so the nested owner stays whole",
			cards:     []string{createCard(&createLeg{draft: "plan:" + namespace + "#Outer.Item.draft", head: "public Item.Kind Get()"})},
			canonical: "plan:" + namespace + "#Outer.Item.Get()",
		},
		{
			name:         "an Edit of a namespace self glyph that a directory also names is glyph-ambiguous at both gates",
			cards:        []string{editCard(namespace + "#")},
			files:        map[string]string{namespace + "/readme.txt": "readme\n"},
			planFindings: []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			details:      crossAlphabetDetails,
		},
		{
			name:         "a Create of a namespace self glyph that a directory also names is create-already-exists",
			cards:        []string{"**Create:**\n- `" + namespace + "#`\n\n**Intent:** create\n"},
			files:        map[string]string{namespace + "/readme.txt": "readme\n"},
			planFindings: []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
			details:      crossAlphabetDetails,
		},
		{
			name:         "a Delete of a namespace self glyph that a directory also names is delete-not-done",
			cards:        []string{deleteCard(namespace + "#")},
			files:        map[string]string{namespace + "/readme.txt": "readme\n"},
			planFindings: []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			details:      crossAlphabetDetails,
			doneCheck:    &findingKey{"delete-not-done", "1-card1", SeverityBlocking},
		},
		{
			name:      "a member declared once per #if branch resolves as one, and its Delete is not done while both stand",
			cards:     []string{deleteCard("Shop#Vm.Now()")},
			files:     map[string]string{"shop/Vm.cs": "namespace Shop;\n\npublic class Vm\n{\n#if NET8_0_OR_GREATER\n    public int Now() => 1;\n#elif NETSTANDARD\n    public int Now() => 2;\n#else\n    public int Now() => 3;\n#endif\n}\n"},
			doneCheck: &findingKey{"delete-not-done", "1-card1", SeverityBlocking},
		},
		{
			name:         "a member declared twice in one #if branch is glyph-ambiguous",
			cards:        []string{editCard("Shop#Vm.Now()")},
			files:        map[string]string{"shop/Vm.cs": "namespace Shop;\n\npublic class Vm\n{\n#if NET8_0_OR_GREATER\n    public int Now() => 1;\n/*\n#else\n*/\n    public int Now() => 2;\n#endif\n}\n"},
			planFindings: []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
		},
		{
			name:     "a partial type in two files renames to the canonical handle",
			cards:    []string{renameCard("Shop#Order", "plan:Shop#Purchase")},
			sections: []plankit.Section{renameMechanic},
			files: map[string]string{
				"shop/Order.cs":            "namespace Shop;\n\npublic partial class Order\n{\n    public int Id { get; set; }\n}\n",
				"shop/Order.Validation.cs": "namespace Shop;\n\npublic partial class Order\n{\n    public bool IsValid() => Id > 0;\n}\n",
			},
			canonical: "plan:Shop#Purchase",
		},
		{
			name:      "a generic type renames to the canonical handle with its arity",
			cards:     []string{renameCard(namespace+"#Box<>", "plan:"+namespace+"#Crate<>")},
			sections:  []plankit.Section{renameMechanic},
			canonical: "plan:" + namespace + "#Crate<>",
		},
		{
			name:      "a method renames with its parameter list canonicalized and no func receiver",
			cards:     []string{renameCard(namespace+"#Renderer.Draw(int)", "plan:"+namespace+"#Renderer.Paint")},
			sections:  []plankit.Section{renameMechanic},
			canonical: "plan:" + namespace + "#Renderer.Paint(int)",
		},
		{
			name:      "a const declared beside another renames through a one-declarator head",
			cards:     []string{renameCard(namespace+"#Renderer.A", "plan:"+namespace+"#Renderer.C")},
			sections:  []plankit.Section{renameMechanic},
			canonical: "plan:" + namespace + "#Renderer.C",
		},
		{
			name:      "a property named like its type renames its declared name",
			cards:     []string{renameCard(namespace+"#Renderer.Color", "plan:"+namespace+"#Renderer.Hue")},
			sections:  []plankit.Section{renameMechanic},
			canonical: "plan:" + namespace + "#Renderer.Hue",
		},
		{
			name:      "a field with a generic type renames through a one-declarator head",
			cards:     []string{renameCard(namespace+"#Renderer.map", "plan:"+namespace+"#Renderer.renamed")},
			sections:  []plankit.Section{renameMechanic},
			canonical: "plan:" + namespace + "#Renderer.renamed",
		},
		{
			name:      "an event with accessors renames through an event field head",
			cards:     []string{renameCard(namespace+"#Renderer.Moved", "plan:"+namespace+"#Renderer.Shifted")},
			sections:  []plankit.Section{renameMechanic},
			canonical: "plan:" + namespace + "#Renderer.Shifted",
		},
		{
			name:         "a Rename new side the C# alphabet rejects names the C# handle spelling",
			cards:        []string{renameCard(namespace+"#Renderer.Draw(int)", "plan:"+namespace+"#Renderer.Bad(Int32)")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: []findingKey{{"rename-old-unresolved", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"rename-old-unresolved", "1-card1", SeverityBlocking}},
			details:      []string{"plan:<namespace>#<owner.member>"},
		},
		{
			name:         "a Rename that makes a method generic is refused",
			cards:        []string{renameCard(namespace+"#Renderer.Fill(int)", "plan:"+namespace+"#Renderer.Fill<>(int)")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"type parameters", "delete the old symbol and create the new one"},
		},
		{
			name:         "a Rename that makes the owner generic is refused",
			cards:        []string{renameCard(namespace+"#Renderer.Fill(int)", "plan:"+namespace+"#Renderer<>.Paint(int)")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"owner", "delete the old symbol and create the new one"},
		},
		{
			name:         "a Rename that drops a type's type parameters is refused",
			cards:        []string{renameCard(namespace+"#Box<>", "plan:"+namespace+"#Crate")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"type parameters"},
		},
		{
			name:         "a Rename that changes the parameter list is refused",
			cards:        []string{renameCard(namespace+"#Renderer.Fill(int)", "plan:"+namespace+"#Renderer.Paint(string)")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"parameter list"},
		},
		{
			name:         "a go Rename that changes the unit alone is refused",
			language:     "go",
			cards:        []string{renameCard("shapes#Func", "plan:dirname#Func")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"shapes#Func", "give the new side a new name"},
		},
		{
			name:         "a go Rename that changes the unit and the name is refused",
			language:     "go",
			cards:        []string{renameCard("shapes#Func", "plan:dirname#Moved")},
			sections:     []plankit.Section{renameMechanic},
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"plan:shapes#Moved", "delete the old symbol and create the new one"},
		},
		{
			name:     "a go Rename of a type and its method puts the method under the new type name",
			language: "go",
			cards: []string{renamesCard(
				[2]string{"shapes#Struct", "plan:shapes#Record"},
				[2]string{"shapes#Struct.PointerMethod", "plan:shapes#Record.Bump"},
			)},
			sections:  []plankit.Section{renameMechanic},
			canonical: "`plan:shapes#Record.Bump`",
		},
		{
			name:      "a Rename of a type and its method puts the method under the new type name",
			cards:     []string{renamesCard(orderTypePair, [2]string{"Shop#OrderService.PlaceOrder(int)", "plan:Shop#PurchaseService.PlacePurchase"})},
			sections:  []plankit.Section{renameMechanic},
			files:     orderService,
			canonical: "`plan:Shop#PurchaseService.PlacePurchase(int)`",
		},
		{
			name: "a method renames under the new name of a type a built card renames",
			cards: []string{
				renamesCard(orderTypePair),
				renameCard("Shop#OrderService.PlaceOrder(int)", "plan:Shop#PurchaseService.PlacePurchase(int)"),
			},
			sections:  []plankit.Section{renameMechanic},
			files:     orderService,
			completed: 1,
		},
		{
			name: "a method keeps the old type name when only a later card renames the type",
			cards: []string{
				renameCard("Shop#OrderService.PlaceOrder(int)", "plan:Shop#OrderService.PlacePurchase(int)"),
				renamesCard(orderTypePair),
			},
			sections:  []plankit.Section{renameMechanic},
			files:     orderService,
			canonical: "`plan:Shop#OrderService.PlacePurchase(int)`",
		},
		{
			name:         "a method left under the old name of a type its own card renames is refused",
			cards:        []string{renamesCard(orderTypePair, [2]string{"Shop#OrderService.PlaceOrder(int)", "plan:Shop#OrderService.PlacePurchase(int)"})},
			sections:     []plankit.Section{renameMechanic},
			files:        orderService,
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"plan:Shop#PurchaseService.PlacePurchase(int)"},
		},
		{
			name: "a method under the new name of a type only a later card renames is refused",
			cards: []string{
				renameCard("Shop#OrderService.PlaceOrder(int)", "plan:Shop#PurchaseService.PlacePurchase(int)"),
				renamesCard(orderTypePair),
			},
			sections:     []plankit.Section{renameMechanic},
			files:        orderService,
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"plan:Shop#OrderService.PlacePurchase(int)", "on this card or an earlier one"},
		},
		{
			name:      "a method that takes the type its card renames is written with the new name",
			cards:     []string{renamesCard(mergeTypePair, [2]string{"Shop#Order.Merge(Order)", "plan:Shop#Purchase.Join(Purchase)"})},
			sections:  []plankit.Section{renameMechanic},
			files:     mergingOrder,
			canonical: "`plan:Shop#Purchase.Join(Purchase)`",
		},
		{
			name:      "a method written with no parameter list takes the new name of the type its card renames",
			cards:     []string{renamesCard(mergeTypePair, [2]string{"Shop#Order.Merge(Order)", "plan:Shop#Purchase.Join"})},
			sections:  []plankit.Section{renameMechanic},
			files:     mergingOrder,
			canonical: "`plan:Shop#Purchase.Join(Purchase)`",
		},
		{
			name:      "an explicit member's interface takes the new name of a type argument its card renames",
			cards:     []string{renamesCard(mergeTypePair, [2]string{"Shop#Shelf.IStore<Order>.Add(Order)", "plan:Shop#Shelf.IStore<Purchase>.Put"})},
			sections:  []plankit.Section{renameMechanic},
			files:     mergingOrder,
			canonical: "`plan:Shop#Shelf.IStore<Purchase>.Put(Purchase)`",
		},
		{
			name: "another namespace's parameter type keeps its name beside a renamed namesake",
			cards: []string{renamesCard(
				[2]string{"Shop#Color", "plan:Shop#Hue"},
				[2]string{"Shop#Order.Paint(System.Drawing.Color)", "plan:Shop#Order.Draw"},
			)},
			sections:  []plankit.Section{renameMechanic},
			files:     mergingOrder,
			canonical: "`plan:Shop#Order.Draw(System.Drawing.Color)`",
		},
		{
			name: "a qualified interface follows its rename past a namesake in the member's own namespace",
			cards: []string{renamesCard(
				[2]string{"Legacy#IPriced", "plan:Legacy#ICosted"},
				[2]string{"Shop#Till.Legacy.IPriced.Price", "plan:Shop#Till.Legacy.ICosted.Cost"},
			)},
			sections: []plankit.Section{renameMechanic},
			files: map[string]string{
				"shop/Legacy.cs":  "namespace Legacy;\n\npublic interface IPriced\n{\n    int Price { get; }\n}\n",
				"shop/IPriced.cs": "namespace Shop;\n\npublic interface IPriced\n{\n}\n",
				"shop/Till.cs":    "namespace Shop;\n\npublic class Till : Legacy.IPriced\n{\n    int Legacy.IPriced.Price { get { return 0; } }\n}\n",
			},
			canonical: "`plan:Shop#Till.Legacy.ICosted.Cost`",
		},
		{
			name: "a member of a nested type and an explicit member follow the types and the interface the card renames",
			cards: []string{renamesCard(
				[2]string{"Shop#OrderService.Line.IPriced.Price", "plan:Shop#PurchaseService.Entry.ICosted.Cost"},
				orderTypePair,
				[2]string{"Shop#OrderService.Line", "plan:Shop#PurchaseService.Entry"},
				[2]string{"Shop#IPriced", "plan:Shop#ICosted"},
			)},
			sections:  []plankit.Section{renameMechanic},
			files:     orderService,
			canonical: "`plan:Shop#PurchaseService.Entry.ICosted.Cost`",
		},
		{
			name:         "a Rename to an owner no pair renames is refused",
			cards:        []string{renameCard("Shop#OrderService.PlaceOrder(int)", "plan:Shop#Till.PlacePurchase(int)")},
			sections:     []plankit.Section{renameMechanic},
			files:        orderService,
			planFindings: notARenameKeys,
			dispatch:     notARenameKeys,
			details:      []string{"plan:Shop#OrderService.PlacePurchase(int)", "add a pair that renames the owner"},
		},
		{
			name:  "an Edit of a member that two projects declare names their files as the way forward",
			cards: []string{editCard("Tools#Options.Depth")},
			files: map[string]string{
				"one/Options.cs": "namespace Tools;\n\npublic class Options\n{\n    public int Depth;\n}\n",
				"two/Options.cs": "namespace Tools;\n\npublic class Options\n{\n    public int Depth;\n}\n",
			},
			planFindings: []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			details:      []string{"one/Options.cs", "two/Options.cs", "name the file under Edit or Uses"},
		},
		{
			name:         "a Create of a type another project declares names that file and the way forward",
			cards:        []string{createCard(&createLeg{draft: "plan:Tools#Options", head: "public class Options"})},
			files:        map[string]string{"one/Options.cs": "namespace Tools;\n\npublic class Options\n{\n}\n"},
			planFindings: []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"create-already-exists", "1-card1", SeverityBlocking}},
			details:      []string{"one/Options.cs", "name the file it goes into by its path"},
		},
		{
			name:  "an Edit of members beside an #if that splits a statement is clean",
			cards: []string{editCard("Shop#Till.After()", "Shop#Till.Twin()")},
			files: splitStatement,
		},
		{
			name:         "an Edit of a missing member beside an #if that splits a statement is glyph-not-found",
			cards:        []string{editCard("Shop#Till.Before()")},
			files:        splitStatement,
			planFindings: []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}},
			details:      []string{"check for a misspelled member", "Till.After()"},
		},
		{
			name: "an explicit-interface operator keeps its interface once",
			cards: []string{createCard(&createLeg{
				draft: "plan:" + namespace + "#Renderer.IAdd<Renderer>.operator +(Renderer,Renderer)",
				head:  "static Renderer IAdd<Renderer>.operator +(Renderer a, Renderer b)",
			})},
			canonical: "plan:" + namespace + "#Renderer.IAdd<Renderer>.operator +(Renderer,Renderer)",
		},
		{
			name:         "a glyph in a former spelling names the current one",
			cards:        []string{editCard("Shop#Box.Take(float<int>)")},
			files:        formerlySpelled,
			planFindings: []findingKey{{"glyph-respelled", "1-card1", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-respelled", "1-card1", SeverityBlocking}},
			details:      []string{"write Shop#Box.Take(Single<int>) in place of it"},
		},
		{
			name:         "a later Delete of operators in their former spelling is not taken for one already done",
			cards:        []string{editCard(namespace + "#Renderer.Title"), deleteCard("Shop#Box.operator +(Box,Box)", "Shop#Box.operator -(int)", "Shop#Box.operator +(Box)")},
			files:        formerlySpelled,
			completed:    1,
			planFindings: []findingKey{{"glyph-respelled", "2-card2", SeverityBlocking}, {"glyph-respelled", "2-card2", SeverityBlocking}, {"glyph-respelled", "2-card2", SeverityBlocking}},
			dispatch:     []findingKey{{"glyph-respelled", "2-card2", SeverityBlocking}, {"glyph-respelled", "2-card2", SeverityBlocking}, {"glyph-respelled", "2-card2", SeverityBlocking}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := copyGlyphChainFixture(t)
			applyEdits(t, root, wholeFiles(tt.files))
			language := cmp.Or(tt.language, "csharp")
			if tt.noLanguageKey {
				language = ""
			}
			dir, plan := writeLanguagePlan(t, language, tt.cards, tt.sections...)
			assertPlanGate(t, plan, root, tt.planFindings)
			if tt.canonical != "" {
				if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, tt.canonical) {
					t.Errorf("card 1 lacks the canonical handle %q: %s", tt.canonical, got)
				}
			}
			if tt.completed > 0 {
				findings, err := ValidateDispatch(plan, root, plan.Cards[:tt.completed], nil)
				if err != nil {
					t.Fatalf("ValidateDispatch(...) returned error: %v", err)
				}
				if got := sortedKeys(findings); !slices.Equal(got, tt.dispatch) {
					t.Errorf("ValidateDispatch with %d completed findings = %+v; want %+v", tt.completed, got, tt.dispatch)
				}
			} else {
				assertDispatch(t, plan, root, tt.dispatch)
			}
			if len(tt.details) > 0 {
				findings, err := ValidateFormat(plan, root)
				if err != nil {
					t.Fatalf("ValidateFormat(...) returned error: %v", err)
				}
				assertSingleFindingDetails(t, "ValidateFormat", findings, tt.details)
			}
			if tt.doneCheck != nil {
				findings, err := DoneChecks(plan, plan.Cards, root)
				if err != nil {
					t.Fatalf("DoneChecks(...) returned error: %v", err)
				}
				if got := sortedKeys(findings); !slices.Equal(got, []findingKey{*tt.doneCheck}) {
					t.Errorf("DoneChecks findings = %+v; want %+v", got, *tt.doneCheck)
				}
				assertSingleFindingDetails(t, "DoneChecks", findings, tt.details)
			}
		})
	}
}

// crossAlphabetDetails are the phrases a cross-alphabet ambiguity's detail holds: both alphabets and the way forward.
var crossAlphabetDetails = []string{"csharp", "go", "name the file"}

// assertSingleFindingDetails fails unless findings is one finding whose detail holds every one of details.
func assertSingleFindingDetails(t *testing.T, source string, findings []Finding, details []string) {
	t.Helper()
	if len(findings) != 1 {
		t.Errorf("%s findings = %+v; want one", source, findings)
		return
	}
	for _, detail := range details {
		if !strings.Contains(findings[0].Detail, detail) {
			t.Errorf("%s detail %q lacks %q", source, findings[0].Detail, detail)
		}
	}
}

func TestGlyphChain_RedundantFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// files are written into the fixture copy before the plan is checked.
		files   map[string]string
		targets []string
		want    []findingKey
		// keepFile is whether the way forward offers keeping the file, which it does for every file but a test file.
		keepFile bool
	}{
		{
			name:     "file beside a member declared in it",
			targets:  []string{"shapes/shapes.go", "shapes#Func"},
			want:     []findingKey{{"redundant-file-target", "1-card1", SeverityBlocking}},
			keepFile: true,
		},
		{
			name:    "test file beside a member declared in it",
			targets: []string{"shapes/shapes_test.go", "shapes#testHelper"},
			want:    []findingKey{{"redundant-file-target", "1-card1", SeverityBlocking}},
		},
		{
			name: "file beside a member partitioned by build constraints, declared in it",
			files: map[string]string{
				"parts/a.go": "//go:build linux\n\npackage parts\n\nfunc Part() {}\n",
				"parts/b.go": "//go:build !linux\n\npackage parts\n\nfunc Part() {}\n",
			},
			targets:  []string{"parts/a.go", "parts#Part"},
			want:     []findingKey{{"redundant-file-target", "1-card1", SeverityBlocking}},
			keepFile: true,
		},
		{
			name:     "file beside a member listed twice",
			targets:  []string{"shapes/shapes.go", "shapes#Func", "shapes#Func"},
			want:     []findingKey{{"redundant-file-target", "1-card1", SeverityBlocking}},
			keepFile: true,
		},
		{
			name:    "file beside a member declared in another file",
			targets: []string{"shapes/shapes.go", "dirname#DirDiffers"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := copyGlyphChainFixture(t)
			applyEdits(t, root, wholeFiles(tc.files))
			_, plan := writeLanguagePlan(t, "go", []string{editCard(tc.targets...)})
			assertPlanGate(t, plan, root, tc.want)

			formatFindings, err := ValidateFormat(plan, root)
			if err != nil {
				t.Fatalf("ValidateFormat(...) returned error: %v", err)
			}
			for _, finding := range formatFindings {
				if finding.Check != "redundant-file-target" {
					continue
				}
				if offersKeep := strings.Contains(finding.Detail, "keep the file when the card changes the whole file"); offersKeep != tc.keepFile {
					t.Errorf("redundant-file-target detail %q offers keeping the file = %v; want %v", finding.Detail, offersKeep, tc.keepFile)
				}
			}

			findings, err := ValidateDispatch(plan, root, nil, nil)
			if err != nil {
				t.Fatalf("ValidateDispatch(...) returned error: %v", err)
			}
			for _, finding := range findings {
				if finding.Check == "redundant-file-target" {
					t.Errorf("ValidateDispatch reported %+v; want the pass skipped", finding)
				}
			}
		})
	}
}

func TestGlyphChain_ResignScenarios(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		namespace = "Glyphchain.Sharp"
		draw      = namespace + "#Renderer.Draw(int)"
		drawText  = namespace + "#Renderer.Draw(string)"
	)
	mismatch := []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}}
	collision := func(card string) []findingKey {
		return []findingKey{{"resign-overload-collision", card, SeverityBlocking}}
	}
	// pairFiles declares the C# explicit-interface member that a case re-signs, which the fixture does not hold.
	pairFiles := map[string]string{"csharp/Pair.cs": "namespace Glyphchain.Sharp\n{\n    public class Renderer\n    {\n        int IPair<string, int>.First { get { return 0; } }\n    }\n}\n"}
	tests := []struct {
		name string
		// language is the plan's language, go when empty.
		language string
		cards    []string
		// files are written into the fixture copy before the plan is checked.
		files map[string]string
		// planGate is what ValidateFormat reports, and dispatch what ValidateDispatch reports.
		planGate, dispatch []findingKey
		// detail are the substrings the detail of every finding ValidateFormat reports must hold.
		detail []string
	}{
		{
			name:     "a C# head on a python plan's card naming a .py and a .cs file is accepted",
			language: "python",
			cards: []string{resignCard(resignLeg{namespace + "#Renderer.Title", "public string Title { get; }"}) +
				"\n**Uses:**\n- `tool.py`\n- `csharp/Renderer.cs`\n"},
			files: map[string]string{"tool.py": "def run():\n    pass\n"},
		},
		{name: "a head naming another member", cards: []string{resignCard(resignLeg{"shapes#Func", "func Other() int"})}, planGate: mismatch, dispatch: mismatch},
		{name: "a head that fails to parse", cards: []string{resignCard(resignLeg{"shapes#Func", "func ("})}, planGate: mismatch, dispatch: mismatch},
		{name: "a changed receiver type", cards: []string{resignCard(resignLeg{"shapes#Struct.ValueMethod", "func (s Plain) ValueMethod() int"})}, planGate: mismatch, dispatch: mismatch},
		{
			name:  "an interface method partitioned by build constraints",
			cards: []string{resignCard(resignLeg{"parted#Measurer.Measure", "func (Measurer) Measure(count int) int"})},
			files: map[string]string{
				"parted/a.go": "//go:build linux\n\npackage parted\n\ntype Measurer interface {\n\tMeasure() int\n}\n",
				"parted/b.go": "//go:build !linux\n\npackage parted\n\ntype Measurer interface {\n\tMeasure() int\n}\n",
			},
			planGate: []findingKey{{"resign-interface-method", "1-card1", SeverityBlocking}},
		},
		{
			name:     "a C# method re-signed to another parameter type is clean and no interface method",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{draw, "public void Draw(long count)"})},
		},
		{
			name:     "a C# head dropping the parameter list is a mismatch naming the parameter list",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{draw, "public int Draw"})},
			planGate: mismatch,
			dispatch: mismatch,
			detail:   []string{"keep the member's parameter list"},
		},
		{
			name:     "a C# head adding a parameter list is a mismatch naming the parameter list",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{namespace + "#Renderer.Title", "public string Title()"})},
			planGate: mismatch,
			dispatch: mismatch,
			detail:   []string{"keep the member's parameter list"},
		},
		{
			name:     "a C# head naming another member is a mismatch naming a Rename pair",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{draw, "public void Other(int count)"})},
			planGate: mismatch,
			dispatch: mismatch,
			detail:   []string{"Rename pair"},
		},
		{
			name:     "a C# head that makes the method generic is a mismatch naming a Delete and a Create",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{draw, "public void Draw<T>(int count)"})},
			planGate: mismatch,
			dispatch: mismatch,
			detail:   []string{"type parameters", "delete the old symbol and create the new one"},
		},
		{
			name:     "a C# head that fails to name is a mismatch asking to correct the head",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{draw, "public void Draw("})},
			planGate: mismatch,
			dispatch: mismatch,
			detail:   []string{"correct the head"},
		},
		{
			name:     "a C# head minting an existing overload is a collision",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{draw, "public void Draw(string text)"})},
			planGate: collision("1-card1"),
			dispatch: collision("1-card1"),
			detail:   []string{drawText, "free signature"},
		},
		{
			name:     "a C# head minting an overload declared once per branch is a collision",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{namespace + "#Sketch.Draw(int)", "public void Draw(string text)"})},
			files: map[string]string{"csharp/Sketch.cs": "namespace Glyphchain.Sharp\n{\n    public class Sketch\n    {\n        public void Draw(int count) { }\n" +
				"#if NET8_0\n        public void Draw(string text) { }\n#else\n        public void Draw(string text) { }\n#endif\n    }\n}\n"},
			planGate: collision("1-card1"),
			dispatch: collision("1-card1"),
		},
		{
			name:     "a C# head minting an overload an earlier card deletes is clean",
			language: "csharp",
			cards:    []string{deleteCard(drawText), resignCard(resignLeg{draw, "public void Draw(string text)"})},
		},
		{
			name:     "a C# head minting an overload the same card re-signs away is clean",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{draw, "public void Draw(string text)"}, resignLeg{drawText, "public void Draw(char c)"})},
		},
		{
			name:     "a C# head minting an overload an earlier card renames away is clean",
			language: "csharp",
			cards:    []string{renameCard(drawText, "plan:"+namespace+"#Renderer.Write"), resignCard(resignLeg{draw, "public void Draw(string text)"})},
		},
		{
			name:     "a C# head minting the id of an earlier Create handle is a collision on the later card",
			language: "csharp",
			cards: []string{
				createCard(&createLeg{draft: "plan:" + namespace + "#Renderer.Draw(long)", head: "public void Draw(long count)"}),
				resignCard(resignLeg{draw, "public void Draw(long count)"}),
			},
			planGate: collision("2-card2"),
			dispatch: collision("2-card2"),
			detail:   []string{"1-card1", "free signature"},
		},
		{
			name:     "a C# head minting the id of an earlier Rename new handle is a collision on the later card",
			language: "csharp",
			cards: []string{
				renameCard(drawText, "plan:"+namespace+"#Renderer.Fill"),
				resignCard(resignLeg{namespace + "#Renderer.Fill(int)", "public void Fill(string text)"}),
			},
			planGate: collision("2-card2"),
			dispatch: collision("2-card2"),
			detail:   []string{"1-card1", "free signature"},
		},
		{
			name:     "two C# arrows on different members minting one id collide on the later card",
			language: "csharp",
			cards: []string{
				resignCard(resignLeg{draw, "public void Draw(long count)"}),
				resignCard(resignLeg{drawText, "public void Draw(long other)"}),
			},
			planGate: collision("2-card2"),
			dispatch: collision("2-card2"),
			detail:   []string{"1-card1", "free signature"},
		},
		{
			name:     "one C# arrow written on two cards never collides with itself",
			language: "csharp",
			cards: []string{
				resignCard(resignLeg{draw, "public void Draw(long count)"}),
				resignCard(resignLeg{draw, "public void Draw(long count)"}),
			},
		},
		{
			name:     "an explicit-interface C# member re-signed keeps its own id",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{namespace + "#Renderer.IProvider<int>.Value", "int IProvider<int>.Value { get; }"})},
		},
		{
			name:     "a C# qualifier spelled with a space names the member of the canonical qualifier",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{namespace + "#Renderer.IPair<string,int>.First", "int IPair<string, int>.First { get; }"})},
			files:    pairFiles,
		},
		{
			// The parser loses the second Draw behind the null-conditional assignment.
			name:     "a C# head minting an overload that a file read in part may declare says so",
			language: "csharp",
			cards:    []string{resignCard(resignLeg{"Shop#Pen.Draw(int)", "public void Draw(string text)"})},
			files: map[string]string{"shop/Pen.cs": "namespace Shop;\n\npublic class Pen\n{\n    public string T = \"\";\n    public void Draw(int count) { }\n" +
				"    public void Set(Pen p) { p?.T = \"a\"; }\n    public void Draw(string text) { }\n}\n"},
			planGate: []findingKey{{"resign-unverified", "1-card1", SeverityInformational}},
			dispatch: []findingKey{{"resign-unverified", "1-card1", SeverityInformational}},
			detail:   []string{"shop/Pen.cs"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := copyGlyphChainFixture(t)
			applyEdits(t, root, wholeFiles(tc.files))
			var sections []plankit.Section
			if strings.Contains(strings.Join(tc.cards, ""), "**Rename:**") {
				sections = append(sections, renameMechanic)
			}
			_, plan := writeLanguagePlan(t, cmp.Or(tc.language, "go"), tc.cards, sections...)
			assertPlanGate(t, plan, root, tc.planGate)
			assertDispatch(t, plan, root, tc.dispatch)

			findings, err := ValidateFormat(plan, root)
			if err != nil {
				t.Fatalf("ValidateFormat(...) returned error: %v", err)
			}
			for _, finding := range findings {
				for _, detail := range tc.detail {
					if !strings.Contains(finding.Detail, detail) {
						t.Errorf("%s detail %q lacks %q", finding.Check, finding.Detail, detail)
					}
				}
			}
		})
	}

	t.Run("one member re-signed on two cards", func(t *testing.T) {
		t.Parallel()
		root := copyGlyphChainFixture(t)
		leg := resignLeg{"shapes#Func", "func Func(count int) int"}
		dir, plan := writeLanguagePlan(t, "go", []string{resignCard(leg), resignCard(leg)})
		before := []string{readCardFile(t, dir, 1, "card1"), readCardFile(t, dir, 2, "card2")}

		assertPlanGate(t, plan, root, nil)

		for n := 1; n <= 2; n++ {
			if got := readCardFile(t, dir, n, fmt.Sprintf("card%d", n)); got != before[n-1] {
				t.Errorf("ValidateFormat rewrote card %d:\nbefore: %s\nafter: %s", n, before[n-1], got)
			}
		}
	})
}

func TestGlyphChain_FuncNamedInterfaceMethod(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The interface method's name opens with "func", and it must still be told apart from a declared method.
	const member = "shapes#FuncNamed.funcLike"
	withFuncNamed := func(t *testing.T) string {
		t.Helper()
		root := copyGlyphChainFixture(t)
		source := "package shapes\n\ntype FuncNamed interface {\n\tfuncLike() int\n}\n"
		if err := os.WriteFile(filepath.Join(root, "shapes", "funcnamed.go"), []byte(source), 0o644); err != nil {
			t.Fatalf("WriteFile(funcnamed.go) failed: %v", err)
		}
		return root
	}

	t.Run("arrow", func(t *testing.T) {
		t.Parallel()
		_, plan := writeLanguagePlan(t, "go", []string{resignCard(resignLeg{member, "func (FuncNamed) funcLike(count int) int"})})
		assertPlanGate(t, plan, withFuncNamed(t), []findingKey{{"resign-interface-method", "1-card1", SeverityBlocking}})
	})

	t.Run("rename", func(t *testing.T) {
		t.Parallel()
		dir, plan := writeLanguagePlan(t, "go", []string{renameCard(member, "plan:shapes#FuncNamed.funcRenamed")}, renameMechanic)
		assertPlanGate(t, plan, withFuncNamed(t), nil)
		if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "plan:shapes#FuncNamed.funcRenamed") {
			t.Errorf("card 1 lacks the canonical handle: %s", got)
		}
	})
}

// partitionedCaller declares callers#PartUse once per build-constraint set.
// Only its linux declaration calls callees.Target.
var partitionedCaller = map[string]string{
	"callers/partuse_a.go": "//go:build linux\n\npackage callers\n\nimport \"example.com/glyphchain/callees\"\n\nfunc PartUse() int { return callees.Target() }\n",
	"callers/partuse_b.go": "//go:build !linux\n\npackage callers\n\nfunc PartUse() int { return 0 }\n",
}

// nestedImporter holds a nested package, nested/inner, and its user, nested/user, which imports it.
// A card that deletes nested/inner and a later card that edits nested/user make a delete-before-reference.
var nestedImporter = map[string]string{
	"nested/inner/inner.go": "package inner\n\nfunc Help() {}\n",
	"nested/user/user.go":   "package user\n\nimport \"example.com/glyphchain/nested/inner\"\n\nfunc Use() { inner.Help() }\n",
}

// skippedCaller is a Go file that calls callees.Target, written under a directory the reference scan skips.
const skippedCaller = "package caller\n\nimport \"example.com/glyphchain/callees\"\n\nfunc use() { callees.Target() }\n"

// TestGlyphChain_CallerCoverage pins caller-uncovered over the callees fixture.
// A deleted or re-signed member whose references no admissible card covers is reported per file.
// It blocks for a package-level member and is informational for a method.
// The plan gate reports it, and ValidateDispatch never does.
// The untagged tier's type loader always fails,
// so the rows pin that the gate then answers with the scan's findings and no error.
// One row fails the load at a slotted index's acquire instead, over an unusable gate.yaml.
// Another fails it at a slot wait past its bound, while another holder keeps the only slot.
// Both pin the same answer, with no wait record left.
// The slot-wait row also pins that the wait and the fallback to the scan are named as stages.
func TestGlyphChain_CallerCoverage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		resignHead = "func Target(count int) int"
		tests      = "callees/callees_external_test.go"
	)
	covers := []string{"callees/local.go", tests}

	cases := []struct {
		name string
		// language is the plan's language, go when empty.
		language string
		cards    []string
		sections []plankit.Section
		// files are extra Go files, by fixture-relative path, written into the fixture copy.
		files map[string]string
		// subject is the card that deletes or re-signs the member, 1-card1 when empty.
		subject string
		// unusableGate validates through a slotted index whose hub gate.yaml holds slots: 0, so the slot acquire fails.
		unusableGate bool
		// heldGate validates through a slotted index whose only slot another holder keeps past the index's slot-wait bound.
		heldGate bool
		// emptyLoad validates through a loader that returns no package and no error.
		emptyLoad bool
		// partScope validates the plan as one part of a split plan, which reports no caller-uncovered finding.
		partScope bool
		// want lists "<severity> <file>" for every caller-uncovered finding, sorted.
		want []string
		// wantDeleteOrder lists "<severity> <location>" for every delete-before-reference finding, sorted.
		// A blocking finding's location is "<file>:<line>"; an informational one's is "<file> at line <n>".
		wantDeleteOrder []string
	}{
		{
			name:  "delete with no covers",
			cards: []string{deleteCard("callees#Target")},
			want:  []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:         "a gate slot that cannot be acquired leaves the slotted load to the scan",
			cards:        []string{deleteCard("callees#Target")},
			unusableGate: true,
			want:         []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:     "a gate slot held past the slot-wait bound leaves the slotted load to the scan",
			cards:    []string{deleteCard("callees#Target")},
			heldGate: true,
			want:     []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:      "a type load that returns no type information leaves the plan to the scan and says so",
			cards:     []string{deleteCard("callees#Target")},
			emptyLoad: true,
			want:      []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:  "delete of a member listed twice",
			cards: []string{deleteCard("callees#Target", "callees#Target")},
			want:  []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:  "delete with the covers on its own card",
			cards: []string{deleteWithEdit([]string{"callees#Target"}, append(slices.Clone(covers), "callers#UseTarget"))},
		},
		{
			name:  "delete with the covers on an earlier card",
			cards: []string{editCard(append(slices.Clone(covers), "callers#")...), deleteCard("callees#Target")},
		},
		{
			name:    "re-sign with the covers only on an earlier card",
			cards:   []string{editCard(append(slices.Clone(covers), "callers#")...), editWithResign("callees#Target", resignHead)},
			subject: "2-card2",
			want:    []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:      "re-sign with an uncovered caller under a part scope reports no caller-uncovered",
			cards:     []string{editCard(append(slices.Clone(covers), "callers#")...), editWithResign("callees#Target", resignHead)},
			subject:   "2-card2",
			partScope: true,
		},
		{
			name:            "delete with a later card editing a caller keeps delete-before-reference under a part scope",
			cards:           []string{deleteCard("callees#Target"), editCard("callers/callers.go")},
			partScope:       true,
			wantDeleteOrder: []string{"blocking callers/callers.go:6"},
		},
		{
			name:  "re-sign with the covers on its own card",
			cards: []string{editWithResign("callees#Target", resignHead, append(slices.Clone(covers), "callers#UseTarget")...)},
		},
		{
			name:  "callers under directories the go tool ignores are not seen",
			cards: []string{deleteWithEdit([]string{"callees#Target"}, append(slices.Clone(covers), "callers#UseTarget"))},
			files: map[string]string{
				"testdata/caller.go":      skippedCaller,
				"vendor/caller.go":        skippedCaller,
				".hidden/caller.go":       skippedCaller,
				"_ignored/caller.go":      skippedCaller,
				"callers/testdata/use.go": skippedCaller,
			},
		},
		{
			name:  "delete of a member called in its own file",
			cards: []string{deleteCard("callees#Helper")},
			want:  []string{"blocking callees/callees.go"},
		},
		{
			name:  "delete of a member with its caller on the same card",
			cards: []string{deleteWithEdit([]string{"callees#Helper"}, []string{"callees#UsesHelper"})},
		},
		{
			name:  "delete of a method collapses its name matches into one informational finding",
			cards: []string{deleteCard("callees#Thing.Method")},
			files: map[string]string{
				"callers/more.go": "package callers\n\nimport \"example.com/glyphchain/callees\"\n\nfunc more(t callees.Thing) int { return t.Method() }\n",
			},
			want: []string{"informational callers/callers.go, callers/more.go"},
		},
		{
			name:  "a selector on an imported package that declares the same name is no method match",
			cards: []string{deleteCard("callees#Thing.Method")},
			files: map[string]string{
				"other/method.go":     "package other\n\nfunc Method() int { return 0 }\n",
				"callers/useother.go": "package callers\n\nimport \"example.com/glyphchain/other\"\n\nfunc useOther() int { return other.Method() }\n",
			},
			want: []string{"informational callers/callers.go"},
		},
		{
			name:  "an import binds its last path element without a major-version suffix",
			cards: []string{deleteCard("callees#Thing.Method")},
			files: map[string]string{
				"callers/usev2.go": "package callers\n\nimport \"example.com/other/v2\"\n\nfunc useV2() int { return other.Method() }\n",
			},
			want: []string{"informational callers/callers.go"},
		},
		{
			name:  "an import of a subject's package binds its package clause",
			cards: []string{deleteCard("dirname#DirDiffers")},
			files: map[string]string{
				"callers/clause.go": "package callers\n\nimport \"example.com/glyphchain/dirname\"\n\nfunc clause() { clausename.DirDiffers() }\n",
			},
			want: []string{"blocking callers/clause.go"},
		},
		{
			name:  "an aliased importer is a blocking caller",
			cards: []string{coveredTargetCard(covers)},
			files: map[string]string{
				"callers/aliased.go": aliasedImporter,
			},
			want: []string{"blocking callers/aliased.go"},
		},
		{
			name:  "a dot importer is a blocking caller",
			cards: []string{coveredTargetCard(covers)},
			files: map[string]string{
				"dotted/dotted.go": dotImporter,
			},
			want: []string{"blocking dotted/dotted.go"},
		},
		{
			name:  "a nested module's file calling a root member is a blocking caller",
			cards: []string{coveredTargetCard(covers)},
			files: map[string]string{
				"nested/go.mod": nestedModuleFile,
				"nested/use.go": "package nested\n\nimport \"example.com/glyphchain/callees\"\n\nfunc use() int { return callees.Target() }\n",
			},
			want: []string{"blocking nested/use.go"},
		},
		{
			name:  "a nested module's method call folds into the informational finding",
			cards: []string{deleteCard("callees#Thing.Method")},
			files: map[string]string{
				"nested/go.mod": nestedModuleFile,
				"nested/use.go": "package nested\n\nimport \"example.com/glyphchain/callees\"\n\nfunc use(t callees.Thing) int { return t.Method() }\n",
			},
			want: []string{"informational callers/callers.go, nested/use.go"},
		},
		{
			name:  "a member declared in a nested module is found by that module's import path",
			cards: []string{deleteCard("nested/lib#Func")},
			files: map[string]string{
				"nested/go.mod":     nestedModuleFile,
				"nested/lib/lib.go": "package lib\n\nfunc Func() int { return 1 }\n",
				"callers/nested.go": "package callers\n\nimport \"example.com/nested/lib\"\n\nfunc nested() int { return lib.Func() }\n",
			},
			want: []string{"blocking callers/nested.go"},
		},
		{
			name:  "delete of a member partitioned by build constraints is a subject through its declarations",
			cards: []string{deleteCard("parted#Gone")},
			files: map[string]string{
				"parted/a.go":          "//go:build linux\n\npackage parted\n\nfunc Gone() {}\n",
				"parted/b.go":          "//go:build !linux\n\npackage parted\n\nfunc Gone() {}\n",
				"callers/useparted.go": "package callers\n\nimport \"example.com/glyphchain/parted\"\n\nfunc useParted() { parted.Gone() }\n",
			},
			want: []string{"blocking callers/useparted.go"},
		},
		{
			name:  "a member partitioned by build constraints covers the callers its declarations span",
			cards: []string{deleteWithEdit([]string{"callees#Target"}, append(slices.Clone(covers), "callers#UseTarget", "callers#PartUse"))},
			files: partitionedCaller,
		},
		{
			name:            "a later card editing a member partitioned by build constraints leaves its callers to delete-before-reference",
			cards:           []string{coveredTargetCard(covers), editCard("callers#PartUse")},
			files:           partitionedCaller,
			wantDeleteOrder: []string{"blocking callers/partuse_a.go:7"},
		},
		{
			name:     "rename is not a subject",
			cards:    []string{renameCard("callees#Target", "plan:callees#Moved")},
			sections: []plankit.Section{renameMechanic},
		},
		{
			name:  "delete of a file is not a subject",
			cards: []string{deleteCard("callees/callees.go")},
		},
		{
			name:  "delete of a package is not a subject",
			cards: []string{deleteCard("callees#")},
		},
		{
			name:            "delete with a later card editing a caller is delete-before-reference's alone",
			cards:           []string{deleteCard("callees#Target"), editCard("callers/callers.go")},
			want:            []string{"blocking callees/callees_external_test.go", "blocking callees/local.go"},
			wantDeleteOrder: []string{"blocking callers/callers.go:6"},
		},
		{
			name:  "re-sign with a later card editing a caller",
			cards: []string{editWithResign("callees#Target", resignHead), editCard("callers/callers.go")},
			want:  []string{"blocking callees/callees_external_test.go", "blocking callees/local.go", "blocking callers/callers.go"},
		},
		{
			name:            "delete of a method with a later card editing its caller is one informational delete-before-reference",
			cards:           []string{deleteCard("callees#Thing.Method"), editCard("callers/callers.go")},
			wantDeleteOrder: []string{"informational callers/callers.go at line 9"},
		},
		{
			name:  "a reference inside a later card's code that the deleting card's own Edit covers is not reported",
			cards: []string{coveredTargetCard(covers), editCard("callers#UseTarget")},
		},
		{
			name:  "a deleted package's import is searched in Go regions alone",
			cards: []string{deleteCard("other#"), editCard("callees/callees.go", "docs/notes.md")},
			files: map[string]string{
				"docs/notes.md": "The package \"example.com/glyphchain/other\" is going away.\n",
			},
			wantDeleteOrder: []string{"blocking callees/callees.go:5"},
		},
		{
			name:            "a deleted package's import in a later card's Go file is reported under go",
			cards:           []string{deleteCard("nested/inner#"), editCard("nested/user/user.go")},
			files:           nestedImporter,
			wantDeleteOrder: []string{"blocking nested/user/user.go:3"},
		},
		{
			name:            "a deleted package's import in a later card's Go file is read under csharp",
			language:        "csharp",
			cards:           []string{deleteCard("nested/inner#"), editCard("nested/user/user.go")},
			files:           nestedImporter,
			wantDeleteOrder: []string{"blocking nested/user/user.go:3"},
		},
		{
			name:     "a deleted C# member beside Go code naming its identifier reports no caller-uncovered under csharp",
			language: "csharp",
			cards:    []string{deleteCard("Glyphchain.Sharp#Renderer.Title")},
			files: map[string]string{
				"callers/title.go": "package callers\n\nfunc title(t struct{ Title string }) string { return t.Title }\n",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := copyGlyphChainFixture(t)
			applyEdits(t, root, wholeFiles(tc.files))
			_, plan := writeLanguagePlan(t, cmp.Or(tc.language, "go"), tc.cards, tc.sections...)
			if tc.partScope {
				plan.Part = &planparser.PartScope{Name: "p"}
			}

			findings, err := ValidateFormat(plan, root)
			if tc.unusableGate {
				waitDir := t.TempDir()
				findings, err = NewSlottedIndex(fabricengine.NewReferenceRule(), unusableGatePool(t), waitDir, nil, nil).ValidateFormat(plan, root, nil)
				if waits, readErr := gateslot.ReadWaits(waitDir); readErr != nil || len(waits) != 0 {
					t.Errorf("ReadWaits after the failed acquire = (%+v, %v); want no records", waits, readErr)
				}
			}
			if tc.heldGate {
				waitDir := t.TempDir()
				var stages []string
				loader := goListLoader{
					timeout:  time.Minute,
					slots:    heldGatePool(t, root),
					waitDir:  waitDir,
					slotWait: func() time.Duration { return 20 * time.Millisecond },
					progress: func(stage string) { stages = append(stages, stage) },
				}
				findings, err = index{matcher: fabricengine.NewReferenceRule(), loader: loader}.ValidateFormat(plan, root, nil)
				if want := "caller-uncovered type load: waiting up to 20ms for a gate slot"; !slices.Contains(stages, want) {
					t.Errorf("stages = %q; want one naming the slot wait, %q", stages, want)
				}
				fallback := "caller-uncovered and delete-before-reference checks by import-path scan, the type load having failed: no gate slot held within 20ms"
				if !slices.ContainsFunc(stages, func(stage string) bool { return strings.HasPrefix(stage, fallback) }) {
					t.Errorf("stages = %q; want one opening with %q", stages, fallback)
				}
				if waits, readErr := gateslot.ReadWaits(waitDir); readErr != nil || len(waits) != 0 {
					t.Errorf("ReadWaits after the bounded wait = (%+v, %v); want no records", waits, readErr)
				}
			}
			if tc.emptyLoad {
				findings, err = index{matcher: fabricengine.NewReferenceRule(), loader: noPackagesLoader{}}.ValidateFormat(plan, root, nil)
			}
			if err != nil {
				t.Fatalf("ValidateFormat(...) returned error: %v", err)
			}
			var got, scanOnly []string
			for _, f := range findings {
				switch f.Check {
				case "reference-scan-only":
					scanOnly = append(scanOnly, string(f.Severity))
					if tc.heldGate && !strings.Contains(f.Detail, "no gate slot held within 20ms") {
						t.Errorf("reference-scan-only detail = %q; want it to name the slot wait that ran out", f.Detail)
					}
				case "caller-uncovered":
					if want := cmp.Or(tc.subject, "1-card1"); f.Card != want {
						t.Errorf("caller-uncovered attributed to %q; want the subject's card %s", f.Card, want)
					}
					named := coverageFileOf(f.Detail)
					got = append(got, fmt.Sprintf("%s %s", f.Severity, named))
					namesTestFile := slices.ContainsFunc(strings.Split(named, ", "), func(file string) bool { return strings.HasSuffix(file, "_test.go") })
					if offersFile := strings.Contains(f.Detail, "list the file"); offersFile == namesTestFile {
						t.Errorf("caller-uncovered detail %q offers the file = %v with a test file named = %v; want them to differ", f.Detail, offersFile, namesTestFile)
					}
				}
			}
			var wantScanOnly []string
			if tc.unusableGate || tc.heldGate || tc.emptyLoad {
				wantScanOnly = []string{"informational"}
			}
			if !slices.Equal(scanOnly, wantScanOnly) {
				t.Errorf("reference-scan-only severities = %q; want %q", scanOnly, wantScanOnly)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Errorf("caller-uncovered findings = %q; want %q", got, tc.want)
			}
			if sites := deleteOrderSites(findings); !slices.Equal(sites, tc.wantDeleteOrder) {
				t.Errorf("delete-before-reference sites = %q; want %q", sites, tc.wantDeleteOrder)
			}

			dispatch, err := ValidateDispatch(plan, root, nil, nil)
			if err != nil {
				t.Fatalf("ValidateDispatch(...) returned error: %v", err)
			}
			for _, f := range dispatch {
				if f.Check == "caller-uncovered" {
					t.Errorf("ValidateDispatch reported %+v; want the plan-gate pass skipped", f)
				}
			}
		})
	}
}

// noPackagesLoader is a types loader whose load succeeds and returns no package.
type noPackagesLoader struct{}

func (noPackagesLoader) load(string, []string) ([]*packages.Package, error) {
	return nil, nil
}

// unusableGatePool returns a gate-slot pool whose limits come from a hub gate.yaml holding slots: 0,
// so every acquire fails without spawning.
func unusableGatePool(t *testing.T) *gateslot.Pool {
	t.Helper()
	boardDir := t.TempDir()
	config := configengine.ConfigFile(boardDir, "gate")
	if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, []byte("slots: 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &gateslot.Pool{
		Dir: filepath.Join(t.TempDir(), "gate"),
		Limits: func() (gateslot.Limits, error) {
			cfg, err := gateslot.LoadConfig(configengine.Dirs{Board: boardDir})
			return cfg.Limits(), err
		},
	}
}

// heldGatePool returns a one-slot gate pool whose slot a test holder keeps for root until the test ends.
func heldGatePool(t *testing.T, root string) *gateslot.Pool {
	t.Helper()
	pool := &gateslot.Pool{
		Dir:    t.TempDir(),
		Limits: func() (gateslot.Limits, error) { return gateslot.Limits{Slots: 1, Tier0Parallel: 1}, nil },
		Poll:   5 * time.Millisecond,
	}
	held, err := pool.Acquire(context.Background(), gateslot.Holder{Worktree: root, Site: "test holder"})
	if err != nil {
		t.Fatalf("Acquire(...) returned error: %v", err)
	}
	t.Cleanup(func() {
		if err := held.Release(); err != nil {
			t.Errorf("Release() returned error: %v", err)
		}
	})
	return pool
}
