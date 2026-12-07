// scopekind_test.go covers the gate's kind registries and a language row the gate learns from a table it is handed.
// It also covers the words the vitest counter kind opens an invocation's {args} with.

package gatecli

import (
	"io"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestKindRegistries_CoverEveryDeclaredKind pins that the gate's kind registries cover every declared kind.
func TestKindRegistries_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.CounterKinds() {
		if _, ok := counterKinds[kind]; !ok {
			t.Errorf("counterKinds holds no entry for the counter kind %s; want one per declared kind", kind)
		}
	}
	for _, kind := range langtable.ScopeKinds() {
		if _, ok := scopeKinds[kind]; !ok {
			t.Errorf("scopeKinds holds no entry for the scope kind %s; want one per declared kind", kind)
		}
	}
	for _, kind := range langtable.RedFirstKinds() {
		if _, ok := redFirstKinds[kind]; !ok {
			t.Errorf("redFirstKinds holds no entry for the red-first kind %s; want one per declared kind", kind)
		}
	}
}

// TestStartInvocationResults_OpensTheArgsWithTheKindsWords pins the words a vitest tier puts before the call's own.
// A narrowed share of a vitest tier also passes with no test; a whole invocation never does.
func TestStartInvocationResults_OpensTheArgsWithTheKindsWords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const file = "/results/gate.xml"
	tests := []struct {
		name  string
		tier  gateslot.Tier
		share bool
		want  []string
	}{
		{
			"AWholeVitestInvocationAsksForItsJUnitFileBesideTheConsole", gateslot.Tier{Counter: counterVitest, Results: resultsJUnit}, false,
			[]string{"--reporter=default", "--reporter=junit", "--outputFile.junit=" + file, "-run", "X"},
		},
		{
			"AVitestShareAlsoPassesWithNoTest", gateslot.Tier{Counter: counterVitest, Results: resultsJUnit}, true,
			[]string{"--reporter=default", "--reporter=junit", "--outputFile.junit=" + file, "--passWithNoTests", "-run", "X"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			counter, err := newCounter(tt.tier.Counter, io.Discard)
			if err != nil {
				t.Fatalf("newCounter(%q) error = %v; want nil", tt.tier.Counter, err)
			}
			run := tierRun{tier: tt.tier, args: []string{"-run", "X"}, junitFile: file}
			results, got := startInvocationResults(run, counter, tt.share)
			results.discard()
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("startInvocationResults(%s, share %t) args = %q; want %q", tt.tier.Counter, tt.share, got, tt.want)
			}
		})
	}
}

// TestLanguageRow_AnExtraRowRunsAsItSays hands the gate a parsed table with an extra row.
// The row names the scope kind whole and the red-first kind none:
// its computed scope runs whole, and red-first leaves its tests unjudged.
func TestLanguageRow_AnExtraRowRunsAsItSays(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	table, err := langtable.Parse([]byte(`languages:
  - name: extra
    files:
      source_extensions: [.ex]
    gate:
      scope: whole
      red_first: none
      build_cache: none
      extras: none
`))
	if err != nil {
		t.Fatalf("langtable.Parse() error = %v; want nil", err)
	}
	cfg := gateslot.Config{Scoper: "extra", Languages: table}
	got, err := computeScope(t.Context(), cfg, nil, t.TempDir(), testRequest{stderr: io.Discard}, nil)
	if err != nil {
		t.Fatalf("computeScope() error = %v; want nil", err)
	}
	if want := (scope{form: scopeComputed, whole: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("computeScope() = %+v; want %+v", got, want)
	}
	if redFirstKinds[cfg.RedFirstMode()].run != nil {
		t.Errorf("the red-first kind of the extra row runs the changed tests; want it to leave them unjudged")
	}
	if cfg.GoExtras() {
		t.Errorf("Config{Scoper: extra}.GoExtras() = true; want false")
	}
}
