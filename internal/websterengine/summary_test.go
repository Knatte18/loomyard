// summary_test.go exercises the Append* helpers that add sections to the final summary.

package websterengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/summaryparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// writeSummaryFile writes raw content to path, creating its parent directory first, failing the test on any error.
func writeSummaryFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q): %v", path, err)
	}
}

// readSummaryFile returns the summary.md content under dir.
func readSummaryFile(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(summaryparser.Path(dir))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	return string(b)
}

const triageSectionHead = "\n\n## Integration suite triage\n\nThe `final` gate failed, but webster's triage did not attribute the failure to this run.\n"

const batchGateSectionHead = "\n\n## Batch gates red on unrelated failures\n\nAn attempt of each batch below judged that its cards did not cause these failures of its batch gate.\n\n"

// gateBatches are three batches in an execution order that is not their number order.
var gateBatches = []batcher.Batch{
	{Cards: []planparser.Card{{Number: 3, Slug: "third"}}},
	{Cards: []planparser.Card{{Number: 1, Slug: "first"}}},
	{Cards: []planparser.Card{{Number: 2, Slug: "second"}}},
}

// gateState returns run state whose batches 1 to 3 record the given batch gate results, nil meaning none.
func gateState(gates map[int]*websterengine.ReportBatchGate) *websterengine.State {
	batches := map[int]*websterengine.BatchState{}
	for number, gate := range gates {
		batches[number] = &websterengine.BatchState{Terminal: true, Status: websterengine.DigestStatusDone, Digest: &websterengine.Digest{Status: websterengine.DigestStatusDone, BatchGate: gate}}
	}
	return &websterengine.State{State: runplan.State{Batches: batches}}
}

const fixCommitsSectionHead = "\n\n## Verify gate fix commits\n\nThe verify-gate fixers' commits above the pre-fix head, and the PATTERN departures their messages declare.\n\n"

// TestAppendSummarySections pins each Append* helper: an empty list leaves the file byte-identical,
// and a non-empty list appends its section after the existing content in order.
func TestAppendSummarySections(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		append func(dir string) error
		// want is the full summary.md after the call.
		want string
	}{
		{
			name:   "audit warnings: empty is a no-op",
			append: func(dir string) error { return websterengine.AppendAuditWarnings(dir, nil) },
			want:   "# S\n",
		},
		{
			name:   "audit warnings: bullets follow the existing content in order",
			append: func(dir string) error { return websterengine.AppendAuditWarnings(dir, []string{"first", "second"}) },
			want:   "# S\n\n\n## Audit warnings\n\nThese findings (fork-audit policy findings, and drift about a later card) were recorded as warnings and did not stop the run.\n\n- first\n- second\n",
		},
		{
			name:   "background shells: empty is a no-op",
			append: func(dir string) error { return websterengine.AppendBackgroundShells(dir, nil) },
			want:   "# S\n",
		},
		{
			name: "background shells: one bullet per shell in order with signal and duration",
			append: func(dir string) error {
				return websterengine.AppendBackgroundShells(dir, []shuttleengine.EndedShell{
					{Label: "first", Signal: shuttleengine.SignalPayload, Outstanding: 2 * time.Minute},
					{Label: "second", Signal: shuttleengine.SignalTranscript, Outstanding: 90 * time.Second},
				})
			},
			want: "# S\n\n\n## Background shells at the run's end\n\nMaster's run ended while these background shells were still outstanding, and the run never read their results.\n\n- `first` (payload signal, outstanding 2m0s)\n- `second` (transcript signal, outstanding 1m30s)\n",
		},
		{
			name: "batch gate failures: no batch gate red on unrelated failures is a no-op",
			append: func(dir string) error {
				return websterengine.AppendBatchGateFailures(dir, gateBatches, gateState(map[int]*websterengine.ReportBatchGate{
					1: {Result: websterengine.BatchGateResultPassed},
					2: nil,
					3: {Result: websterengine.BatchGateResultFailed},
				}))
			},
			want: "# S\n",
		},
		{
			name: "batch gate failures: each red gate's unrelated failures follow the existing content in execution order",
			append: func(dir string) error {
				return websterengine.AppendBatchGateFailures(dir, gateBatches, gateState(map[int]*websterengine.ReportBatchGate{
					1: {Result: websterengine.BatchGateResultFailed, Unrelated: []string{"cmd/lym TestPins: a pin\nno card moved"}},
					2: {Result: websterengine.BatchGateResultPassed},
					3: {Result: websterengine.BatchGateResultFailed, Unrelated: []string{"internal/gitkit TestClone: a clone timeout", "guard step: a stale allowlist"}},
				}))
			},
			want: "# S\n" + batchGateSectionHead + "- `03-third`: internal/gitkit TestClone: a clone timeout; guard step: a stale allowlist\n- `01-first`: cmd/lym TestPins: a pin no card moved\n",
		},
		{
			name: "batch gate failures: a stuck batch lists its earlier attempts' gates before its own",
			append: func(dir string) error {
				st := gateState(map[int]*websterengine.ReportBatchGate{1: {Result: websterengine.BatchGateResultFailed, Unrelated: []string{"last attempt"}}})
				st.Batches[1].Status = websterengine.DigestStatusStuck
				st.Batches[1].EarlierBatchGates = []websterengine.ReportBatchGate{{Result: websterengine.BatchGateResultFailed, Unrelated: []string{"first attempt"}}}
				return websterengine.AppendBatchGateFailures(dir, gateBatches, st)
			},
			want: "# S\n" + batchGateSectionHead + "- `01-first`: first attempt\n- `01-first`: last attempt\n",
		},
		{
			name:   "integration triage: empty is a no-op",
			append: func(dir string) error { return websterengine.AppendIntegrationTriage(dir, nil, nil) },
			want:   "# S\n",
		},
		{
			name: "integration triage: flaky tests are listed by identity",
			append: func(dir string) error {
				return websterengine.AppendIntegrationTriage(dir, []string{"TestF1", "TestF2"}, nil)
			},
			want: "# S\n" + triageSectionHead + "\nFlaky (passed on rerun):\n\n- `TestF1`\n- `TestF2`\n",
		},
		{
			name: "integration triage: a verify command failure is listed apart by its first run's log",
			append: func(dir string) error {
				return websterengine.AppendIntegrationTriage(dir, []string{"TestF1"}, []string{"/v/1.log"})
			},
			want: "# S\n" + triageSectionHead + "\nFlaky (passed on rerun):\n\n- `TestF1`\n" +
				"\nVerify command failed naming no failing test (passed on rerun), first run's log:\n\n- `/v/1.log`\n",
		},
		{
			name: "fix commits: each fix commit and departure line follows the existing content",
			append: func(dir string) error {
				return websterengine.AppendVerifyGateFixCommits(dir, []websterengine.CommitLogEntry{
					{SHA: "aaa111", Subject: "fix: repair a", Departures: []string{"PATTERN-x — differs"}},
					{SHA: "bbb222", Subject: "fix: repair b"},
				})
			},
			want: "# S\n" + fixCommitsSectionHead + "- `aaa111` fix: repair a\n- `bbb222` fix: repair b\n- fix: repair a: PATTERN-x — differs\n",
		},
		{
			name: "fix commits: a non-fix commit's departure is listed beside a fix commit",
			append: func(dir string) error {
				return websterengine.AppendVerifyGateFixCommits(dir, []websterengine.CommitLogEntry{
					{SHA: "aaa111", Subject: "fix: repair a"},
					{SHA: "ccc333", Subject: "refactor: move b", Departures: []string{"PATTERN-y — moved"}},
				})
			},
			want: "# S\n" + fixCommitsSectionHead + "- `aaa111` fix: repair a\n- refactor: move b: PATTERN-y — moved\n",
		},
		{
			name: "fix commits: no fix subject appends nothing, even with a departure",
			append: func(dir string) error {
				return websterengine.AppendVerifyGateFixCommits(dir, []websterengine.CommitLogEntry{
					{SHA: "ccc333", Subject: "refactor: move b", Departures: []string{"PATTERN-y — moved"}},
				})
			},
			want: "# S\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			writeSummaryFile(t, summaryparser.Path(dir), "# S\n")

			if err := tt.append(dir); err != nil {
				t.Fatalf("append: %v", err)
			}
			if got := readSummaryFile(t, dir); got != tt.want {
				t.Errorf("summary = %q, want %q", got, tt.want)
			}
		})
	}

	t.Run("a missing summary file errors naming its path", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		err := websterengine.AppendAuditWarnings(dir, []string{"w"})
		if err == nil {
			t.Fatal("AppendAuditWarnings on missing file: want error, got nil")
		}
		if !strings.Contains(err.Error(), summaryparser.Path(dir)) {
			t.Errorf("error %q does not name path %q", err, summaryparser.Path(dir))
		}
	})
}
