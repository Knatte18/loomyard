// hubdirectory_test.go covers the production HubDirectory over temporary hubs.
// Each hub holds only a shortname record and a board creel.yaml, so nothing is spawned.
// The rows replace the package's client seam, which is process-global state, so the test does not run in parallel.

package creelcli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newShortnameHub creates a hub directory holding only a shortname record and returns its path.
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

// writeBoardCreelConfig writes the hub's board creel.yaml.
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

// selfGeometry is the geometry of a hub the rows never touch on disk.
var selfGeometry = creelengine.Geometry{HubPath: "/hubs/self", Shortname: "ly"}

// recordsOutside returns the records of stateDir read from outside an area, where no area registry entry is off.
func recordsOutside(stateDir string) hubregistry.Records {
	return hubregistry.Records{StateDir: stateDir, AreaOff: fixedAreaCheck(true)}
}

// recordsInside returns the records of stateDir read from inside an area.
func recordsInside(stateDir string) hubregistry.Records {
	return hubregistry.Records{StateDir: stateDir, Inside: true, AreaOff: fixedAreaCheck(false)}
}

// recordsWithAreas returns the records of stateDir read from outside an area, where every area registry entry is live.
func recordsWithAreas(stateDir string) hubregistry.Records {
	return hubregistry.Records{StateDir: stateDir, AreaOff: fixedAreaCheck(false)}
}

// fixedAreaCheck returns an area check that answers off for every hub, or for none.
func fixedAreaCheck(off bool) func() hubregistry.AreaCheck {
	return func() hubregistry.AreaCheck {
		return func(string) (bool, error) { return off, nil }
	}
}

// writeCorruptRecord writes an undecodable machine record in the hub directory under stateDir.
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
		directory := newHubDirectory(selfGeometry, t.TempDir(), recordsOutside(registry), nil)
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
		if err := newHubDirectory(own, root, recordsOutside(registry), nil).Record(); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		got, err := newHubDirectory(selfGeometry, root, recordsOutside(registry), nil).Lookup("xx")
		if err != nil || got != other {
			t.Errorf("Lookup(xx) = (%q, %v); want (%q, nil)", got, err, other)
		}
	})

	t.Run("Record writes the hub's shortname, socket path and an empty repository for a hub with no origin", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		other := newShortnameHub(t, root, "other", "xx")
		own := creelengine.Geometry{HubPath: other, Shortname: "xx", SocketPath: "/tmp/creel/xx-1/creel.sock"}
		if err := newHubDirectory(own, root, recordsOutside(registry), nil).Record(); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		entry, found, err := recordsOutside(registry).Find(other)
		if err != nil || !found {
			t.Fatalf("Find(%q) = (%+v, %v, %v); want the recorded entry", other, entry, found, err)
		}
		if entry.Shortname != "xx" || entry.SocketPath != "/tmp/creel/xx-1/creel.sock" || entry.Repository != "" {
			t.Errorf("Find(%q) = %+v; want shortname xx, socket /tmp/creel/xx-1/creel.sock and no repository", other, entry)
		}
	})

	t.Run("Record inside an area writes no file", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		other := newShortnameHub(t, root, "other", "xx")
		own := creelengine.Geometry{HubPath: other, Shortname: "xx"}
		if err := newHubDirectory(own, root, recordsInside(registry), nil).Record(); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		if _, err := os.Stat(hubregistry.HubDir(registry)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(hub directory) after Record inside an area = %v; want it absent", err)
		}
	})

	t.Run("Geometry names the other hub's socket under the temp root", func(t *testing.T) {
		root, tempRoot := t.TempDir(), t.TempDir()
		other := newShortnameHub(t, root, "other", "xx")
		geom, err := newHubDirectory(selfGeometry, tempRoot, recordsOutside(t.TempDir()), nil).Geometry(other)
		if err != nil {
			t.Fatalf("Geometry() = %v", err)
		}
		if want := filepath.Join(tempRoot, "creel", creelengine.SocketDirName("xx", other), "creel.sock"); geom.SocketPath != want || geom.HubPath != other || geom.Shortname != "xx" {
			t.Errorf("Geometry() = %+v; want the socket %q of the hub %q", geom, want, other)
		}
	})

	t.Run("an area hub's geometry and repository come from its area-registry entry", func(t *testing.T) {
		registry, areaHub := t.TempDir(), filepath.Join(t.TempDir(), "area-hub")
		records := recordsWithAreas(registry)
		entry := hubregistry.Entry{HubPath: areaHub, Shortname: "zz", SocketPath: "/x/creel/zz-1/creel.sock", Repository: "o/r"}
		if err := records.RecordArea(entry); err != nil {
			t.Fatalf("RecordArea() = %v", err)
		}
		directory := newHubDirectory(selfGeometry, t.TempDir(), records, nil)
		geom, err := directory.Geometry(areaHub)
		if err != nil {
			t.Fatalf("Geometry() = %v", err)
		}
		if geom.SocketPath != "/x/creel/zz-1/creel.sock" || geom.Shortname != "zz" || geom.HubPath != areaHub {
			t.Errorf("Geometry(%q) = %+v; want the socket /x/creel/zz-1/creel.sock and shortname zz", areaHub, geom)
		}
		if repository, err := directory.RepositoryName(areaHub); err != nil || repository != "o/r" {
			t.Errorf("RepositoryName(%q) = (%q, %v); want (o/r, nil)", areaHub, repository, err)
		}

		bare := filepath.Join(t.TempDir(), "bare-area-hub")
		if err := records.RecordArea(hubregistry.Entry{HubPath: bare, Shortname: "bb", SocketPath: "/x/creel/bb-1/creel.sock"}); err != nil {
			t.Fatalf("RecordArea(no repository) = %v", err)
		}
		if repository, err := directory.RepositoryName(bare); err == nil {
			t.Errorf("RepositoryName(%q) = (%q, nil); want an error for an entry with no repository", bare, repository)
		}
	})

	t.Run("Startable refuses an area hub outside an area and every other hub inside one", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		plain := newShortnameHub(t, root, "plain", "xx")
		areaHub := filepath.Join(root, "area-hub")
		outside := recordsWithAreas(registry)
		if err := outside.Record(hubregistry.Entry{HubPath: plain, Shortname: "xx"}); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		if err := outside.RecordArea(hubregistry.Entry{HubPath: areaHub, Shortname: "zz", SocketPath: "/x/creel/zz-1/creel.sock"}); err != nil {
			t.Fatalf("RecordArea() = %v", err)
		}
		own := creelengine.Geometry{HubPath: "/hubs/self", Shortname: "ly"}
		corrupt := t.TempDir()
		writeCorruptRecord(t, corrupt)
		tests := []struct {
			name      string
			directory *hubDirectory
			hub       string
			want      bool
		}{
			{"outside, an area hub", newHubDirectory(own, root, outside, nil), areaHub, false},
			{"outside, a plain recorded hub", newHubDirectory(own, root, outside, nil), plain, true},
			{"inside, another hub", newHubDirectory(own, root, recordsInside(registry), nil), plain, false},
			{"inside, the own hub", newHubDirectory(own, root, recordsInside(registry), nil), own.HubPath, true},
			{"outside, the records could not be opened", newHubDirectory(own, root, recordsOutside(registry), errors.New("no state directory")), plain, true},
			{"outside, a record that cannot be read", newHubDirectory(own, root, recordsOutside(corrupt), nil), plain, false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				if got := tt.directory.Startable(tt.hub); got != tt.want {
					t.Errorf("Startable(%q) = %v; want %v", tt.hub, got, tt.want)
				}
			})
		}
	})

	t.Run("inside an area Geometry refuses a hub no record lists and a record with no socket path", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		old := newShortnameHub(t, root, "old", "oo")
		if err := recordsOutside(registry).Record(hubregistry.Entry{HubPath: old, Shortname: "oo"}); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		tests := []struct {
			name string
			hub  string
			want string
		}{
			{"a hub no record lists", filepath.Join(root, "unlisted"), "no record of hubs"},
			{"a machine-record entry with no socket path", old, "older binary"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := newHubDirectory(selfGeometry, root, recordsInside(registry), nil).Geometry(tt.hub)
				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("Geometry(%q) inside an area = %v; want an error naming %q", tt.hub, err, tt.want)
				}
			})
		}
	})

	t.Run("inside an area a hub without an area resolves from its machine-record entry", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		other := newShortnameHub(t, root, "other", "xx")
		entry := hubregistry.Entry{HubPath: other, Shortname: "xx", SocketPath: "/x/creel/xx-1/creel.sock", Repository: "Owner/Repo"}
		if err := recordsOutside(registry).Record(entry); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		directory := newHubDirectory(selfGeometry, root, recordsInside(registry), nil)
		geom, err := directory.Geometry(other)
		if err != nil {
			t.Fatalf("Geometry() = %v", err)
		}
		if geom.SocketPath != "/x/creel/xx-1/creel.sock" || geom.Shortname != "xx" || geom.HubPath != other {
			t.Errorf("Geometry(%q) = %+v; want the socket /x/creel/xx-1/creel.sock and shortname xx", other, geom)
		}
		if repository, err := directory.RepositoryName(other); err != nil || repository != "Owner/Repo" {
			t.Errorf("RepositoryName(%q) = (%q, %v); want (Owner/Repo, nil)", other, repository, err)
		}
	})

	t.Run("TrustedHubs reads a rewritten base file at the next call with no restart", func(t *testing.T) {
		self := newShortnameHub(t, t.TempDir(), "self", "ly")
		directory := newHubDirectory(creelengine.Geometry{HubPath: self, Shortname: "ly"}, t.TempDir(), recordsOutside(t.TempDir()), nil)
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

	t.Run("a hub trusts another only while its trusted_hubs lists that hub's repository", func(t *testing.T) {
		root, registry := t.TempDir(), t.TempDir()
		self := newShortnameHub(t, root, "self", "ly")
		other := newShortnameHub(t, root, "other", "xx")
		entry := hubregistry.Entry{HubPath: other, Shortname: "xx", SocketPath: "/x/creel.sock", Repository: "Owner/Repo"}
		if err := recordsOutside(registry).Record(entry); err != nil {
			t.Fatalf("Record() = %v", err)
		}
		directory := newHubDirectory(creelengine.Geometry{HubPath: self, Shortname: "ly"}, root, recordsInside(registry), nil)
		for _, tt := range []struct {
			config string
			want   bool
		}{
			{"trusted_hubs:\n  - owner/else\n", false},
			{"trusted_hubs:\n  - owner/repo\n", true},
		} {
			writeBoardCreelConfig(t, self, tt.config)
			trusted, repository, err := directory.trusts(other)
			if err != nil || trusted != tt.want || repository != "Owner/Repo" {
				t.Errorf("trusts(%q) with %q = (%v, %q, %v); want (%v, Owner/Repo, nil)", other, tt.config, trusted, repository, err, tt.want)
			}
		}
	})

	t.Run("Spawn hands the client seam the hub path and the log path", func(t *testing.T) {
		previous := seam
		t.Cleanup(func() { seam = previous })
		var gotHub, gotLog string
		seam.spawn = func(hubPath, logPath string) (creelengine.Spawn, error) {
			gotHub, gotLog = hubPath, logPath
			return creelengine.Spawn{PID: 7}, nil
		}
		spawned, err := newHubDirectory(selfGeometry, t.TempDir(), recordsOutside(t.TempDir()), nil).Spawn("/hubs/other", "/logs/other.log")
		if err != nil || spawned.PID != 7 || gotHub != "/hubs/other" || gotLog != "/logs/other.log" {
			t.Errorf("Spawn() = (%+v, %v) with the seam called for (%q, %q); want pid 7 for (/hubs/other, /logs/other.log)", spawned, err, gotHub, gotLog)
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
