// cardtiers_test.go covers which tiers a --card scope runs beside its listed tiers for the test files its change edits.

package gatecli

import (
	"bytes"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requireFile returns a test file of package a whose one test opens with `tiergate.Require` naming each tier of tiers.
func requireFile(tiers ...int) string {
	var tests strings.Builder
	for _, tier := range tiers {
		fmt.Fprintf(&tests, "\nfunc TestTier%d(t *testing.T) {\n\ttiergate.Require(t, %d)\n}\n", tier, tier)
	}
	return fmt.Sprintf("package a\n\nimport (\n\t\"testing\"\n\n\t%q\n)\n%s", impactset.RequireImportPath, tests.String())
}

// taggedFile returns a test file of package a whose build constraint names the tag of tier.
func taggedFile(tier int) string {
	return fmt.Sprintf("//go:build tier%d\n\npackage a\n\nimport \"testing\"\n\nfunc TestTagged(t *testing.T) {}\n", tier)
}

func TestWithEditedTiers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tier := func(command string, covers ...int) gateslot.Tier {
		return gateslot.Tier{Command: command, Dir: ".", AllTargets: "./...", TimeoutMin: 1, Counter: "go-json", Parallel: 1, Slots: 1, Covers: covers}
	}
	manual := tier("go test {targets} {args}")
	manual.Manual = true
	cfg := gateslot.Config{
		Scoper:    "go",
		Languages: langtable.Shipped(),
		Tiers: map[string]gateslot.Tier{
			"tier0": tier("go test {targets} {args}"),
			"tier1": tier("go test {targets} {args}", 0),
			"tier2": tier("go test {targets} {args}", 0, 1),
			"tier3": manual,
			"tier6": tier("go test {targets} {args}", 2),
		},
	}
	noArgsCfg := gateslot.Config{Scoper: cfg.Scoper, Languages: cfg.Languages, Tiers: maps.Clone(cfg.Tiers)}
	noArgsCfg.Tiers["tier1"] = tier("go test {targets}", 0)
	modules := []moduleTargets{{dir: ".", targets: []string{"./a", "./b", "./c"}}, {dir: "nested", targets: []string{"."}}}
	rootA := func(targets ...string) []moduleTargets { return []moduleTargets{{dir: ".", targets: targets}} }

	tests := []struct {
		name    string
		files   map[string]string
		changed []string
		request testRequest
		// unread marks a scope whose changes could not be read.
		unread bool
		// noArgsTier1 swaps in a config whose tier1 command holds no {args}.
		noArgsTier1 bool
		want        map[int][]moduleTargets
		// wantStderr is a line the call must print; empty leaves stderr unchecked.
		wantStderr string
	}{
		{
			name: "a tier1 test file adds tier1 over its package and over each module's packages in scope order",
			files: map[string]string{
				"a/x_test.go": requireFile(1), "nested/n_test.go": requireFile(1),
			},
			changed:    []string{"nested/n_test.go", "a/x_test.go"},
			want:       map[int][]moduleTargets{1: {{dir: ".", targets: []string{"./a"}}, {dir: "nested", targets: []string{"."}}}},
			wantStderr: "gate test: the change edits test files in a, nested, so tier1 runs over those packages too\n",
		},
		{
			name:    "a test file naming tier1 by its build tag alone adds tier1",
			files:   map[string]string{"b/y_test.go": taggedFile(1)},
			changed: []string{"b/y_test.go"},
			want:    map[int][]moduleTargets{1: rootA("./b")},
		},
		{
			name:    "a test file whose tests name tier1 and a higher tier adds tier1 alone",
			files:   map[string]string{"a/two_test.go": requireFile(6, 1)},
			changed: []string{"a/two_test.go"},
			want:    map[int][]moduleTargets{1: rootA("./a")},
		},
		{
			name:    "a higher non-manual targetable tier adds nothing",
			files:   map[string]string{"a/x_test.go": requireFile(2, 6)},
			changed: []string{"a/x_test.go"},
			want:    map[int][]moduleTargets{},
		},
		{
			name: "a support test file with no test function adds the tier of the package's other test files",
			files: map[string]string{
				"a/tier1_test.go":   requireFile(1),
				"a/support_test.go": "package a\n\nvar fixture = 1\n",
			},
			changed: []string{"a/support_test.go"},
			want:    map[int][]moduleTargets{1: rootA("./a")},
		},
		{
			name:    "a tier0 test file, a file that is no test and a test file outside the scope add nothing",
			files:   map[string]string{"a/z_test.go": requireFile(0), "a/a.go": "package a\n", "other/o_test.go": requireFile(1)},
			changed: []string{"a/z_test.go", "a/a.go", "other/o_test.go"},
			want:    map[int][]moduleTargets{},
		},
		{
			name:    "tier1 covered by a listed tier adds nothing",
			files:   map[string]string{"a/x_test.go": requireFile(1)},
			changed: []string{"a/x_test.go"},
			request: testRequest{tiers: []int{2}},
			want:    map[int][]moduleTargets{},
		},
		{
			name:        "words after -- leave out tier1 when its command holds no {args}",
			files:       map[string]string{"b/y_test.go": requireFile(1)},
			changed:     []string{"b/y_test.go"},
			request:     testRequest{args: []string{"-v"}},
			noArgsTier1: true,
			want:        map[int][]moduleTargets{},
		},
		{
			name:    "a --no-carry call adds nothing, since its tiers run whole",
			files:   map[string]string{"a/x_test.go": requireFile(1)},
			changed: []string{"a/x_test.go"},
			request: testRequest{noCarry: true},
			want:    map[int][]moduleTargets{},
		},
		{
			name:    "a deleted test file and one that does not parse add nothing",
			files:   map[string]string{"a/bad_test.go": "package a\n\nfunc (\n"},
			changed: []string{"a/gone_test.go", "a/bad_test.go"},
			want:    map[int][]moduleTargets{},
		},
		{
			name:    "a scope whose changes were not read adds nothing",
			files:   map[string]string{"a/x_test.go": requireFile(1)},
			changed: []string{"a/x_test.go"},
			unread:  true,
			want:    map[int][]moduleTargets{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			plankit.WriteTree(t, root, tt.files)
			var stderr bytes.Buffer
			request := tt.request
			request.stderr = &stderr
			skip := []string{"TestWatched"}
			config := cfg
			if tt.noArgsTier1 {
				config = noArgsCfg
			}
			sc := withEditedTiers(config, request, root, scope{form: scopeCard, modules: modules, changed: tt.changed, changesRead: !tt.unread, skip: skip})

			got := map[int][]moduleTargets{}
			for _, number := range sc.editedTiers {
				share := sc.tiers[number]
				got[number] = share.modules
				if !slices.Equal(share.skip, skip) {
					t.Errorf("tier%d share skip = %q; want the scope's watch skip %q", number, share.skip, skip)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("edited tier shares = %+v; want %+v", got, tt.want)
			}
			if !slices.IsSorted(sc.editedTiers) {
				t.Errorf("editedTiers = %v; want them ascending", sc.editedTiers)
			}
			if tt.wantStderr != "" && !strings.Contains(stderr.String(), tt.wantStderr) {
				t.Errorf("stderr = %q; want it to hold %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestUnrunEditedTestLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tier := func(command string) gateslot.Tier {
		return gateslot.Tier{Command: command, Dir: ".", AllTargets: "./...", TimeoutMin: 1, Counter: "go-json", Parallel: 1, Slots: 1}
	}
	manual := tier("go test {targets} {args}")
	manual.Manual = true
	cfg := gateslot.Config{
		Scoper:    "go",
		Languages: langtable.Shipped(),
		Tiers: map[string]gateslot.Tier{
			"tier0": tier("go test {targets} {args}"),
			"tier1": tier("go test {targets} {args}"),
			"tier2": tier("go test {targets} {args}"),
			"tier3": manual,
			"tier4": tier("go test {targets}"),
			"tier6": tier("go test ./..."),
		},
	}
	modules := []moduleTargets{{dir: ".", targets: []string{"./a", "./b"}}, {dir: "nested", targets: []string{"."}}}
	listed := []invocation{{dir: ".", targets: []string{"./a", "./b"}}, {dir: "nested", targets: []string{"."}}}
	tier0Run := tierRun{number: 0, invocations: listed}
	lineOfTier1 := func(dir string) string {
		return fmt.Sprintf("gate test: the change adds or edits tier1 tests in %[1]s that this call does not run: TestTier1; way forward: lym gate test --tier 1 ./%[1]s -- -run '^(TestTier1)$'", dir)
	}

	tests := []struct {
		name    string
		files   map[string]string
		changed []string
		// unread marks a scope whose changes could not be read.
		unread bool
		// plan are the call's runs; nil stands for tier0 and tier1 runs over every package of the scope.
		plan     []tierRun
		guardDir string
		guards   map[int]map[string][]string
		want     []string
	}{
		{
			name: "a changed test file's tests of a tier no run reaches are named per tier and package with the call that runs them",
			files: map[string]string{
				"a/x_test.go": requireFile(2, 4, 6), "a/y_test.go": requireFile(2),
				"nested/n_test.go": requireFile(2), "b/t_test.go": taggedFile(2),
			},
			changed: []string{"nested/n_test.go", "a/y_test.go", "b/t_test.go", "a/x_test.go"},
			want: []string{
				"gate test: the change adds or edits tier2 tests in a that this call does not run: TestTier2; way forward: lym gate test --tier 2 ./a -- -run '^(TestTier2)$'",
				"gate test: the change adds or edits tier2 tests in b that this call does not run: TestTagged; way forward: lym gate test --tier 2 ./b -- -run '^(TestTagged)$'",
				"gate test: the change adds or edits tier2 tests in nested that this call does not run: TestTier2; way forward: lym gate test -C nested --tier 2 . -- -run '^(TestTier2)$'",
				"gate test: the change adds or edits tier4 tests in a that this call does not run: TestTier4; way forward: lym gate test --tier 4 ./a",
				"gate test: the change adds or edits tier6 tests in a that this call does not run: TestTier6; way forward: lym gate test --tier 6",
			},
		},
		{
			name:    "a test of a tier whose run does not hold its package is named",
			files:   map[string]string{"a/x_test.go": requireFile(1), "b/y_test.go": requireFile(1)},
			changed: []string{"a/x_test.go", "b/y_test.go"},
			plan:    []tierRun{{number: 1, invocations: []invocation{{dir: ".", targets: []string{"./b"}}}}},
			want:    []string{lineOfTier1("a")},
		},
		{
			name:    "a test the tier's run holds back is named",
			files:   map[string]string{"a/x_test.go": requireFile(1)},
			changed: []string{"a/x_test.go"},
			plan:    []tierRun{{number: 1, invocations: listed, held: []string{"TestTier1"}}},
			want:    []string{lineOfTier1("a")},
		},
		{
			name:    "a covering tier's run over a wildcard runs the covered tier's tests, a nested module's left out",
			files:   map[string]string{"a/x_test.go": requireFile(1), "nested/n_test.go": requireFile(1)},
			changed: []string{"a/x_test.go", "nested/n_test.go"},
			plan:    []tierRun{{number: 2, tier: gateslot.Tier{Covers: []int{1}}, invocations: []invocation{{dir: ".", targets: []string{"./..."}}}}},
			want: []string{
				"gate test: the change adds or edits tier1 tests in nested that this call does not run: TestTier1; way forward: lym gate test -C nested --tier 1 . -- -run '^(TestTier1)$'",
			},
		},
		{
			name:     "a test the guard step runs is not named, in the guard module's own packages alone",
			files:    map[string]string{"nested/n_test.go": requireFile(1), "a/x_test.go": requireFile(1)},
			changed:  []string{"nested/n_test.go", "a/x_test.go"},
			plan:     []tierRun{tier0Run, {number: 1, guardStep: true}},
			guardDir: "nested",
			guards:   map[int]map[string][]string{1: {".": {"TestTier1"}}},
			want:     []string{lineOfTier1("a")},
		},
		{
			name:    "a guard test whose guard run the call never reached is named",
			files:   map[string]string{"a/x_test.go": requireFile(1)},
			changed: []string{"a/x_test.go"},
			plan:    []tierRun{tier0Run},
			guards:  map[int]map[string][]string{1: {"a": {"TestTier1"}}},
			want:    []string{lineOfTier1("a")},
		},
		{
			name:    "tests of a tier the call runs, of a manual tier, outside the scope or in a file that is no test are not named",
			files:   map[string]string{"a/x_test.go": requireFile(0, 1, 3), "a/a.go": "package a\n", "other/o_test.go": requireFile(2)},
			changed: []string{"a/x_test.go", "a/a.go", "other/o_test.go"},
		},
		{
			name:    "a deleted test file and one that does not parse name nothing",
			files:   map[string]string{"a/bad_test.go": "package a\n\nfunc (\n"},
			changed: []string{"a/gone_test.go", "a/bad_test.go"},
		},
		{
			name:    "a scope whose changes were not read names nothing",
			files:   map[string]string{"a/x_test.go": requireFile(2)},
			changed: []string{"a/x_test.go"},
			unread:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			plankit.WriteTree(t, root, tt.files)
			sc := scope{form: scopeCard, modules: modules, changed: tt.changed, changesRead: !tt.unread, guardDir: tt.guardDir, guards: tt.guards}
			plan := tt.plan
			if plan == nil {
				plan = []tierRun{tier0Run, {number: 1, invocations: listed}}
			}
			if got := unrunEditedTestLines(cfg, root, sc, plan); !slices.Equal(got, tt.want) {
				t.Errorf("unrunEditedTestLines() = %q; want %q", got, tt.want)
			}
		})
	}
}
