// targetpath_test.go covers which directory an explicit target's path is read from.

package gatecli

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTargetsIn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	for _, dir := range []string{"services/api/handlers", "services/api/both", "both", "services/web"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	absolute := filepath.Join(root, "services", "api")
	tests := []struct {
		name   string
		dir    string
		target string
		want   string
	}{
		{name: "RunDirFromRoot", target: "./services/api", want: "."},
		{name: "RunDirFromRoot_Wildcard", target: "./services/api/...", want: "./..."},
		{name: "BelowRunDirFromRoot", target: "./services/api/handlers", want: "./handlers"},
		{name: "BelowRunDirFromRoot_Wildcard", target: "./services/api/handlers/...", want: "./handlers/..."},
		{name: "BelowRunDirFromRoot_NoDotSlash", target: "services/api/handlers", want: "handlers"},
		{name: "RelativeToRunDir", target: "./handlers", want: "./handlers"},
		{name: "InBoth_RunDirWins", target: "./both", want: "./both"},
		{name: "WholeRunDir", target: "./...", want: "./..."},
		{name: "OutsideRunDir", target: "./services/web", want: "./services/web"},
		{name: "Missing", target: "./services/api/gone", want: "./services/api/gone"},
		{name: "Absolute", target: absolute, want: absolute},
		{name: "DirFlag", dir: absolute, target: "./services/api", want: "./services/api"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			request := testRequest{root: root, dir: tt.dir, targets: []string{tt.target}}
			if got := request.targetsIn(absolute); !slices.Equal(got, []string{tt.want}) {
				t.Errorf("targetsIn(%q) of %q = %q; want %q", absolute, tt.target, got, tt.want)
			}
		})
	}
}

func TestMarkedScope_TakesATargetFromTheWorktreeRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub", "held"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := planConfig()
	tier0 := cfg.Tiers["tier0"]
	tier0.Dir = "sub"
	cfg.Tiers["tier0"] = tier0
	cfg.Gates = map[string]gateslot.GateKey{"upkeep": {Tiers: []int{0}, Scope: gateslot.ScopeMarked}}
	sc, err := markedScope(cfg, testRequest{
		root: root, gate: "upkeep", targets: []string{"./sub/held"},
		marked: map[int]map[string][]string{0: {"held": {"TestHeld"}, "other": {"TestOther"}}},
	})
	if err != nil {
		t.Fatalf("markedScope() error = %v", err)
	}
	if want := map[int]map[string][]string{0: {"held": {"TestHeld"}}}; !reflect.DeepEqual(sc.guards, want) {
		t.Errorf("markedScope() guards = %v; want %v", sc.guards, want)
	}
}
