// beginbatch_test.go pins the values BeginBatch fills into the fork prompt and the strand it stops before a re-begin.
// A temp directory backs WorktreeRoot, and a fakeGit answers the HeadSHA capture.
// A recordingStopper stands in for the strand-stop seam.

package websterengine_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/batcher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// TestBeginBatch_PromptFile checks the fork prompt that BeginBatch writes under PromptsDir.
// The {{.prev_digest}} placeholder is filled from the batch that runs immediately before in execution order.
// This holds whatever the batch numbers are.
// The first batch gets the first-batch sentinel instead.
// Each card's Go-derived gate command appears in the prompt.
//
//testtiming:keep pins the prompt's predecessor digest or first-batch sentinel in execution order, the prompt path and the card gate command; the covering tests render a prompt without reading these
func TestBeginBatch_PromptFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	done := func(number int, slug, head string) *websterengine.BatchState {
		return &websterengine.BatchState{
			Slug:     slug,
			Terminal: true,
			Status:   "done",
			Digest: &websterengine.Digest{
				Batch:   fmt.Sprintf("%02d-%s", number, slug),
				Status:  websterengine.DigestStatusDone,
				HeadSHA: head,
			},
		}
	}
	reordered := func(t *testing.T, fx *beginFixture) {
		fx.Deps.Batches = []batcher.Batch{beginCard(2, "list-tests"), beginCard(1, "json-flag")}
	}

	tests := []struct {
		name    string
		prepare func(t *testing.T, fx *beginFixture)
		number  int
		want    []string
		// wantNot lists text the prompt must not contain.
		wantNot []string
	}{
		{name: "batch 1 renders the first-batch sentinel", number: 1, want: []string{"none (first batch)"}},
		{
			name: "batch N>1 renders the persisted predecessor digest",
			prepare: func(t *testing.T, fx *beginFixture) {
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{1: done(1, "json-flag", "deadbeef")}
			},
			number: 2,
			want:   []string{"01-json-flag", "done", "head_sha=deadbeef"},
		},
		{
			name: "the predecessor digest names the guard's deviations",
			prepare: func(t *testing.T, fx *beginFixture) {
				d := done(1, "json-flag", "deadbeef")
				d.Digest.Deviations = []string{"a.go", "docs/b.md"}
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{1: d}
			},
			number: 2,
			want:   []string{"scope-guard deviations=a.go,docs/b.md"},
		},
		{
			name: "the predecessor digest names the batch's pattern departures",
			prepare: func(t *testing.T, fx *beginFixture) {
				d := done(1, "json-flag", "deadbeef")
				d.Digest.Departures = []string{"1: json-flag: kept a legacy name", "1: json-flag: skipped a scan"}
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{1: d}
			},
			number: 2,
			want:   []string{"pattern departures=1: json-flag: kept a legacy name; 1: json-flag: skipped a scan"},
		},
		{
			name: "the predecessor digest names a red batch gate's unrelated failures",
			prepare: func(t *testing.T, fx *beginFixture) {
				d := done(1, "json-flag", "deadbeef")
				d.Digest.BatchGate = &websterengine.ReportBatchGate{Result: websterengine.BatchGateResultFailed, Unrelated: []string{"internal/gitkit TestClone: a clone timeout", "cmd/lym TestPins: a pin no card moved"}}
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{1: d}
			},
			number: 2,
			want:   []string{"batch gate=failed unrelated=internal/gitkit TestClone: a clone timeout; cmd/lym TestPins: a pin no card moved"},
		},
		{
			name: "a passed batch gate adds nothing to the predecessor digest",
			prepare: func(t *testing.T, fx *beginFixture) {
				d := done(1, "json-flag", "deadbeef")
				d.Digest.BatchGate = &websterengine.ReportBatchGate{Result: websterengine.BatchGateResultPassed}
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{1: d}
			},
			number:  2,
			want:    []string{"head_sha=deadbeef"},
			wantNot: []string{"batch gate="},
		},
		{
			name: "a failed batch gate naming no unrelated failure adds nothing to the predecessor digest",
			prepare: func(t *testing.T, fx *beginFixture) {
				d := done(1, "json-flag", "deadbeef")
				d.Digest.BatchGate = &websterengine.ReportBatchGate{Result: websterengine.BatchGateResultFailed}
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{1: d}
			},
			number:  2,
			want:    []string{"head_sha=deadbeef"},
			wantNot: []string{"batch gate="},
		},
		{
			name: "the predecessor digest names the batch's signature changes, each on one line",
			prepare: func(t *testing.T, fx *beginFixture) {
				d := done(1, "json-flag", "deadbeef")
				d.Digest.SignatureChanges = []websterengine.ReportSignatureChange{{Target: "pkg#F", Declared: "(a)", Built: "(a, b)", Reason: "one\ntwo"}}
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{1: d}
			},
			number: 2,
			want:   []string{"01-json-flag: done head_sha=deadbeef signature changes=pkg#F: (a) -> (a, b) (one two)"},
		},
		{
			name: "a signature change two batches back reaches the line",
			prepare: func(t *testing.T, fx *beginFixture) {
				fx.Deps.Batches = []batcher.Batch{beginCard(3, "extra"), beginCard(1, "json-flag"), beginCard(2, "list-tests")}
				far := done(3, "extra", "cafef00d")
				far.Digest.SignatureChanges = []websterengine.ReportSignatureChange{
					{Target: "pkg#Old", Declared: "()", Built: "() error", Reason: "can fail"},
					{Target: "pkg#Again", Declared: "()", Built: "(x)", Reason: "superseded"},
				}
				near := done(1, "json-flag", "deadbeef")
				near.Digest.SignatureChanges = []websterengine.ReportSignatureChange{{Target: "pkg#Again", Declared: "()", Built: "(y)", Reason: "newer"}}
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{3: far, 1: near}
			},
			number:  2,
			want:    []string{"head_sha=deadbeef signature changes=pkg#Again: () -> (y) (newer) earlier signature changes=pkg#Old: () -> () error (can fail)"},
			wantNot: []string{"superseded"},
		},
		{
			name: "reordered execution: the predecessor is the batch that ran before it",
			prepare: func(t *testing.T, fx *beginFixture) {
				reordered(t, fx)
				fx.Deps.State.Batches = map[int]*websterengine.BatchState{2: done(2, "list-tests", "cafef00d")}
			},
			number: 1,
			want:   []string{"02-list-tests", "head_sha=cafef00d"},
		},
		{
			name:    "reordered execution: the batch sitting first renders the sentinel regardless of its number",
			prepare: reordered,
			number:  2,
			want:    []string{"none (first batch)"},
		},
		{
			name: "the hub's gate tier lines render verbatim",
			prepare: func(t *testing.T, fx *beginFixture) {
				fx.Deps.GateTiers = "- tier1: unit tests\n- gate card: [1]"
			},
			number: 1,
			want:   []string{"- tier1: unit tests\n- gate card: [1]\n"},
		},
		{
			name: "the hub's rename tools render",
			prepare: func(t *testing.T, fx *beginFixture) {
				fx.Deps.Rename.Tools = []string{"rename Go symbols with `gopls rename`"}
			},
			number: 1,
			want:   []string{"- rename Go symbols with `gopls rename`\n"},
		},
		{
			name: "the prompt is worded for Master's engine",
			prepare: func(t *testing.T, fx *beginFixture) {
				fx.Deps.Engine = "codex"
			},
			number:  1,
			want:    []string{"your developer instructions"},
			wantNot: []string{"your system prompt"},
		},
		{
			name:   "each card carries its gate call, and the batch carries the batch gate call",
			number: 1,
			want: []string{
				"  - `lym gate test --gate card --card 1-json-flag`\n",
				"- `lym gate test --gate batch --card 1-json-flag`",
			},
			wantNot: []string{"{{.", "## verify:", "-run '^(", "--card 1-json-flag --main-packages"},
		},
		{
			name:   "the last batch's gate call ends with --main-packages",
			number: 2,
			want:   []string{"- `lym gate test --gate batch --card 2-list-tests --main-packages`"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fx := newBeginFixture(t)
			if tt.prepare != nil {
				tt.prepare(t, fx)
			}
			result, err := websterengine.BeginBatch(fx.Deps, tt.number)
			if err != nil {
				t.Fatalf("BeginBatch() error = %v; want nil", err)
			}
			if filepath.Dir(result.PromptPath) != fx.PromptDir {
				t.Errorf("PromptPath dir = %q; want %q", filepath.Dir(result.PromptPath), fx.PromptDir)
			}
			data, err := os.ReadFile(result.PromptPath)
			if err != nil {
				t.Fatalf("read prompt file %s: %v", result.PromptPath, err)
			}
			for _, want := range tt.want {
				if !strings.Contains(string(data), want) {
					t.Errorf("prompt file does not contain %q; got:\n%s", want, data)
				}
			}
			for _, notWant := range tt.wantNot {
				if strings.Contains(string(data), notWant) {
					t.Errorf("prompt file contains %q; want none; got:\n%s", notWant, data)
				}
			}
		})
	}
}

// TestBeginBatch_ReclaimsPriorRecoveryStrandBeforeOverwrite checks a fork begin over a prior recovery record.
// A dead recovery can keep its strand live.
// BeginBatch must stop that strand before the overwrite erases its StrandGUID.
// Otherwise the unreclaimed strand would race the fresh fork on the repo.
// A stop that fails fails the begin and leaves the record as it was.
func TestBeginBatch_ReclaimsPriorRecoveryStrandBeforeOverwrite(t *testing.T) {
	tiergate.Require(t, 0)
	fx := newBeginFixture(t)
	fx.Deps.State.Batches = map[int]*websterengine.BatchState{
		1: {Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", StrandGUID: "dead-but-live-recovery"},
	}

	t.Run("the prior strand is stopped before the record is overwritten", func(t *testing.T) {
		if _, err := websterengine.BeginBatch(fx.Deps, 1); err != nil {
			t.Fatalf("BeginBatch() error = %v; want nil", err)
		}

		if want := []string{"dead-but-live-recovery"}; !slices.Equal(fx.Stopper.Stopped, want) {
			t.Errorf("stopped = %v; want %v stopped before the record overwrite", fx.Stopper.Stopped, want)
		}
		if bs := fx.Deps.State.Batches[1]; bs.Kind != "fork" || bs.Terminal || bs.StrandGUID != "" {
			t.Errorf("Batches[1] = %+v; want a fresh non-terminal fork record with no strand", bs)
		}
	})

	t.Run("a stop failure fails the begin and keeps the record", func(t *testing.T) {
		failing := newBeginFixture(t)
		failing.Stopper.Err = errors.New("record write refused")
		failing.Deps.State.Batches = map[int]*websterengine.BatchState{
			1: {Slug: "json-flag", Kind: "recovery", Terminal: true, Status: "dead", StrandGUID: "dead-but-live-recovery"},
		}

		_, err := websterengine.BeginBatch(failing.Deps, 1)
		if !errors.Is(err, failing.Stopper.Err) {
			t.Fatalf("BeginBatch() error = %v; want it to wrap %v", err, failing.Stopper.Err)
		}
		if bs := failing.Deps.State.Batches[1]; bs.Kind != "recovery" || bs.StrandGUID != "dead-but-live-recovery" {
			t.Errorf("Batches[1] = %+v; want the recovery record kept", bs)
		}
	})
}
