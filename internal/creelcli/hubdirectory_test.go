// `hubdirectory_test.go` covers the production `HubDirectory` over temporary hubs.
// Its subtests replace fields of `seam`, the package's process-global client seam, so the tests do not run in parallel.

package creelcli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// `newShortnameHub` creates a hub directory holding only a shortname record and returns its path.
func newShortnameHub(t *testing.T, root, name, shortname string) string {
	t.Helper()
	hub := filepath.Join(root, name)
	boltDir := fabriclayout.BoltDir(hub)
	if err := os.MkdirAll(boltDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v", boltDir, err)
	}
	if err := fabricengine.WriteShortname(boltDir, shortname); err != nil {
		t.Fatalf("WriteShortname(%q) = %v", shortname, err)
	}
	return hub
}

// `writeBoardCreelConfig` writes the hub's board `creel.yaml`.
func writeBoardCreelConfig(t *testing.T, hub, text string) {
	t.Helper()
	board := fabriclayout.BoltDir(hub)
	if err := os.MkdirAll(configengine.ConfigDir(board), 0o755); err != nil {
		t.Fatalf("MkdirAll(config dir) = %v", err)
	}
	if err := os.WriteFile(configengine.ConfigFile(board, "creel"), []byte(text), 0o644); err != nil {
		t.Fatalf("WriteFile(creel.yaml) = %v", err)
	}
}

// `selfGeometry` is the geometry of a hub the tests never touch on disk.
var selfGeometry = creelengine.Geometry{HubPath: "/hubs/self", Shortname: "ly"}

// `recordsOf` returns the records of stateDir.
func recordsOf(stateDir string) hubregistry.Records {
	return hubregistry.Records{StateDir: stateDir}
}

// `writeCorruptRecord` writes an undecodable machine record in the hub directory under stateDir.
func writeCorruptRecord(t *testing.T, stateDir string) {
	t.Helper()
	hubDir := hubregistry.HubDir(stateDir)
	if err := os.MkdirAll(hubDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v", hubDir, err)
	}
	if err := os.WriteFile(filepath.Join(hubDir, hubregistry.RecordFileName), []byte("{not json"), 0o644); err != nil {
		t.Fatalf("WriteFile(record) = %v", err)
	}
}

func TestHubDirectory(t *testing.T) {
	tiergate.Require(t, 0)

	t.Run("an unknown shortname's error matches ErrHubUnresolved and a corrupt record's does not", func(t *testing.T) {
		registry := t.TempDir()
		directory := newHubDirectory(selfGeometry, t.TempDir(), recordsOf(registry), nil)
		if _, err := directory.Lookup("zz"); !errors.Is(err, creelengine.ErrHubUnresolved) {
			t.Errorf("Lookup of an unknown shortname = %v; want an error matching ErrHubUnresolved", err)
		}
		writeCorruptRecord(t, registry)
		_, err := directory.Lookup("zz")
		if err == nil || errors.Is(err, creelengine.ErrHubUnresolved) {
			t.Errorf("Lookup over a corrupt record = %v; want an error that does not match ErrHubUnresolved", err)
		}
	})

	t.Run("a recorded hub is found by its shortname", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		other := newShortnameHub(t, root, "other", "xx")
		own := creelengine.Geometry{HubPath: other, Shortname: "xx"}
		if err := newHubDirectory(own, root, recordsOf(registry), nil).Record(); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		got, err := newHubDirectory(selfGeometry, root, recordsOf(registry), nil).Lookup("xx")
		if err != nil || got != other {
			t.Errorf("Lookup(xx) = (%q, %v); want (%q, nil)", got, err, other)
		}
	})

	t.Run("Record writes the hub's shortname, socket path and an empty repository for a hub with no origin", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		other := newShortnameHub(t, root, "other", "xx")
		own := creelengine.Geometry{HubPath: other, Shortname: "xx", SocketPath: "/tmp/creel/xx-1/creel.sock"}
		if err := newHubDirectory(own, root, recordsOf(registry), nil).Record(); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		entry, found, err := recordsOf(registry).Find(other)
		if err != nil || !found {
			t.Fatalf("Find(%q) = (%+v, %v, %v); want the recorded entry", other, entry, found, err)
		}
		if entry.Shortname != "xx" || entry.SocketPath != "/tmp/creel/xx-1/creel.sock" || entry.Repository != "" {
			t.Errorf("Find(%q) = %+v; want shortname xx, socket /tmp/creel/xx-1/creel.sock and no repository", other, entry)
		}
	})

	t.Run("Geometry names the other hub's socket under the temp root", func(t *testing.T) {
		root, tempRoot := t.TempDir(), t.TempDir()
		other := newShortnameHub(t, root, "other", "xx")
		geom, err := newHubDirectory(selfGeometry, tempRoot, recordsOf(t.TempDir()), nil).Geometry(other)
		if err != nil {
			t.Fatalf("Geometry() = %v", err)
		}
		if want := filepath.Join(tempRoot, "creel", creelengine.SocketDirName("xx", other), "creel.sock"); geom.SocketPath != want || geom.HubPath != other || geom.Shortname != "xx" {
			t.Errorf("Geometry() = %+v; want the socket %q of the hub %q", geom, want, other)
		}
	})

	t.Run("TrustedHubs reads a rewritten base file at the next call with no restart", func(t *testing.T) {
		self := newShortnameHub(t, t.TempDir(), "self", "ly")
		directory := newHubDirectory(creelengine.Geometry{HubPath: self, Shortname: "ly"}, t.TempDir(), recordsOf(t.TempDir()), nil)
		for _, text := range []string{"trusted_hubs:\n  - aa\n", "trusted_hubs:\n  - bb\n  - cc\n"} {
			writeBoardCreelConfig(t, self, text)
			got, err := directory.TrustedHubs()
			if err != nil {
				t.Fatalf("TrustedHubs() = %v", err)
			}
			want := []string{"aa"}
			if strings.Contains(text, "bb") {
				want = []string{"bb", "cc"}
			}
			if !slices.Equal(got, want) {
				t.Errorf("TrustedHubs() after writing %q = %v; want %v", text, got, want)
			}
		}
	})

	t.Run("Spawn hands the client seam the hub path and the log path, and starts nothing inside a tent", func(t *testing.T) {
		previous := seam
		t.Cleanup(func() { seam = previous })
		var gotHub, gotLog string
		seam.spawn = func(hubPath, logPath string) (creelengine.Spawn, error) {
			gotHub, gotLog = hubPath, logPath
			return creelengine.Spawn{PID: 7}, nil
		}
		// The tests themselves may run inside a tent.
		t.Setenv(agentname.TentEnv, "")
		spawned, err := newHubDirectory(selfGeometry, t.TempDir(), recordsOf(t.TempDir()), nil).Spawn("/hubs/other", "/logs/other.log")
		if err != nil || spawned.PID != 7 || gotHub != "/hubs/other" || gotLog != "/logs/other.log" {
			t.Errorf("Spawn() = (%+v, %v) with the seam called for (%q, %q); want pid 7 for (/hubs/other, /logs/other.log)", spawned, err, gotHub, gotLog)
		}

		gotHub = ""
		t.Setenv(agentname.TentEnv, "1")
		_, err = newHubDirectory(selfGeometry, t.TempDir(), recordsOf(t.TempDir()), nil).Spawn("/hubs/other", "/logs/other.log")
		if !errors.Is(err, creelengine.ErrStartWithheld) || gotHub != "" {
			t.Errorf("Spawn() inside a tent = %v with the seam called for %q; want ErrStartWithheld and no call", err, gotHub)
		}
	})

	t.Run("a registryDir that fails makes Lookup and Record name the cause while the directory still builds", func(t *testing.T) {
		previous := seam
		t.Cleanup(func() { seam = previous })
		seam.registryDir = func() (string, error) { return "", errors.New("no home here") }
		directory := daemonHubs(selfGeometry, t.TempDir())
		_, lookupErr := directory.Lookup("xx")
		for name, err := range map[string]error{"Lookup": lookupErr, "Record": directory.Record()} {
			if err == nil || !strings.Contains(err.Error(), "no home here") || !strings.Contains(err.Error(), "XDG_STATE_HOME") {
				t.Errorf("%s with a failing registryDir = %v; want the cause and the way forward naming XDG_STATE_HOME", name, err)
			}
		}
		if errors.Is(lookupErr, creelengine.ErrHubUnresolved) {
			t.Errorf("Lookup with a failing registryDir = %v; want an error that does not match ErrHubUnresolved", lookupErr)
		}
	})
}
