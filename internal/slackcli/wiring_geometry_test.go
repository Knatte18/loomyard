// wiring_geometry_test.go covers liveHubGeometries, the seam that lists the machine's live hubs.
// It reads a temp machine record of hubs.

package slackcli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestLiveHubGeometries reads the machine record of hubs from a temp per-user state directory.
// It is not parallel: it points the process environment at that directory, which t.Setenv forbids a parallel test.
func TestLiveHubGeometries(t *testing.T) {
	tiergate.Require(t, 0)

	// machineWithHub points the per-user state and config directories at temp ones.
	// It records one live hub in the state directory.
	// It returns the state directory and the hub's path.
	machineWithHub := func(t *testing.T) (stateDir, hubPath string) {
		t.Helper()
		base := t.TempDir()
		t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
		t.Setenv("LOCALAPPDATA", base)
		t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
		stateDir, err := standalonestate.UserStateDir()
		if err != nil {
			t.Fatalf("UserStateDir() = %v", err)
		}
		if err := os.MkdirAll(stateDir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v", stateDir, err)
		}
		hubPath = filepath.Join(base, "hub")
		boltDir := fabriclayout.BoltDir(hubPath)
		if err := os.MkdirAll(boltDir, 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v", boltDir, err)
		}
		if err := fabricengine.WriteShortname(boltDir, "hub"); err != nil {
			t.Fatalf("WriteShortname() = %v", err)
		}
		records := hubregistry.Records{StateDir: stateDir, AreaOff: func() hubregistry.AreaCheck {
			return func(string) (bool, error) { return true, nil }
		}}
		if err := records.Record(hubregistry.Entry{HubPath: hubPath, Shortname: "hub", RecordedAt: time.Now()}); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		return stateDir, hubPath
	}

	t.Run("BuildsOneGeometryPerLiveHub", func(t *testing.T) {
		_, hubPath := machineWithHub(t)
		got, err := liveHubGeometries()
		if err != nil || len(got) != 1 || got[0].HubPath != hubPath || got[0].Shortname != "hub" {
			t.Errorf("liveHubGeometries() = (%+v, %v); want one geometry of the hub at %q with shortname hub", got, err, hubPath)
		}
	})

	t.Run("AnUnreadableRecordIsRefusedNamingItsPathAndWrappingTheReadError", func(t *testing.T) {
		stateDir, _ := machineWithHub(t)
		recordPath := filepath.Join(hubregistry.HubDir(stateDir), hubregistry.RecordFileName)
		if err := os.WriteFile(recordPath, []byte("not json"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v", recordPath, err)
		}
		got, err := liveHubGeometries()
		wantNaming := "the record of hubs " + recordPath
		if err == nil || !strings.Contains(err.Error(), wantNaming) || !errors.Is(err, state.ErrDecode) {
			t.Errorf("liveHubGeometries() = (%+v, %v); want an error containing %q and wrapping state.ErrDecode", got, err, wantNaming)
		}
	})

	t.Run("AHubWhoseGeometryFailsIsNamedByItsPath", func(t *testing.T) {
		_, hubPath := machineWithHub(t)
		// A machine file that does not decode fails the hub's geometry and leaves the records of hubs readable.
		machineFile, _, ok, err := machinename.FilePath()
		if err != nil || !ok {
			t.Fatalf("FilePath() = (%q, %v, %v); want a resolved path", machineFile, ok, err)
		}
		if err := os.MkdirAll(filepath.Dir(machineFile), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v", filepath.Dir(machineFile), err)
		}
		if err := os.WriteFile(machineFile, []byte("not json"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v", machineFile, err)
		}
		got, err := liveHubGeometries()
		if err == nil || !strings.Contains(err.Error(), hubPath) {
			t.Errorf("liveHubGeometries() = (%+v, %v); want an error naming the hub at %q", got, err, hubPath)
		}
	})
}
