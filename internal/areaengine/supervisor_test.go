// supervisor_test.go covers the supervisor's pure steps.
// They are the refresh of the creel directories' times, the boot's worktree rule and a beam start's command line.

package areaengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRefreshTimes covers when the supervisor sets the creel directories' times again.
func TestRefreshTimes(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	last := time.Unix(1_800_000_000, 0)
	old := last.Add(-48 * time.Hour)
	tests := []struct {
		name        string
		sinceLast   time.Duration
		wantRefresh bool
	}{
		{"ADayPastTheLastRefresh", 24 * time.Hour, true},
		{"AnHourPastTheLastRefresh", time.Hour, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			creelRoot := t.TempDir()
			hubCreelDir := filepath.Join(creelRoot, "hub")
			if err := os.Mkdir(hubCreelDir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{creelRoot, hubCreelDir} {
				if err := os.Chtimes(dir, old, old); err != nil {
					t.Fatal(err)
				}
			}
			now := last.Add(tt.sinceLast)
			if err := areaengine.RefreshTimes(creelRoot, hubCreelDir, last, now); err != nil {
				t.Fatalf("RefreshTimes() = %v; want nil", err)
			}
			want := old
			if tt.wantRefresh {
				want = now
			}
			for _, dir := range []string{creelRoot, hubCreelDir} {
				info, err := os.Stat(dir)
				if err != nil {
					t.Fatal(err)
				}
				if !info.ModTime().Equal(want) {
					t.Errorf("RefreshTimes() left %s modified at %v; want %v", dir, info.ModTime().UTC(), want.UTC())
				}
			}
		})
	}
}

// TestBeamStartArgv covers the command line a beam start request gets, and the requests it refuses.
func TestBeamStartArgv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		action   string
		argument string
		want     []string
	}{
		{"TheWorktreesOwnBeam", "", "", []string{"/bin/lym", "beam", "start"}},
		{"ABeamBySlug", "", "payments", []string{"/bin/lym", "beam", "start", "payments"}},
		{"EveryOwnedBeam", areaengine.BeamStartAll, "", []string{"/bin/lym", "beam", "start", "--all"}},
		{"EveryOwnedBeamWithASlug", areaengine.BeamStartAll, "payments", nil},
		{"AnUnknownAction", "stop", "", nil},
		{"ASlugThatReadsAsAFlag", "", "--no-prime-claim", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			req := areaengine.Request{Verb: areaengine.VerbBeamStart, Action: tt.action, Argument: tt.argument}
			got, err := areaengine.BeamStartArgv("/bin/lym", req)
			if !slices.Equal(got, tt.want) || (err == nil) != (tt.want != nil) {
				t.Errorf("BeamStartArgv(%q, %q) = %q, %v; want %q", tt.action, tt.argument, got, err, tt.want)
			}
		})
	}
}

// TestWorktreeUnderHub covers which worktree paths a boot accepts.
func TestWorktreeUnderHub(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hubRoot, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	for _, dir := range []string{
		filepath.Join(hubRoot, "wt"),
		filepath.Join(hubRoot, "wt", "deeper"),
		filepath.Join(outside, "wt"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "wt"), filepath.Join(hubRoot, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(hubRoot, "wt"), filepath.Join(hubRoot, "alias")); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		worktree string
		wantName string
		wantErr  bool
	}{
		{"DirectlyUnderTheHubRoot", filepath.Join(hubRoot, "wt"), "wt", false},
		{"ALinkToAnotherDirectoryUnderTheHubRoot", filepath.Join(hubRoot, "alias"), "wt", false},
		{"DeeperThanTheHubRoot", filepath.Join(hubRoot, "wt", "deeper"), "", true},
		{"ALinkToADirectoryOutsideTheHubRoot", filepath.Join(hubRoot, "link"), "", true},
		{"ADirectoryOutsideTheHubRoot", filepath.Join(outside, "wt"), "", true},
		{"ADirectoryThatDoesNotExist", filepath.Join(hubRoot, "gone"), "", true},
		{"ARelativePath", "wt", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, name, err := areaengine.WorktreeUnderHub(hubRoot, tt.worktree)
			if (err != nil) != tt.wantErr || name != tt.wantName {
				t.Errorf("WorktreeUnderHub(%q, %q) = %q, %v; want %q, error %v", hubRoot, tt.worktree, name, err, tt.wantName, tt.wantErr)
			}
		})
	}
}
