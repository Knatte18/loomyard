// retile_test.go pins the Bolt checkouts of the machine's other hubs that a placement and a retile are told.

package reedcli

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordHub creates a hub under root whose Bolt record reads shortname, records it in registry and returns its path.
func recordHub(t *testing.T, root, registry, shortname string) string {
	t.Helper()
	hub := filepath.Join(root, shortname)
	if err := os.MkdirAll(fabriclayout.BoltDir(hub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub), shortname); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	records := hubregistry.Records{StateDir: registry, AreaOff: func(string) (bool, error) { return true, nil }}
	if err := records.Record(hubregistry.Entry{HubPath: hub, Shortname: shortname, RecordedAt: now}); err != nil {
		t.Fatal(err)
	}
	return hub
}

func TestOtherHubBoltDirsIn(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root, registry := t.TempDir(), t.TempDir()
	own := recordHub(t, root, registry, "aa")
	other := recordHub(t, root, registry, "bb")
	want := []string{fabriclayout.BoltDir(other)}
	if got := otherHubBoltDirsIn(registry, own); !slices.Equal(got, want) {
		t.Errorf("otherHubBoltDirsIn() = %q; want %q", got, want)
	}
}

// TestOtherHubBoltDirs_ListsNoneAndWarnsWithoutARecord is not parallel:
// it captures the process-wide logger and empties the variables the per-user state directory is read from.
func TestOtherHubBoltDirs_ListsNoneAndWarnsWithoutARecord(t *testing.T) {
	tiergate.Require(t, 0)

	tests := []struct {
		name string
		// list asks for the other hubs where the machine record cannot be had.
		list    func(t *testing.T) []string
		wantLog string
	}{
		{"NoStateDirectory", func(t *testing.T) []string {
			t.Setenv("HOME", "")
			t.Setenv("XDG_STATE_HOME", "")
			t.Setenv("LOCALAPPDATA", "")
			return otherHubBoltDirs(t.TempDir())
		}, "the machine record of hubs is not found"},
		{"AnUnreadableRecord", func(t *testing.T) []string {
			if runtime.GOOS == "windows" || os.Geteuid() == 0 {
				t.Skip("the mode bits do not make a file unreadable on Windows or to root")
			}
			root, registry := t.TempDir(), t.TempDir()
			recordHub(t, root, registry, "bb")
			permkit.Chmod(t, filepath.Join(hubregistry.HubDir(registry), hubregistry.RecordFileName), 0o000)
			return otherHubBoltDirsIn(registry, t.TempDir())
		}, "the machine record of hubs is unreadable"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := logcapture.Capture(t)
			if got := tt.list(t); got != nil {
				t.Errorf("other Bolt checkouts = %q; want none", got)
			}
			if got := logs.String(); !strings.Contains(got, tt.wantLog) {
				t.Errorf("logs = %q; want them to hold %q", got, tt.wantLog)
			}
		})
	}
}
