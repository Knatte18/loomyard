package loomcli

import (
	"bytes"
	"cmp"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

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
		// row is the row the run stands at, reviewRow when empty.
		row string
		// openScope leaves the run's scope open at its row.
		openScope bool
		// wantErr is the refusal the verb answers, empty for a recorded ruling.
		wantErr string
		// wantNot is text the refusal must not contain.
		wantNot string
		// wantSilent expects a recorded ruling to notify no agent.
		wantSilent bool
	}{
		{name: "ParentRulesOnAClosedScope", in: rulingInput{by: "parent", call: "keep  the guard", finding: " D2 "}},
		{name: "PRReviewStillTakesARuling", in: rulingInput{by: "parent", call: "keep the guard", finding: "D2"}, row: "PR-Review"},
		{name: "DescribeRefusesACallThatMayAskForAChange", in: rulingInput{by: "parent", call: "keep the guard"}, row: "Describe", wantErr: "the run stands at Describe, where no agent can change the work any more; way forward: file a change"},
		{name: "DescribeRecordsANoChangeCallSilently", in: rulingInput{by: "parent", call: "keep the guard", finding: "D2", noChange: true}, row: "Describe", wantSilent: true},
		{name: "DescribeRefusesOnAnOpenScope", in: rulingInput{by: "parent", call: "keep the guard"}, row: "Describe", openScope: true, wantErr: "the run stands at Describe, where no agent can change the work any more; way forward: file a change"},
		{name: "DescribeRecordsANoChangeCallOnAnOpenScope", in: rulingInput{by: "parent", call: "keep the guard", finding: "D2", noChange: true}, row: "Describe", openScope: true, wantSilent: true},
		{name: "ArbiterLabelIsRefused", in: rulingInput{by: "arbiter", call: "keep the guard"}, wantErr: `--by is "arbiter"`},
		{name: "EmptyCallIsRefused", in: rulingInput{by: "parent", call: " "}, wantErr: "--call is empty"},
		{name: "CallTooLongForTheNoticeIsRefused", in: rulingInput{by: "parent", call: strings.Repeat("keep ", 2000)}, wantErr: decisionWayRuleTooLong},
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
			row := cmp.Or(tt.row, reviewRow)
			f.status.CurrentProducer, f.found = row, true
			f.closedRows = map[string]bool{row: !tt.openScope}
			f.pastRows = map[string]bool{row: true}
			f.liveStrands = []string{"hub:task-a:darn"}
			deps := f.deps()
			var events []hubevents.Draft
			deps.recordEvent = func(draft hubevents.Draft) { events = append(events, draft) }
			var out bytes.Buffer

			code := decisionRuleVerb(&out, "task-a", deps, tt.in)

			record := readDecisionRecord(t, f.path)
			section, sectionErr := rulingsSection(f.path)()
			if tt.wantErr != "" {
				if msg := envelope.Decode(t, out.String()).Error; code == 0 || !strings.Contains(msg, tt.wantErr) || (tt.wantNot != "" && strings.Contains(msg, tt.wantNot)) {
					t.Errorf("decisionRuleVerb() = %d, %q; want a refusal containing %q and not %q", code, msg, tt.wantErr, tt.wantNot)
				}
				if f.commits != 0 || record != prior || len(f.posts) != 0 {
					t.Errorf("commits, record, posts = %d, %q, %v; want none, the prior record and none", f.commits, record, f.posts)
				}
				if len(events) != 0 || len(f.stored) != 0 {
					t.Errorf("events, stored = %+v, %q; want neither after a refusal", events, f.stored)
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
			if len(events) != 1 || events[0].Kind != hubevents.KindSettle || events[0].Entry.Slug != "task-a" || events[0].What != "decision rule: keep the guard" {
				t.Errorf("events = %+v; want one settle event of task-a naming the ruling", events)
			}
			if len(f.stored) != 1 || string(f.stored[0]) != record {
				t.Errorf("stored = %q; want one board copy of the committed record %q", f.stored, record)
			}
			const wantNotice = "Parent ruling recorded with lym loom decision rule, in the decision record "
			const wantQuote = `: "Ruled by parent on 2026-03-03, on finding D2: keep the guard". Act on it as your parent's instruction.`
			if tt.wantSilent {
				if len(f.posts) != 0 {
					t.Errorf("posts = %+v; want none", f.posts)
				}
			} else if len(f.posts) != 1 || f.posts[0].receiver != "hub:task-a:darn" || f.posts[0].line != wantNotice+f.path+wantQuote {
				t.Errorf("posts = %+v; want one notice to hub:task-a:darn reading %q", f.posts, wantNotice+f.path+wantQuote)
			}
			const wantLine = "- Ruled by parent on 2026-03-03, on finding D2: keep the guard"
			if !strings.HasPrefix(section, "## Rulings") || !slices.Contains(strings.Split(section, "\n"), wantLine) || sectionErr != nil {
				t.Errorf("rulingsSection() = %q, %v; want a section opening with its heading and holding %q", section, sectionErr, wantLine)
			}
		})
	}
}
