// glyphchain_rust_test.go drives rust plans over a Rust fixture through the glyph chain:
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

// rustCartFile is the fixture file that declares the Cart struct and its impl blocks.
// It also declares the total function and the cart_of macro.
const rustCartFile = "src/shop/cart.rs"

func TestGlyphChain_Rust(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	notFound := []findingKey{{"glyph-not-found", "1-card1", SeverityBlocking}}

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
				name: "an impl method, a trait impl method, a struct, a function and a macro resolve found",
				cards: []string{editCard(rustCartFile+"#Cart.add", rustCartFile+"#Cart.Display.fmt", rustCartFile+"#Cart",
					rustCartFile+"#total", rustCartFile+"#cart_of!")},
			},
			{
				name:  "a file resolves found as a path and as a self glyph",
				cards: []string{editCard(rustCartFile, "src/shop/price.rs#")},
			},
			{
				name:         "a method no impl block of its type declares is glyph-not-found at both gates",
				cards:        []string{editCard(rustCartFile + "#Cart.missing")},
				planFindings: notFound,
				dispatch:     notFound,
			},
			{
				name:         "a method no generic trait impl declares is glyph-not-found at both gates",
				cards:        []string{editCard("src/money.rs#Money.From<u64>.missing", "src/money.rs#Money.From<u16>.from")},
				files:        map[string]string{"src/money.rs": "pub struct Money(u64);\n\nimpl From<u64> for Money {\n    fn from(cents: u64) -> Self {\n        Money(cents)\n    }\n}\n"},
				planFindings: []findingKey{notFound[0], notFound[0]},
				dispatch:     []findingKey{notFound[0], notFound[0]},
			},
			{
				name:      "a Create handle of a method canonicalizes to a method of its type and passes its done-check once built",
				cards:     []string{createCard(&createLeg{draft: "plan:" + rustCartFile + "#Cart.draft", head: "pub fn remove(&mut self, item: &str)"})},
				canonical: "plan:" + rustCartFile + "#Cart.remove",
				build: []codeEdit{replaceText(rustCartFile, "    pub fn count(&self) -> usize {",
					"    pub fn remove(&mut self, item: &str) {\n        self.items.retain(|kept| kept != item);\n    }\n\n    pub fn count(&self) -> usize {")},
			},
			{
				name:  "a function declared once per cfg attribute resolves as one declaration",
				cards: []string{editCard("src/os.rs#home")},
				files: map[string]string{"src/os.rs": "#[cfg(unix)]\nfn home() -> u32 {\n    1\n}\n\n#[inline]\n#[cfg(not(unix))]\nfn home() -> u32 {\n    2\n}\n"},
			},
			{
				name:         "a function declared twice with one cfg attribute is glyph-ambiguous",
				cards:        []string{editCard("src/os.rs#home")},
				files:        map[string]string{"src/os.rs": "#[cfg(unix)]\nfn home() -> u32 {\n    1\n}\n\n#[cfg_attr(unix, inline)]\nfn home() -> u32 {\n    2\n}\n"},
				planFindings: []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"glyph-ambiguous", "1-card1", SeverityBlocking}},
			},
			{
				name:      "a Create of a function written once per cfg attribute passes its done-check",
				cards:     []string{createCard(&createLeg{draft: "plan:" + rustCartFile + "#draft", head: "pub fn home() -> u32"})},
				canonical: "plan:" + rustCartFile + "#home",
				build:     []codeEdit{appendText(rustCartFile, "\n#[cfg(unix)]\npub fn home() -> u32 {\n    1\n}\n\n#[cfg(not(unix))]\npub fn home() -> u32 {\n    2\n}\n")},
			},
			{
				name:         "a Create handle body the Rust alphabet rejects is handle-name-failed",
				cards:        []string{createCard(&createLeg{draft: "plan:" + rustCartFile + "#Cart.remove()", head: "pub fn remove(&mut self, item: &str)"})},
				planFindings: []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"handle-name-failed", "1-card1", SeverityBlocking}},
			},
			{
				name:      "a method renames to the canonical handle on its type and passes its done-check once renamed",
				cards:     []string{renameCard(rustCartFile+"#Cart.add", "plan:"+rustCartFile+"#Cart.put")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:" + rustCartFile + "#Cart.put",
				build:     []codeEdit{replaceText(rustCartFile, "pub fn add(&mut self, item: &str) {", "pub fn put(&mut self, item: &str) {")},
			},
			{
				name:      "a method whose attribute holds its name renames the method",
				cards:     []string{renameCard(rustCartFile+"#Cart.clear", "plan:"+rustCartFile+"#Cart.empty")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:" + rustCartFile + "#Cart.empty",
			},
			{
				name: "a method in another file than its type renames under the type's new name",
				cards: []string{renamesCard(
					[2]string{rustCartFile + "#Cart", "plan:" + rustCartFile + "#Basket"},
					[2]string{"src/shop/extra.rs#Cart.drain", "plan:src/shop/extra.rs#Basket.empty_out"},
				)},
				sections:  []plankit.Section{renameMechanic},
				files:     map[string]string{"src/shop/extra.rs": "use super::cart::Cart;\n\nimpl Cart {\n    pub fn drain(&mut self) {}\n}\n"},
				canonical: "plan:src/shop/extra.rs#Basket.empty_out",
			},
			{
				name: "a method of a type its own file declares keeps that name when another file's namesake is renamed",
				cards: []string{renamesCard(
					[2]string{"src/a.rs#Config", "plan:src/a.rs#Settings"},
					[2]string{"src/b.rs#Config.load", "plan:src/b.rs#Config.fetch"},
				)},
				sections: []plankit.Section{renameMechanic},
				files: map[string]string{
					"src/a.rs": "pub struct Config;\n",
					"src/b.rs": "pub struct Config;\n\nimpl Config {\n    pub fn load(&self) {}\n}\n",
				},
				canonical: "plan:src/b.rs#Config.fetch",
			},
			{
				name:      "a macro renames to the canonical handle and passes its done-check once renamed",
				cards:     []string{renameCard(rustCartFile+"#cart_of!", "plan:"+rustCartFile+"#basket_of!")},
				sections:  []plankit.Section{renameMechanic},
				canonical: "plan:" + rustCartFile + "#basket_of!",
				build:     []codeEdit{replaceText(rustCartFile, "macro_rules! cart_of {", "macro_rules! basket_of {")},
			},
			{
				name:       "a function still declared is delete-not-done",
				cards:      []string{deleteCard(rustCartFile + "#total")},
				doneChecks: []findingKey{{"delete-not-done", "1-card1", SeverityBlocking}},
			},
			{
				name:  "a method re-signed with an arrow validates clean",
				cards: []string{resignCard(resignLeg{rustCartFile + "#Cart.add", "pub fn add(&mut self, item: &str, count: usize)"})},
			},
			{
				name:         "a method re-signed with a head that renames it is resign-head-mismatch at both gates",
				cards:        []string{resignCard(resignLeg{rustCartFile + "#Cart.add", "pub fn put(&mut self, item: &str)"})},
				planFindings: []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}},
				dispatch:     []findingKey{{"resign-head-mismatch", "1-card1", SeverityBlocking}},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				root := copyChainFixture(t, "rustchain")
				applyEdits(t, root, wholeFiles(tt.files))
				dir, plan := writeLanguagePlan(t, "rust", tt.cards, tt.sections...)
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
		root := copyChainFixture(t, "rustchain")
		applyEdits(t, root, []codeEdit{replaceText(rustCartFile, "pub fn add(&mut self, item: &str) {", "pub fn put(&mut self, item: &str) {")})
		dir, plan := writeLanguagePlan(t, "rust", []string{editCard(rustCartFile + "#Cart.add")})
		delta := quarry.DeltaAnswer{Renamed: []quarry.RenamedPair{{
			From: quarry.Symbol{ID: rustCartFile + "#Cart.add", File: rustCartFile},
			To:   quarry.Symbol{ID: rustCartFile + "#Cart.put", File: rustCartFile},
		}}}
		findings, err := DetectDrift(plan, plan, dir, root, quarry.GitDeltaAnswer{DeltaAnswer: delta}, nil, "deadbeef", driftTestTimestamp)
		if err != nil {
			t.Fatalf("DetectDrift(...) returned error: %v", err)
		}
		if got := sortedKeys(findings); len(got) != 0 {
			t.Errorf("DetectDrift findings = %+v; want none", got)
		}
		if got := readCardFile(t, dir, 1, "card1"); !strings.Contains(got, "`"+rustCartFile+"#Cart.put`") {
			t.Errorf("card 1 = %q; want it rewritten to `%s#Cart.put`", got, rustCartFile)
		}
	})

	t.Run("scope guard", func(t *testing.T) {
		t.Parallel()
		created := quarry.Symbol{ID: rustCartFile + "#Cart.remove", File: rustCartFile}
		tests := []struct {
			name    string
			targets []string
			// want is the files of the scope-outside-plan findings, nil when the targets cover the created symbol.
			want []string
		}{
			{name: "the method's own glyph covers it", targets: []string{rustCartFile + "#Cart.remove"}},
			{name: "its file path covers it", targets: []string{rustCartFile}},
			{name: "its file self glyph covers it", targets: []string{rustCartFile + "#"}},
			{name: "its directory self glyph covers it", targets: []string{"src/shop#"}},
			{name: "another member of its file does not cover it", targets: []string{rustCartFile + "#total"}, want: []string{rustCartFile}},
			{name: "another file does not cover it", targets: []string{"src/shop/price.rs#"}, want: []string{rustCartFile}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				delta := quarry.GitDeltaAnswer{DeltaAnswer: quarry.DeltaAnswer{Created: []quarry.Symbol{created}}}
				cards := []planparser.Card{{Number: 1, Slug: "one", Targets: tt.targets}}
				var got []string
				for _, f := range ScopeGuard(&planparser.Plan{Language: "rust"}, cards, delta) {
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
