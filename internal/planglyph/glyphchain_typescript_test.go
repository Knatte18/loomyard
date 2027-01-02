// glyphchain_typescript_test.go drives typescript plans over a TypeScript fixture through the glyph chain:
// resolve, both plan gates, the done-checks, drift detection and the scope guard.

package planglyph

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

// cartFile is the fixture file that declares the Cart class and the total function.
const cartFile = "src/shop/cart.ts"

// viewFile is a file the rows on owners and merged declarations write into the fixture copy, holding viewSource.
const viewFile = "src/shop/view.ts"

// viewSource declares owners whose members have a glyph and owners whose members have none, and an overloaded function.
const viewSource = `export type Props = { size: number };

export const api = { get(): void {} };

export interface View {
  id: string;
}

declare global {
  interface Window {
    shop: string;
  }
}

export function pick(id: string): string;
export function pick(id: number): string;
export function pick(id: unknown): string {
  return String(id);
}
`

func TestGlyphChain_TypeScript(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	notFound := []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}}
	withoutGlyph := []findingKey{{"create-member-without-glyph", "1-card1", SeverityBlocking}}
	view := map[string]string{viewFile: viewSource}

	t.Run("gates and done-checks", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			cards    []string
			sections []plankit.Section
			// files are written into the fixture copy before the plan is checked.
			files        map[string]string
			planFindings []findingKey
			dispatch     []findingKey
			// canonical is the handle card 1's file must hold once the plan gate has canonicalized it, when set.
			canonical string
			// build is the code change the cards describe, applied to the fixture copy after both gates.
			build []codeEdit
			// doneChecks is the exact finding set DoneChecks reports over every card once build is applied.
			// DoneChecks runs when either field is set.
			doneChecks []findingKey
		}{
			{
				name:  "a class member, a class and a file function resolve found",
				cards: []string{editCard(cartFile+"#Cart.add", cartFile+"#Cart", cartFile+"#total")},
			},
			{
				name:  "a file resolves found as a path and as a self glyph",
				cards: []string{editCard(cartFile, "src/shop/price.ts#")},
			},
			{
				name:         "a member its class does not declare is glyph-not-found at both gates",
				cards:        []string{editCard(cartFile + "#Cart.missing")},
				planFindings: notFound,
				dispatch:     notFound,
			},
			{
				name:      "a Create handle of a method canonicalizes to a method of its class and passes its done-check once built",
				cards:     []string{createCard(&createLeg{draft: "plan:" + cartFile + "#Cart.draft", head: "remove(item: string): void"})},
				canonical: "plan:" + cartFile + "#Cart.remove",
				build: []codeEdit{replaceText(cartFile, "  count(): number {",
					"  remove(item: string): void {\n    this.items = this.items.filter((kept) => kept !== item);\n  }\n\n  count(): number {")},
			},
			{
				name:         "a Create handle body the TypeScript alphabet rejects is handle-name-failed",
				cards:        []string{createCard(&createLeg{draft: "plan:" + cartFile + "#Cart.remove(string)", head: "remove(item: string): void"})},
				planFindings: []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
			},
			{
				name:         "a Create of a member of a type alias is refused, since it never resolves",
				cards:        []string{createCard(&createLeg{draft: "plan:" + viewFile + "#Props.title", head: "title: string"})},
				files:        view,
				planFindings: withoutGlyph,
				dispatch:     withoutGlyph,
			},
			{
				name:         "a Create of a member of an object literal is refused, since it never resolves",
				cards:        []string{createCard(&createLeg{draft: "plan:" + viewFile + "#api.post", head: "post(): void"})},
				files:        view,
				planFindings: withoutGlyph,
				dispatch:     withoutGlyph,
			},
			{
				name:         "a Create of a member of an interface in a declare global block is refused, since it never resolves",
				cards:        []string{createCard(&createLeg{draft: "plan:" + viewFile + "#Window.lang", head: "lang: string"})},
				files:        view,
				planFindings: withoutGlyph,
				dispatch:     withoutGlyph,
			},
			{
				name: "a Create of a member of a type alias another card creates is refused",
				cards: []string{
					createCard(&createLeg{draft: "plan:" + cartFile + "#Line.price", head: "price: number"}),
					createCard(&createLeg{draft: "plan:" + cartFile + "#Line", head: "export type Line = { price: number }"}),
				},
				planFindings: withoutGlyph,
				dispatch:     withoutGlyph,
			},
			{
				name: "a Create of a member of a class another card creates passes its done-check once built",
				cards: []string{
					createCard(&createLeg{draft: "plan:" + cartFile + "#Basket.add", head: "add(item: string): void"}),
					createCard(&createLeg{draft: "plan:" + cartFile + "#Basket", head: "export class Basket"}),
				},
				build: []codeEdit{appendText(cartFile, "\nexport class Basket {\n  add(item: string): void {}\n}\n")},
			},
			{
				name:  "a Create of a member of an interface passes its done-check once built",
				cards: []string{createCard(&createLeg{draft: "plan:" + viewFile + "#View.title", head: "title: string"})},
				files: view,
				build: []codeEdit{replaceText(viewFile, "  id: string;", "  id: string;\n  title: string;")},
			},
			{
				name:      "an overloaded function renames to the canonical handle",
				cards:     []string{renameCard(viewFile+"#pick", "plan:"+viewFile+"#choose")},
				sections:  []plankit.Section{renameMechanic},
				files:     view,
				canonical: "plan:" + viewFile + "#choose",
			},
			{
				name:      "a method renames to the canonical handle in its class and passes its done-check once renamed",
				cards:     []string{renameCard(cartFile+"#Cart.add", "plan:"+cartFile+"#Cart.put")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:" + cartFile + "#Cart.put",
				build:     []codeEdit{replaceText(cartFile, "add(item: string): void {", "put(item: string): void {")},
			},
			{
				name:      "a method whose name ends in $ renames",
				cards:     []string{renameCard(cartFile+"#Cart.items$", "plan:"+cartFile+"#Cart.entries$")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:" + cartFile + "#Cart.entries$",
			},
			{
				name:      "a decorated method whose decorator holds its name renames the method",
				cards:     []string{renameCard(cartFile+"#Cart.clear", "plan:"+cartFile+"#Cart.empty")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:" + cartFile + "#Cart.empty",
			},
			{
				name:      "a class and its method rename together and pass their done-checks once renamed",
				cards:     []string{renamesCard([2]string{cartFile + "#Cart", "plan:" + cartFile + "#Basket"}, [2]string{cartFile + "#Cart.add", "plan:" + cartFile + "#Basket.put"})},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:" + cartFile + "#Basket.put",
				build: []codeEdit{
					replaceText(cartFile, "export class Cart {", "export class Basket {"),
					replaceText(cartFile, "add(item: string): void {", "put(item: string): void {"),
				},
			},
			{
				name:       "a file function still declared is delete-not-done",
				cards:      []string{deleteCard(cartFile + "#total")},
				doneChecks: []findingKey{{"delete-not-done", "1-card1", SeverityBlocking}},
			},
			{
				name:  "a method re-signed with an arrow validates clean",
				cards: []string{resignCard(resignLeg{cartFile + "#Cart.add", "add(item: string, count: number): void"})},
			},
			{
				name:         "a method re-signed with a head that renames it is resign-head-mismatch at both gates",
				cards:        []string{resignCard(resignLeg{cartFile + "#Cart.add", "put(item: string): void"})},
				planFindings: []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				root := copyChainFixture(t, "typescriptchain")
				applyEdits(t, root, wholeFiles(tt.files))
				dir, plan := writeLanguagePlan(t, "typescript", tt.cards, tt.sections...)
				assertPlanGate(t, plan, root, tt.planFindings)
				assertDispatch(t, plan, root, tt.dispatch)
				if tt.canonical != "" {
					if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "`"+tt.canonical+"`") {
						t.Errorf("card 1 lacks the canonical handle %q: %s", tt.canonical, got)
					}
				}
				if tt.build == nil && tt.doneChecks == nil {
					return
				}
				applyEdits(t, root, tt.build)
				canonical, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
				if err != nil {
					t.Fatalf("ParsePlan(%q) after canonicalization returned error: %v", dir, err)
				}
				findings, err := DoneChecks(canonical, canonical.Cards, root)
				if err != nil {
					t.Fatalf("DoneChecks(...) returned error: %v", err)
				}
				want := tt.doneChecks
				if want == nil {
					want = []findingKey{}
				}
				if got := sortedKeys(findings); !slices.Equal(got, want) {
					t.Errorf("DoneChecks findings = %+v; want %+v", got, want)
				}
			})
		}
	})

	t.Run("drift", func(t *testing.T) {
		t.Parallel()
		root := copyChainFixture(t, "typescriptchain")
		applyEdits(t, root, []codeEdit{replaceText(cartFile, "add(item: string): void {", "put(item: string): void {")})
		dir, plan := writeLanguagePlan(t, "typescript", []string{editCard(cartFile + "#Cart.add")})
		delta := quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{
			From: quarry.Symbol{ID: cartFile + "#Cart.add", File: cartFile},
			To:   quarry.Symbol{ID: cartFile + "#Cart.put", File: cartFile},
		}}}
		findings, err := DetectDrift(plan, plan, dir, root, quarry.GitDeltaAnswer{DeltaAnswer: delta}, nil, "deadbeef", driftTestTimestamp)
		if err != nil {
			t.Fatalf("DetectDrift(...) returned error: %v", err)
		}
		if got := sortedKeys(findings); len(got) != 0 {
			t.Errorf("DetectDrift findings = %+v; want none", got)
		}
		if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "`"+cartFile+"#Cart.put`") {
			t.Errorf("card 1 = %q; want it rewritten to `%s#Cart.put`", got, cartFile)
		}
	})

	t.Run("scope guard", func(t *testing.T) {
		t.Parallel()
		created := quarry.Symbol{ID: cartFile + "#Cart.remove", File: cartFile}
		tests := []struct {
			name    string
			targets []string
			// want is the files of the scope-outside-plan findings, nil when the targets cover the created symbol.
			want []string
		}{
			{name: "the method's own glyph covers it", targets: []string{cartFile + "#Cart.remove"}},
			{name: "its file path covers it", targets: []string{cartFile}},
			{name: "its file self glyph covers it", targets: []string{cartFile + "#"}},
			{name: "its directory self glyph covers it", targets: []string{"src/shop#"}},
			{name: "another member of its file does not cover it", targets: []string{cartFile + "#total"}, want: []string{cartFile}},
			{name: "another file does not cover it", targets: []string{"src/shop/price.ts#"}, want: []string{cartFile}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				delta := quarry.GitDeltaAnswer{DeltaAnswer: quarry.DeltaAnswer{Created: []quarry.Symbol{created}}}
				cards := []planparser.Card{{Number: 1, Slug: "one", Targets: tt.targets}}
				var got []string
				for _, f := range ScopeGuard(&planparser.Plan{Language: "typescript"}, cards, delta) {
					if f.Check != "scope-outside-plan" || f.Severity != SeverityInformational {
						t.Errorf("finding = %+v; want an informational scope-outside-plan", f)
					}
					got = append(got, f.File)
				}
				if !slices.Equal(got, tt.want) {
					t.Errorf("ScopeGuard files = %v; want %v", got, tt.want)
				}
			})
		}
	})
}
