// runnotices_test.go covers the commit subjects and notices a loom run builds from its slug.

package loomcore_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRunCommitSubject(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		kind loomcore.RunCommit
		want string
	}{
		{"Discussion", loomcore.RunCommitDiscussion, "loom: discussion artifacts for s1"},
		{"Description", loomcore.RunCommitDescription, "loom: change description for s1"},
		{"CarryOver", loomcore.RunCommitCarryOver, "loom: review carry-over for s1"},
		{"Webster", loomcore.RunCommitWebster, "loom: webster run record for s1"},
		{"Plan", loomcore.RunCommitPlan, "loom: plan artifacts for s1"},
		{"Parts", loomcore.RunCommitParts, "loom: parts artifacts for s1"},
		{"Status", loomcore.RunCommitStatus, "loom: status checkpoint for s1"},
		{"PullRequestRecord", loomcore.RunCommitPullRequestRecord, "loom: pull request record for s1"},
		{"AlignEntries", loomcore.RunCommitAlignEntries, "loom: re-align entries for s1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.RunCommitSubject(tt.kind, "s1"); got != tt.want {
				t.Errorf("RunCommitSubject(%d, s1) = %q; want %q", tt.kind, got, tt.want)
			}
		})
	}
}

func TestNamedSubjectsAndNoticePrefix(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		got  string
		want string
	}{
		{"DropLandedPullRequest", loomcore.DropLandedPullRequestSubject("b1"), "loom: drop the landed pull request from the landing record of b1"},
		{"BeamYamlWithoutForkedAccounts", loomcore.BeamYamlWithoutForkedAccountsSubject("b1"), "loom: commit the beam.yaml of the new beam b1 without the accounts it forked with"},
		{"ParentNoticeNamesTheRun", loomcore.ParentNoticeLine("s1", "the plan is ready"), "loom s1: the plan is ready"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.got != tt.want {
				t.Errorf("got %q; want %q", tt.got, tt.want)
			}
		})
	}
}

// TestSketchRefusedNotice pins that the notice names the refusal and gives a way forward with the slug in each command.
func TestSketchRefusedNotice(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	got := loomcore.SketchRefusedNotice("s1", "the entry has a type label")

	for _, want := range []string{
		"loom s1: the finished run's entry stays a draft task with its decision record stored: the entry has a type label; way forward: ",
		`lym board upsert '{"slug":"s1","kind":"note","labels":["sketch"]`,
		`lym board upsert '{"slug":"s1","recipe":"raddle","depends_on":[]}'`,
		"lym board set-status '{\"slug\":\"s1\",\"status\":null}'",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("SketchRefusedNotice() = %q; want it to contain %q", got, want)
		}
	}
}

func TestBeamUpWarningLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		warnings []string
		want     string
	}{
		{"NoWarningsPostsNothing", nil, ""},
		{"EveryWarningJoinsOneNotice", []string{"the dobby was not started (refused)", "could not add the runs strand (reed refused)"}, "Beam-Up brought the beam b up with warnings: the dobby was not started (refused); could not add the runs strand (reed refused)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.BeamUpWarningLine("b", tt.warnings); got != tt.want {
				t.Errorf("BeamUpWarningLine(b, %q) = %q; want %q", tt.warnings, got, tt.want)
			}
		})
	}
}
