// keeper_test.go pins how the running action settles from each state its run's record can be in.
// A record of another build is read as this one reads it.

package actionengine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/actionconfig"
	"github.com/Knatte18/loomyard/internal/actionengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSettleRunning_SettlesFromTheRunRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	self := proc.SelfRecord()
	live := fmt.Sprintf(`"runner":{"pid":%d,"start_time":%q}`, self.PID, self.StartTime)
	dead := fmt.Sprintf(`"runner":{"pid":%d,"start_time":"another start"}`, self.PID)
	const notMoved = "the script succeeded, but the dobby did not start itself again on the new lym; way forward: run `lym beam stop`, then `lym beam start` in the prime"
	const late = "the script succeeded, but the dobby had not started itself again on the new lym 30 minutes later, for example with a pass still in flight; way forward: run `lym beam stop`, then `lym beam start` in the prime"
	tests := []struct {
		name string
		// record is the run's record, empty for none; HUB stands for the hub's directory.
		record  string
		machine string
		// waited is how long after the first look the second one comes.
		waited time.Duration
		// replacesLym marks a script that installed a binary the keeper's process does not run.
		// blind leaves that process no way to move to it, and reexecFailed says that it tried in vain.
		replacesLym, blind, reexecFailed bool
		// scriptDropped takes the script out of the config after the first look.
		scriptDropped          bool
		status, commit, reason string
		// succeeded says that the unsettled action carries the success of its script.
		succeeded bool
		// deaths is the count of runner deaths on the action before the settling, and wantDeaths the one after it.
		deaths, wantDeaths int
	}{
		{name: "FailureWinsOverAStopMark", record: `{` + dead + `,"commit":"c1","result":"failed","reason":"exit 3","stopped_by":"ly:orch"}`, status: "failed", commit: "c1", reason: "exit 3"},
		{name: "SuccessWinsOverAStopMark", record: `{` + dead + `,"commit":"c1","result":"done","stopped_by":"ly:orch"}`, status: "done", commit: "c1"},
		{name: "StoppedRunThatNeverStartedFails", record: `{` + dead + `,"result":"not_started","reason":"paused","stopped_by":"ly:orch"}`, status: "failed", reason: "stopped by ly:orch"},
		{name: "StopMarkWithADeadRunnerFails", record: `{` + dead + `,"commit":"c1","stopped_by":"ly:orch"}`, status: "failed", commit: "c1", reason: "stopped by ly:orch"},
		{name: "StopMarkWithALiveRunnerSettlesNothingYet", record: `{` + live + `,"stopped_by":"ly:orch"}`, waited: time.Hour, status: "running"},
		{name: "ReplacedLymShowsItsSuccessAndWaitsForTheReexec", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, waited: 28 * time.Minute, replacesLym: true, status: "running", commit: "c1", succeeded: true},
		{name: "ReplacedLymSettlesAfterHalfAnHour", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, waited: 29 * time.Minute, replacesLym: true, status: "done", commit: "c1", reason: late},
		{name: "RecordedSuccessOutlivesItsScriptInTheConfig", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, waited: 28 * time.Minute, replacesLym: true, scriptDropped: true, status: "running", commit: "c1", succeeded: true},
		{name: "ReplacedLymSettlesAtOnceWithNoReexec", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, replacesLym: true, blind: true, status: "done", commit: "c1"},
		{name: "ReplacedLymSettlesAtOnceAfterAFailedReexec", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, replacesLym: true, reexecFailed: true, status: "done", commit: "c1", reason: notMoved},
		{name: "RecordedSuccessWinsOverADeadRunner", record: `{` + dead + `,"commit":"c1","result":"done"}`, status: "done", commit: "c1"},
		{name: "UnknownKeyIsIgnored", record: `{` + live + `,"commit":"c1","result":"done","added_later":{"x":1}}`, status: "done", commit: "c1"},
		{name: "FailureKeepsItsReasonWithoutTheHubsPath", record: `{` + dead + `,"commit":"c1","result":"failed","reason":"exit 3; its output is in HUB/x/script.log"}`,
			status: "failed", commit: "c1", reason: "exit 3; its output is in x/script.log"},
		{name: "NotStartedReleasesTheActionAgainAndCountsNoDeath", record: `{` + dead + `,"result":"not_started","reason":"paused"}`, status: "", deaths: 2, wantDeaths: 2},
		{name: "LiveRunnerRunsOn", record: `{` + live + `}`, waited: time.Hour, status: "running"},
		{name: "DeadRunnerWithNoOutcomeFails", record: `{` + dead + `,"commit":"c1"}`, status: "failed", commit: "c1", reason: "the runner ended without an outcome"},
		{name: "DeadRunnerThatRecordedNoCommitReleasesTheActionAgain", record: `{` + dead + `,"holds_land_lock":true}`, status: "", wantDeaths: 1},
		{name: "DeathOnRecordFromAnEarlierLookCounts", record: `{` + dead + `,"result":"not_started","runner_died":true}`, status: "", deaths: 1, wantDeaths: 2},
		{name: "ThirdDeathInARowFails", record: `{` + dead + `}`, status: "failed", deaths: 2,
			reason: "the runner died before the script started in 3 runs in a row; what the last one printed is in " + filepath.Join("runs", "ship", "r1", "runner.log")},
		{name: "StopMarkWithADeadRunnerThatRecordedNoCommitFails", record: `{` + dead + `,"stopped_by":"ly:orch"}`, status: "failed", reason: "stopped by ly:orch"},
		{name: "UnclaimedRunIsGivenItsMinute", waited: 59 * time.Second, status: "running"},
		{name: "RunUnclaimedForAMinuteFails", waited: time.Minute, status: "failed", reason: "the runner ended without an outcome"},
		{name: "RunOfAnotherMachineFailsNamingIt", record: `{` + live + `}`, machine: "elsewhere", status: "failed", reason: `the outcome is unknown here: the run started on the machine "elsewhere"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub, boardDir := t.TempDir(), t.TempDir()
			machine := tt.machine
			if machine == "" {
				machine = "here"
			}
			boardkit.WriteBoard(t, boardDir, `{"id":1,"handle":"A1","slug":"ship","title":"Ship","kind":"action","labels":[],"issues":[],"script":"deploy",`+
				`"status":"running","action_run":"r1","action_machine":"`+machine+`","action_runner_deaths":`+strconv.Itoa(tt.deaths)+`}`)
			if tt.record != "" {
				run := filepath.Join(hub, "runs", "ship", "r1")
				if err := os.MkdirAll(run, 0o755); err != nil {
					t.Fatal(err)
				}
				record := strings.ReplaceAll(tt.record, "HUB", strings.ReplaceAll(hub, `\`, `\\`))
				if err := os.WriteFile(filepath.Join(run, "run.json"), []byte(record), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			looks := 0
			keeper := &actionengine.Keeper{
				HubDir: hub, RunsDir: filepath.Join(hub, "runs"),
				Read: func() (actionengine.Reading, error) {
					tasks, err := boardengine.ReadTasks(boardDir)
					return actionengine.Reading{Tasks: tasks, Machine: "here", IsHere: func(name string) bool { return name == "here" }}, err
				},
				OpenBoard: func() (*boardengine.Board, error) {
					return boardengine.New(boardengine.Config{Path: boardDir, Readme: "README.md", DesignPrefix: "design-", SkipGit: true}), nil
				},
				Settings: func(string) (actionconfig.Script, error) {
					looks++
					return actionconfig.Script{ReplacesLym: tt.replacesLym && !(tt.scriptDropped && looks > 1)}, nil
				},
				RunsInstalled: func() bool { return !tt.replacesLym },
				CanReexec:     func() bool { return !tt.blind },
			}

			start := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
			for _, at := range []time.Time{start, start.Add(tt.waited)} {
				if _, err := keeper.SettleRunning(at, tt.reexecFailed); err != nil {
					t.Fatalf("SettleRunning(%s) error = %v; want nil", at.Format(time.TimeOnly), err)
				}
			}

			tasks, err := boardengine.ReadTasks(boardDir)
			if err != nil {
				t.Fatal(err)
			}
			got, status := tasks[0], ""
			if got.Status != nil {
				status = *got.Status
			}
			if status != tt.status || got.ActionCommit != tt.commit || got.ActionFailure != tt.reason {
				t.Errorf("settled as %q at %q, failure %q; want %q at %q, failure %q", status, got.ActionCommit, got.ActionFailure, tt.status, tt.commit, tt.reason)
			}
			if !got.ActionSucceeded.IsZero() != tt.succeeded {
				t.Errorf("success recorded at %s; want one on record = %t", got.ActionSucceeded, tt.succeeded)
			}
			if got.ActionRunnerDeaths != tt.wantDeaths {
				t.Errorf("runner deaths = %d; want %d", got.ActionRunnerDeaths, tt.wantDeaths)
			}
		})
	}
}
