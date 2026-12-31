// carddependents_integration_test.go covers what a narrowed call reads of the packages its change reaches:
// a card scope's module whose dependent packages cannot be listed, the importers of the change's packages,
// and the recording and seam tests the guard step runs beside the guard tests.
// It spawns `go list` in a temp directory, so it is Tier 1.

package gatecli

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCardPackageReach(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// guardsOf returns the guard tests of sc at root.
	guardsOf := func(sc scope) func(*testing.T, string, *bytes.Buffer) any {
		return func(t *testing.T, root string, _ *bytes.Buffer) any {
			t.Helper()
			got, err := scanGuards(context.Background(), sc, root)
			if err != nil {
				t.Fatalf("scanGuards() error = %v", err)
			}
			return got.guards
		}
	}

	tests := []struct {
		name   string
		module map[string]string
		// call reads the module at root and returns what it read.
		call func(t *testing.T, root string, stderr *bytes.Buffer) any
		want any
		// wantStderr is the whole of stderr, unless wantStderrPrefix is set.
		wantStderr, wantStderrPrefix string
	}{
		{
			name:   "cardDependents keeps the cards' packages of an unlistable module and says so",
			module: map[string]string{"lib/lib.go": "package lib\n"},
			call: func(_ *testing.T, root string, stderr *bytes.Buffer) any {
				return cardDependents(context.Background(), root, planparser.ModulePackages{Dir: ".", Packages: []string{"./lib"}}, stderr)
			},
			want:             []string{"./lib"},
			wantStderrPrefix: "gate test: the card scope holds the cards' packages alone: cannot list the packages that depend on them in .: ",
		},
		{
			name: "importersOf names the packages whose build or tests import the change",
			module: map[string]string{
				"go.mod":              "module example.com/m\n\ngo 1.22\n\nrequire example.com/n v0.0.0\n\nreplace example.com/n => ./nested\n",
				"nested/go.mod":       "module example.com/n\n\ngo 1.22\n",
				"nested/dep/dep.go":   "package dep\n\nconst X = 1\n",
				"usesdep/usesdep.go":  "package usesdep\n\nimport \"example.com/n/dep\"\n\nvar Y = dep.X\n",
				"lib/lib.go":          "package lib\n\nconst X = 1\n",
				"user/user.go":        "package user\n\nimport \"example.com/m/lib\"\n\nvar Y = lib.X\n",
				"other/other.go":      "package other\n",
				"other/other_test.go": "package other\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/lib\"\n)\n\nfunc TestX(t *testing.T) { _ = lib.X }\n",
				"alone/alone.go":      "package alone\n",
			},
			call: func(_ *testing.T, root string, stderr *bytes.Buffer) any {
				own := []moduleTargets{{dir: ".", targets: []string{"./lib"}}, {dir: "nested", targets: []string{"./dep"}}}
				return importersOf(context.Background(), root, own, stderr)
			},
			want:       []moduleTargets{{dir: ".", targets: []string{"./other", "./user", "./usesdep"}}},
			wantStderr: "gate test: go vet compiles other, user, usesdep, whose build or tests import the change's packages, with their tests\n",
		},
		{
			name: "scanGuards keeps the watched guard tests of a whole scope whose changes leave them alone",
			module: map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.22\n",
				"w/w_test.go": "package w\n\nimport \"testing\"\n\n//lym:guard\n//lym:watch *_linux.go\nfunc TestWatchedGuard(t *testing.T) {}\n",
			},
			call: guardsOf(scope{form: scopeComputed, whole: true, guardDir: ".", changed: []string{"README.md"}, changesRead: true}),
			want: map[int]map[string][]string{0: {"w": {"TestWatchedGuard"}}},
		},
		{
			name: "scanGuards runs the recording tests beside the guard tests",
			module: map[string]string{
				"go.mod":      "module example.com/m\n\ngo 1.22\n",
				"a/a_test.go": "package a\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuard(t *testing.T) {}\n",
				"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestReplay(t *testing.T) {}\n",
			},
			call: guardsOf(scope{form: scopeTargets, guardDir: ".", recordings: map[string][]gatecore.GuardTest{"b": {{Name: "TestReplay", Tier: 0}}}}),
			want: map[int]map[string][]string{0: {"a": {"TestGuard"}, "b": {"TestReplay"}}},
		},
		{
			name: "scanGuards runs the seam tests over a struct of an edited package, once each and up to tier1",
			module: map[string]string{
				"go.mod":           "module example.com/m\n\ngo 1.22\n",
				"edited/e.go":      "package edited\n\ntype Deps struct{}\n",
				"other/o.go":       "package other\n\ntype Deps struct{}\n",
				"kit/kit_test.go":  "package kit\n\nimport \"testing\"\n\n//lym:guard\n//lym:seam edited#Deps\nfunc TestBoth(t *testing.T) {}\n\n//lym:seam other#Deps\n//lym:seam edited#Deps\nfunc TestFills(t *testing.T) {}\n\n//lym:seam other#Deps\nfunc TestOther(t *testing.T) {}\n",
				"kit/high_test.go": "//go:build tier2\n\npackage kit\n\nimport \"testing\"\n\n//lym:seam edited#Deps\nfunc TestHigh(t *testing.T) {}\n",
			},
			call: guardsOf(scope{form: scopeComputed, guardDir: ".", changed: []string{"edited/e.go", "other/notes.md"}, changesRead: true}),
			want: map[int]map[string][]string{0: {"kit": {"TestBoth", "TestFills"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			plankit.WriteTree(t, root, tt.module)
			var stderr bytes.Buffer

			if got := tt.call(t, root, &stderr); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("read = %+v; want %+v", got, tt.want)
			}
			switch {
			case tt.wantStderrPrefix != "":
				if !strings.HasPrefix(stderr.String(), tt.wantStderrPrefix) {
					t.Errorf("stderr = %q; want it to open with %q", stderr.String(), tt.wantStderrPrefix)
				}
			case stderr.String() != tt.wantStderr:
				t.Errorf("stderr = %q; want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}
