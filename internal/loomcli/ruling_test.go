package loomcli

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDecisionRuleVerb pins that a ruling on a closed scope lands in the record's Rulings section and is committed,
// and that the landing's Rulings section lists it.
// It also pins each refusal, which writes and commits nothing, and that a refused write names no commit way forward.
func TestDecisionRuleVerb(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const reviewRow = "Code-Bouncer"
	const block = "<!-- lym:ruling %s -->\n- Ruled by parent on 2026-03-03, on finding D2: keep the guard\n"
	tests := []struct {
		name string
		in   rulingInput
		// record, when set, replaces the decision record the run starts from.
		record string
		// openScope leaves the run's scope open at its row.
		openScope bool
		// wantErr is the refusal the verb answers, empty for a recorded ruling.
		wantErr string
		// wantNot is text the refusal must not contain.
		wantNot string
	}{
		{name: "ParentRulesOnAClosedScope", in: rulingInput{by: "parent", call: "keep  the guard", finding: " D2 "}},
		{name: "ArbiterLabelIsRefused", in: rulingInput{by: "arbiter", call: "keep the guard"}, wantErr: `--by is "arbiter"`},
		{name: "EmptyCallIsRefused", in: rulingInput{by: "parent", call: " "}, wantErr: "--call is empty"},
		{
			name: "OpenScopeIsRefused", in: rulingInput{by: "parent", call: "keep the guard"}, openScope: true,
			wantErr: "the run stands at " + reviewRow + ", where the task's scope is open; " + decisionWayRuleOpenScope,
		},
		{
			name: "MalformedRulingsSectionNamesNoCommit", in: rulingInput{by: "parent", call: "keep the guard"},
			record:  decisionPriorRecord + "\n## Rulings\n\n<!-- lym:ruling parent-x1 -->\n- stray\n",
			wantErr: "has no closing line", wantNot: "lym fabric commit",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newDecisionFake(t)
			prior := decisionPriorRecord
			if tt.record != "" {
				prior = tt.record
				if err := os.WriteFile(f.path, []byte(prior), 0o644); err != nil {
					t.Fatalf("WriteFile(record) = %v; want nil", err)
				}
			}
			f.status.CurrentProducer, f.found = reviewRow, true
			f.closedRows = map[string]bool{reviewRow: !tt.openScope}
			var out bytes.Buffer

			code := decisionRuleVerb(&out, "task-a", f.deps(), tt.in)

			record := readDecisionRecord(t, f.path)
			section, sectionErr := rulingsSection(f.path)()
			if tt.wantErr != "" {
				if msg := envelope.Decode(t, out.String()).Error; code == 0 || !strings.Contains(msg, tt.wantErr) || (tt.wantNot != "" && strings.Contains(msg, tt.wantNot)) {
					t.Errorf("decisionRuleVerb() = %d, %q; want a refusal containing %q and not %q", code, msg, tt.wantErr, tt.wantNot)
				}
				if f.commits != 0 || record != prior {
					t.Errorf("commits, record = %d, %q; want none and the prior record", f.commits, record)
				}
				if tt.record == "" && (section != "" || sectionErr != nil) {
					t.Errorf("rulingsSection() after a refusal = %q, %v; want an empty section", section, sectionErr)
				}
				return
			}
			id := rulingID("parent", "D2", "keep the guard")
			if got := envelope.Decode(t, out.String()); code != 0 || got.Raw["ruling"] != id {
				t.Fatalf("decisionRuleVerb() = %d, %+v; want 0 and the ruling %q", code, got, id)
			}
			if want := decisionPriorRecord + "\n## Rulings\n\n" + strings.ReplaceAll(block, "%s", id) + "<!-- /lym:ruling " + id + " -->\n"; record != want || f.commits != 1 {
				t.Errorf("record, commits = %q, %d; want %q, 1", record, f.commits, want)
			}
			const wantLine = "- Ruled by parent on 2026-03-03, on finding D2: keep the guard"
			if !strings.HasPrefix(section, "## Rulings") || !slices.Contains(strings.Split(section, "\n"), wantLine) || sectionErr != nil {
				t.Errorf("rulingsSection() = %q, %v; want a section opening with its heading and holding %q", section, sectionErr, wantLine)
			}
		})
	}
}
