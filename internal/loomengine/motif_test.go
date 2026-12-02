// motif_test.go holds the tier0 tests for the motif config.
// They cover LoadMotifConfig over worktree and hub layers, the move table,
// and the discussion block that loom.yaml no longer owns.

package loomengine

import (
	"maps"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoadMotifConfig verifies the discussion values load from motif.yaml, and a refused value names its motif key.
func TestLoadMotifConfig(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("every moved key's new path is in the template and its old name is gone", func(t *testing.T) {
		t.Parallel()
		requireMovesIntoTemplate(t, motifMovedKeys(), MotifConfigTemplate())
	})

	t.Run("the move table holds every flat discussion key", func(t *testing.T) {
		t.Parallel()
		want := map[string]string{
			"discussion_timeout_min":               "discussion.timeout_min",
			"discussion_interactive":               "discussion.interactive",
			"discussion_advisors":                  "discussion.advisors",
			"discussion_lenses":                    "discussion.lenses",
			"discussion_gate_fixer":                "discussion.gate_fixer",
			"discussion_reviewer_model":            "discussion.reviewer_model",
			"discussion_fixer_model":               "discussion.fixer_model",
			"discussion_reviewer_fan":              "discussion.reviewer_fan",
			"discussion_fixer_fan":                 "discussion.fixer_fan",
			"discussion_assist_reviewer_model":     "discussion.assist_reviewer_model",
			"discussion_assist_reviewer_fan":       "discussion.assist_reviewer_fan",
			"discussion_judge":                     "discussion.judge",
			"discussion_seed":                      "discussion.seed",
			"discussion_max_bounces":               "discussion.max_bounces",
			"discussion_hard_max_bounces":          "discussion.hard_max_bounces",
			"discussion_auto_accept":               "discussion.auto_accept",
			"discussion_review_ask_parent":         "discussion.review_ask_parent",
			"discussion_review_parent_timeout_min": "discussion.review_parent_timeout_min",
		}
		if got := motifMovedKeys(); !maps.Equal(got, want) {
			t.Errorf("motifMovedKeys() = %v; want %v", got, want)
		}
	})

	tests := []struct {
		name    string
		hubBase string
		local   string
		values  map[string]string
		wantMax *int
		wantErr []string
	}{
		{name: "the hub value loads", hubBase: "discussion: {max_bounces: 1}\n", wantMax: intPtr(1)},
		{name: "a local value wins over the hub value", hubBase: "discussion: {max_bounces: 1}\n", local: "discussion: {max_bounces: 2}\n", wantMax: intPtr(2)},
		{name: "a negative budget is refused naming its motif key", values: map[string]string{"discussion.max_bounces": "-1"}, wantErr: []string{"motif.discussion.max_bounces", "must not be negative"}},
		{name: "an advisor entry that is no mapping is refused naming its motif key", values: map[string]string{"discussion.advisors": `["sonnet[high]"]`}, wantErr: []string{"motif.discussion.advisors", "entry 1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, anchor := t.TempDir(), t.TempDir()
			seedLoomConfig(t, board, ConfigTemplate())
			switch {
			case tt.values != nil:
				seedConfigsWith(t, anchor, tt.values)
			case tt.hubBase != "":
				seedMotifConfig(t, board, tt.hubBase)
			}
			if tt.local != "" {
				writeLocalConfig(t, anchor, "motif", tt.local)
			}

			got, err := LoadMotifConfig(configengine.Dirs{Anchor: anchor, Board: board}, "motif")
			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("LoadMotifConfig() error = nil; want a refusal holding %q", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("LoadMotifConfig() error = %q; want it to contain %q", err.Error(), want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadMotifConfig() = _, %v; want nil error", err)
			}
			if got.Discussion.MaxBounces == nil || *got.Discussion.MaxBounces != *tt.wantMax {
				t.Errorf("LoadMotifConfig().Discussion.MaxBounces = %v; want %d", got.Discussion.MaxBounces, *tt.wantMax)
			}
		})
	}
}

// TestLoadConfig_WarnsOfADiscussionBlockInLoom pins the warning for a discussion block in a worktree-layer loom.yaml.
// Its value is not read.
// It captures the process-wide log, so it does not run in parallel.
func TestLoadConfig_WarnsOfADiscussionBlockInLoom(t *testing.T) {
	tiergate.Require(t, 0)
	board, anchor := t.TempDir(), t.TempDir()
	seedLoomConfig(t, board, ConfigTemplate())
	seedLoomConfig(t, anchor, "discussion: {max_bounces: 1}\n")
	logged := logcapture.Capture(t)

	got, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "loom")
	if err != nil {
		t.Fatalf("LoadConfig() = _, %v; want nil error", err)
	}
	if got.Discussion.MaxBounces == nil || *got.Discussion.MaxBounces != 2 {
		t.Errorf("LoadConfig().Discussion.MaxBounces = %v; want 2, the motif.yaml value", got.Discussion.MaxBounces)
	}
	for _, want := range []string{"loom.discussion.max_bounces", "lym config reconcile --apply"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log = %q; want a warning naming %q", logged.String(), want)
		}
	}
}
