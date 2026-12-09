// raddlemerge_test.go covers the merge rule that keeps every decision of a removed raddle part in a filed part's record.

package boardengine_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMergeKeepsRaddleDecisions files part-a (D1), part-b (D2) and part-c (D1, D2) from one Sketch, then merges.
// A merge whose surviving records hold every removed decision passes; any other is refused and writes nothing.
func TestMergeKeepsRaddleDecisions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		remove      []string
		kept        string
		wantRefused bool
	}{
		{"KeptPartHoldsEveryDecision", []string{"part-a", "part-b"}, "part-c", false},
		{"AnotherFiledPartHoldsTheDecision", []string{"part-a"}, "part-b", false},
		{"KeptPartLacksADecision", []string{"part-b", "part-c"}, "part-a", true},
		{"NewSlugHoldsNoRecord", []string{"part-a", "part-b", "part-c"}, "merged", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			b := boardengine.New(boardengine.Config{Path: t.TempDir(), Readme: readmeFile, DesignPrefix: "proposal-", Types: testTypes, Labels: testLabels, SkipGit: true})
			fileRaddlePart(t, b, "part-a", "D1")
			fileRaddlePart(t, b, "part-b", "D2")
			fileRaddlePart(t, b, "part-c", "D1", "D2")

			_, _, err := b.MergeTasks(tt.remove, map[string]any{"slug": tt.kept, "title": "Merged", "labels": bugLabels}, nil)

			if !tt.wantRefused {
				if err != nil {
					t.Fatalf("MergeTasks() error = %v; want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "--record-file") {
				t.Fatalf("MergeTasks() error = %v; want a refusal naming the record store", err)
			}
			for _, slug := range tt.remove {
				if _, found, _ := b.GetTask(slug); !found {
					t.Errorf("GetTask(%s) found = false; want the refused merge to remove nothing", slug)
				}
			}
		})
	}
}

// fileRaddlePart upserts slug as a part filed from the Sketch sk and stores its decision record, which holds ids.
func fileRaddlePart(t *testing.T, b *boardengine.Board, slug string, ids ...string) {
	t.Helper()
	body := boardengine.RaddlePartBodyPrefix("sk") + ".\n"
	if _, err := b.UpsertTask(map[string]any{"slug": slug, "title": slug, "kind": boardengine.KindTask, "labels": bugLabels, "body": body}); err != nil {
		t.Fatalf("UpsertTask(%s): %v", slug, err)
	}
	var record strings.Builder
	record.WriteString("## Decisions\n\n")
	for _, id := range ids {
		fmt.Fprintf(&record, "### %s — Call\n\nThe call.\n\n", id)
	}
	if err := b.StoreDecisionRecord(slug, []byte(record.String())); err != nil {
		t.Fatalf("StoreDecisionRecord(%s): %v", slug, err)
	}
}
