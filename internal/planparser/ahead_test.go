// ahead_test.go covers the ahead scope.
// It tests what AheadCreates reads from the dependencies' plans.
// It also tests that path-missing reads a path the scope creates as present.

package planparser_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestAheadCreates asserts the scope holds each created glyph, file and Go unit, and each Create declaration's head.
// It holds nothing a plan only edits or renames away.
func TestAheadCreates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	create := cardOfType(1, "create", planparser.CardTypeCreate, []string{"plan:internal/dep#Widget", "internal/dep/new.go#", "internal/dep#Helper"})
	create.Declarations = []planparser.CardDeclaration{{Handle: "plan:internal/dep#Widget", Decl: "type Widget struct{}"}}
	rename := cardOfType(2, "rename", planparser.CardTypeRename, nil)
	rename.TargetGroups[0].Pairs = []planparser.MovePair{{Old: "internal/dep#Old", New: "plan:internal/dep#Renamed"}}
	edit := cardOfType(3, "edit", planparser.CardTypeEdit, []string{"internal/other#Edited"})
	files := cardOfType(1, "files", planparser.CardTypeCreate, []string{"docs/new.md"})
	scope := planparser.AheadCreates([]*planparser.Plan{
		{Format: 5, Language: "go", Cards: []planparser.Card{create, rename, edit}},
		{Format: 5, Language: "none", Cards: []planparser.Card{files}},
	})

	if want := []string{"internal/dep#Helper", "internal/dep#Renamed", "internal/dep#Widget", "internal/dep/new.go#"}; !slices.Equal(scope.Refs, want) {
		t.Errorf("AheadCreates().Refs = %v; want %v", scope.Refs, want)
	}
	if want := []string{"docs/new.md", "internal/dep", "internal/dep/new.go"}; !slices.Equal(scope.Paths, want) {
		t.Errorf("AheadCreates().Paths = %v; want %v", scope.Paths, want)
	}

	var none *planparser.AheadScope
	for _, tt := range []struct {
		scope *planparser.AheadScope
		ref   string
		want  bool
	}{
		{scope, "internal/dep#Widget", true},
		{scope, "internal/dep/new.go#", true},
		{scope, "docs/new.md#", true},
		{scope, "internal/other#Edited", false},
		{scope, "internal/dep#Old", false},
		{none, "internal/dep#Widget", false},
	} {
		if got := tt.scope.Creates(tt.ref); got != tt.want {
			t.Errorf("Creates(%q) on scope %v = %v; want %v", tt.ref, tt.scope, got, tt.want)
		}
	}
	if none.CreatesPath("internal/dep/new.go") {
		t.Error("CreatesPath on a nil scope = true; want false")
	}

	for _, tt := range []struct {
		scope    *planparser.AheadScope
		ref      string
		wantHead string
		wantOK   bool
	}{
		{scope, "internal/dep#Widget", "type Widget struct{}", true},
		{scope, "internal/dep#Helper", "", false},
		{none, "internal/dep#Widget", "", false},
	} {
		if head, ok := tt.scope.Declaration(tt.ref); head != tt.wantHead || ok != tt.wantOK {
			t.Errorf("Declaration(%q) on scope %v = %q, %v; want %q, %v", tt.ref, tt.scope, head, ok, tt.wantHead, tt.wantOK)
		}
	}
}

// TestValidate_AheadScope asserts path-missing reads a path the ahead scope creates as present,
// and a reparse keeps the scope.
func TestValidate_AheadScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const created = "internal/dep/new.go"
	scope := &planparser.AheadScope{Paths: []string{created}}

	t.Run("a path the scope creates is present, and absent without the scope", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name  string
			ahead *planparser.AheadScope
			want  int
		}{
			{"scope creates the path", scope, 0},
			{"no scope", nil, 1},
		} {
			user := cardOfType(1, "user", planparser.CardTypeEdit, []string{created})
			plan := &planparser.Plan{Format: 5, Approved: true, Ahead: tt.ahead, Cards: []planparser.Card{user}}
			if got := countFor(planparser.Validate(plan, t.TempDir()), "path-missing"); got != tt.want {
				t.Errorf("%s: countFor(findings, path-missing) = %d; want %d", tt.name, got, tt.want)
			}
		}
	})

	t.Run("a reparsed plan keeps the scope", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		plankit.Write(t, dir, plankit.Plan{Cards: []plankit.Card{{
			Number: 1, Slug: "a", Groups: []plankit.Group{{Label: "Edit", Targets: []string{"pkg/a.go"}}}, ImpactSummary: "none",
		}}})
		plan, err := planparser.ParsePlan(dir)
		if err != nil {
			t.Fatalf("ParsePlan() = _, %v; want nil error", err)
		}
		plan.Ahead = scope
		reparsed, err := plan.Reparse()
		if err != nil {
			t.Fatalf("Reparse() = _, %v; want nil error", err)
		}
		if reparsed.Ahead != scope {
			t.Errorf("Reparse().Ahead = %v; want the receiver's scope %v", reparsed.Ahead, scope)
		}
	})
}
