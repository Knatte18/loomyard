// only_test.go covers the pure rules of --gate scopes and //lym:only narrowing:
// which flags a key's scope keeps, which marked tests a target names, and what a narrowed call says.
// It needs no process and no hub.

package gatecli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWithGateScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	cfg := gateslot.Config{Gates: map[string]gateslot.GateKey{
		"card":     {Scope: "card"},
		"all":      {Scope: "all"},
		"diff":     {Scope: "diff"},
		"own":      {Scope: gateslot.ScopeOwn},
		"upkeep":   {Scope: gateslot.ScopeMarked},
		"unscoped": {},
	}}
	tests := []struct {
		name     string
		request  testRequest
		want     testRequest
		wantMark bool
	}{
		{name: "NoKeyIsUnchanged", request: testRequest{cards: []string{"1"}}, want: testRequest{cards: []string{"1"}}},
		{name: "CardKeepsTheCardIds", request: testRequest{gate: "card", cards: []string{"1"}}, want: testRequest{gate: "card", cards: []string{"1"}}},
		{name: "AllIsTheAllFormAndDropsCards", request: testRequest{gate: "all", cards: []string{"1"}}, want: testRequest{gate: "all", all: true}},
		{name: "AllUnderDiffStaysComputed", request: testRequest{gate: "all", diff: true, cards: []string{"1"}}, want: testRequest{gate: "all", diff: true}},
		{name: "DiffDropsCards", request: testRequest{gate: "diff", cards: []string{"1"}}, want: testRequest{gate: "diff"}},
		{name: "OwnDropsCards", request: testRequest{gate: "own", cards: []string{"1"}}, want: testRequest{gate: "own"}},
		{name: "MarkedDropsCards", request: testRequest{gate: "upkeep", cards: []string{"1"}}, want: testRequest{gate: "upkeep"}, wantMark: true},
		{name: "ExplicitTargetsReplaceTheScope", request: testRequest{gate: "all", targets: []string{"./x"}, cards: []string{"1"}}, want: testRequest{gate: "all", targets: []string{"./x"}, cards: []string{"1"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := withGateScope(cfg, tt.request); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("withGateScope() = %+v; want %+v", got, tt.want)
			}
			if got := isMarkedCall(cfg, tt.request); got != tt.wantMark {
				t.Errorf("isMarkedCall() = %v; want %v", got, tt.wantMark)
			}
		})
	}
}

func TestMarkedTargets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	marked := map[int]map[string][]string{
		0: {"heldpkg": {"TestHeld"}, "deep/inner": {"TestInner"}, "nested": {"TestNested"}},
		1: {"heldpkg": {"TestHeldTierOne"}},
	}
	tests := []struct {
		name    string
		targets []string
		want    map[int]map[string][]string
	}{
		{name: "ExactDirectory", targets: []string{"./heldpkg"}, want: map[int]map[string][]string{0: {"heldpkg": {"TestHeld"}}, 1: {"heldpkg": {"TestHeldTierOne"}}}},
		{name: "TrailingSlash", targets: []string{"./heldpkg/"}, want: map[int]map[string][]string{0: {"heldpkg": {"TestHeld"}}, 1: {"heldpkg": {"TestHeldTierOne"}}}},
		{name: "DirectoryPattern", targets: []string{"./heldpkg/..."}, want: map[int]map[string][]string{0: {"heldpkg": {"TestHeld"}}, 1: {"heldpkg": {"TestHeldTierOne"}}}},
		{name: "PatternNamesEverythingBelow", targets: []string{"./deep/..."}, want: map[int]map[string][]string{0: {"deep/inner": {"TestInner"}}}},
		{name: "RootPatternNamesEveryPackage", targets: []string{"./..."}, want: marked},
		{name: "DotNamesTheModuleRootAlone", targets: []string{"."}, want: map[int]map[string][]string{}},
		{name: "ANamePrefixingTheDirectoryNamesNone", targets: []string{"./held/..."}, want: map[int]map[string][]string{}},
		{name: "APathWithoutDotSlashNamesNone", targets: []string{"heldpkg"}, want: map[int]map[string][]string{}},
		{name: "AnImportPathNamesNone", targets: []string{"example.com/scopes/heldpkg"}, want: map[int]map[string][]string{}},
		{name: "ALaterTargetMatchesWhenTheFirstDoesNot", targets: []string{"./lib", "./nested"}, want: map[int]map[string][]string{0: {"nested": {"TestNested"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := markedInTargets(marked, tt.targets); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("markedInTargets(%q) = %v; want %v", tt.targets, got, tt.want)
			}
		})
	}
}

func TestWithoutHeld(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	guards := map[int]map[string][]string{
		0: {"a": {"TestHeld", "TestKept"}, "b": {"TestHeld"}},
		1: {"c": {"TestLandingGuard"}},
	}
	tests := []struct {
		name   string
		guards map[int]map[string][]string
		held   []string
		want   map[int]map[string][]string
	}{
		{name: "NilStaysNil", guards: nil, held: []string{"TestHeld"}, want: nil},
		{name: "NothingHeldKeepsEverything", guards: guards, want: guards},
		{
			name: "HeldNamesGoAndEmptyDirectoriesAndTiersWithThem", guards: guards, held: []string{"TestHeld", "TestLandingGuard"},
			want: map[int]map[string][]string{0: {"a": {"TestKept"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := withoutHeld(tt.guards, tt.held); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("withoutHeld() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestNarrowedLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const base = `gate test: --gate "upkeep" has scope marked, so these targets narrow it to TestHeld`
	oneTest := "; the guard step's -run over those names replaces the caller's -run; way forward for any other test: " + oneTestCall
	tests := []struct {
		name    string
		targets []string
		args    []string
		want    string
	}{
		{name: "AllTargetsMatch", targets: []string{"./heldpkg"}, want: base},
		{name: "UnmatchedTargetsAreNamed", targets: []string{"./heldpkg", "./lib"}, want: base + "; no package that ./lib names holds a test marked //lym:only upkeep"},
		{name: "ASkipFlagIsNotReplaced", targets: []string{"./heldpkg"}, args: []string{"-skip", "TestOther"}, want: base},
		{name: "ARunFlagIsSaidToBeReplaced", targets: []string{"./heldpkg"}, args: []string{"-run", "TestOther"}, want: base + oneTest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			request := testRequest{gate: "upkeep", targets: tt.targets, args: tt.args, marked: map[int]map[string][]string{0: {"heldpkg": {"TestHeld"}}}}
			if got := narrowedLine(request); got != tt.want {
				t.Errorf("narrowedLine() = %q; want %q", got, tt.want)
			}
		})
	}
}
