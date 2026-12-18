// pawlwiring_test.go covers how the pawl run's wiring surfaces Beam-Up's warnings.
// The words of the notices are pinned in internal/loomcore.

package loomcli

import (
	"errors"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestSurfaceBeamUpWarnings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		warnings  []string
		notifyErr error
		wantPosts []string
	}{
		{name: "NoWarningsPostsNothing"},
		{
			name:      "WarningsPostOneNotice",
			warnings:  []string{"the dobby was not started (refused)", "could not add the runs strand (reed refused)"},
			wantPosts: []string{"Beam-Up brought the beam b up with warnings: the dobby was not started (refused); could not add the runs strand (reed refused)"},
		},
		{
			name:      "AFailedPostReturnsWithoutHaltingTheRow",
			warnings:  []string{"the dobby was not started (refused)"},
			notifyErr: errors.New("creel refused"),
			wantPosts: []string{"Beam-Up brought the beam b up with warnings: the dobby was not started (refused)"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var posts []string
			notify := func(line string) error {
				posts = append(posts, line)
				return tt.notifyErr
			}
			surfaceBeamUpWarnings(notify, "b", tt.warnings)
			if !slices.Equal(posts, tt.wantPosts) {
				t.Errorf("surfaceBeamUpWarnings(b, %q) posted %q; want %q", tt.warnings, posts, tt.wantPosts)
			}
		})
	}
}

func TestRunBeamUpStep(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		report    orchcli.BeamUpReport
		beamUpErr error
		notifyErr error
		wantErr   bool
		wantPosts []string
	}{
		{name: "NoWarningsPostsNothing"},
		{
			name:      "WarningsAreSurfacedAndTheRowContinues",
			report:    orchcli.BeamUpReport{Warnings: []string{"the dobby was not started (refused)"}},
			wantPosts: []string{"Beam-Up brought the beam b up with warnings: the dobby was not started (refused)"},
		},
		{
			name:      "AFailedPostNeverHaltsTheRow",
			report:    orchcli.BeamUpReport{Warnings: []string{"the dobby was not started (refused)"}},
			notifyErr: errors.New("creel refused"),
			wantPosts: []string{"Beam-Up brought the beam b up with warnings: the dobby was not started (refused)"},
		},
		{name: "ABringUpErrorHaltsTheRowWithoutANotice", beamUpErr: errors.New("refused"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var posts []string
			notify := func(line string) error {
				posts = append(posts, line)
				return tt.notifyErr
			}
			err := runBeamUpStep(func() (orchcli.BeamUpReport, error) { return tt.report, tt.beamUpErr }, notify, "b")
			if (err != nil) != tt.wantErr {
				t.Errorf("runBeamUpStep() error = %v; want error %v", err, tt.wantErr)
			}
			if !slices.Equal(posts, tt.wantPosts) {
				t.Errorf("runBeamUpStep() posted %q; want %q", posts, tt.wantPosts)
			}
		})
	}
}
