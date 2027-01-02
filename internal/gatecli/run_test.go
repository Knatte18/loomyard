// run_test.go covers the pure rules of a gate call: how failed runs become the closing line and the exit code.
// It also covers how a halted call exits, which refusal a failed gate-config load becomes, and the child environment.
// It checks that run records of two calls never share a name, and spawns nothing.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWriteRecord_TwoCallsOfOneProcessKeepEachRunsRecordAndLog(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	dir := t.TempDir()
	first := &execution{ctx: context.Background(), runLogDir: dir, request: testRequest{args: []string{"-run", "X"}}}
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
	records, err := gateslot.ReadRunRecords(dir)
	if err != nil {
		t.Fatal(err)
	}
	var handPicked int
	for _, record := range records {
		if record.HandPicked {
			handPicked++
		}
	}
	if len(records) != 2 || handPicked != 1 {
		t.Errorf("records = %+v; want two, and only the one of the call that named its tests hand-picked", records)
	}
}

func TestCallFailures_NameTheFailedRunsAndKeepTheFirstFailuresCode(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	type step struct {
		run tierRun
		end runEnd
	}
	crash := runEnd{code: 134, ran: true, unjudged: []gateslot.Unjudged{crashReason}}
	tests := []struct {
		name  string
		steps []step
		// lint is a failed lint step's outcome, or empty when no lint ran.
		lint string
		// lintLacked are the reasons that lint step judged no code.
		lintLacked  []gateslot.Unjudged
		wantLabels  []string
		wantCode    int
		wantFirst   string
		wantClosing string
		// wantStayed is the closing line naming the runs that stayed off a farm the call asked for.
		wantStayed string
	}{
		{name: "PassingRunsNameNothing", steps: []step{{tierRun{number: 0}, runEnd{ran: true}}}},
		{
			name:        "ARunThatGotNoTentIsNoFailedRun",
			steps:       []step{{tierRun{number: 0}, runEnd{ran: true}}, {tierRun{number: 1}, runEnd{code: 1, halt: true, unjudged: refusedTent(true)}}},
			wantClosing: lineOf(gateslot.CauseTentRefused, "tier1 (not run)"),
		},
		{
			name: "APassingRunThatStayedOffTheFarmIsNamedWithItsCause",
			steps: []step{
				{tierRun{number: 0}, runEnd{ran: true}},
				{tierRun{number: 1}, runEnd{ran: true, stayedHere: "gate.farm.enabled is false"}},
			},
			wantStayed: "gate test: not on the farm: the call asked for the farm, and this machine ran tier1 (gate.farm.enabled is false)",
		},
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
			steps:      []step{{tierRun{number: 0}, runEnd{code: 3, blockedBy: "build"}}, {tierRun{number: 6}, runEnd{code: 3, blockedBy: "build"}}},
			wantLabels: []string{"build (exit 3)", "tier0 (blocked by the build)", "tier6 (blocked by the build)"},
			wantCode:   3,
			wantFirst:  "build",
		},
		{
			name: "EachDistinctFailedBuildIsNamedOnceBeforeTheFirstTierItBlocked",
			steps: []step{
				{tierRun{number: 0}, runEnd{code: 3, blockedBy: "build"}}, {tierRun{number: 2}, runEnd{code: 4, blockedBy: "build of tier2"}},
				{tierRun{number: 6}, runEnd{code: 3, blockedBy: "build"}},
			},
			wantLabels: []string{"build (exit 3)", "tier0 (blocked by the build)", "build of tier2 (exit 4)", "tier2 (blocked by the build of tier2)", "tier6 (blocked by the build)"},
			wantCode:   3,
			wantFirst:  "build",
		},
		{
			name: "ABuildThatLacksItsToolchainClosesWithTheMissingToolchainLineOnce",
			steps: []step{
				{tierRun{number: 0}, runEnd{code: 127, ran: true, blockedBy: "build", unjudged: []gateslot.Unjudged{lackingReason}}},
				{tierRun{number: 6}, runEnd{code: 127, ran: true, blockedBy: "build", unjudged: []gateslot.Unjudged{lackingReason}}},
			},
			wantLabels:  []string{"build (exit 127, cargo not found: an infrastructure stop, not a test failure)", "tier0 (blocked by the build)", "tier6 (blocked by the build)"},
			wantCode:    127,
			wantFirst:   "build",
			wantClosing: lineOf(gateslot.CauseMissingToolchain, "build (exit 127, cargo not found)"),
		},
		{
			name:        "ACrashAloneClosesWithTheRunnerCrashLine",
			steps:       []step{{tierRun{number: 6}, crash}},
			wantLabels:  []string{"tier6 (exit 134, a runner crash, SIGABRT, in its run and its rerun with no failing test: the code under test was not judged)"},
			wantCode:    134,
			wantFirst:   "tier6",
			wantClosing: "lym gate test: runner crash: tier6 (exit 134, SIGABRT); every failed run ended on a signal or a fatal error of the runtime with no failing test, in its run and its one rerun, so no test judged the code; way forward: re-run the same command, and when the runner crashes again, look in the runs' logs for a fault of the runtime itself, such as a .NET CLR or Go runtime error",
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
			steps:      []step{{tierRun{number: 0}, runEnd{code: 3, blockedBy: "build"}}, {tierRun{number: 2}, crash}},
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
		{
			name:        "ALintThatLackedItsProgramAloneJudgesNoCode",
			lint:        "could not run",
			lintLacked:  []gateslot.Unjudged{{Cause: gateslot.CauseMissingToolchain}},
			wantLabels:  []string{"lint comments (could not run)"},
			wantCode:    1,
			wantFirst:   "lint comments",
			wantClosing: lineOf(gateslot.CauseMissingToolchain, "lint comments (not run)"),
		},
		{
			name: "ACallWhoseOwnPicksSelectNoTestInAnyTierFails",
			steps: []step{
				{tierRun{number: 0}, runEnd{ran: true, selection: selectionEmpty}},
				{tierRun{number: 1}, runEnd{ran: true, selection: selectionEmpty}},
				{tierRun{number: 1, guardStep: true}, runEnd{ran: true, selection: selectionSome}},
			},
			wantLabels: []string{"tier0 (no test selected)", "tier1 (no test selected)"},
			wantCode:   1,
			wantFirst:  "tier0",
		},
		{
			name: "ATierThatSelectsNoTestBesideOneThatSelectsSomePasses",
			steps: []step{
				{tierRun{number: 0}, runEnd{ran: true, selection: selectionSome}},
				{tierRun{number: 1}, runEnd{ran: true, selection: selectionEmpty}},
			},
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
				failed.addLint("lint comments", tt.lint, tt.lintLacked)
			}
			failed.addNoTestSelected(testRequest{targets: []string{"crates/a"}})
			if !slices.Equal(failed.labels, tt.wantLabels) {
				t.Errorf("labels = %q; want %q", failed.labels, tt.wantLabels)
			}
			if failed.code != tt.wantCode || failed.firstFailed != tt.wantFirst {
				t.Errorf("code, firstFailed = %d, %q; want %d, %q", failed.code, failed.firstFailed, tt.wantCode, tt.wantFirst)
			}
			if got := failed.unjudged.closingLine(); got != tt.wantClosing {
				t.Errorf("closingLine() = %q; want %q", got, tt.wantClosing)
			}
			if got := failed.stayedHereLine(); got != tt.wantStayed {
				t.Errorf("stayedHereLine() = %q; want %q", got, tt.wantStayed)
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
		if !stopsCall(runEnd{code: 3, blockedBy: "build"}) || !stopsCall(runEnd{code: 7, ran: true}) || stopsCall(runEnd{ran: true}) {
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
		// wantLoadErr is whether a gate config is present and does not load.
		wantLoadErr bool
		want        []string
	}{
		{
			name: "AnUnresolvableHubAsksForARerun",
			step: loadStepResolveHub,
			err:  errors.New("boom"),
			want: []string{"boom", "re-run the same command"},
		},
		{
			name: "ADirectoryInNoWorktreeNamesLymConfigGate",
			step: loadStepResolveWorktree,
			err:  lymcwd.ErrNotAGitRepo,
			want: []string{"/x", `run "lym config gate" in a git worktree`, gateslot.RoleClause},
		},
		{
			name: "AnotherWorktreeLookupFailureAsksForARerun",
			step: loadStepResolveWorktree,
			err:  errors.New("boom"),
			want: []string{"/x", "boom", "re-run the same command"},
		},
		{
			name: "AWorktreeWithNoGateYamlIsNoConfigRefusal",
			step: loadStepWorktreeConfig,
			err:  gateslot.ErrConfigAbsent,
			want: []string{"take the step it names"},
		},
		{
			name:        "AWorktreeGateYamlThatDoesNotLoadIsAConfigRefusal",
			step:        loadStepWorktreeConfig,
			err:         errors.New("slots: below 1"),
			wantLoadErr: true,
			want:        []string{"slots: below 1", "take the step it names"},
		},
		{
			name: "AHubWithNoGateYamlNamesLymFabricReconcile",
			step: loadStepHubConfig,
			err:  gateslot.ErrConfigAbsent,
			want: []string{`run "lym fabric reconcile"`},
		},
		{
			name:        "AHubGateYamlThatDoesNotLoadIsAConfigRefusal",
			step:        loadStepHubConfig,
			err:         errors.New("slots: below 1"),
			wantLoadErr: true,
			want:        []string{"slots: below 1", "take the step it names"},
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

func TestGateEnv_DropsTheSessionsIdentityAndLaysTheHubsVariablesBeforeTheDotnetSwitches(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	base := []string{
		"KEEP=1",
		"PATH=" + strings.Join([]string{"/home/user/.claude-account1/rm-guard/0123abcd", "/usr/bin", "/opt/rm-guard-tools/bin", "/src/rm-guard/bin"}, string(os.PathListSeparator)),
		agentname.StrandNameEnv + "=a-strand",
		agentname.DoorEnv + "=1",
		logger.TraceIDEnv + "=0123456789abcdef",
		gateslot.PrebuiltLymEnv + "=/stale/lym",
		gateslot.OwnCallEntry,
		"BUILD_MARK=inherited",
		"MSBUILDDISABLENODEREUSE=0",
		"DOTNET_CLI_USE_MSBUILD_SERVER=1",
		"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=1",
		"DOTNET_CLI_UI_LANGUAGE=de",
	}
	got := gateEnv(base, envconfig.Config{Vars: map[string]string{"BUILD_MARK": "from-hub", "MSBUILDDISABLENODEREUSE": "0"}})

	want := []string{
		"KEEP=1",
		"PATH=" + strings.Join([]string{"/usr/bin", "/opt/rm-guard-tools/bin", "/src/rm-guard/bin"}, string(os.PathListSeparator)),
		"BUILD_MARK=inherited",
		"BUILD_MARK=from-hub",
		"MSBUILDDISABLENODEREUSE=1",
		"DOTNET_CLI_USE_MSBUILD_SERVER=0",
		"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true",
		"DOTNET_CLI_UI_LANGUAGE=en",
	}
	if !slices.Equal(got, want) {
		t.Errorf("gateEnv = %q; want %q", got, want)
	}
}
