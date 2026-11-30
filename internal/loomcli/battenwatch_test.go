// battenwatch_test.go pins the batten-watched marker's reading and the park marker's writing.

package loomcli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDriverWatched asserts that a marker holding a live pid reads as watched.
// An absent marker, a garbage one and a dead pid read as unwatched.
func TestDriverWatched(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const livePID = 4242
	isAlive := func(pid int) bool { return pid == livePID }
	cases := []struct {
		name    string
		content *string
		want    bool
	}{
		{"live pid", ptr("4242\n"), true},
		{"live pid with a scratch directory and a row name", ptr("4242\n/hub/.lym/batten\nRun-Shed\n"), true},
		{"dead pid", ptr("4243\n"), false},
		{"garbage", ptr("not a pid\n"), false},
		{"absent marker", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			marker := filepath.Join(t.TempDir(), "batten-watched")
			if tc.content != nil {
				if err := os.WriteFile(marker, []byte(*tc.content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := driverWatched(marker, isAlive); got != tc.want {
				t.Errorf("driverWatched() = %v; want %v", got, tc.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }

// TestWriteParkMarker_CreatesDirAndHoldsReportPath asserts the marker is written under a missing directory.
// The marker it writes holds the report path.
func TestWriteParkMarker_CreatesDirAndHoldsReportPath(t *testing.T) {
	tiergate.Require(t, 0)
	marker := filepath.Join(t.TempDir(), "shed", "run", "driver-parked")
	if err := writeParkMarker(marker, "/hub/wt/report.md"); err != nil {
		t.Fatalf("writeParkMarker() error = %v; want nil", err)
	}
	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	if string(got) != "/hub/wt/report.md" {
		t.Errorf("marker = %q; want %q", got, "/hub/wt/report.md")
	}
}
