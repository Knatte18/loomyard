// keeper_test.go pins how the running action settles from each state its run's record can be in.
// A record of another build is read as this one reads it.

package actionengine_test

import (
	"fmt"
	"os"
	"path/filepath"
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
		status, commit, reason           string
	}{
		{name: "FailureWinsOverAStopMark", record: `{` + dead + `,"commit":"c1","result":"failed","reason":"exit 3","stopped_by":"ly:orch"}`, status: "failed", commit: "c1", reason: "exit 3"},
		{name: "SuccessWinsOverAStopMark", record: `{` + dead + `,"commit":"c1","result":"done","stopped_by":"ly:orch"}`, status: "done", commit: "c1"},
		{name: "StoppedRunThatNeverStartedFails", record: `{` + dead + `,"result":"not_started","reason":"paused","stopped_by":"ly:orch"}`, status: "failed", reason: "stopped by ly:orch"},
		{name: "StopMarkWithADeadRunnerFails", record: `{` + dead + `,"commit":"c1","stopped_by":"ly:orch"}`, status: "failed", commit: "c1", reason: "stopped by ly:orch"},
		{name: "StopMarkWithALiveRunnerSettlesNothingYet", record: `{` + live + `,"stopped_by":"ly:orch"}`, waited: time.Hour, status: "running"},
		{name: "ReplacedLymWaitsForTheReexec", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, waited: 28 * time.Minute, replacesLym: true, status: "running"},
		{name: "ReplacedLymSettlesAfterHalfAnHour", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, waited: 29 * time.Minute, replacesLym: true, status: "done", commit: "c1"},
		{name: "ReplacedLymSettlesAtOnceWithNoReexec", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, replacesLym: true, blind: true, status: "done", commit: "c1"},
		{name: "ReplacedLymSettlesAtOnceAfterAFailedReexec", record: `{` + dead + `,"commit":"c1","result":"done","ended":"2026-12-24T08:59:00Z"}`, replacesLym: true, reexecFailed: true, status: "done", commit: "c1"},
		{name: "RecordedSuccessWinsOverADeadRunner", record: `{` + dead + `,"commit":"c1","result":"done"}`, status: "done", commit: "c1"},
		{name: "UnknownKeyIsIgnored", record: `{` + live + `,"commit":"c1","result":"done","added_later":{"x":1}}`, status: "done", commit: "c1"},
		{name: "FailureKeepsItsReasonWithoutTheHubsPath", record: `{` + dead + `,"commit":"c1","result":"failed","reason":"exit 3; its output is in HUB/x/script.log"}`,
			status: "failed", commit: "c1", reason: "exit 3; its output is in x/script.log"},
		{name: "NotStartedReleasesTheActionAgain", record: `{` + dead + `,"result":"not_started","reason":"paused"}`, status: ""},
		{name: "LiveRunnerRunsOn", record: `{` + live + `}`, waited: time.Hour, status: "running"},
		{name: "DeadRunnerWithNoOutcomeFails", record: `{` + dead + `,"commit":"c1"}`, status: "failed", commit: "c1", reason: "the runner ended without an outcome"},
		{name: "DeadRunnerThatRecordedNoCommitReleasesTheActionAgain", record: `{` + dead + `,"holds_land_lock":true}`, status: ""},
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
				`"status":"running","action_run":"r1","action_machine":"`+machine+`"}`)
			if tt.record != "" {
				run := filepath.Join(hub, "runs", "ship", "r1")
				if err := os.MkdirAll(run, 0o755); err != nil {
					t.Fatal(err)
				}
				record := strings.ReplaceAll(tt.record, "HUB", filepath.ToSlash(hub))
				if err := os.WriteFile(filepath.Join(run, "run.json"), []byte(record), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			keeper := &actionengine.Keeper{
				HubDir: filepath.ToSlash(hub), RunsDir: filepath.Join(hub, "runs"),
				Read: func() (actionengine.Reading, error) {
					tasks, err := boardengine.ReadTasks(boardDir)
					return actionengine.Reading{Tasks: tasks, Machine: "here", IsHere: func(name string) bool { return name == "here" }}, err
				},
				OpenBoard: func() (*boardengine.Board, error) {
					return boardengine.New(boardengine.Config{Path: boardDir, Readme: "README.md", DesignPrefix: "design-", SkipGit: true}), nil
				},
				Settings: func(string) (actionconfig.Script, error) {
					return actionconfig.Script{ReplacesLym: tt.replacesLym}, nil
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
		})
	}
}
