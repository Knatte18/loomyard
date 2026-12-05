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
