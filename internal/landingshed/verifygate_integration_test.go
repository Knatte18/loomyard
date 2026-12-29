// verifygate_integration_test.go tests the landing verify gate with real shell commands against a scratch repo,
// and pins the record-keyed behaviour the unit tests fake.
// It also tests Finalize's narrowing of its gate over a real gate config.

package landingshed

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// gateLookupsOver returns the scope lookup and the narrowing trust lookup over a real gate config.
// The config's `finalize` key has scope, and its one language is go.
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
			{Key: gateslot.LanguagesKey, Value: "{go: {}}"},
		}
		if err := configengine.Set(dirs, gateslot.ConfigSpec(), configengine.LayerDefault, keys); err != nil {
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

func TestFinalize_NarrowsTheGateToTheDiff(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// own is the call of the row's gate key, a command every shell passes.
	const own = "echo finalize"
	const mergeBase = "base-1"
	tier0Narrowed := gateslot.Tier0BaseCall(own, mergeBase)
	goOnly := []string{"docs/a.md", "internal/a/a.go"}
	withTemplate := []string{"internal/a/a.go", "internal/a/template.yaml"}
	tests := []struct {
		name string
		// mergeBase is the merge base with the parent read before the merge-in; empty reads none.
		mergeBase string
		scope     string
		// changed is the landed change's files, read from the merge base; nil makes that read fail.
		changed []string
		// beam makes the landing a beam's.
		beam bool
		// gateFails fails the first gate, so the fixer commits a change.
		gateFails bool
		want      string
	}{
		{name: "a change of Go files and docs", mergeBase: mergeBase, scope: "all", changed: goOnly, want: tier0Narrowed},
		{name: "a change beyond Go files and docs", mergeBase: mergeBase, scope: "all", changed: withTemplate, want: own},
		{name: "a change that cannot be read", mergeBase: mergeBase, scope: "all", want: own},
		{name: "a beam's landing", mergeBase: mergeBase, scope: "all", changed: goOnly, beam: true, want: own},
		{name: "no merge base read", scope: "all", changed: goOnly, want: own},
		{name: "a key of scope diff", mergeBase: mergeBase, scope: "diff", changed: goOnly, want: own},
		{name: "a gate config that cannot be read", mergeBase: mergeBase, changed: goOnly, want: own},
		{name: "a failed tier0-narrowed gate", mergeBase: mergeBase, scope: "all", changed: goOnly, gateFails: true, want: tier0Narrowed + "," + own},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runsWhole, trusted := gateLookupsOver(t, tt.scope)

			fx := newFinalizeGateFixture(t)
			if tt.mergeBase != "" {
				fx.fz.deps.MergeBase = func(string) (string, error) { return tt.mergeBase, nil }
			}
			if tt.beam {
				fx.fz.deps.PullRequest.BeamRecord = func() (BeamPullRequest, bool, error) { return BeamPullRequest{}, false, nil }
			}
			fx.fz.deps.ChangedPaths = func(from, to string) ([]string, error) {
				if tt.changed == nil || from != mergeBase || to != fx.head {
					return nil, fmt.Errorf("no diff from %s to %s", from, to)
				}
				return tt.changed, nil
			}
			fx.fz.deps.GateNarrowingTrusted = trusted
			fx.fz.gate.command = func(string) (string, error) { return own, nil }
			fx.fz.gate.runsWhole = runsWhole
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

// panicOnceTests is a test file whose first test panics on its first run only, and whose second test always fails.
// It reads the path of the file that marks the first run from the constant MARKER, which it leaves undeclared.
const panicOnceTests = `package calc

import (
	"os"
	"testing"
)

func TestA(t *testing.T) {
	if _, err := os.Stat(MARKER); err != nil {
		_ = os.WriteFile(MARKER, nil, 0o644)
		panic("a race hit once")
	}
}

func TestB(t *testing.T) { t.Fatal("the change is broken") }
`

// It is not parallel: the gate's command needs the built `lym` first on `PATH`,
// and `t.Setenv` sets that process-global state.
func TestVerifyGate_APassedRerunCoversTheTestsThePanicStopped(t *testing.T) {
	tiergate.Require(t, 1)
	lymbin.PutFirstOnPath(t)

	deps, _ := newGateScratch(t)
	marker := filepath.Join(t.TempDir(), "panicked")
	filekit.WriteTree(t, deps.WorktreeRoot, map[string]string{
		"go.mod":            "module example.com/m\n\ngo 1.21\n",
		".gitignore":        ".lym/\n",
		"calc/calc.go":      "package calc\n",
		"calc/calc_test.go": panicOnceTests + "\nconst MARKER = `" + marker + "`\n",
	})
	filekit.Write(t, configengine.ConfigFile(deps.WorktreeRoot, "gate"),
		"slots: 1\nlanguages: {go: {}}\ntiers:\n  tier0: {about: tests, command: 'go test -json {targets} {args}', all_targets: ./..., counter: go-json, timeout_min: 5}\ngates:\n  finalize: {tiers: [0], scope: all}\n")
	gitkit.Git(t, deps.WorktreeRoot, "add", "-A")
	gitkit.Git(t, deps.WorktreeRoot, "commit", "-q", "-m", "a module whose TestB fails")
	deps.VerifyCommand = func(string) (string, error) { return "lym gate test --wait --gate finalize", nil }
	gate := newVerifyGate(deps)
	gate.onFlakyPass = func(pass flakyPass) {
		t.Errorf("flaky pass of %q; want none, since TestB fails on every run", pass.failures)
	}

	reason, _, result, err := gate.checkResult(context.Background(), "Finalize", "main")
	if err != nil {
		t.Fatalf("checkResult() error = %v; want nil", err)
	}
	if reason == "" {
		t.Fatalf("checkResult() passed with status %q; want a refusal, since TestB fails on every run", result.Status)
	}
	log, err := os.ReadFile(result.Log)
	if err != nil {
		t.Fatal(err)
	}
	if want := []gateslot.FailedTest{{Tier: 0, Package: "example.com/m/calc", Test: "TestB"}}; !slices.Equal(gateslot.NamedFailedTests(string(log)), want) {
		t.Errorf("failed tests of the judged run = %+v; want %+v", gateslot.NamedFailedTests(string(log)), want)
	}
}

func TestVerifyGate_RealVerifytreeScenario(t *testing.T) {
	tiergate.Require(t, 1)
	// The test is parallel because the repo is its own.
	// Its steps run in order on that repo and one verified-tree record, never in parallel:
	// each relies on the state the one before it left.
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
