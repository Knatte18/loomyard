// testtargets_test.go covers a call's targets.
// It covers the directory an explicit path is read from and how a stderr line names a list.
// It also covers how a tier's `{test_targets}` narrows them to the packages holding a test of the tier.

package gatecli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRenderTargetList(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		targets   []string
		separator string
		want      string
	}{
		{
			name:      "ShortList_JoinedWhole",
			targets:   []string{"./a", "./b/..."},
			separator: ", ",
			want:      "./a, ./b/...",
		},
		{
			name:      "LimitReached_JoinedWhole",
			targets:   []string{"./a", "./b", "./c", "./d", "./e", "./f", "./g", "./h"},
			separator: " ",
			want:      "./a ./b ./c ./d ./e ./f ./g ./h",
		},
		{
			name: "LongList_CountedPerDirectoryBelowTheCommonOne",
			targets: []string{
				"./internal/a", "./internal/b/...", "./cmd/lym", "./internal/c", "./internal/d",
				"./internal/e/f", "./cmd/lymfarm", "./internal/g", "./internal/h",
			},
			separator: " ",
			want:      "9 targets (2 under ./cmd, 7 under ./internal)",
		},
		{
			name: "ImportPaths_CountedBelowTheirModule",
			targets: []string{
				"example.com/m/internal/a", "example.com/m/internal/b", "example.com/m/internal/c",
				"example.com/m/internal/d", "example.com/m/internal/e", "example.com/m/internal/f",
				"example.com/m/internal/g", "example.com/m/cmd/x", "example.com/m",
			},
			separator: ", ",
			want:      "9 targets (1 under example.com/m, 1 under example.com/m/cmd, 7 under example.com/m/internal)",
		},
		{
			name: "TooManyDirectories_CountedUnderTheCommonOne",
			targets: []string{
				"./internal/a", "./internal/b", "./internal/c", "./internal/d", "./internal/e",
				"./internal/f", "./internal/g", "./internal/h", "./internal/i",
			},
			separator: " ",
			want:      "9 targets under ./internal",
		},
		{
			name:      "NoCommonDirectory_CountAlone",
			targets:   []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"},
			separator: " ",
			want:      "9 targets",
		},
		{
			name: "AbsoluteTargetsInManyTopDirectories_CountAlone",
			targets: []string{
				"/a/x", "/b/x", "/c/x", "/d/x", "/e/x", "/f/x", "/g/x", "/h/x", "/i/x",
			},
			separator: " ",
			want:      "9 targets",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := renderTargetList(tt.targets, tt.separator, "targets"); got != tt.want {
				t.Errorf("renderTargetList(%q, %q) = %q; want %q", tt.targets, tt.separator, got, tt.want)
			}
		})
	}
}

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

func TestTierTestTargets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	moduleDir := writeTierModule(t)
	// Enough import paths, each kept, to push the narrowed list past the command budget.
	pastBudget := []string{"./b"}
	for len(strings.Join(pastBudget, " ")) <= greenCommandBudget {
		pastBudget = append(pastBudget, fmt.Sprintf("example.com/m/package%04d", len(pastBudget)))
	}

	tests := []struct {
		name string
		// goBinary is the go command that lists a pattern's packages.
		// Empty means the default.
		goBinary string
		covers   []int
		targets  []string
		want     []string
	}{
		{name: "a package without a test of the tier is left out", targets: []string{"./a", "./b"}, want: []string{"./a"}},
		{name: "a package with a test of a covered tier is kept", covers: []int{0}, targets: []string{"./b", "./a"}, want: []string{"./a", "./b"}},
		{name: "no package with a test of the tier leaves none", targets: []string{"./b"}},
		{name: "an import path is kept", targets: []string{"example.com/m/c", "./b"}, want: []string{"example.com/m/c"}},
		{name: "a narrowed list past the command budget runs every target", targets: pastBudget, want: pastBudget},
		{name: "a pattern is listed and narrowed", targets: []string{"./..."}, want: []string{"./a"}},
		{name: "a pattern whose packages cannot be listed runs every target", goBinary: "no-such-go-binary", targets: []string{"./..."}, want: []string{"./..."}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			goBinary := tt.goBinary
			if goBinary == "" {
				goBinary = defaultGoBinary
			}
			run := tierRun{number: 1, tier: gateslot.Tier{Covers: tt.covers}}
			got := tierTestTargets(context.Background(), goBinary, moduleDir, run, tt.targets, nil)
			if !slices.Equal(got, tt.want) {
				t.Errorf("tierTestTargets(%q) = %q; want %q", tt.targets, got, tt.want)
			}
		})
	}
}

func TestRunInvocationsTestTargets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	moduleDir := writeTierModule(t)
	tests := []struct {
		name        string
		invocations [][]string
		// tierTestsUnread runs under a scope kind that reads no Go test files.
		tierTestsUnread bool
		// command replaces the tier's echo command when set.
		command string
		// laterDir is the directory of every invocation after the first, below the module; empty is the module's own.
		laterDir string
		// scopeForm is the form of the run's scope, and args are the call's words.
		scopeForm  string
		args       []string
		wantOutput string
		wantStderr string
		wantExit   int
		// wantUnrun is the failure report's lines on what the run left unrun.
		wantUnrun []string
	}{
		{
			name:        "the command gets the kept packages in {test_targets} and every target in {targets}",
			invocations: [][]string{{"./a", "./b"}},
			wantOutput:  "narrowed ./a\nwhole ./a ./b\n",
		},
		{
			name:        "explicit targets without a test of the tier are named beside the ones that run",
			invocations: [][]string{{"./a", "./b"}},
			scopeForm:   scopeTargets,
			wantOutput:  "narrowed ./a\nwhole ./a ./b\n",
			wantStderr:  "gate test: no package of ./b in " + moduleDir + " holds a tier1 test, so tier1 runs none there\n",
		},
		{
			name:        "an invocation left with no package runs no command and says so",
			invocations: [][]string{{"./b"}},
			wantStderr:  "gate test: no package of ./b in " + moduleDir + " holds a tier1 test, so the command of tier1 does not run there\n",
		},
		{
			name:        "an invocation left with no package does not stop the next one",
			invocations: [][]string{{"./b"}, {"./a"}},
			wantOutput:  "narrowed ./a\nwhole ./a\n",
			wantStderr:  "gate test: no package of ./b in " + moduleDir + " holds a tier1 test, so the command of tier1 does not run there\n",
		},
		{
			name:            "a scope kind that reads no Go test files gives {test_targets} every target",
			invocations:     [][]string{{"./a", "./b"}},
			tierTestsUnread: true,
			wantOutput:      "narrowed ./a ./b\nwhole ./a ./b\n",
		},
		{
			name:        "a failing invocation leaves the later ones, a target of the tier's own directory as typed",
			invocations: [][]string{{"./a"}, {"./b", "example.com/m/c"}},
			command:     "exit 3",
			wantExit:    3,
			wantUnrun:   []string{gateslot.ReportUnrunLine([]string{"./b", "example.com/m/c"})},
		},
		{
			name:        "a target left in a nested module is named from the worktree root",
			invocations: [][]string{{"./a"}, {"./..."}},
			command:     "exit 3",
			laterDir:    "nested",
			wantExit:    3,
			wantUnrun:   []string{gateslot.ReportUnrunLine([]string{"./nested/..."})},
		},
		{
			name:        "an option among the targets left gives the line that names none",
			invocations: [][]string{{"./a"}, {"-short", "./b"}},
			command:     "exit 3",
			wantExit:    3,
			wantUnrun:   []string{gateslot.ReportUnrunLine(nil)},
		},
		{
			name:        "explicit targets of another module run after a failing one, and the first exit code stands",
			invocations: [][]string{{"./a"}, {"./..."}},
			scopeForm:   scopeTargets,
			command:     "echo ran {targets}; test {targets} = ./... && exit 4; exit 3",
			laterDir:    "b",
			wantOutput:  "ran ./a\nran ./...\n",
			wantExit:    3,
		},
		{
			name:        "explicit targets under -failfast stop at the failing one",
			invocations: [][]string{{"./a"}, {"./..."}},
			scopeForm:   scopeTargets,
			args:        []string{"-failfast"},
			command:     "echo ran {targets}; exit 3",
			laterDir:    "b",
			wantOutput:  "ran ./a\n",
			wantExit:    3,
			wantUnrun:   []string{gateslot.ReportUnrunLine(nil), gateslot.ReportUnrunLine([]string{"./b/..."})},
		},
		{
			name:        "a command that cannot start after a failed one keeps the failure and names what it left",
			invocations: [][]string{{"./a"}, {"./..."}},
			scopeForm:   scopeTargets,
			command:     "exit 3",
			laterDir:    "absent",
			wantExit:    3,
			wantUnrun:   []string{gateslot.ReportUnrunLine([]string{"./absent/..."})},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var output, stderr bytes.Buffer
			counter, err := newCounter(counterGoJSON, &output)
			if err != nil {
				t.Fatal(err)
			}
			run := tierRun{
				number: 1, tier: gateslot.Tier{Command: "echo narrowed {test_targets} && echo whole {targets}", Counter: counterGoJSON},
				scopeForm: tt.scopeForm, args: tt.args,
			}
			if tt.command != "" {
				run.tier.Command = tt.command
			}
			for i, targets := range tt.invocations {
				dir := moduleDir
				if i > 0 {
					dir = filepath.Join(moduleDir, tt.laterDir)
				}
				run.invocations = append(run.invocations, invocation{dir: dir, targets: targets})
			}
			request := testRequest{goBinary: defaultGoBinary, root: moduleDir, stderr: &stderr, pipeWaitDelay: defaultPipeWaitDelay, tierTestsUnread: tt.tierTestsUnread}

			end, refusal := runInvocations(context.Background(), run, counter, nil, request, gaterun.QuietWatch{}, func(string) {})
			if err := counter.Flush(); err != nil {
				t.Fatal(err)
			}
			if end.exit != tt.wantExit || refusal != "" {
				t.Errorf("runInvocations() = exit %d, refusal %q; want exit %d and no refusal", end.exit, refusal, tt.wantExit)
			}
			if got := unrunTestLines(run, request, nil, end.left); !slices.Equal(got, tt.wantUnrun) {
				t.Errorf("unrunTestLines() = %q; want %q", got, tt.wantUnrun)
			}
			if output.String() != tt.wantOutput {
				t.Errorf("command output = %q; want %q", output.String(), tt.wantOutput)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q; want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}
