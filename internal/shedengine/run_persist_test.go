// run_persist_test.go covers the boundary between Shed and disk.
// It covers the merge against a concurrent external writer.
// It also covers the read refusals that neither create nor overwrite a status file.

package shedengine

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// assertZeroResult fails the test unless result is the Result zero value.
// Result contains a slice field, so each field is checked on its own.
func assertZeroResult(t *testing.T, result Result) {
	t.Helper()
	if result.Outcome != "" || result.HaltedProducer != "" || result.Reason != "" || result.History != nil {
		t.Errorf("Result = %+v; want the zero value", result)
	}
}

// TestRun_ExternalWriteSurvivesPersist guards against a persist that rewrites the file from an in-memory copy:
// a pause requested during a long producer call must be observed, and every externally written key must survive.
func TestRun_ExternalWriteSurvivesPersist(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	replacedProduct := json.RawMessage(`{"replaced":true}`)
	p1 := &funcProducer{}
	p1.fn = func(ctx context.Context) (Outcome, OutputPointer, error) {
		// Both mutations happen from inside the producer's own Call -- the only point in
		// the loop guaranteed to fall between the read and the persist.
		externalUpdate(t, statusPath, statusLockPath, func(cur map[string]any) {
			cur["pause_requested"] = true
			cur["product"] = replacedProduct
			cur["external_key"] = "kept"
			cur["cancel"] = map[string]any{"started_at": "2026-11-15T10:00:00Z", "machine": "neve", "remove": false}
			cur["pause_intent"] = map[string]any{"by": "orch", "at": "2026-11-15T09:00:00Z"}
		})
		return Done, OutputPointer{}, nil
	}
	p2 := fixedOutcomeProducer(Done, "")
	shed.Producers = linearChain(t, []string{"A", "B"}, []ShedProducer{p1, p2})
	seed := commonSeed("A")
	seed.Product = json.RawMessage(`{"original":true}`)
	seedStatus(t, statusPath, statusLockPath, seed)

	result, err := shed.Run(context.Background())
	if err != nil {
		t.Fatalf("Run(...) = _, %v; want nil error", err)
	}
	// The pause must be honoured at the very next iteration: the run exits RunPaused without
	// ever calling the second producer.
	if result.Outcome != RunPaused {
		t.Errorf("Result.Outcome = %q; want %q", result.Outcome, RunPaused)
	}
	if p2.calls != 0 {
		t.Errorf("p2.calls = %d; want 0 -- the external pause request must be observed before B is called", p2.calls)
	}

	got := readStatus(t, statusPath, statusLockPath)
	if got.State != StatePaused {
		t.Errorf("persisted State = %q; want %q", got.State, StatePaused)
	}
	wantCancel := &CancelIntent{StartedAt: "2026-11-15T10:00:00Z", Machine: "neve"}
	if !reflect.DeepEqual(got.Cancel, wantCancel) {
		t.Errorf("persisted Cancel = %+v; want %+v", got.Cancel, wantCancel)
	}
	wantPauseIntent := &PauseIntent{By: "orch", At: "2026-11-15T09:00:00Z"}
	if !reflect.DeepEqual(got.PauseIntent, wantPauseIntent) {
		t.Errorf("persisted PauseIntent = %+v; want %+v", got.PauseIntent, wantPauseIntent)
	}
	var gotProduct, wantProduct any
	if err := json.Unmarshal(got.Product, &gotProduct); err != nil {
		t.Fatalf("unmarshal persisted product: %v", err)
	}
	if err := json.Unmarshal(replacedProduct, &wantProduct); err != nil {
		t.Fatalf("unmarshal replaced product: %v", err)
	}
	if !reflect.DeepEqual(gotProduct, wantProduct) {
		t.Errorf("persisted Product = %s; want semantically equal to %s", got.Product, replacedProduct)
	}
	raw := readRawStatus(t, statusPath)
	if string(raw["external_key"]) != `"kept"` {
		t.Errorf("persisted external_key = %s; want %q, a key the externally written file held and the persist's type does not declare", raw["external_key"], `"kept"`)
	}
}

// TestRun_StatusFileDeletedMidRun proves the never-seed rule holds at the write as well as at the read:
// the update primitive would otherwise re-create a deleted file from a zero value.
func TestRun_StatusFileDeletedMidRun(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, statusLockPath := newTestShed(t)

	p1 := &funcProducer{}
	p1.fn = func(ctx context.Context) (Outcome, OutputPointer, error) {
		if err := os.Remove(statusPath); err != nil {
			t.Fatalf("remove status file: %v", err)
		}
		return Done, OutputPointer{}, nil
	}
	shed.Producers = []ProducerDef{{Name: "A", Producer: p1}}
	seedStatus(t, statusPath, statusLockPath, commonSeed("A"))

	_, err := shed.Run(context.Background())
	if err == nil {
		t.Fatalf("Run(...) = _, nil; want a non-nil error")
	}
	if _, statErr := os.Stat(statusPath); !os.IsNotExist(statErr) {
		t.Errorf("os.Stat(statusPath) = _, %v; want a not-exist error -- the file must not be silently re-created", statErr)
	}
}

// TestRun_MissingStatusFile covers the missing-status-file refusal: no producer is called and no status file is created.
func TestRun_MissingStatusFile(t *testing.T) {
	tiergate.Require(t, 0)
	shed, statusPath, _, _ := newTestShed(t)
	producer := fixedOutcomeProducer(Done, "")
	shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}

	result, err := shed.Run(context.Background())
	if err == nil {
		t.Fatalf("Run(...) = _, nil; want a non-nil error")
	}
	assertZeroResult(t, result)
	if producer.calls != 0 {
		t.Errorf("producer.calls = %d; want 0", producer.calls)
	}
	if _, statErr := os.Stat(statusPath); !os.IsNotExist(statErr) {
		t.Errorf("os.Stat(statusPath) = _, %v; want a not-exist error", statErr)
	}
}

// TestRun_UnrecognisedState covers a typo and the empty string as persisted state values.
// An empty state left by a partial seed would otherwise be silently treated as running, or as done.
func TestRun_UnrecognisedState(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		state State
	}{
		{"Typo", State("runing")},
		{"Empty", State("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			shed, statusPath, _, statusLockPath := newTestShed(t)
			seed := commonSeed("A")
			seed.State = tt.state
			seedStatus(t, statusPath, statusLockPath, seed)

			producer := fixedOutcomeProducer(Done, "")
			shed.Producers = []ProducerDef{{Name: "A", Producer: producer}}

			result, err := shed.Run(context.Background())
			if err == nil {
				t.Fatalf("Run(...) = _, nil; want a non-nil error")
			}
			assertZeroResult(t, result)
			if producer.calls != 0 {
				t.Errorf("producer.calls = %d; want 0", producer.calls)
			}
		})
	}
}
