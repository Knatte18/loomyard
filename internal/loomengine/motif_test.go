// motif_test.go holds the tier0 table of the warnings a config load logs.

package loomengine

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLoadConfig_WarnsOfADiscussionBlockInLoom verifies each worktree loom.yaml that loads with a warning.
// The value the warning is about is not read.
// It captures the process-wide log, so it does not run in parallel.
func TestLoadConfig_WarnsOfADiscussionBlockInLoom(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name     string
		loomYAML string
		wantLog  []string
	}{
		{"a discussion block, which motif.yaml owns", "discussion: {max_bounces: 1}\n", []string{"loom.discussion.max_bounces", "lym config reconcile --apply"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			board, anchor := t.TempDir(), t.TempDir()
			seedLoomConfig(t, board, ConfigTemplate())
			seedLoomConfig(t, anchor, tt.loomYAML)
			logged := logcapture.Capture(t)

			got, err := LoadConfig(configengine.Dirs{Anchor: anchor, Board: board}, "loom")
			if err != nil {
				t.Fatalf("LoadConfig() = _, %v; want nil error", err)
			}
			if got.Discussion.MaxBounces == nil || *got.Discussion.MaxBounces != 2 {
				t.Errorf("LoadConfig().Discussion.MaxBounces = %v; want 2, the motif.yaml value", got.Discussion.MaxBounces)
			}
			for _, want := range tt.wantLog {
				if !strings.Contains(logged.String(), want) {
					t.Errorf("log = %q; want a warning naming %q", logged.String(), want)
				}
			}
		})
	}
}
