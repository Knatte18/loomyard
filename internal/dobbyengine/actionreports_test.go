// actionreports_test.go pins who is told of an action that ended or waits for its release, how often, and with what.

package dobbyengine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestActionReports_TellEachStateOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const output = "the output's last line"
	report := func(status string, change func(*ActionReport)) ActionReport {
		r := ActionReport{Slug: "ship", Handle: "A1", Script: "deploy", Key: status, Status: status, Waiting: []string{"T2 after"}}
		if status != "draft" {
			r.Commit, r.Settled = "c1", newLoopClock().now()
		}
		if status == "failed" {
			r.Failure, r.Output, r.LogPath = "the script exited with code 3", output, "/runs/script.log"
		}
		if change != nil {
			change(&r)
		}
		return r
	}
	operators := func(r *ActionReport) { r.OperatorRelease = true }
	tests := []struct {
		name   string
		report ActionReport
		// postErr fails the first post of each kind.
		postErr error
		// notice, failed and knockOff are texts of the one line each channel gets, none where it gets no line.
		notice, failed, knockOff []string
	}{
		{name: "Done", report: report("done", nil), notice: []string{"A1 ship is done", "deploy", "c1"}},
		{name: "DoneWithARestartOwed", report: report("done", func(r *ActionReport) { r.RestartOwed = true }), notice: []string{"A1 ship is done", "lym beam start"}},
		{name: "DoneOfAnOperatorsScript", report: report("done", operators), notice: []string{"A1 ship is done"}},
		{name: "Failed", report: report("failed", nil), failed: []string{"exited with code 3", "c1", output, "/runs/script.log", "T2 after"}},
		{name: "FailedOfAnOperatorsScriptLongAgoIsStillTold", report: report("failed", func(r *ActionReport) { r.OperatorRelease, r.Settled = true, r.Settled.Add(-2*time.Hour) }), failed: []string{output}, knockOff: []string{"exited with code 3", "T2 after"}},
		{name: "ForgottenDraft", report: report("draft", nil), notice: []string{"A1 ship is a draft", "lym board set-status"}},
		{name: "ForgottenDraftOfAnOperatorsScript", report: report("draft", operators), notice: []string{"only the operator"}, knockOff: []string{"is a draft"}},
		{name: "AFailedPostIsTriedAgain", report: report("failed", operators), postErr: errors.New("no orch"), failed: []string{output}, knockOff: []string{"exited with code 3"}},
		{name: "ADoneActionSettledLongAgoIsNoNews", report: report("done", func(r *ActionReport) { r.Settled = r.Settled.Add(-2 * time.Hour) })},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := newPassHarness(t)
			var failed, knockOffs []string
			failFirst := func(lines *[]string) func(string) error {
				tries := 0
				return func(line string) error {
					if tries++; tries == 1 && tt.postErr != nil {
						return tt.postErr
					}
					*lines = append(*lines, line)
					return nil
				}
			}
			postFailed, postKnockOff := failFirst(&failed), failFirst(&knockOffs)
			h.d.deps.KnockOff.Slack = func(_ context.Context, line string) error { return postKnockOff(line) }
			h.d.deps.Actions = ActionDeps{
				SettleRunning: func(time.Time, bool) (ActionStep, error) { return ActionStep{}, nil },
				StartNext:     func(time.Time) (ActionStep, error) { return ActionStep{}, nil },
				Reports: func(func(slug, key string) bool) ([]ActionReport, error) {
					return []ActionReport{tt.report}, nil
				},
				PostFailed: func(_ context.Context, line string, operatorRelease bool) error {
					if operatorRelease != tt.report.OperatorRelease {
						t.Errorf("PostFailed(operatorRelease = %t); want %t", operatorRelease, tt.report.OperatorRelease)
					}
					return postFailed(line)
				},
			}

			h.tick(true)
			h.tick(true)
			h.restartDobby()
			h.tick(true)

			requireOneLine(t, "notice", h.fake.notices, tt.notice)
			requireOneLine(t, "failed-action line", failed, tt.failed)
			requireOneLine(t, "knock-off", knockOffs, tt.knockOff)
			if slices.ContainsFunc(knockOffs, func(line string) bool { return strings.Contains(line, output) }) {
				t.Errorf("the knock-off %q holds the script's output; want none of it", knockOffs)
			}
		})
	}
}

// requireOneLine fails the test unless lines is one line that holds every text of wants, or none when wants is empty.
func requireOneLine(t *testing.T, what string, lines, wants []string) {
	t.Helper()
	if want := min(len(wants), 1); len(lines) != want {
		t.Errorf("%d lines went out as a %s: %q; want %d", len(lines), what, lines, want)
		return
	}
	for _, want := range wants {
		if !strings.Contains(lines[0], want) {
			t.Errorf("the %s %q lacks %q", what, lines[0], want)
		}
	}
}
