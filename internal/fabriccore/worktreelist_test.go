// worktreelist_test.go tests the rules that read a pair off a repository's worktree list and off its paths on disk.

package fabriccore_test

import (
	"path/filepath"
	"reflect"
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
		{"SingleMatch", []fabriclayout.WorktreeEntry{{Path: "/hub/wt1", Branch: "main"}}, "main", "/hub/wt1", true},
		{"NoMatch", []fabriclayout.WorktreeEntry{{Path: "/hub/wt1", Branch: "other"}}, "main", "", false},
		{"DetachedNeverMatches", []fabriclayout.WorktreeEntry{{Path: "/hub/wt1", Branch: "(detached)"}}, "main", "", false},
		{"TheCallersOwnBranchStillMatches", []fabriclayout.WorktreeEntry{{Path: "/hub/wt-self", Branch: "task-branch"}},
			"task-branch", "/hub/wt-self", true},
		{"ForwardSlashPathIsNormalized", []fabriclayout.WorktreeEntry{{Path: "C:/hub/wt1", Branch: "main"}},
			"main", filepath.FromSlash("C:/hub/wt1"), true},
		{"MainFlagPlaysNoRole", []fabriclayout.WorktreeEntry{
			{Path: "/hub/wt-main", Branch: "other", Main: true},
			{Path: "/hub/wt-match", Branch: "main"},
		}, "main", "/hub/wt-match", true},
		{"MainFlagDoesNotExcludeAMatch", []fabriclayout.WorktreeEntry{{Path: "/hub/prime", Branch: "main", Main: true}},
			"main", "/hub/prime", true},
		{"PrunableEntryNeverMatches", []fabriclayout.WorktreeEntry{{Path: "/hub/wt1", Branch: "main", Prunable: true}},
			"main", "", false},
		{"PrunableEntryIsSkippedForALiveOne", []fabriclayout.WorktreeEntry{
			{Path: "/hub/gone", Branch: "main", Prunable: true},
			{Path: "/hub/live", Branch: "main"},
		}, "main", "/hub/live", true},
		{"NoEntriesMatchNothing", nil, "main", "", false},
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
		{"LinkedWorktreeIsListed", "/hub/task", true},
		{"UncleanTargetIsCleaned", "/hub/other/../task/", true},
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
		{"NothingThereIsAbsent", false, false, fabriccore.TaskPathAbsent},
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

	names := []string{"_lym", "docs", "notes"}
	tests := []struct {
		name     string
		existing map[string]bool
		want     []string
	}{
		{"AllPresentKeepPathspecOrder", map[string]bool{"notes": true, "_lym": true, "docs": true}, []string{"_lym", "docs", "notes"}},
		{"AnOptionalDirectoryMayBeMissing", map[string]bool{"_lym": true, "notes": true}, []string{"_lym", "notes"}},
		{"AnUnlistedPathIsNotStaged", map[string]bool{"other": true}, nil},
		{"NothingPresentIsNil", map[string]bool{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.RecordPathsPresent(names, tt.existing); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RecordPathsPresent(%v, %v) = %#v; want %#v", names, tt.existing, got, tt.want)
			}
		})
	}
}

func TestNewestCommitTime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	older := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		times []time.Time
		want  time.Time
	}{
		{"TheLaterSecondSideWins", []time.Time{older, newer}, newer},
		{"TheLaterFirstSideWins", []time.Time{newer, older}, newer},
		{"OneSideAloneCounts", []time.Time{older}, older},
		{"NoSidePresentReadsTheZeroTime", nil, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.NewestCommitTime(tt.times); !got.Equal(tt.want) {
				t.Errorf("NewestCommitTime(%v) = %v; want %v", tt.times, got, tt.want)
			}
		})
	}
}
