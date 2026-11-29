// validateprogress_test.go pins validate-plan's stage lines on stderr:
// silent inside the quiet period, each stage named as it starts once the run is past it,
// and a stage that is still running named again on a timer until the run ends.

package loomcli

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestValidatePlanCmd_NamesItsStagesOnStderrPastTheQuietPeriod runs validate-plan over a valid plan on a frozen clock.
// Stdout carries the ok envelope alone in every row.
func TestValidatePlanCmd_NamesItsStagesOnStderrPastTheQuietPeriod(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	frozen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name  string
		quiet time.Duration
		// merged gives the command one writer for stdout and stderr.
		merged bool
		want   []string
	}{
		{name: "a run inside its quiet period writes nothing on stderr", quiet: time.Hour},
		{name: "a run whose stderr is its stdout writes the envelope alone", quiet: 0, merged: true},
		{
			name:  "a run past its quiet period names each stage as it starts",
			quiet: 0,
			want: []string{
				"validate-plan: 0s: parse the plan",
				"validate-plan: 0s: load the language and gate config",
				"validate-plan: 0s: read the implementer's run record",
				"validate-plan: 0s: plan format and quarry resolve checks",
				"validate-plan: 0s: card-fabric-reference and fabric-vocabulary-name checks",
				"validate-plan: 0s: edit-test-file check through quarry's file listing",
				"validate-plan: 0s: done-card and overview-frame checks",
				"validate-plan: 0s: PATTERN checks against the decision record and the base PATTERN.md, read through git",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := planFixture(t, t.TempDir(), t.TempDir(), true)
			c.progress = &stageReporter{quiet: tt.quiet, repeat: time.Hour, now: func() time.Time { return frozen }}
			c.env.PlanIndex = planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", c.progress.report)

			cmd := c.validatePlanCmd()
			var out, stderr bytes.Buffer
			var errWriter io.Writer = &stderr
			if tt.merged {
				errWriter = &out
			}
			cmd.SetOut(&out)
			cmd.SetErr(errWriter)
			cmd.SetArgs(nil)
			if exitCode := clihelp.RunRoot(cmd, &out); exitCode != 0 {
				t.Fatalf("exit code = %d; want 0 (stdout: %q, stderr: %q)", exitCode, out.String(), stderr.String())
			}
			envelope.RequireOK(t, out.String())
			if tt.merged && strings.Contains(out.String(), "validate-plan: ") {
				t.Errorf("merged output = %q; want no stage line", out.String())
			}

			var got []string
			if stderr.Len() > 0 {
				got = strings.Split(strings.TrimSuffix(stderr.String(), "\n"), "\n")
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("stderr lines = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestStageReporter_NamesARunningStageOnItsTimersUntilTheRunEnds drives the production reporter on a fake clock.
// A stage started inside the quiet period is named when that period runs out and again every repeat interval.
// Nothing is written once the run has ended.
func TestStageReporter_NamesARunningStageOnItsTimersUntilTheRunEnds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		r := newStageReporter()
		var stdout, stderr bytes.Buffer
		end := r.start(&stderr, &stdout)
		r.report("slow check")

		steps := []struct {
			after time.Duration
			want  string
		}{
			{after: 2 * time.Second},
			{after: time.Second, want: "validate-plan: 3s: slow check\n"},
			{after: 15 * time.Second, want: "validate-plan: 3s: slow check\nvalidate-plan: 18s: slow check\n"},
		}
		for _, step := range steps {
			time.Sleep(step.after)
			synctest.Wait()
			if got := stderr.String(); got != step.want {
				t.Errorf("stderr after a further %s = %q; want %q", step.after, got, step.want)
			}
		}

		end()
		written := stderr.String()
		r.report("later check")
		time.Sleep(time.Minute)
		synctest.Wait()
		if got := stderr.String(); got != written {
			t.Errorf("stderr after the run ended = %q; want %q", got, written)
		}
	})
}
