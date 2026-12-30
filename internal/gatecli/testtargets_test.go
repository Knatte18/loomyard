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
			got, _ := tierTestTargets(context.Background(), goBinary, moduleDir, run, tt.targets, nil)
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
	// Import paths past the command budget keep every target in the one command, while the narrowed list leaves ./b out.
	overBudget := []string{"./a", "./b"}
	for len(strings.Join(overBudget[2:], " ")) <= greenCommandBudget {
		overBudget = append(overBudget, fmt.Sprintf("example.com/m/package%04d", len(overBudget)))
	}
	imports := len(overBudget) - 2
	// A module whose listed packages pass the budget, so that the pattern stays the one target of its command.
	wideModule, wide := writeTierModule(t), 0
	for name := strings.Repeat("w", 200); wide*len(name) <= greenCommandBudget; wide++ {
		dir := filepath.Join(wideModule, fmt.Sprintf("%s%02d", name, wide))
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		test := "package p\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\nfunc TestP(t *testing.T) {\n\ttiergate.Require(t, 1)\n}\n"
		if err := os.WriteFile(filepath.Join(dir, "p_test.go"), []byte(test), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name        string
		invocations [][]string
		// module replaces the module the run is in when set.
		module string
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
		// peaks is what each package held in earlier runs, and room what this one may take; two packages run at once.
		peaks map[string]int64
		room  int64
		// wantCommand is the one command the run renders; empty checks none.
		wantCommand string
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
		{
			name:        "packages that fit in the memory together get the command as it is",
			invocations: [][]string{{"./a", "./b"}}, tierTestsUnread: true,
			command: "echo ran {test_targets}",
			peaks:   map[string]int64{"example.com/m/a": 60 << 20, "example.com/m/b": 60 << 20}, room: 120 << 20,
			wantOutput: "ran ./a ./b\n", wantCommand: "echo ran './a' './b'",
		},
		{
			name:        "packages with no earlier value get the command as it is",
			invocations: [][]string{{"./a", "./b"}}, tierTestsUnread: true,
			command: "echo ran {test_targets}",
			peaks:   map[string]int64{"example.com/m/a": 600 << 20}, room: 100 << 20,
			wantOutput: "ran ./a ./b\n", wantCommand: "echo ran './a' './b'",
		},
		{
			name:        "packages that would pass the memory together run apart, and the first failure's code stands",
			invocations: [][]string{{"./a", "./b"}}, tierTestsUnread: true,
			command: "set -e; echo ran {test_targets}; test {test_targets} = ./b && exit 4; exit 3",
			peaks:   map[string]int64{"example.com/m/a": 60 << 20, "example.com/m/b": 60 << 20}, room: 100 << 20,
			wantOutput: "ran ./a\nran ./b\n", wantExit: 3,
			wantStderr: "gate test: tier1 runs its 2 packages in 2 parts, one after another, " +
				"since the heaviest of them by earlier runs would together pass the 100 MB of memory the run may take\n",
		},
		{
			name:        "targets past the command budget are still split by the listed packages, an import path's earlier value included",
			invocations: [][]string{overBudget},
			command:     `printf '%s\n' {test_targets} | grep -c .`,
			peaks:       map[string]int64{"example.com/m/a": 60 << 20, "example.com/m/package0002": 60 << 20}, room: 100 << 20,
			wantOutput: fmt.Sprintf("1\n%d\n", imports),
			wantStderr: fmt.Sprintf("gate test: tier1 runs its %d packages in 2 parts, one after another, "+
				"since the heaviest of them by earlier runs would together pass the 100 MB of memory the run may take\n", imports+1),
		},
		{
			name:        "a pattern whose listed packages pass the command budget is split by them",
			invocations: [][]string{{"./..."}}, module: wideModule,
			command: `printf '%s\n' {test_targets} | grep -c .`,
			peaks:   map[string]int64{"example.com/m/a": 60 << 20, "example.com/m/" + strings.Repeat("w", 200) + "00": 60 << 20}, room: 100 << 20,
			wantOutput: fmt.Sprintf("1\n%d\n", wide),
			wantStderr: fmt.Sprintf("gate test: tier1 runs its %d packages in 2 parts, one after another, "+
				"since the heaviest of them by earlier runs would together pass the 100 MB of memory the run may take\n", wide+1),
		},
		{
			name:        "a command that names a coverage profile is not split",
			invocations: [][]string{{"./a", "./b"}}, tierTestsUnread: true,
			command: "echo ran {test_targets} -coverprofile=c.out",
			peaks:   map[string]int64{"example.com/m/a": 60 << 20, "example.com/m/b": 60 << 20}, room: 100 << 20,
			wantOutput: "ran ./a ./b -coverprofile=c.out\n",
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
				number: 1, tier: gateslot.Tier{Command: "echo narrowed {test_targets} && echo whole {targets}", Counter: counterGoJSON, Parallel: 2},
				scopeForm: tt.scopeForm, args: tt.args,
			}
			if tt.command != "" {
				run.tier.Command = tt.command
			}
			root := moduleDir
			if tt.module != "" {
				root = tt.module
			}
			for i, targets := range tt.invocations {
				dir := root
				if i > 0 {
					dir = filepath.Join(root, tt.laterDir)
				}
				run.invocations = append(run.invocations, invocation{dir: dir, targets: targets})
			}
			request := testRequest{goBinary: defaultGoBinary, root: root, stderr: &stderr, pipeWaitDelay: defaultPipeWaitDelay, tierTestsUnread: tt.tierTestsUnread}
			request.memoryRoom = func(int64) int64 { return tt.room }
			request.earlierPeaks = func(int) map[string]int64 { return tt.peaks }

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
			if tt.wantCommand != "" && !slices.Equal(end.commands, []string{tt.wantCommand}) {
				t.Errorf("rendered commands = %q; want only %q", end.commands, tt.wantCommand)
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
