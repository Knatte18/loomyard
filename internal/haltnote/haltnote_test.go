// haltnote_test.go pins the halt note's rendered bytes, its tolerant parse and its file-name test.

package haltnote

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const blockedGolden = "loom halted blocked at Plan-Write\n\n" +
	"```\nthe plan lacks a card\n```\n\n" +
	"producer: Plan-Write\n" +
	"state: blocked\n" +
	"anomaly: process-signal\n" +
	"history_entries: 2\n" +
	"trace_file: /tmp/trace.log\n" +
	"\nhistory:\n" +
	"- Discussion-Write / done / 2026-01-02T03:04:05Z\n" +
	"- Plan-Write / blocked / 2026-01-02T03:05:06Z\n"

func TestRenderParse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	blocked := Note{
		Producer:       "Plan-Write",
		State:          "blocked",
		Reason:         "the plan lacks a card",
		Anomaly:        "process-signal",
		HistoryEntries: 2,
		TraceFile:      "/tmp/trace.log",
		History: []Row{
			{Producer: "Discussion-Write", Outcome: "done", At: "2026-01-02T03:04:05Z"},
			{Producer: "Plan-Write", Outcome: "blocked", At: "2026-01-02T03:05:06Z"},
		},
	}

	tests := []struct {
		name        string
		note        Note
		golden      string
		wantContain string
	}{
		{name: "blocked note with anomaly and history", note: blocked, golden: blockedGolden},
		{name: "no history", note: Note{Producer: "P", State: "failed", Reason: "r", TraceFile: "t"}, wantContain: "history:\nno history entries\n"},
		{
			name: "a routine stuck row names the producer it handed the run on to",
			note: Note{
				Producer:       "Code-Burler-Review",
				State:          "failed",
				Reason:         "r",
				HistoryEntries: 1,
				TraceFile:      "t",
				History:        []Row{{Producer: "Code-Bouncer", Outcome: "stuck", At: "2026-01-02T03:04:05Z", RoutedTo: "Code-Burler-Review"}},
			},
			wantContain: "history:\n- Code-Bouncer / stuck / 2026-01-02T03:04:05Z / routed to Code-Burler-Review\n",
		},
		{
			name: "a folded row names its repeat count and newest time before its route",
			note: Note{
				Producer:       "Code-Bouncer",
				State:          "blocked",
				Reason:         "r",
				HistoryEntries: 1,
				TraceFile:      "t",
				History: []Row{{
					Producer: "Code-Bouncer", Outcome: "stuck", At: "2026-01-02T03:04:05Z",
					Repeats: 2, LastAt: "2026-01-02T03:15:00Z", RoutedTo: "Code-Burler-Review",
				}},
			},
			wantContain: "history:\n- Code-Bouncer / stuck / 2026-01-02T03:04:05Z / repeats 2, last at 2026-01-02T03:15:00Z" +
				" / routed to Code-Burler-Review\n",
		},
		{
			name: "an agent's markdown report keeps its line breaks and its own fence inside a longer fence",
			note: Note{
				Producer:  "Darn-Write",
				State:     "blocked",
				Reason:    "## Stop report\n\n```yaml\nkind: stop\n```\n\nproducer: a line of the report",
				Anomaly:   "escalation-to-human",
				TraceFile: "t",
			},
			wantContain: "\n\n````\n## Stop report\n\n```yaml\nkind: stop\n```\n\nproducer: a line of the report\n````\n\n" +
				"producer: Darn-Write\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rendered := Render(tc.note)
			if tc.golden != "" && string(rendered) != tc.golden {
				t.Fatalf("Render bytes:\n%q\nwant:\n%q", rendered, tc.golden)
			}
			if tc.wantContain != "" && !strings.Contains(string(rendered), tc.wantContain) {
				t.Fatalf("Render %q lacks %q", rendered, tc.wantContain)
			}
			got, err := Parse(rendered)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !reflect.DeepEqual(got, tc.note) {
				t.Fatalf("Parse = %+v, want %+v", got, tc.note)
			}
		})
	}

	t.Run("unknown line is skipped", func(t *testing.T) {
		t.Parallel()
		data := []byte("loom halted blocked at Plan-Write\n\n```\nthe plan lacks a card\n```\n\n" +
			"producer: Plan-Write\nfoo: bar\nstate: blocked\nhistory_entries: 0\ntrace_file: t\n")
		got, err := Parse(data)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		want := Note{Producer: "Plan-Write", State: "blocked", Reason: "the plan lacks a card", TraceFile: "t"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Parse = %+v, want %+v", got, want)
		}
	})

	t.Run("an older note's parent fabric status section is skipped and not re-rendered", func(t *testing.T) {
		t.Parallel()
		got, err := Parse([]byte(blockedGolden + "\nparent fabric status:\na.go\nb.go\n"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		want := Note{
			Producer:       "Plan-Write",
			State:          "blocked",
			Reason:         "the plan lacks a card",
			Anomaly:        "process-signal",
			HistoryEntries: 2,
			TraceFile:      "/tmp/trace.log",
			History: []Row{
				{Producer: "Discussion-Write", Outcome: "done", At: "2026-01-02T03:04:05Z"},
				{Producer: "Plan-Write", Outcome: "blocked", At: "2026-01-02T03:05:06Z"},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Parse = %+v, want %+v", got, want)
		}
		if rendered := string(Render(got)); strings.Contains(rendered, "parent fabric status") {
			t.Fatalf("Render %q carries a parent fabric status section; want none", rendered)
		}
	})

	for name, data := range map[string]string{
		"missing state":    "producer: P\nhistory_entries: 0\n",
		"missing producer": "state: blocked\nhistory_entries: 0\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := Parse([]byte(data)); err == nil {
				t.Fatal("Parse succeeded, want an error")
			}
		})
	}
}

func TestIsNoteName(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := map[string]bool{
		"loom-halt.md":         true,
		"loom-halt-2.md":       true,
		"reflection-report.md": false,
		"loom-halt.txt":        false,
		"01-plan-write.md":     false,
		"loom-halt-x.md":       false,
	}
	for name, want := range tests {
		if got := IsNoteName(name); got != want {
			t.Errorf("IsNoteName(%q) = %v, want %v", name, got, want)
		}
	}
}
