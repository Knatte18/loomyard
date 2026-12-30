// redfirstgate_test.go exercises the red-first gate against a real scratch repo and real shell processes.

package loomshed

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// noTestSeamRecord is a decision record whose added entry records the bug as having no test seam.
const noTestSeamRecord = validDecisionRecord +
	"\n### Added after Discussion (parent, 2026-11-19): No test seam: the bug lives in a tmux race\n\nDecision text.\n"

func TestRedFirstGate_GitCases(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// redFirstStep is one evaluation of a row's gate.
	type redFirstStep struct {
		name string
		// commit, when set, is a file committed before the evaluation.
		commit string
		// exitCode, when set, is the code the check exits with from this step on.
		exitCode string
		// checkLog, when set, is the line the check prints from this step on.
		checkLog string
		// record, when set, replaces the decision record before the evaluation.
		record string
		// signal makes the check's shell kill itself from this step on.
		signal bool
		// final runs the entry's Final closure in place of its Gate.
		final        bool
		wantPassed   bool
		wantPending  bool
		wantTerminal bool
		wantSend     bool
		// wantSendHas is a substring of the line to the writer.
		wantSendHas  string
		wantFindings string
		// deliver reports the pending answer's line as delivered, as after a send that landed.
		deliver  bool
		wantRuns int
	}

	var refusal, verdict bytes.Buffer
	output.Err(&refusal, "the go.mod names no module")
	output.Err(&verdict, "the tiers judged none of the tests")
	// besideRefusals puts line, a call's cause line, between another call's refusal and the check's own verdict.
	besideRefusals := func(line string) string {
		return refusal.String() + gateslot.FailureReportHeader + "\n" + line + "\n" + strings.TrimSpace(verdict.String())
	}
	crash := gateslot.Unjudged{Cause: gateslot.CauseRunnerCrash, Named: "tier1 (exit 134, SIGABRT)"}.Line()
	overBudget := gateslot.BudgetLine([]string{"example.com/m/slow"}, nil, nil, false)

	tests := []struct {
		name string
		// changed are the files committed on top of the merge base;
		// a row without any wires no merge base reader.
		changed []string
		steps   []redFirstStep
	}{
		{
			name: "a hold runs nothing until a commit or the record lands",
			steps: []redFirstStep{
				{name: "the first refusal holds and offers the writer a line, the send failing", wantPending: true, wantSend: true, wantRuns: 1},
				{name: "a re-check on the same tree offers the line again and runs nothing", wantPending: true, wantSend: true, deliver: true, wantRuns: 1},
				{name: "an arrival on the same tree holds silently and runs nothing", wantPending: true, wantRuns: 1},
				{name: "an arrival on a new commit runs the check again and holds silently", commit: "b.txt", wantPending: true, wantRuns: 2},
				{name: "a commit that makes the check pass lifts the hold", commit: "c.txt", exitCode: "0", wantPassed: true, wantRuns: 3},
				{name: "a refusal after the passing run holds afresh and offers the line again", commit: "d.txt", exitCode: "4", wantPending: true, wantSend: true, deliver: true, wantRuns: 4},
				{name: "the parent's No test seam record lifts the hold", record: noTestSeamRecord, wantPassed: true, wantRuns: 4},
			},
		},
		{
			name: "the final evaluation of a held tree fails from the hold without running the check",
			steps: []redFirstStep{
				{name: "the refusal holds", wantPending: true, wantSend: true, wantRuns: 1},
				{name: "the final evaluation", final: true, wantFindings: "The diff adds or changes no test, so nothing shows the bug the fix fixes.", wantRuns: 1},
			},
		},
		{
			name:    "a diff from the merge base that changes only prose passes and runs nothing",
			changed: []string{"README.md", "stencil.md"},
			steps:   []redFirstStep{{name: "arrival", wantPassed: true}},
		},
		{
			name:    "a diff that changes code beside prose runs the check and holds",
			changed: []string{"README.md", "fix.go"},
			steps: []redFirstStep{
				{name: "arrival", wantPending: true, wantSend: true, wantSendHas: `under a title opening "No test seam"`, wantRuns: 1},
			},
		},
		{
			name: "a check whose runner crashed fails terminally, though it exits with the unjudged code",
			steps: []redFirstStep{
				{name: "arrival", checkLog: crash, exitCode: "5", wantTerminal: true, wantRuns: 1},
			},
		},
		{
			name: "a check that failed for what the diff may cause hands the writer the cause",
			steps: []redFirstStep{
				{name: "a package over its budget", checkLog: overBudget, exitCode: "1", wantFindings: verifytree.BudgetStopLead + "example.com/m/slow", wantRuns: 1},
				{name: "a refusal", checkLog: strings.TrimSpace(refusal.String()), wantFindings: "It ended before any run failed: the go.mod names no module", wantRuns: 2},
				{name: "a cause beside a budget finding", checkLog: gateslot.Unjudged{Cause: gateslot.CauseMemoryPressure, Named: "tier1 (exit 1)"}.Line() + "\n" + overBudget, wantFindings: "tier1 (exit 1)", wantRuns: 3},
				{name: "a cause beside a refusal", checkLog: besideRefusals(crash), wantFindings: "beside its verdict: the go.mod names no module", wantRuns: 4},
				{name: "a signal", checkLog: strings.TrimSpace(refusal.String()), signal: true, wantFindings: "A signal ended the red-first check", wantRuns: 5},
				{name: "a signal beside a cause", checkLog: crash, wantFindings: "A signal ended the red-first check", wantRuns: 6},
			},
		},
		{
			name: "a check the farm gives no verdict runs again and fails terminally once the farm wait is spent",
			steps: []redFirstStep{
				{name: "arrival", checkLog: besideRefusals(gateslot.Unjudged{Cause: gateslot.CauseFarmFault, Named: "tier1 (not run)"}.Line()), exitCode: "1", wantTerminal: true, wantFindings: "tier1 (not run)", wantRuns: 2},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree, verifyDir, told := newScratchRepo(t), t.TempDir(), t.TempDir()
			var mergeBase func() (string, error)
			if tt.changed != nil {
				base := gitkit.Git(t, worktree, "rev-parse", "HEAD")
				for _, changed := range tt.changed {
					gitkit.CommitFile(t, worktree, changed, "changed\n", "change "+changed)
				}
				mergeBase = func() (string, error) { return base, nil }
			}
			recordPath, exitCodePath := filepath.Join(told, "decision-record.md"), filepath.Join(told, "exit-code")
			filekit.Write(t, recordPath, validDecisionRecord)
			filekit.Write(t, exitCodePath, "4")
			checkLogPath := filepath.Join(told, "check-log")
			filekit.Write(t, checkLogPath, "")
			signalPath := filepath.Join(told, "signal")
			command := "cat " + filepath.ToSlash(checkLogPath) + "; test ! -f " + filepath.ToSlash(signalPath) + " || kill -9 $$" +
				"; exit $(cat " + filepath.ToSlash(exitCodePath) + ")"
			bugLabels := func() ([]string, error) { return []string{"area", gateslot.BugLabel}, nil }
			farmWait := &verifytree.FarmWait{Limit: time.Minute, Sleep: func(context.Context, time.Duration) error { return nil }}
			gate := NewRedFirstGate(worktree, verifyDir, "Darn-Write red-first gate", command, bugLabels, recordPath, mergeBase, nil, nil, farmWait)

			for _, step := range tt.steps {
				if step.exitCode != "" {
					filekit.Write(t, exitCodePath, step.exitCode)
				}
				if step.checkLog != "" {
					filekit.Write(t, checkLogPath, step.checkLog+"\n")
				}
				if step.signal {
					filekit.Write(t, signalPath, "")
				}
				if step.record != "" {
					filekit.Write(t, recordPath, step.record)
				}
				if step.commit != "" {
					gitkit.CommitFile(t, worktree, step.commit, "changed\n", "change "+step.commit)
				}
				closure := gate.Gate
				if step.final {
					closure = gate.Final
				}

				got, err := closure()

				if err != nil {
					t.Fatalf("%s: gate() error = %v; want nil", step.name, err)
				}
				if got.Passed != step.wantPassed || got.Pending != step.wantPending || got.Terminal != step.wantTerminal || (got.Send != "") != step.wantSend {
					t.Errorf("%s: gate() = passed %v, pending %v, terminal %v, send %q; want passed %v, pending %v, terminal %v, a send %v", step.name, got.Passed, got.Pending, got.Terminal, got.Send, step.wantPassed, step.wantPending, step.wantTerminal, step.wantSend)
				}
				if !strings.Contains(got.Send, step.wantSendHas) || strings.Contains(got.Send, "\n") {
					t.Errorf("%s: Send = %q; want one line containing %q", step.name, got.Send, step.wantSendHas)
				}
				if !strings.Contains(got.Findings, step.wantFindings) {
					t.Errorf("%s: Findings = %q; want it to contain %q", step.name, got.Findings, step.wantFindings)
				}
				if runs := len(verifyLogs(t, verifyDir)); runs != step.wantRuns {
					t.Errorf("%s: the check ran %d times; want %d", step.name, runs, step.wantRuns)
				}
				if step.wantSend && got.Delivered == nil {
					t.Errorf("%s: the pending answer has no Delivered flag; want one so the loop reports the delivery", step.name)
				}
				if step.deliver && got.Delivered != nil {
					*got.Delivered = true
				}
			}
		})
	}
}
