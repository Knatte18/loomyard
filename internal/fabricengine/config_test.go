// config_test.go tests the reading of fabric's configuration values.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWarpExcludePathsAddsTheHubsListToTheShippedOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	shipped := []string{
		"CLAUDE.local.md", "AGENTS.override.md", ".heddle", ".claude/settings.local.json",
		".claude/skills/board-policy/SKILL.md", "PATTERN.local.md", "pattern.local",
	}
	tests := []struct {
		name string
		file string
		want []string
	}{
		{"NoOwnList", "pathspec: docs\n", shipped},
		{"OwnPathIsAdded", "warp_exclude: mine.txt\n", append(slices.Clone(shipped), "mine.txt")},
		{
			"AShippedPathInTheOwnListIsGivenOnce",
			"warp_exclude: PATTERN.local.md mine.txt CLAUDE.local.md mine.txt\n",
			append(slices.Clone(shipped), "mine.txt"),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir()}
			file := configengine.ConfigFile(dirs.Board, "fabric")
			if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
				t.Fatalf("MkdirAll: %v", err)
			}
			if err := os.WriteFile(file, []byte(tt.file), 0o644); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}
			cfg, err := fabricengine.LoadConfig(dirs)
			if err != nil {
				t.Fatalf("LoadConfig() over %q error = %v", tt.file, err)
			}
			if got := cfg.WarpExcludePaths(); !slices.Equal(got, tt.want) {
				t.Errorf("WarpExcludePaths() over %q = %q; want %q", tt.file, got, tt.want)
			}
		})
	}
}

func TestOriginArchiveTagRetention(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	day := 24 * time.Hour
	tests := []struct {
		name   string
		days   int
		want   time.Duration
		wantOn bool
	}{
		{"Unset", 0, 0, false},
		{"Negative", -5, 0, false},
		{"OneDay", 1, day, true},
		{"NinetyDays", 90, 90 * day, true},
		{"AtTheCeiling", 36500, 36500 * day, true},
		{"AboveTheCeiling", 36501, 36500 * day, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, on := fabricengine.Config{OriginArchiveTagRetentionDays: tt.days}.OriginArchiveTagRetention()
			if got != tt.want || on != tt.wantOn {
				t.Errorf("Config{OriginArchiveTagRetentionDays: %d}.OriginArchiveTagRetention() = (%v, %v); want (%v, %v)",
					tt.days, got, on, tt.want, tt.wantOn)
			}
		})
	}
}
