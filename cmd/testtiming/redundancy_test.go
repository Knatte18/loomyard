package main

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testcover"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestJudgePackage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	run := func(name string, elapsed float64, module, own testcover.BlockSet) measuredRun {
		coverage := testcover.Coverage{Module: module, Package: own}
		return measuredRun{result: testcover.RunResult{Name: name, Elapsed: elapsed, Action: testcover.ActionPass, Coverage: coverage}}
	}
	// Blocks 0 and 1 lie in the package's own files, and blocks 2 to 4 in another package's.
	// TestNarrow's package blocks are a subset of TestWide's, and its one block of the other package is its own.
	// TestFixtureOnly covers blocks of the other package alone, so it covers nothing of its package.
	runs := []measuredRun{
		run("TestNarrow", 2, testcover.BlockSet{0, 2}, testcover.BlockSet{0}),
		run("TestWide", 1, testcover.BlockSet{0, 1, 3}, testcover.BlockSet{0, 1}),
		run("TestFixtureOnly", 1, testcover.BlockSet{4}, nil),
	}
	got := judgePackage(runs, map[string]string{"TestWide": "pins the order"})
	want := []verdict{
		{name: "TestNarrow", candidate: true, removable: true, covering: []string{"TestWide"}},
		{name: "TestWide", keep: "pins the order"},
		{name: "TestFixtureOnly", reason: testcover.ReasonNoBlocks},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("judgePackage =\n%+v\nwant\n%+v", got, want)
	}

	section := renderPackage(pkgReport{pkg: "p", tests: 3, verdicts: got})
	if wantRow := "| `TestNarrow` | `TestWide` | yes | no |\n"; !strings.Contains(section, wantRow) {
		t.Errorf("section =\n%s\nwant the row %q marking the candidate not contained module-wide", section, wantRow)
	}

	// TestSmall's only block is also TestBig's, so it is contained in the package and in the module.
	// Its keep reason leaves the classification as it is.
	containedRuns := []measuredRun{
		run("TestSmall", 2, testcover.BlockSet{0}, testcover.BlockSet{0}),
		run("TestBig", 1, testcover.BlockSet{0, 1, 2}, testcover.BlockSet{0, 1}),
	}
	gotContained := judgePackage(containedRuns, map[string]string{"TestSmall": "pins the error text"})
	wantContained := []verdict{
		{name: "TestSmall", candidate: true, removable: true, covering: []string{"TestBig"}, moduleContained: true, keep: "pins the error text"},
		{name: "TestBig"},
	}
	if !reflect.DeepEqual(gotContained, wantContained) {
		t.Fatalf("judgePackage =\n%+v\nwant\n%+v", gotContained, wantContained)
	}
}

func TestCappedRedundancyCommand(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	args := []string{"-redundancy", "-pkg", "./internal/loomcli"}
	tests := []struct {
		name    string
		environ []string
		// wantEnv is the command's environment, nil for a process that measures in place.
		wantEnv []string
	}{
		{
			name:    "AnUncappedRunStartsItselfAgainUnderTheCap",
			environ: []string{"HOME=/home/u"},
			wantEnv: []string{"HOME=/home/u", "LYM_TESTTIMING_REDUNDANCY_CAPPED=1"},
		},
		{
			name:    "TheCappedRunMeasuresInPlace",
			environ: []string{"HOME=/home/u", "LYM_TESTTIMING_REDUNDANCY_CAPPED=1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd := cappedRedundancyCommand("/opt/testtiming", args, tt.environ)
			if tt.wantEnv == nil {
				if cmd != nil {
					t.Fatalf("cappedRedundancyCommand() = %v; want nil", cmd.Args)
				}
				return
			}
			if cmd == nil {
				t.Fatal("cappedRedundancyCommand() = nil; want a command")
			}
			wantArgs := []string{"/opt/testtiming", "-redundancy", "-pkg", "./internal/loomcli"}
			if cmd.Path != "/opt/testtiming" || !slices.Equal(cmd.Args, wantArgs) {
				t.Errorf("cappedRedundancyCommand() runs %s %q; want /opt/testtiming %q", cmd.Path, cmd.Args, wantArgs)
			}
			if !slices.Equal(cmd.Env, tt.wantEnv) {
				t.Errorf("cappedRedundancyCommand().Env = %q; want %q", cmd.Env, tt.wantEnv)
			}
			if cmd.Stdout != os.Stdout || cmd.Stderr != os.Stderr || cmd.Stdin != os.Stdin {
				t.Error("cappedRedundancyCommand() does not pass this process's standard streams through")
			}
		})
	}
}

func TestRenderPackage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	rows := []struct {
		name string
		in   pkgReport
		want string
	}{
		{
			name: "candidates table and no-coverage list",
			in: pkgReport{
				pkg: "internal/x", tests: 3, wall: 0.5, serial: 0.75,
				verdicts: []verdict{
					{name: "TestA", candidate: true, removable: true, covering: []string{"TestB", "TestD"}, moduleContained: true},
					{name: "TestB"},
					{name: "TestC", reason: testcover.ReasonSkipped},
				},
			},
			want: "## internal/x\n\n" +
				"3 tests, wall 0.50s, serial 0.75s.\n\n" +
				"| Test | Covering tests | Removable | Contained module-wide |\n|---|---|---|---|\n" +
				"| `TestA` | `TestB`, `TestD` | yes | yes |\n\n" +
				"No coverage:\n\n" +
				"- `TestC`: skipped\n",
		},
		{
			name: "kept tests are listed under Kept and a kept candidate stays in the covering pool",
			in: pkgReport{
				pkg: "internal/k", tests: 4, wall: 0.5, serial: 0.75,
				verdicts: []verdict{
					{name: "TestKeptCandidate", candidate: true, covering: []string{"TestBase"}, keep: "pins the error text"},
					{name: "TestOther", candidate: true, removable: true, covering: []string{"TestKeptCandidate"}},
					{name: "TestBase"},
					{name: "TestKeptPlain", keep: "pins the ordering"},
				},
			},
			want: "## internal/k\n\n" +
				"4 tests, wall 0.50s, serial 0.75s.\n\n" +
				"| Test | Covering tests | Removable | Contained module-wide |\n|---|---|---|---|\n" +
				"| `TestOther` | `TestKeptCandidate` | yes | no |\n\n" +
				"Kept:\n\n" +
				"- `TestKeptCandidate`: pins the error text\n" +
				"- `TestKeptPlain`: pins the ordering\n\n" +
				"No test lacks coverage.\n",
		},
		{
			name: "nothing to report",
			in:   pkgReport{pkg: "internal/y", tests: 1, wall: 0.01, serial: 0.01, verdicts: []verdict{{name: "TestOnly"}}},
			want: "## internal/y\n\n1 tests, wall 0.01s, serial 0.01s.\n\nNo candidates.\n\nNo test lacks coverage.\n",
		},
		{
			name: "error",
			in:   pkgReport{pkg: "internal/z", err: "coverage binary: build\nfailed"},
			want: "## internal/z\n\nError: coverage binary: build failed\n",
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			if got := renderPackage(row.in); got != row.want {
				t.Fatalf("renderPackage =\n%q\nwant\n%q", got, row.want)
			}
		})
	}
}
