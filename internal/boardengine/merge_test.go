// merge_test.go — the refusal of a merge that leaves a filed part's decision id in no surviving record.

package boardengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// decisionRecordHolding returns a decision record whose Decisions section holds one decision per id.
func decisionRecordHolding(ids ...string) []byte {
	var record strings.Builder
	record.WriteString("## Decisions\n\n")
	for _, id := range ids {
		record.WriteString("### " + id + " — decision " + id + "\n\nDecision: text.\n\n")
	}
	return []byte(record.String())
}

func TestMergeKeepsEveryFiledDecision(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	b, _ := newRaddleTestBoard(t)
	run := startRaddleRun(t, b, "plan", "")
	partA, partB := raddlePart("plan-a"), raddlePart("plan-b")
	partA.Record, partB.Record = decisionRecordHolding("D1"), decisionRecordHolding("D2")
	filing := RaddleFiling{
		Sketch: "plan", Created: run.Created, Hash: "hash-1", RunEntry: "plan", Parts: []RaddleEntry{partA, partB},
		Proposal: []byte("proposal\n"), ColdProposal: []byte("cold\n"), SketchRecord: []byte("sketch record\n"),
	}
	if err := b.FileRaddle(filing); err != nil {
		t.Fatalf("FileRaddle() error = %v; want nil", err)
	}
	remove := []string{"plan-b"}
	upsert := map[string]any{"slug": "plan-a"}

	_, _, err := b.MergeTasks(remove, upsert, nil)

	if err == nil || !strings.Contains(err.Error(), "D2") || !strings.Contains(err.Error(), "--record-file") {
		t.Fatalf("MergeTasks() error = %v; want a refusal naming D2 and --record-file", err)
	}
	for _, slug := range []string{"plan-a", "plan-b"} {
		if _, found, _ := b.GetTask(slug); !found {
			t.Errorf("entry %q is gone after the refused merge; want both entries on the board", slug)
		}
	}

	if err := b.StoreDecisionRecord("plan-a", decisionRecordHolding("D1", "D2")); err != nil {
		t.Fatalf("StoreDecisionRecord() error = %v; want nil", err)
	}
	if _, _, err := b.MergeTasks(remove, upsert, nil); err != nil {
		t.Fatalf("MergeTasks() after folding the record error = %v; want nil", err)
	}
	if _, found, _ := b.GetTask("plan-b"); found {
		t.Errorf("entry plan-b is on the board after the merge; want it removed")
	}
}
