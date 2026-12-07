// area_test.go covers the area registry: RecordArea, AreaHubs, and how Live, Lookup and Find read area hubs.
// The area check is a stub there, so no area file or process is read; TestAreaOff covers the production check.

package hubregistry_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/prockit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// areaRecords returns Records over dir whose area check answers off for the hubs in off and errs for the hubs in errs.
// Every other hub's area is on.
func areaRecords(dir string, off map[string]bool, errs map[string]error) hubregistry.Records {
	return hubregistry.Records{StateDir: dir, AreaOff: func() hubregistry.AreaCheck {
		return func(hubPath string) (bool, error) {
			if err, ok := errs[hubPath]; ok {
				return false, err
			}
			return off[hubPath], nil
		}
	}}
}

// recordArea upserts an area-registry entry of hub and shortname, failing the test on an error.
func recordArea(t *testing.T, records hubregistry.Records, hub, shortname string, at time.Time) {
	t.Helper()
	if err := records.RecordArea(hubregistry.Entry{HubPath: hub, Shortname: shortname, RecordedAt: at}); err != nil {
		t.Fatalf("RecordArea(%s) error = %v; want nil", hub, err)
	}
}

// readAreaFile returns the text of the area registry under dir.
func readAreaFile(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(hubregistry.HubDir(dir), hubregistry.AreaRecordFileName))
	if err != nil {
		t.Fatalf("ReadFile(area registry) = %v; want nil", err)
	}
	return string(raw)
}

// TestRecordAreaAndAreaHubs covers what an area registry stores and how an off area leaves it.
func TestRecordAreaAndAreaHubs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

	t.Run("AreaHubsAnswersTheEntryMarkedArea", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := areaRecords(dir, nil, nil)
		hub := newHub(t, root, "a", "aa")
		entry := hubregistry.Entry{HubPath: hub, Shortname: "aa", SocketPath: "/run/creel/aa.sock", Repository: "Owner/Repo", RecordedAt: now}
		if err := records.RecordArea(entry); err != nil {
			t.Fatalf("RecordArea() error = %v; want nil", err)
		}
		entry.Area = true
		if got, err := records.AreaHubs(); err != nil || !slices.Equal(got, []hubregistry.Entry{entry}) {
			t.Errorf("AreaHubs() = %+v, %v; want %+v", got, err, entry)
		}
	})

	t.Run("OffAreaIsLeftOutOfEveryReader", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		on := areaRecords(dir, nil, nil)
		first := newHub(t, root, "first", "aa")
		second := newHub(t, root, "second", "bb")
		recordArea(t, on, first, "aa", now)
		recordArea(t, on, second, "bb", now)
		off := areaRecords(dir, map[string]bool{first: true}, nil)
		if got, err := off.AreaHubs(); err != nil || len(got) != 1 || got[0].HubPath != second {
			t.Errorf("AreaHubs() = %+v, %v; want only %s", got, err, second)
		}
		if got := recordedPaths(t, off); len(got) != 1 || got[0] != second {
			t.Errorf("Live() paths = %v; want only %s", got, second)
		}
		if _, err := off.Lookup("aa"); !errors.Is(err, hubregistry.ErrUnresolved) {
			t.Errorf("Lookup(aa) error = %v; want ErrUnresolved", err)
		}
		// The reader leaves the off entry in the file; only a later RecordArea drops it.
		if text := readAreaFile(t, dir); !strings.Contains(text, first) {
			t.Errorf("area registry = %q; want it to still hold %s before a write", text, first)
		}
		third := newHub(t, root, "third", "cc")
		recordArea(t, off, third, "cc", now)
		if text := readAreaFile(t, dir); strings.Contains(text, first) || !strings.Contains(text, second) || !strings.Contains(text, third) {
			t.Errorf("area registry = %q; want %s dropped and %s and %s kept", text, first, second, third)
		}
	})

	t.Run("AreaCheckErrorFailsAreaHubs", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		hub := newHub(t, root, "a", "aa")
		recordArea(t, areaRecords(dir, nil, nil), hub, "aa", now)
		boom := errors.New("cannot tell")
		failing := areaRecords(dir, nil, map[string]error{hub: boom})
		if _, err := failing.AreaHubs(); !errors.Is(err, boom) {
			t.Errorf("AreaHubs() error = %v; want %v", err, boom)
		}
	})

	t.Run("RecordAreaKeepsAnEntryWhoseCheckFailsAndReturnsTheError", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		first := newHub(t, root, "first", "aa")
		second := newHub(t, root, "second", "bb")
		recordArea(t, areaRecords(dir, nil, nil), first, "aa", now)
		boom := errors.New("cannot tell")
		failing := areaRecords(dir, nil, map[string]error{first: boom})
		err := failing.RecordArea(hubregistry.Entry{HubPath: second, Shortname: "bb", RecordedAt: now})
		if !errors.Is(err, boom) {
			t.Errorf("RecordArea() error = %v; want %v", err, boom)
		}
		if text := readAreaFile(t, dir); !strings.Contains(text, first) || !strings.Contains(text, second) {
			t.Errorf("area registry = %q; want both %s and %s", text, first, second)
		}
	})

	t.Run("CorruptRegistryRefusedNamingFile", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(hubregistry.HubDir(dir), hubregistry.AreaRecordFileName)
		writeCorrupt(t, path)
		_, err := areaRecords(dir, nil, nil).AreaHubs()
		if err == nil || errors.Is(err, hubregistry.ErrUnresolved) || !strings.Contains(err.Error(), path) {
			t.Errorf("AreaHubs() error = %v; want a refusal naming %s that is not ErrUnresolved", err, path)
		}
	})
}

// TestAreaOff covers the production check that ends a hub's place in the area registry:
// an area is off while its area file is gone or its switch is off, and no process of it runs.
// It sets XDG_CONFIG_HOME, which is process-global state, so it does not run in parallel.
func TestAreaOff(t *testing.T) {
	tiergate.Require(t, 0)

	// The recorded scope's key was made from this path.
	const hubPath = "/home/u/Code/hub"
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	proc := areaengine.Proc{Root: t.TempDir()}

	t.Run("NoAreaFileAndNoProcessInAScopeIsOff", func(t *testing.T) {
		if got, err := hubregistry.AreaOff(proc, hubPath); err != nil || !got {
			t.Errorf("AreaOff() = %v, %v; want true, nil", got, err)
		}
	})

	t.Run("NoAreaFileWithAProcessInAScopeOfTheKeyIsOn", func(t *testing.T) {
		root := t.TempDir()
		prockit.WriteEntry(t, root, "200", "", prockit.Recording(t, "cgroup-hubregistry-pane-scope.txt"))
		if got, err := hubregistry.AreaOff(areaengine.Proc{Root: root}, hubPath); err != nil || got {
			t.Errorf("AreaOff() = %v, %v; want false, nil", got, err)
		}
	})

	// The switch is read with no symbolic link followed, which Linux alone offers.
	if runtime.GOOS == "linux" {
		t.Run("AreaFileWithTheSwitchOnIsOn", func(t *testing.T) {
			hub, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			configDir, err := areaengine.UserConfigDir()
			if err != nil {
				t.Fatalf("UserConfigDir() error = %v; want nil", err)
			}
			areaFile := areaengine.AreaFilePath(configDir, areaengine.HubKey(hub))
			for path, content := range map[string]string{
				areaFile: "",
				configengine.ConfigFile(fabriclayout.BoltDir(hub), areaengine.ConfigModule): areaengine.EnabledKey + ": true\n",
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatalf("MkdirAll() = %v; want nil", err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
				}
			}
			if got, err := hubregistry.AreaOff(proc, hub); err != nil || got {
				t.Errorf("AreaOff() = %v, %v; want false, nil", got, err)
			}
		})
	}
}

// TestAreaHubsInLiveLookupAndFind covers that an area hub counts by its registry entry alone.
func TestAreaHubsInLiveLookupAndFind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

	t.Run("AreaHubCountsWithoutAMatchingBoltRecord", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			// hub makes the area hub's path under root, with the Bolt record the row needs.
			hub func(t *testing.T, root string) string
		}{
			{"BoltDirAbsent", func(t *testing.T, root string) string { return filepath.Join(root, "absent") }},
			{"BoltReadsAnotherShortname", func(t *testing.T, root string) string { return newHub(t, root, "other", "zz") }},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				dir, root := t.TempDir(), t.TempDir()
				records := areaRecords(dir, nil, nil)
				hub := tt.hub(t, root)
				recordArea(t, records, hub, "aa", now)
				if got := recordedPaths(t, records); len(got) != 1 || got[0] != hub {
					t.Errorf("Live() paths = %v; want only %s", got, hub)
				}
				if got, err := records.Lookup("aa"); err != nil || got != hub {
					t.Errorf("Lookup(aa) = %q, %v; want %q", got, err, hub)
				}
			})
		}
	})

	t.Run("FindAnswersTheAreaEntryOverTheMachineEntry", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := areaRecords(dir, nil, nil)
		hub := newHub(t, root, "a", "aa")
		if err := records.Record(hubregistry.Entry{HubPath: hub, Shortname: "aa", SocketPath: "/run/machine.sock", RecordedAt: now}); err != nil {
			t.Fatalf("Record() error = %v; want nil", err)
		}
		area := hubregistry.Entry{HubPath: hub, Shortname: "aa", SocketPath: "/run/area.sock", RecordedAt: now.Add(time.Hour)}
		if err := records.RecordArea(area); err != nil {
			t.Fatalf("RecordArea() error = %v; want nil", err)
		}
		area.Area = true
		if got, ok, err := records.Find(hub); err != nil || !ok || got != area {
			t.Errorf("Find(%s) = %+v, %v, %v; want %+v", hub, got, ok, err, area)
		}
		if live, err := records.Live(); err != nil || !slices.Equal(live, []hubregistry.Entry{area}) {
			t.Errorf("Live() = %+v, %v; want only %+v", live, err, area)
		}
	})

	t.Run("AnAreaHubTheRegistryLacksIsLeftOutWithoutABoltRead", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := areaRecords(dir, nil, nil)
		hub := newHub(t, root, "a", "aa")
		// The shortname record is a link to a record that matches, so a read of it would list the hub.
		bolt := fabriclayout.BoltDir(hub)
		behind := fabriclayout.BoltDir(newHub(t, root, "behind", "aa"))
		if err := os.RemoveAll(bolt); err != nil {
			t.Fatalf("RemoveAll(bolt) = %v; want nil", err)
		}
		if err := os.Symlink(behind, bolt); err != nil {
			t.Fatalf("Symlink(bolt) = %v; want nil", err)
		}
		if err := records.Record(hubregistry.Entry{HubPath: hub, Shortname: "aa", RecordedAt: now}); err != nil {
			t.Fatalf("Record() error = %v; want nil", err)
		}
		if got := recordedPaths(t, records); len(got) != 0 {
			t.Errorf("Live() paths = %v; want none", got)
		}
	})

	t.Run("EachReadOrWriteJudgesEveryHubByOneCheck", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		seed := areaRecords(dir, nil, nil)
		for _, shortname := range []string{"aa", "bb"} {
			recordArea(t, seed, newHub(t, root, "area-"+shortname, shortname), shortname, now)
			machine := hubregistry.Entry{HubPath: newHub(t, root, "machine-"+shortname, shortname), Shortname: shortname, RecordedAt: now}
			if err := seed.Record(machine); err != nil {
				t.Fatalf("Record() error = %v; want nil", err)
			}
		}
		checks := 0
		counting := hubregistry.Records{StateDir: dir, AreaOff: func() hubregistry.AreaCheck {
			checks++
			return func(string) (bool, error) { return true, nil }
		}}
		added := hubregistry.Entry{HubPath: newHub(t, root, "added", "cc"), Shortname: "cc", RecordedAt: now}
		passes := []struct {
			name string
			run  func() error
		}{
			{"Live", func() error { _, err := counting.Live(); return err }},
			{"Record", func() error { return counting.Record(added) }},
			{"RecordArea", func() error { return counting.RecordArea(added) }},
		}
		for _, pass := range passes {
			checks = 0
			if err := pass.run(); err != nil {
				t.Fatalf("%s() error = %v; want nil", pass.name, err)
			}
			if checks != 1 {
				t.Errorf("%s() asked for %d area checks; want 1", pass.name, checks)
			}
		}
	})

	t.Run("FindAnswersFalseForAnUnlistedHub", func(t *testing.T) {
		t.Parallel()
		if got, ok, err := areaRecords(t.TempDir(), nil, nil).Find("/no/such/hub"); err != nil || ok {
			t.Errorf("Find(/no/such/hub) = %+v, %v, %v; want false and no error", got, ok, err)
		}
	})
}
