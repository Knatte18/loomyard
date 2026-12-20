// recordbatch_test.go holds the rule table of the secret-file and post-batch outcomes.

package webstercore_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/webstercore"
)

func TestRecordOutcomeRules(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	secrets := []struct {
		name        string
		facts       webstercore.SecretPathFacts
		wantReasons []string
	}{
		{
			name:  "no secret hit",
			facts: webstercore.SecretPathFacts{Batch: 3, Opening: "adds a secret file", Findings: []string{"nested agent"}},
		},
		{
			name:        "shipped-pattern hit",
			facts:       webstercore.SecretPathFacts{Batch: 3, Opening: "adds a secret file", Hits: ".env (pattern .env)"},
			wantReasons: []string{"adds a secret file: .env (pattern .env)"},
		},
		{
			name: "hit beside a correctness finding",
			facts: webstercore.SecretPathFacts{
				Batch: 3, Opening: "adds a secret file", Hits: ".env (pattern .env)", Findings: []string{"nested agent", "parent write"},
			},
			wantReasons: []string{"adds a secret file: .env (pattern .env)", "nested agent", "parent write"},
		},
	}
	for _, tt := range secrets {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := webstercore.JudgeSecretPaths(tt.facts)
			if tt.wantReasons == nil {
				if got != nil {
					t.Fatalf("JudgeSecretPaths() = %+v; want nil", got)
				}
				return
			}
			if got == nil {
				t.Fatal("JudgeSecretPaths() = nil; want a failure")
			}
			if !slices.Equal(got.Reasons, tt.wantReasons) {
				t.Errorf("Reasons = %q; want %q", got.Reasons, tt.wantReasons)
			}
			reset := strings.Index(got.WayForward, "lym webster reset --to batch-start --batch 03")
			recovery := strings.Index(got.WayForward, "lym webster recover-batch 03")
			if reset < 0 || recovery < reset {
				t.Errorf("WayForward = %q; want the reset to the batch's start, then the recovery", got.WayForward)
			}
		})
	}

	due := []struct {
		name                      string
		correctness, headResolved bool
		want                      bool
	}{
		{"correctness with a resolved head", true, true, true},
		{"correctness without a resolved head", true, false, false},
		{"normal path", false, true, true},
	}
	for _, tt := range due {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := webstercore.SecretCheckDue(tt.correctness, tt.headResolved); got != tt.want {
				t.Errorf("SecretCheckDue(%t, %t) = %t; want %t", tt.correctness, tt.headResolved, got, tt.want)
			}
		})
	}

	answers := []struct {
		name  string
		facts webstercore.PostBatchFacts
		want  webstercore.PostBatchAnswer
	}{
		{"card not done", webstercore.PostBatchFacts{CardNotDone: true, Amended: true}, webstercore.PostBatchFailNotDone},
		{"failed pass", webstercore.PostBatchFacts{Failed: true, Amended: true}, webstercore.PostBatchStop},
		{"amendment", webstercore.PostBatchFacts{Amended: true}, webstercore.PostBatchFailAmended},
		{"terminal record", webstercore.PostBatchFacts{}, webstercore.PostBatchRecord},
	}
	for _, tt := range answers {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := webstercore.AnswerPostBatch(tt.facts); got != tt.want {
				t.Errorf("AnswerPostBatch(%+v) = %d; want %d", tt.facts, got, tt.want)
			}
		})
	}
}
