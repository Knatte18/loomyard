// discussionpath_test.go tests the discussion, project record and reviews directory path accessors.
// They resolve from the anchor path of a hand-built lymcwd.Location.
// The test is pure path arithmetic, so it spawns nothing and runs untagged at Tier 1.

package loomengine

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDiscussionPaths pins the discussion directory, decision record, support log and advisor notes at the anchor.
// It also pins that DiscussionDirRel is the relative form DiscussionDir composes from.
// It pins the project record's directory, record and support log the same way, one directory per beam slug.
// It pins the reviews directory and its relative form.
// The anchored row's AnchorRel differs from "."; the accessors must follow that subpath, not the bare worktree root.
// The unanchored row's anchor path equals the worktree path.
//
//testtiming:keep pins the exact discussion and reviews paths at an anchored and an unanchored location, which the covering tests only pass through unasserted
func TestDiscussionPaths(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		anchorRel string
	}{
		{"anchored", filepath.Join("sub", "dir")},
		{"unanchored", "."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			l := &lymcwd.Location{
				HubPath:      filepath.Join("home", "user", "repo-LYMHUB"),
				WorktreeName: "repo",
				AnchorRel:    tt.anchorRel,
			}

			wantDir := filepath.Join(l.AnchorPath(), lymdirs.LymDirName, "discussion")
			if got := DiscussionDir(l); got != wantDir {
				t.Errorf("DiscussionDir() = %q; want %q", got, wantDir)
			}
			if tt.anchorRel == "." {
				if want := filepath.Join(l.WorktreePath(), lymdirs.LymDirName, "discussion"); DiscussionDir(l) != want {
					t.Errorf("DiscussionDir() = %q; want the worktree-rooted %q for an unanchored location", DiscussionDir(l), want)
				}
			}
			if got, want := DiscussionDecisionRecord(l), filepath.Join(wantDir, "decision-record.md"); got != want {
				t.Errorf("DiscussionDecisionRecord() = %q; want %q", got, want)
			}
			if got, want := DiscussionSupportLog(l), filepath.Join(wantDir, "support-log.md"); got != want {
				t.Errorf("DiscussionSupportLog() = %q; want %q", got, want)
			}
			if got, want := DiscussionRelevant(l), filepath.Join(wantDir, "relevant.md"); got != want {
				t.Errorf("DiscussionRelevant() = %q; want %q", got, want)
			}
			if got, want := DiscussionAdvisorNotes(l, "critic"), filepath.Join(wantDir, "advisor-critic.md"); got != want {
				t.Errorf("DiscussionAdvisorNotes(critic) = %q; want %q", got, want)
			}
			if got, want := DiscussionDir(l), filepath.Join(l.AnchorPath(), DiscussionDirRel()); got != want {
				t.Errorf("DiscussionDir() = %q; want it to equal the anchor joined with DiscussionDirRel(), %q", got, want)
			}
			if filepath.IsAbs(DiscussionDirRel()) {
				t.Errorf("DiscussionDirRel() = %q; want a relative path", DiscussionDirRel())
			}
			if got, want := DiscussionDecisionRecordRel(), filepath.Join(DiscussionDirRel(), "decision-record.md"); got != want {
				t.Errorf("DiscussionDecisionRecordRel() = %q; want %q", got, want)
			}
			if got, want := DiscussionDecisionRecord(l), filepath.Join(l.AnchorPath(), DiscussionDecisionRecordRel()); got != want {
				t.Errorf("DiscussionDecisionRecord() = %q; want the anchor joined with DiscussionDecisionRecordRel(), %q", got, want)
			}

			wantReviewsRel := filepath.Join(lymdirs.LymDirName, "reviews")
			if got := LoomReviewsDirRel(); got != wantReviewsRel {
				t.Errorf("LoomReviewsDirRel() = %q; want %q", got, wantReviewsRel)
			}
			if got, want := LoomReviewsDir(l), filepath.Join(l.AnchorPath(), wantReviewsRel); got != want {
				t.Errorf("LoomReviewsDir() = %q; want %q", got, want)
			}

			wantProject := filepath.Join(l.AnchorPath(), lymdirs.LymDirName, "project", "beam")
			if got := ProjectDir(l, "beam"); got != wantProject {
				t.Errorf("ProjectDir(beam) = %q; want %q", got, wantProject)
			}
			if got, want := ProjectDecisionRecord(l, "beam"), filepath.Join(wantProject, "decision-record.md"); got != want {
				t.Errorf("ProjectDecisionRecord(beam) = %q; want %q", got, want)
			}
			if got, want := ProjectSupportLog(l, "beam"), filepath.Join(wantProject, "support-log.md"); got != want {
				t.Errorf("ProjectSupportLog(beam) = %q; want %q", got, want)
			}
			if ProjectDir(l, "beam") == ProjectDir(l, "inner") {
				t.Errorf("ProjectDir() = %q for two beams; want one directory per beam slug", ProjectDir(l, "beam"))
			}
		})
	}
}
