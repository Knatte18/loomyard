// inside_linux_test.go holds the contract test of the recorded proc files against the Linux host's own proc.

package areaengine_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/prockit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHostProcMatchesRecordedFormats holds the recordings to the real host proc.
// The lines the reader takes are the `Seccomp_filters:` count and the cgroup v2 line.
// They have the same shape in each recording and in the host's own files.
// A kernel that changes them fails here first.
func TestHostProcMatchesRecordedFormats(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("SelfReadsWithoutError", func(t *testing.T) {
		t.Parallel()
		if _, _, err := areaengine.HostProc().Self(); err != nil {
			t.Errorf("HostProc().Self() error = %v; want nil", err)
		}
	})

	filtersLine := regexp.MustCompile(`(?m)^Seccomp_filters:\t[0-9]+$`)
	unifiedLine := regexp.MustCompile(`(?m)^0::/.*$`)
	tests := []struct {
		name      string
		recording string
		hostFile  string
		line      *regexp.Regexp
	}{
		{"StatusOfAProcessWithFilters", "status-with-filters.txt", "/proc/self/status", filtersLine},
		{"StatusOfAProcessWithNoFilter", "status-no-filter.txt", "/proc/self/status", filtersLine},
		{"CgroupOfASessionScope", "cgroup-session-scope.txt", "/proc/self/cgroup", unifiedLine},
		{"CgroupOfAScopeOfNoArea", "cgroup-lym-pane-scope.txt", "/proc/self/cgroup", unifiedLine},
		{"CgroupOfAnAreaScope", "cgroup-area-pane-scope.txt", "/proc/self/cgroup", unifiedLine},
		{"CgroupOfAnotherAreasScope", "cgroup-other-area-scope.txt", "/proc/self/cgroup", unifiedLine},
		{"CgroupOfADeletedAreaScope", "cgroup-area-deleted-scope.txt", "/proc/self/cgroup", unifiedLine},
		{"CgroupOfAnotherAreasDeletedScope", "cgroup-other-area-deleted-scope.txt", "/proc/self/cgroup", unifiedLine},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if recorded := prockit.Recording(t, tt.recording); !tt.line.MatchString(recorded) {
				t.Errorf("recording %s has no line matching %s", tt.recording, tt.line)
			}
			data, err := os.ReadFile(tt.hostFile)
			if err != nil {
				t.Fatalf("ReadFile(%s) = %v; want nil", tt.hostFile, err)
			}
			if !tt.line.Match(data) {
				t.Errorf("%s has no line matching %s", tt.hostFile, tt.line)
			}
		})
	}
}
