// drivehandback_test.go — tier 0 tests for the shed driver's hand-back:
// the parent messages, the stop report and the park.

package sheddriver

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDriveHandBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	baseHandBack := driveHandBack{
		RunID:    "run-1",
		Stop:     Stop{OK: true, State: "awaiting", LoopState: "awaiting"},
		Question: "widen the task?",
	}
	tests := []struct {
		name         string
		h            driveHandBack
		orchRecorded bool
		notifyErr    error
		// notifyDeclines makes Notify report sent false with no error.
		notifyDeclines bool
		parkErr        error
		// wantReport lists the substrings the written report holds.
		wantReport []string
		wantSent   int
		// wantErr is the text the hand-back's error holds;
		// empty rows expect none.
		wantErr string
		// noFrictionDir leaves the report's friction directory empty.
		noFrictionDir bool
		// unwatched has no batten watch the run.
		unwatched bool
	}{
		{
			name: "report holds the run, reason, rules, attempts, question and directories", h: baseHandBack, orchRecorded: true,
			wantReport: []string{
				"run-1", "Reason: the review needs a decision", "an awaiting stop: planned hand-back", "tackler attempt 1: verdict hand-back, cause timeout, verdict file /t/verdict.yaml",
				"widen the task?", "Friction directory: /friction", "Repair directory: /repair", "history length 4", "sent: Run run-1 stopped with a question",
				"Reason: the review needs a decision. Question: widen the task?",
			},
			wantSent: 1,
		},
		{
			name: "a judged blocked stop with no question tells the parent the run stopped and why",
			h:    driveHandBack{RunID: "run-1", Judged: true, Stop: Stop{OK: true, State: "blocked", LoopState: "blocked"}}, orchRecorded: true,
			wantReport: []string{"sent: Run run-1 stopped; stop report ", "Reason: the review needs a decision. Answer briefly"},
			wantSent:   1,
		},
		{
			name: "failed send appears in the report", h: baseHandBack, orchRecorded: true, notifyErr: errors.New("queue full"),
			wantReport: []string{"send failed (queue full): Run run-1 stopped with a question"}, wantSent: 1,
		},
		{
			name: "no orch strand queues nothing and the report carries the line", h: baseHandBack,
			wantReport: []string{"not queued, no orch strand recorded: Run run-1 stopped with a question"},
		},
		{
			name: "an empty friction directory reads none", h: baseHandBack, orchRecorded: true, noFrictionDir: true,
			wantReport: []string{"Friction directory: none"}, wantSent: 1,
		},
		{
			name: "a notice the recipe declines reads not sent", h: baseHandBack, orchRecorded: true, notifyDeclines: true,
			wantReport: []string{"not sent, the recipe sends none at this stop: Run run-1 stopped with a question"}, wantSent: 1,
		},
		{
			name: "a park that fails is the hand-back's error after the report is written", h: baseHandBack, orchRecorded: true, parkErr: errors.New("marker unwritable"),
			wantReport: []string{"sent: Run run-1 stopped with a question"}, wantSent: 1, wantErr: "marker unwritable",
		},
		{
			name: "a pause a trial asked for sends nothing",
			h:    driveHandBack{RunID: "run-1", Stop: Stop{OK: true, State: "paused", Reason: "paused after Weave, as requested by trial"}}, orchRecorded: true, unwatched: true,
			wantReport: []string{"- none, a trial or the receiving orch asked for the pause"},
		},
		{
			name: "a pause the receiving orch asked for sends nothing",
			h:    driveHandBack{RunID: "run-1", Stop: Stop{OK: true, State: "paused", Reason: "paused after Weave, as requested by ly:orch"}}, orchRecorded: true, unwatched: true,
			wantReport: []string{"- none, a trial or the receiving orch asked for the pause"},
		},
		{
			name: "a pause another orch asked for tells the parent",
			h:    driveHandBack{RunID: "run-1", Stop: Stop{OK: true, State: "paused", Reason: "paused after Weave, as requested by ly:my-beam:orch"}}, orchRecorded: true, unwatched: true,
			wantReport: []string{"sent: Run run-1 stopped; stop report "}, wantSent: 1,
		},
		{
			name: "a pause the operator asked for tells the parent",
			h:    driveHandBack{RunID: "run-1", Stop: Stop{OK: true, State: "paused", Reason: "paused after Weave, as requested by operator"}}, orchRecorded: true, unwatched: true,
			wantReport: []string{"sent: Run run-1 stopped; stop report "}, wantSent: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			var sent []string
			var parked []string
			deps := HandBackDeps{
				ReportPath: filepath.Join(root, "drive-reports", "report.md"),
				Notify: func(_ Stop, line string) (bool, error) {
					sent = append(sent, line)
					return !tt.notifyDeclines, tt.notifyErr
				},
				OrchRecorded: func() (bool, error) { return tt.orchRecorded, nil },
				NoticeOrch:   func() (string, error) { return "ly:orch", nil },
				Park: func(reportPath string) error {
					if _, err := os.Stat(reportPath); err != nil {
						t.Errorf("Park ran before the stop report was written: %v", err)
					}
					parked = append(parked, reportPath)
					return tt.parkErr
				},
				Now: func() time.Time { return time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC) },
			}
			h := tt.h
			h.ReportPath = deps.ReportPath
			report := driveReport{
				RunID:         "run-1",
				HistoryLength: 4,
				Progress:      "step 2 of 5",
				Reason:        "the review needs a decision",
				Rules:         []string{"an awaiting stop: planned hand-back"},
				Attempts:      []driveAttemptNote{{Role: TacklerRole, Number: 1, Verdict: TacklerVerdictHandBack, Cause: "timeout", VerdictPath: "/t/verdict.yaml"}},
				Question:      h.Question,
				FrictionDir:   "/friction",
				RepairDir:     "/repair",
			}

			if tt.noFrictionDir {
				report.FrictionDir = ""
			}

			err := handBackRun(deps, h, report, !tt.unwatched)

			if tt.wantErr == "" && err != nil {
				t.Fatalf("handBackRun() error = %v; want nil", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("handBackRun() error = %v; want it to hold %q", err, tt.wantErr)
			}
			data, readErr := os.ReadFile(deps.ReportPath)
			if readErr != nil {
				t.Fatalf("read the stop report: %v", readErr)
			}
			for _, want := range tt.wantReport {
				if !strings.Contains(string(data), want) {
					t.Errorf("stop report does not hold %q:\n%s", want, data)
				}
			}
			if len(sent) != tt.wantSent {
				t.Errorf("notices queued = %d; want %d", len(sent), tt.wantSent)
			}
			if len(parked) != 1 || parked[0] != deps.ReportPath {
				t.Errorf("Park calls = %q; want one, with the report path %q", parked, deps.ReportPath)
			}
		})
	}
}
