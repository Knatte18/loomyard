// worktreelist_test.go tests the rules that read a pair off a repository's worktree list and off its paths on disk.

package fabriccore_test

import (
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLiveWorktreeOnBranch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name     string
		entries  []fabriclayout.WorktreeEntry
		branch   string
		wantPath string
		wantOK   bool
	}{
		{"AnotherBranchNeverMatches", []fabriclayout.WorktreeEntry{{Path: "/hub/wt1", Branch: "other"}}, "main", "", false},
		{"MainFlagDoesNotExcludeAMatch", []fabriclayout.WorktreeEntry{{Path: "/hub/prime", Branch: "main", Main: true}},
			"main", "/hub/prime", true},
		{"PrunableEntryNeverMatches", []fabriclayout.WorktreeEntry{{Path: "/hub/wt1", Branch: "main", Prunable: true}},
			"main", "", false},
		{"PrunableEntryIsSkippedForALiveOne", []fabriclayout.WorktreeEntry{
			{Path: "/hub/gone", Branch: "main", Prunable: true},
			{Path: "/hub/live", Branch: "main"},
		}, "main", "/hub/live", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotPath, gotOK := fabriccore.LiveWorktreeOnBranch(tt.entries, tt.branch)
			if gotPath != tt.wantPath || gotOK != tt.wantOK {
				t.Errorf("LiveWorktreeOnBranch(%v, %q) = (%q, %v); want (%q, %v)",
					tt.entries, tt.branch, gotPath, gotOK, tt.wantPath, tt.wantOK)
			}
		})
	}
}

func TestWorktreeListsLinked(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entries := []fabriclayout.WorktreeEntry{
		{Path: "/hub/prime", Main: true},
		{Path: "/hub/task"},
	}
	tests := []struct {
		name   string
		target string
		want   bool
	}{
		{"LinkedWorktreeIsListedUnderAnUncleanPath", "/hub/other/../task/", true},
		{"MainWorktreeNeverCounts", "/hub/prime", false},
		{"UnlistedPathIsNot", "/hub/stray", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.WorktreeListsLinked(entries, tt.target); got != tt.want {
				t.Errorf("WorktreeListsLinked(%v, %q) = %v; want %v", entries, tt.target, got, tt.want)
			}
		})
	}
}

func TestClassifyTaskPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                string
		present, registered bool
		want                fabriccore.TaskPathKind
	}{
		{"RegisteredAndPresentStands", true, true, fabriccore.TaskPathWorktree},
		{"PresentButUnregisteredIsStray", true, false, fabriccore.TaskPathStray},
		{"RegistrationWithoutADirectoryIsAbsent", false, true, fabriccore.TaskPathAbsent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.ClassifyTaskPath(tt.present, tt.registered); got != tt.want {
				t.Errorf("ClassifyTaskPath(%v, %v) = %q; want %q", tt.present, tt.registered, got, tt.want)
			}
		})
	}
}

func TestRecordPathsPresent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	names, existing := []string{"_lym", "docs", "notes"}, map[string]bool{"_lym": true, "notes": true, "other": true}
	if got, want := fabriccore.RecordPathsPresent(names, existing), []string{"_lym", "notes"}; !slices.Equal(got, want) {
		t.Errorf("RecordPathsPresent(%q, %v) = %q; want %q, the listed names that exist", names, existing, got, want)
	}
}

func TestNewestCommitTime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	older := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, times := range [][]time.Time{{older, newer}, {newer, older}} {
		if got := fabriccore.NewestCommitTime(times); !got.Equal(newer) {
			t.Errorf("NewestCommitTime(%v) = %v; want %v", times, got, newer)
		}
	}
}
