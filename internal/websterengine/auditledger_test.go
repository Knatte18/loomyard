// auditledger_test.go covers the audit ledger's parent/fork identity split and the ordering of RecordedAuditWarnings.

package websterengine

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins a parent finding's identity carrying its session, so one key under two sessions is two findings, and a fork finding's identity being its bare key; no RecordBatch test records one parent key under two sessions
func TestFindingIdentity_ParentKeyPerSession(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	parent := AuditViolation{Key: "parent:named-spawn:1"}
	a, b := findingIdentity("s1", parent), findingIdentity("s2", parent)
	if a == b {
		t.Errorf("same parent key under two sessions gave one identity %q", a)
	}
	if a != "s1/parent:named-spawn:1" {
		t.Errorf("parent identity = %q; want s1/parent:named-spawn:1", a)
	}

	fork := AuditViolation{TranscriptPath: "t.jsonl", Key: "fork:t.jsonl:nested-agent:1"}
	if got := findingIdentity("s1", fork); got != fork.Key {
		t.Errorf("fork identity = %q; want the bare key", got)
	}
}

//testtiming:keep pins the order of recorded warnings: batch warnings in batch-list order, not batch number, then run-level warnings last; the covering tests record a single batch
func TestRecordedAuditWarnings_BatchesThenRunLevel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	st := &State{State: runplan.State{Batches: map[int]*BatchState{1: {}, 3: {}}}}
	recordBatchWarning(st, st.Batches[1], "a", "c1", "d1")
	recordBatchWarning(st, st.Batches[3], "b", "c3", "d3")
	recordRunWarning(st, "r", "cr", "dr")

	batches := []batcher.Batch{
		{Cards: []planparser.Card{{Number: 3, Slug: "three"}}},
		{Cards: []planparser.Card{{Number: 1, Slug: "one"}}},
	}
	want := []string{
		"audit warning (c3): d3",
		"audit warning (c1): d1",
		"audit warning (cr): dr",
	}
	if got := RecordedAuditWarnings(st, batches); !reflect.DeepEqual(got, want) {
		t.Errorf("RecordedAuditWarnings = %v; want %v", got, want)
	}
}
