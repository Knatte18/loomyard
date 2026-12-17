// run_test.go covers the pure rules of a gate call in run.go:
// how its failed runs become the closing line and the exit code.
// It also covers how a halted call exits and which refusal a failed gate-config load becomes.
// It covers the environment its children start from too, and that run records of two calls never share a name.
// It spawns nothing.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWriteRecord_TwoCallsOfOneProcessKeepEachRunsRecordAndLog(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := t.TempDir()
	first := &execution{ctx: context.Background(), runLogDir: dir}
	second := &execution{ctx: context.Background(), runLogDir: dir}
	firstLog := first.writeRecord(gateslot.RunRecord{Tier: 1}, []byte("first\n"), "tier1")
	secondLog := second.writeRecord(gateslot.RunRecord{Tier: 1}, []byte("second\n"), "tier1")
	if firstLog == secondLog {
		t.Fatalf("writeRecord() of two calls = %q both; want a log of its own for each", firstLog)
	}
	for log, want := range map[string]string{firstLog: "first\n", secondLog: "second\n"} {
		if data, err := os.ReadFile(log); err != nil || string(data) != want {
			t.Errorf("log %s = (%q, %v); want %q", log, data, err, want)
		}
	}
}

func TestCallFailures_NameTheFailedRunsAndKeepTheFirstFailuresCode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type step struct {
		run tierRun
		end runEnd
	}
	crash := runEnd{code: 134, ran: true, crash: "SIGABRT"}
	tests := []struct {
		name  string
		steps []step
		// lint is the outcome of a lint step that found something, or empty when no lint ran.
		lint        string
		wantLabels  []string
		wantCode    int
		wantFirst   string
		wantClosing string
	}{
		{name: "PassingRunsNameNothing", steps: []step{{tierRun{number: 0}, runEnd{ran: true}}}},
		{
			name:       "TwoFailingTiersExitWithTheFirstOnesCode",
			steps:      []step{{tierRun{number: 0}, runEnd{code: 7, ran: true}}, {tierRun{number: 6}, runEnd{code: 9, ran: true}}},
			wantLabels: []string{"tier0 (exit 7)", "tier6 (exit 9)"},
			wantCode:   7,
			wantFirst:  "tier0",
		},
		{
			name:       "AFailingGuardRunIsNamedAfterItsTier",
			steps:      []step{{tierRun{number: 0}, runEnd{code: 3, ran: true}}, {tierRun{number: 0, guardStep: true}, runEnd{code: 5, ran: true}}},
			wantLabels: []string{"tier0 (exit 3)", "guard tier0 (exit 5)"},
			wantCode:   3,
			wantFirst:  "tier0",
		},
		{
			name:       "ABuildFailureIsNamedOnceBeforeTheFirstTierItBlocked",
			steps:      []step{{tierRun{number: 0}, runEnd{code: 3, blocked: true}}, {tierRun{number: 6}, runEnd{code: 3, blocked: true}}},
			wantLabels: []string{"build (exit 3)", "tier0 (blocked by the build)", "tier6 (blocked by the build)"},
			wantCode:   3,
			wantFirst:  "build",
		},
		{
			name:        "ACrashAloneClosesWithTheRunnerCrashLine",
			steps:       []step{{tierRun{number: 6}, crash}},
			wantLabels:  []string{"tier6 (exit 134, a runner crash, SIGABRT, in its run and its rerun with no failing test: the code under test was not judged)"},
			wantCode:    134,
			wantFirst:   "tier6",
			wantClosing: "lym gate test: runner crash: tier6 (exit 134, SIGABRT); every failed run ended on a signal with no failing test, in its run and its one rerun, so no test judged the code; way forward: re-run the same command, and when the runner crashes again, look in the runs' logs for a fault of the runtime itself, such as a .NET CLR or Go runtime error",
		},
		{
			name:       "ACrashBesideAFailingTierClosesWithoutTheRunnerCrashLine",
			steps:      []step{{tierRun{number: 6}, crash}, {tierRun{number: 7}, runEnd{code: 1, ran: true}}},
			wantLabels: []string{"tier6 (exit 134, a runner crash, SIGABRT, in its run and its rerun with no failing test: the code under test was not judged)", "tier7 (exit 1)"},
			wantCode:   134,
			wantFirst:  "tier6",
		},
		{
			name:       "ACrashBesideTheBuildBlockingATierClosesWithoutTheRunnerCrashLine",
			steps:      []step{{tierRun{number: 0}, runEnd{code: 3, blocked: true}}, {tierRun{number: 2}, crash}},
			wantLabels: []string{"build (exit 3)", "tier0 (blocked by the build)", "tier2 (exit 134, a runner crash, SIGABRT, in its run and its rerun with no failing test: the code under test was not judged)"},
			wantCode:   3,
			wantFirst:  "build",
		},
		{
			name:       "ALintFindingAfterAFailingTierKeepsTheTiersCodeAndComesLast",
			steps:      []step{{tierRun{number: 6}, runEnd{code: 7, ran: true}}},
			lint:       "1 finding",
			wantLabels: []string{"tier6 (exit 7)", "lint comments (1 finding)"},
			wantCode:   7,
			wantFirst:  "tier6",
		},
		{
			name:       "ALintFindingAloneExitsOne",
			steps:      []step{{tierRun{number: 6}, runEnd{ran: true}}},
			lint:       "1 finding",
			wantLabels: []string{"lint comments (1 finding)"},
			wantCode:   1,
			wantFirst:  "lint comments",
		},
		{
			name:       "ACrashBesideALintFindingClosesWithoutTheRunnerCrashLine",
			steps:      []step{{tierRun{number: 6}, crash}},
			lint:       "1 finding",
			wantLabels: []string{"tier6 (exit 134, a runner crash, SIGABRT, in its run and its rerun with no failing test: the code under test was not judged)", "lint comments (1 finding)"},
			wantCode:   134,
			wantFirst:  "tier6",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var failed callFailures
			for _, s := range tt.steps {
				failed.addRun(s.run, s.end)
			}
			if tt.lint != "" {
				failed.addLint("lint comments", tt.lint)
			}
			if !slices.Equal(failed.labels, tt.wantLabels) {
				t.Errorf("labels = %q; want %q", failed.labels, tt.wantLabels)
			}
			if failed.code != tt.wantCode || failed.firstFailed != tt.wantFirst {
				t.Errorf("code, firstFailed = %d, %q; want %d, %q", failed.code, failed.firstFailed, tt.wantCode, tt.wantFirst)
			}
			if got := failed.unjudged.closingLine(); got != tt.wantClosing {
				t.Errorf("closingLine() = %q; want %q", got, tt.wantClosing)
			}
		})
	}
}

func TestHaltedAndStoppedCalls_ExitAndSayWhatDidNotRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("HaltExitCode", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name             string
			end              runEnd
			firstFailureCode int
			want             int
		}{
			{"ARunThatFailedKeepsTheFirstFailuresCode", runEnd{code: 7, ran: true, halt: true}, 7, 7},
			{"ARunThatPassedStillExitsOne", runEnd{ran: true, halt: true}, 0, 1},
			{"ARefusalKeepsItsOwnCodeBesideAnEarlierFailure", runEnd{code: 1, halt: true}, 7, 1},
			{"ASignalKeepsItsOwnCode", runEnd{code: 143, halt: true}, 0, 143},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				if got := haltExitCode(tt.end, tt.firstFailureCode); got != tt.want {
					t.Errorf("haltExitCode(%+v, %d) = %d; want %d", tt.end, tt.firstFailureCode, got, tt.want)
				}
			})
		}
	})

	t.Run("PrintFailedRuns", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			failures []string
			halted   bool
			want     string
		}{
			{"NoFailureWritesNothing", nil, false, ""},
			{"AnEndedCallNamesTheFirstFailure", []string{"tier0 (exit 7)", "tier6 (exit 9)"}, false, gateslot.FailedRunsPrefix + "tier0 (exit 7), tier6 (exit 9); the exit code is tier0's\n"},
			{"AHaltedCallSaysLaterRunsDidNotRun", []string{"tier0 (exit 7)"}, true, gateslot.FailedRunsPrefix + "tier0 (exit 7); the exit code is tier0's; the call stopped there, so later runs did not run\n"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				var out bytes.Buffer
				first := ""
				if len(tt.failures) > 0 {
					first = "tier0"
				}
				printFailedRuns(&out, tt.failures, first, tt.halted)
				if out.String() != tt.want {
					t.Errorf("printFailedRuns wrote %q; want %q", out.String(), tt.want)
				}
			})
		}
	})

	t.Run("StopOnFail", func(t *testing.T) {
		t.Parallel()
		if got, want := stopOnFailLine("tier0", []tierRun{{number: 6}}), "gate test: --stop-on-fail ended the call after tier0 failed, so tier6 did not run"; got != want {
			t.Errorf("stopOnFailLine = %q; want %q", got, want)
		}
		if got, want := stopOnFailLine("build", []tierRun{{number: 2}, {number: 0, guardStep: true}}), "gate test: --stop-on-fail ended the call after build failed, so tier2, guard tier0 did not run"; got != want {
			t.Errorf("stopOnFailLine = %q; want %q", got, want)
		}
		if !stopsCall(runEnd{code: 3, blocked: true}) || !stopsCall(runEnd{code: 7, ran: true}) || stopsCall(runEnd{ran: true}) {
			t.Error("stopsCall: want a blocked run and a failed run to stop the call, and a passed run not to")
		}
	})
}

func TestGateLoadRefusal_NamesTheStepAndTheWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		step gateLoadStep
		err  error
		// wantLoadErr is whether a gate config is present and does not load, which the call also prints as a config refusal line.
		wantLoadErr bool
		want        []string
	}{
		{
			name: "AnUnresolvableHubAsksForARerun",
			step: loadStepResolveHub,
			err:  errors.New("boom"),
			want: []string{"gate test: boom; way forward: re-run the same command"},
		},
		{
			name: "ADirectoryInNoWorktreeNamesLymConfigGate",
			step: loadStepResolveWorktree,
			err:  lymcwd.ErrNotAGitRepo,
			want: []string{"/x is in no git worktree", `run "lym config gate" in a git worktree`, gateslot.RoleClause},
		},
		{
			name: "AnotherWorktreeLookupFailureAsksForARerun",
			step: loadStepResolveWorktree,
			err:  errors.New("boom"),
			want: []string{"resolve the worktree of /x: boom", "re-run the same command"},
		},
		{
			name: "AWorktreeWithNoGateYamlIsNoConfigRefusal",
			step: loadStepWorktreeConfig,
			err:  gateslot.ErrConfigAbsent,
			want: []string{"cannot read the worktree's gate config", "take the step it names"},
		},
		{
			name:        "AWorktreeGateYamlThatDoesNotLoadIsAConfigRefusal",
			step:        loadStepWorktreeConfig,
			err:         errors.New("slots: below 1"),
			wantLoadErr: true,
			want:        []string{"cannot read the worktree's gate config: slots: below 1", "take the step it names"},
		},
		{
			name: "AHubWithNoGateYamlNamesLymFabricReconcile",
			step: loadStepHubConfig,
			err:  gateslot.ErrConfigAbsent,
			want: []string{"the hub has no gate config", `run "lym fabric reconcile"`, "reports status: FAILED and the orch runs it"},
		},
		{
			name:        "AHubGateYamlThatDoesNotLoadIsAConfigRefusal",
			step:        loadStepHubConfig,
			err:         errors.New("slots: below 1"),
			wantLoadErr: true,
			want:        []string{"cannot read the hub's gate config: slots: below 1", "take the step it names, then re-run the same command"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			refusal, loadErr := gateLoadRefusal(tt.step, "/x", tt.err)
			for _, want := range tt.want {
				if !strings.Contains(refusal, want) {
					t.Errorf("refusal = %q; want it to hold %q", refusal, want)
				}
			}
			if (loadErr != nil) != tt.wantLoadErr || (tt.wantLoadErr && !errors.Is(loadErr, tt.err)) {
				t.Errorf("loadErr = %v; want the load's own error: %v", loadErr, tt.wantLoadErr)
			}
		})
	}
}

func TestGateEnv_DropsTheSessionsIdentityAndLaysTheHubsVariablesBeforeTheBuildServerSwitches(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	shimDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(shimDir, "git"), []byte(tenting.GitShimScriptHeader), 0o755); err != nil {
		t.Fatalf("write the shim script: %v", err)
	}
	base := []string{
		"KEEP=1",
		"PATH=" + shimDir + string(os.PathListSeparator) + "/usr/bin",
		tenting.GitShimDirEnv + "=" + shimDir,
		tenting.WorktreeEnv + "=/hub/task",
		tenting.CodeStoreEnv + "=/hub/store.git",
		agentname.StrandNameEnv + "=a-strand",
		logger.TraceIDEnv + "=0123456789abcdef",
		gateslot.PrebuiltLymEnv + "=/stale/lym",
		"BUILD_MARK=inherited",
		"MSBUILDDISABLENODEREUSE=0",
		"DOTNET_CLI_USE_MSBUILD_SERVER=1",
	}
	got := gateEnv(base, envconfig.Config{Vars: map[string]string{"BUILD_MARK": "from-hub", "MSBUILDDISABLENODEREUSE": "0"}})

	want := []string{
		"KEEP=1",
		"PATH=/usr/bin",
		"BUILD_MARK=inherited",
		"BUILD_MARK=from-hub",
		"MSBUILDDISABLENODEREUSE=1",
		"DOTNET_CLI_USE_MSBUILD_SERVER=0",
	}
	if !slices.Equal(got, want) {
		t.Errorf("gateEnv = %q; want %q", got, want)
	}
}
