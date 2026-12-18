// carddependents_integration_test.go covers what a narrowed call reads of the packages its change reaches:
// a --card scope's module whose dependent packages cannot be listed, the importers of the change's packages,
// and the recording tests the guard step runs beside the guard tests.
// It spawns `go list` in a temp directory, so it is Tier 1.

package gatecli

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestCardDependents_UnlistableModuleKeepsTheCardsPackagesAndSaysSo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	module := planparser.ModulePackages{Dir: ".", Packages: []string{"./lib"}}
	root := t.TempDir()
	plankit.WriteTree(t, root, map[string]string{"lib/lib.go": "package lib\n"})
	var stderr bytes.Buffer

	if got, want := cardDependents(context.Background(), root, module, &stderr), []string{"./lib"}; !slices.Equal(got, want) {
		t.Errorf("cardDependents() = %q; want %q", got, want)
	}
	want := "gate test: the card scope holds the cards' packages alone: cannot list the packages that depend on them in .: "
	if got := stderr.String(); !strings.HasPrefix(got, want) {
		t.Errorf("cardDependents() stderr = %q; want it to open with %q", got, want)
	}
}

func TestImportersOf_NamesThePackagesWhoseBuildOrTestsImportTheChange(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	plankit.WriteTree(t, root, map[string]string{
		"go.mod":              "module example.com/m\n\ngo 1.22\n\nrequire example.com/n v0.0.0\n\nreplace example.com/n => ./nested\n",
		"nested/go.mod":       "module example.com/n\n\ngo 1.22\n",
		"nested/dep/dep.go":   "package dep\n\nconst X = 1\n",
		"usesdep/usesdep.go":  "package usesdep\n\nimport \"example.com/n/dep\"\n\nvar Y = dep.X\n",
		"lib/lib.go":          "package lib\n\nconst X = 1\n",
		"user/user.go":        "package user\n\nimport \"example.com/m/lib\"\n\nvar Y = lib.X\n",
		"other/other.go":      "package other\n",
		"other/other_test.go": "package other\n\nimport (\n\t\"testing\"\n\n\t\"example.com/m/lib\"\n)\n\nfunc TestX(t *testing.T) { _ = lib.X }\n",
		"alone/alone.go":      "package alone\n",
	})
	var stderr bytes.Buffer

	own := []moduleTargets{{dir: ".", targets: []string{"./lib"}}, {dir: "nested", targets: []string{"./dep"}}}
	got := importersOf(context.Background(), root, own, &stderr)
	if want := []moduleTargets{{dir: ".", targets: []string{"./other", "./user", "./usesdep"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("importersOf() = %+v; want %+v", got, want)
	}
	if got, want := stderr.String(), "gate test: go vet compiles other, user, usesdep, whose build or tests import the change's packages, with their tests\n"; got != want {
		t.Errorf("importersOf() stderr = %q; want %q", got, want)
	}
}

func TestScanGuards_AWholeScopeKeepsTheWatchedGuardTestsItsChangesLeaveAlone(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	plankit.WriteTree(t, root, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.22\n",
		"w/w_test.go": "package w\n\nimport \"testing\"\n\n//lym:guard\n//lym:watch *_linux.go\nfunc TestWatchedGuard(t *testing.T) {}\n",
	})
	sc := scope{form: scopeComputed, whole: true, guardDir: ".", changed: []string{"README.md"}, changesRead: true}

	got, err := scanGuards(sc, root)
	if err != nil {
		t.Fatalf("scanGuards() error = %v", err)
	}
	if want := map[int]map[string][]string{0: {"w": {"TestWatchedGuard"}}}; !reflect.DeepEqual(got.guards, want) {
		t.Errorf("scanGuards() guards = %v; want %v", got.guards, want)
	}
}

func TestScanGuards_RunsTheRecordingTestsBesideTheGuardTests(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	root := t.TempDir()
	plankit.WriteTree(t, root, map[string]string{
		"go.mod":      "module example.com/m\n\ngo 1.22\n",
		"a/a_test.go": "package a\n\nimport \"testing\"\n\n//lym:guard\nfunc TestGuard(t *testing.T) {}\n",
		"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestReplay(t *testing.T) {}\n",
	})
	sc := scope{form: scopeTargets, guardDir: ".", recordings: map[string][]gatecore.GuardTest{"b": {{Name: "TestReplay", Tier: 0}}}}

	got, err := scanGuards(sc, root)
	if err != nil {
		t.Fatalf("scanGuards() error = %v", err)
	}
	if want := map[int]map[string][]string{0: {"a": {"TestGuard"}, "b": {"TestReplay"}}}; !reflect.DeepEqual(got.guards, want) {
		t.Errorf("scanGuards() guards = %v; want %v", got.guards, want)
	}
}
