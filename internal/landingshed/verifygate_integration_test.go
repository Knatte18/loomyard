// verifygate_integration_test.go drives newVerifyGate's real verifytree functions against a scratch repo.
// It runs them with real shell commands, and pins the record-keyed behaviour the unit tests fake.
// The log holds the command's output on a pass and a fail.
// A verify interrupted before the record write runs again, and a no-op merge onto a verified tree skips it.
// It also drives Finalize's narrowing of its gate over a real record and gate config.

package landingshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// gateLookupsOver returns the scope lookup and the narrowing trust lookup over a real gate config.
// The config's `finalize` key has scope, and its scoper is go.
// An empty scope writes no config, so every lookup fails.
func gateLookupsOver(t *testing.T, scope string) (runsWhole func(string) (bool, error), trusted func([]string) (bool, error)) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, lymdirs.LymDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	dirs := configengine.Dirs{Anchor: dir, Board: dir}
	if scope != "" {
		keys := []yamlengine.KV{
			{Key: "gates.finalize", Value: "{tiers: [0], scope: " + scope + "}"},
			{Key: "scoper", Value: gateslot.ScoperGo},
		}
		if _, err := configengine.Set(dirs, gateslot.ConfigSpec(), configengine.LayerDefault, keys); err != nil {
			t.Fatalf("configengine.Set() error = %v", err)
		}
	}
	runsWhole = func(gate string) (bool, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if err != nil {
			return false, err
		}
		key, err := cfg.Gate(gate)
		return key.RunsWhole(), err
	}
	trusted = func(paths []string) (bool, error) {
		cfg, err := gateslot.LoadConfig(dirs)
		if err != nil {
			return false, err
		}
		return cfg.NarrowingTrusted(paths), nil
	}
	return runsWhole, trusted
}

// TestFinalize_NarrowsTheGateToTheDiff pins when Finalize's gate runs its key over the diff from the merge base.
// It also pins when tier0 runs over the diff from the merge base read before a merge-in that brought parent commits.
// It runs over a real verified-tree record of a scratch repo,
// and the key's scope and the trust in a narrowed gate come from a real gate config.
// A fixer's change after a failed narrowed gate is gated by the key's own call.
func TestFinalize_NarrowsTheGateToTheDiff(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// own is the call of the row's gate key and other another verify's, each a command every shell passes.
	const own, other = "echo finalize", "echo darn-write"
	narrowed := gateslot.DiffCall(own)
	const mergeBase = "base-1"
	tier0Narrowed := gateslot.Tier0BaseCall(own, mergeBase)
	goOnly := []string{"docs/a.md", "internal/a/a.go"}
	withTemplate := []string{"internal/a/a.go", "internal/a/template.yaml"}
	tests := []struct {
		name     string
		upToDate bool
		// mergeBase is the merge base with the parent read before the merge-in; empty reads none.
		mergeBase string
		scope     string
		// changed is the landed change's files, read from the merge base.
		changed []string
		// passes are the commands that pass the tree before Finalize is called.
		passes []string
		// noRepo makes the record read run over a directory that is no git repository.
		noRepo bool
		// gateFails fails the first gate, so the fixer commits a change.
		gateFails bool
		want      string
	}{
		{name: "an unmoved parent and another call's pass of the tree", upToDate: true, mergeBase: mergeBase, scope: "all", changed: goOnly, passes: []string{other, own}, want: narrowed},
		{name: "an unmoved parent and a change beyond Go files and docs", upToDate: true, mergeBase: mergeBase, scope: "all", changed: withTemplate, passes: []string{other}, want: own},
		{name: "an unmoved parent and only the key's own passes", upToDate: true, mergeBase: mergeBase, scope: "all", changed: goOnly, passes: []string{own, narrowed, tier0Narrowed}, want: own},
		{name: "only the pass of a few named tests", upToDate: true, mergeBase: mergeBase, scope: "all", changed: goOnly, passes: []string{other + " -- -run TestA"}, want: own},
		{name: "only the pass of a card's call", upToDate: true, mergeBase: mergeBase, scope: "all", changed: goOnly, passes: []string{other + " --card 1"}, want: own},
		{name: "a merge that brought parent commits", mergeBase: mergeBase, scope: "all", changed: goOnly, want: tier0Narrowed},
		{name: "a merge that brought parent commits and a change beyond Go files and docs", mergeBase: mergeBase, scope: "all", changed: withTemplate, want: own},
		{name: "a merge that brought parent commits with no merge base read", scope: "all", changed: goOnly, passes: []string{other}, want: own},
		{name: "a merge that brought parent commits under a key of scope diff", mergeBase: mergeBase, scope: "diff", changed: goOnly, want: own},
		{name: "a failed tier0-narrowed gate", mergeBase: mergeBase, scope: "all", changed: goOnly, gateFails: true, want: tier0Narrowed + "," + own},
		{name: "a record that cannot be read", upToDate: true, mergeBase: mergeBase, scope: "all", changed: goOnly, passes: []string{other}, noRepo: true, want: own},
		{name: "a key of scope diff", upToDate: true, mergeBase: mergeBase, scope: "diff", changed: goOnly, passes: []string{other}, want: own},
		{name: "a gate config that cannot be read", upToDate: true, mergeBase: mergeBase, changed: goOnly, passes: []string{other}, want: own},
		{name: "a failed narrowed gate", upToDate: true, mergeBase: mergeBase, scope: "all", changed: goOnly, passes: []string{other}, gateFails: true, want: narrowed + "," + own},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			deps, _ := newGateScratch(t)
			paths := verifytree.NewPaths(deps.WorktreeRoot, deps.VerifyDir)
			for _, command := range tt.passes {
				result, err := verifytree.Verify(context.Background(), paths, verifytree.Site{Label: "earlier"}, command)
				if err != nil || result.Status != verifytree.StatusPassed {
					t.Fatalf("Verify(%q) = (%+v, %v); want a pass", command, result, err)
				}
			}
			if tt.noRepo {
				deps.WorktreeRoot = t.TempDir()
			}
			var trusted func([]string) (bool, error)
			deps.GateRunsWhole, trusted = gateLookupsOver(t, tt.scope)
			wired := newVerifyGate(deps)

			fx := newFinalizeGateFixture(t)
			fx.fz.resolver = &countingResolver{onMerge: func(int) bool { return tt.upToDate }}
			if tt.mergeBase != "" {
				fx.fz.deps.MergeBase = func(string) (string, error) { return tt.mergeBase, nil }
			}
			fx.fz.deps.ChangedPaths = func(string, string) ([]string, error) { return tt.changed, nil }
			fx.fz.deps.GateNarrowingTrusted = trusted
			fx.fz.gate.command = func(string) (string, error) { return own, nil }
			fx.fz.gate.treePasses, fx.fz.gate.runsWhole = wired.treePasses, wired.runsWhole
			if tt.gateFails {
				fx.lineChange = fabriclayout.LineChange{Lines: 3, Paths: []string{"a/a.go"}}
				fx.scriptGate(verifytree.Result{Status: verifytree.StatusFailed, ExitCode: 1}, verifytree.Result{Status: verifytree.StatusPassed})
				fx.seats.turns = []func(){fx.turn(t, fixedReport, "f1")}
			}

			outcome, ptr := fx.call(t)

			fx.requireLanded(t, outcome, ptr)
			if got := strings.Join(fx.gate.fake.commands, ","); got != tt.want {
				t.Errorf("verify commands = %q; want %q", got, tt.want)
			}
		})
	}
}

// newGateScratch returns a Deps over a fresh one-commit repo.
// Its verify directory and counter file lie outside the worktree.
// The verify command appends one line to the counter file, so a test counts how often it ran.
func newGateScratch(t *testing.T) (deps Deps, counter string) {
	t.Helper()
	worktree := t.TempDir()
	gitkit.Git(t, worktree, "init", "-b", "main")
	gitkit.Git(t, worktree, "config", "user.email", "test@test.com")
	gitkit.Git(t, worktree, "config", "user.name", "Test")
	gitkit.CommitFile(t, worktree, "a.txt", "a\n", "init")

	counter = filepath.Join(t.TempDir(), "runs")
	deps = newTestDeps(t)
	deps.WorktreeRoot = worktree
	deps.VerifyDir = t.TempDir()
	deps.VerifyCommand = func(string) (string, error) { return "echo run >> " + counter, nil }
	return deps, counter
}

// runs returns how many times the counting command has run.
func runs(t *testing.T, counter string) int {
	t.Helper()
	data, err := os.ReadFile(counter)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "run")
}

// TestVerifyGate_RealVerifytreeScenario drives newVerifyGate's real verifytree functions through one scratch repo.
// It runs the steps one at a time, and pins the record-keyed behaviour the unit tests fake.
// A verify cut off before the record write runs again.
// The log holds the command's output on a pass and a fail.
// A check over a tree already verified runs nothing.
// A tree the record does not name is verified.
// The clean-tree seam sees an untracked file.
//
// The steps run in order on one repo and one verified-tree record, never in parallel.
// Each relies on the state the one before it left.
// The top-level test calls t.Parallel because the repo is its own.
func TestVerifyGate_RealVerifytreeScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	deps, counter := newGateScratch(t)
	command := "echo verify-ok; echo run >> " + counter
	deps.VerifyCommand = func(string) (string, error) { return command, nil }
	gate := newVerifyGate(deps)
	check := func(ctx context.Context) (string, error) {
		reason, _, _, err := gate.checkResult(ctx, "Publish", "main")
		return reason, err
	}
	requireRuns := func(t *testing.T, want int) {
		t.Helper()
		if got := runs(t, counter); got != want {
			t.Fatalf("command ran %d time(s); want %d", got, want)
		}
	}
	// requireLogHas reads the log of the n-th run, counting from one; the cancelled first step is run one.
	requireLogHas := func(t *testing.T, n int, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(gate.paths.Dir, fmt.Sprintf("verify-%d.log", n)))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), want) {
			t.Fatalf("log = %q, want it to contain %q", got, want)
		}
	}

	// A verify cut off before the record write leaves a mismatch, so the next check runs it.
	if !t.Run("interrupted verify runs nothing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := check(ctx); err == nil {
			t.Fatal("check on a cancelled context: want an error")
		}
		requireRuns(t, 0)
	}) {
		return
	}

	// Relies on the cancelled step having left no record for this tree.
	if !t.Run("resumed check runs the command once and logs its output", func(t *testing.T) {
		if reason, err := check(context.Background()); reason != "" || err != nil {
			t.Fatalf("resumed check = (%q, %v); want (\"\", nil)", reason, err)
		}
		requireRuns(t, 1)
		requireLogHas(t, 2, "verify-ok")
	}) {
		return
	}

	// Relies on the resumed step having recorded this tree as verified.
	if !t.Run("a tree already verified runs nothing", func(t *testing.T) {
		if reason, err := check(context.Background()); reason != "" || err != nil {
			t.Fatalf("check over a verified tree = (%q, %v); want (\"\", nil)", reason, err)
		}
		requireRuns(t, 1)
	}) {
		return
	}

	// A new commit gives a tree the record does not name, as after a merge that brought in parent commits.
	if !t.Run("a new commit verifies again and a failing command is logged", func(t *testing.T) {
		gitkit.CommitFile(t, deps.WorktreeRoot, "b.txt", "b\n", "parent progress")
		command = "echo verify-broken; echo run >> " + counter + "; exit 3"
		reason, err := check(context.Background())
		if err != nil || reason == "" {
			t.Fatalf("check over a new tree with a failing command = (%q, %v); want a failure reason", reason, err)
		}
		requireRuns(t, 2)
		requireLogHas(t, 3, "verify-broken")
		requireLogHas(t, 2, "verify-ok")
	}) {
		return
	}

	// Relies on the previous step's commit leaving the worktree clean.
	t.Run("the clean-tree seam sees an untracked file", func(t *testing.T) {
		if reason, err := gate.clean("Publish", "before the merge-in"); reason != "" || err != nil {
			t.Fatalf("clean tree: (%q, %v); want (\"\", nil)", reason, err)
		}
		if err := os.WriteFile(filepath.Join(deps.WorktreeRoot, "stray.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		reason, err := gate.clean("Publish", "before the merge-in")
		if err != nil || !strings.Contains(reason, "stray.txt") {
			t.Fatalf("dirty tree: (%q, %v); want a reason naming stray.txt", reason, err)
		}
	})
}
