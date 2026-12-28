package shedadapters

import (
	"strings"
	"testing"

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
			name:    "AbsentRubricStencil",
			mutate:  func(cfg *BouncerConfig) { cfg.RubricStencil = "bouncer-template-rubric-absent" },
			wantErr: "RubricStencil",
		},
		{
			name:    "NegativeHardCap",
			mutate:  func(cfg *BouncerConfig) { cfg.HardCap = -1 },
			wantErr: "HardCap",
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
