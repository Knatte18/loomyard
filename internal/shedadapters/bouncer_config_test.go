package shedadapters

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestNewBouncer_ValidationRules(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		mutate  func(cfg *BouncerConfig)
		wantErr string
	}{
		{
			name:    "EmptyName",
			mutate:  func(cfg *BouncerConfig) { cfg.Name = "" },
			wantErr: "Name",
		},
		{
			name:    "AbsentRubricStencil",
			mutate:  func(cfg *BouncerConfig) { cfg.RubricStencil = "bouncer-template-rubric-absent" },
			wantErr: "RubricStencil",
		},
		{
			name:    "RelativeRunDir",
			mutate:  func(cfg *BouncerConfig) { cfg.RunDir = "relative/run" },
			wantErr: "RunDir",
		},
		{
			name:    "EmptyArtifactPaths",
			mutate:  func(cfg *BouncerConfig) { cfg.ArtifactPaths = nil },
			wantErr: "ArtifactPaths",
		},
		{
			name:    "RelativeArtifactPathsEntry",
			mutate:  func(cfg *BouncerConfig) { cfg.ArtifactPaths = []string{"relative/artifact.md"} },
			wantErr: "ArtifactPaths",
		},
		{
			name:    "NilReportName",
			mutate:  func(cfg *BouncerConfig) { cfg.ReportName = nil },
			wantErr: "ReportName",
		},
		{
			name:    "RelativeStencilsDir",
			mutate:  func(cfg *BouncerConfig) { cfg.StencilsDir = "relative/stencils" },
			wantErr: "StencilsDir",
		},
		{
			name:    "EmptyRubricStencil",
			mutate:  func(cfg *BouncerConfig) { cfg.RubricStencil = "" },
			wantErr: "RubricStencil",
		},
		{
			name:    "NilShuttle",
			mutate:  func(cfg *BouncerConfig) { cfg.Shuttle = nil },
			wantErr: "Shuttle",
		},
		{
			name:    "NegativeHardCap",
			mutate:  func(cfg *BouncerConfig) { cfg.HardCap = -1 },
			wantErr: "HardCap",
		},
		{
			name: "CarryOverWithEmptySegment",
			mutate: func(cfg *BouncerConfig) {
				cfg.CarryOver = func(discussionparser.CarryOver) error { return nil }
				cfg.AnchorPath = filepath.Dir(cfg.RunDir)
			},
			wantErr: "Segment",
		},
		{
			name: "CarryOverWithRelativeAnchorPath",
			mutate: func(cfg *BouncerConfig) {
				cfg.CarryOver = func(discussionparser.CarryOver) error { return nil }
				cfg.Segment = "Plan-Review"
				cfg.AnchorPath = "relative/anchor"
			},
			wantErr: "AnchorPath",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newBouncerFixture(t, withBareConfig(), withRubricName("bouncer-template-rubric-"+tt.name)).Config
			tt.mutate(&cfg)

			_, err := NewBouncer(cfg)
			if err == nil {
				t.Fatalf("NewBouncer(%+v) error = nil; want non-nil naming %q", cfg, tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("NewBouncer(...) error = %q; want it to name %q", err.Error(), tt.wantErr)
			}
		})
	}
}

// TestNewBouncer_AcceptedConfigs pins that NewBouncer accepts empty seed and judge pairs.
// It also accepts an artifact path that does not exist yet, and it defaults a nil clock.
//
//testtiming:keep pins the config shapes NewBouncer accepts: empty seed and judge pairs, a nil clock that defaults, and an artifact path that does not exist yet
func TestNewBouncer_AcceptedConfigs(t *testing.T) {
	tiergate.Require(t, 0)
	cfg := newBouncerFixture(t, withBareConfig()).Config

	b, err := NewBouncer(cfg)
	if err != nil {
		t.Fatalf("NewBouncer(...) error = %v; want nil", err)
	}
	if b.cfg.Now == nil {
		t.Error("NewBouncer(...).cfg.Now = nil; want a non-nil clock")
	}
}
