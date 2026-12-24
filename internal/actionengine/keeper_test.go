// keeper_test.go pins how the running action settles from each state its run's record can be in.
// The records are written as files, so a record of another build is read as this one reads it.

package actionengine_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		waited                 time.Duration
		status, commit, reason string
	}{
		{name: "RecordedSuccessWinsOverADeadRunner", record: `{` + dead + `,"commit":"c1","result":"done"}`, status: "done", commit: "c1"},
		{name: "UnknownKeyIsIgnored", record: `{` + live + `,"commit":"c1","result":"done","added_later":{"x":1}}`, status: "done", commit: "c1"},
		{name: "FailureKeepsItsReasonWithoutTheHubsPath", record: `{` + dead + `,"commit":"c1","result":"failed","reason":"exit 3; its output is in HUB/x/script.log"}`,
			status: "failed", commit: "c1", reason: "exit 3; its output is in x/script.log"},
		{name: "NotStartedReleasesTheActionAgain", record: `{` + dead + `,"result":"not_started","reason":"paused"}`, status: ""},
		{name: "LiveRunnerRunsOn", record: `{` + live + `}`, waited: time.Hour, status: "running"},
		{name: "DeadRunnerWithNoOutcomeFails", record: `{` + dead + `,"commit":"c1"}`, status: "failed", commit: "c1", reason: "the runner ended without an outcome"},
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
			}

			start := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
			for _, at := range []time.Time{start, start.Add(tt.waited)} {
				if _, err := keeper.SettleRunning(at); err != nil {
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
