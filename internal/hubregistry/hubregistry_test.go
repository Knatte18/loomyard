// hubregistry_test.go covers the machine record: Record, Lookup, Find and Live over temporary hubs.
// The hubs hold only a Bolt shortname record.
// It also covers an older binary's record and the Inside reading.
// Nothing is spawned.

package hubregistry_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newHub creates a hub directory under root holding a Bolt shortname record of shortname, and returns its path.
func newHub(t *testing.T, root, name, shortname string) string {
	t.Helper()
	hub := filepath.Join(root, name)
	if err := os.MkdirAll(fabriclayout.BoltDir(hub), 0o755); err != nil {
		t.Fatalf("MkdirAll(bolt) = %v; want nil", err)
	}
	if shortname != "" {
		if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub), shortname); err != nil {
			t.Fatalf("WriteShortname = %v; want nil", err)
		}
	}
	return hub
}

// hostRecords returns Records over dir outside an area, with no area hub on.
func hostRecords(dir string) hubregistry.Records {
	return hubregistry.Records{StateDir: dir, AreaOff: func() hubregistry.AreaCheck {
		return func(string) (bool, error) { return true, nil }
	}}
}

// record upserts a machine-record entry of hub, shortname and at, failing the test on an error.
func record(t *testing.T, records hubregistry.Records, hub, shortname string, at time.Time) {
	t.Helper()
	if err := records.Record(hubregistry.Entry{HubPath: hub, Shortname: shortname, RecordedAt: at}); err != nil {
		t.Fatalf("Record(%s) error = %v; want nil", hub, err)
	}
}

// writeCorrupt writes undecodable JSON at path, creating its directory.
func writeCorrupt(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() = %v; want nil", err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatalf("WriteFile() = %v; want nil", err)
	}
}

// writeLegacyRecord writes an older binary's record directly in dir, one entry per hub path and shortname.
func writeLegacyRecord(t *testing.T, dir string, at time.Time, hubs map[string]string) {
	t.Helper()
	var entries []map[string]any
	for hubPath, shortname := range hubs {
		entries = append(entries, map[string]any{"hub_path": hubPath, "shortname": shortname, "recorded_at": at})
	}
	raw, err := json.Marshal(map[string]any{"hubs": entries})
	if err != nil {
		t.Fatalf("Marshal() = %v; want nil", err)
	}
	if err := os.WriteFile(filepath.Join(dir, hubregistry.RecordFileName), raw, 0o644); err != nil {
		t.Fatalf("WriteFile() = %v; want nil", err)
	}
}

// recordedPaths returns the hub paths of the entries in records that are still live.
// Outside an area an entry is live when its hub's Bolt shortname record still reads the entry's own shortname.
func recordedPaths(t *testing.T, records hubregistry.Records) []string {
	t.Helper()
	live, err := records.Live()
	if err != nil {
		t.Fatalf("Live() error = %v; want nil", err)
	}
	var paths []string
	for _, entry := range live {
		paths = append(paths, entry.HubPath)
	}
	return paths
}

// TestRecord covers the upsert, the drops of vanished and renamed hubs, and the entries it keeps.
// It also covers the stored fields, the record's place, concurrent recorders and a corrupt file.
func TestRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

	t.Run("FirstRecord", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		hub := newHub(t, root, "a", "aa")
		record(t, records, hub, "aa", now)
		live, err := records.Live()
		if err != nil || len(live) != 1 || live[0].HubPath != hub || live[0].Shortname != "aa" || !live[0].RecordedAt.Equal(now) {
			t.Errorf("Live() = %+v, %v; want the one entry %s aa %v", live, err, hub, now)
		}
	})

	t.Run("StoresSocketPathAndRepository", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		hub := newHub(t, root, "a", "aa")
		want := hubregistry.Entry{HubPath: hub, Shortname: "aa", SocketPath: "/run/creel/aa.sock", Repository: "Owner/Repo", RecordedAt: now}
		if err := records.Record(want); err != nil {
			t.Fatalf("Record() error = %v; want nil", err)
		}
		live, err := records.Live()
		if err != nil || !slices.Equal(live, []hubregistry.Entry{want}) {
			t.Errorf("Live() = %+v, %v; want %+v", live, err, want)
		}
		found, ok, err := records.Find(hub)
		if err != nil || !ok || found != want {
			t.Errorf("Find(%s) = %+v, %v, %v; want %+v", hub, found, ok, err, want)
		}
	})

	t.Run("RecordLivesInTheHubDirectory", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		record(t, hostRecords(dir), newHub(t, root, "a", "aa"), "aa", now)
		inHubDir := filepath.Join(hubregistry.HubDir(dir), hubregistry.RecordFileName)
		if _, err := os.Stat(inHubDir); err != nil {
			t.Errorf("Stat(%s) error = %v; want the record there", inHubDir, err)
		}
		legacy := filepath.Join(dir, hubregistry.RecordFileName)
		if _, err := os.Stat(legacy); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Stat(%s) error = %v; want no file there", legacy, err)
		}
	})

	t.Run("SecondRecordUpdatesTime", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		hub := newHub(t, root, "a", "aa")
		later := now.Add(time.Hour)
		for _, at := range []time.Time{now, later} {
			record(t, records, hub, "aa", at)
		}
		live, err := records.Live()
		if err != nil || len(live) != 1 || !live[0].RecordedAt.Equal(later) {
			t.Errorf("Live() = %+v, %v; want one entry recorded at %v", live, err, later)
		}
	})

	t.Run("GonePathIsDropped", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		gone := newHub(t, root, "gone", "gg")
		kept := newHub(t, root, "kept", "kk")
		record(t, records, gone, "gg", now)
		if err := os.RemoveAll(gone); err != nil {
			t.Fatal(err)
		}
		record(t, records, kept, "kk", now)
		if got := recordedPaths(t, records); len(got) != 1 || got[0] != kept {
			t.Errorf("Live() paths = %v; want only %s", got, kept)
		}
	})

	t.Run("PathUnderRegularFileIsKept", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		file := filepath.Join(root, "file")
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
		unsure := filepath.Join(file, "hub")
		other := newHub(t, root, "other", "oo")
		record(t, records, unsure, "uu", now)
		record(t, records, other, "oo", now)
		// The unsure entry has no readable Bolt record, so Live drops it from its answer, but Record kept it in the file.
		if _, err := records.Lookup("uu"); !errors.Is(err, hubregistry.ErrUnresolved) {
			t.Fatalf("Lookup(uu) error = %v; want ErrUnresolved", err)
		}
		raw, err := os.ReadFile(filepath.Join(hubregistry.HubDir(dir), hubregistry.RecordFileName))
		if err != nil || !strings.Contains(string(raw), unsure) {
			t.Errorf("record = %q, %v; want it to still hold %s", raw, err, unsure)
		}
	})

	t.Run("ChangedShortnameIsDropped", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		changed := newHub(t, root, "changed", "aa")
		other := newHub(t, root, "other", "oo")
		record(t, records, changed, "aa", now)
		if err := fabricengine.WriteShortname(fabriclayout.BoltDir(changed), "bb"); err != nil {
			t.Fatal(err)
		}
		record(t, records, other, "oo", now)
		raw, err := os.ReadFile(filepath.Join(hubregistry.HubDir(dir), hubregistry.RecordFileName))
		if err != nil || strings.Contains(string(raw), changed) {
			t.Errorf("record = %q, %v; want it without %s", raw, err, changed)
		}
	})

	t.Run("AbsentShortnameRecordIsKept", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		bare := newHub(t, root, "bare", "")
		other := newHub(t, root, "other", "oo")
		record(t, records, bare, "bb", now)
		record(t, records, other, "oo", now)
		raw, err := os.ReadFile(filepath.Join(hubregistry.HubDir(dir), hubregistry.RecordFileName))
		if err != nil || !strings.Contains(string(raw), bare) {
			t.Errorf("record = %q, %v; want it to still hold %s", raw, err, bare)
		}
	})

	t.Run("ConcurrentRecordersLoseNoEntry", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		const recorders = 12
		var wg sync.WaitGroup
		errs := make(chan error, recorders)
		for i := range recorders {
			hub := newHub(t, root, fmt.Sprintf("h%d", i), fmt.Sprintf("h%c", 'a'+i))
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- records.Record(hubregistry.Entry{HubPath: hub, Shortname: fmt.Sprintf("h%c", 'a'+i), RecordedAt: now})
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("Record() error = %v; want nil", err)
			}
		}
		if got := recordedPaths(t, records); len(got) != recorders {
			t.Errorf("Live() holds %d entries; want %d", len(got), recorders)
		}
	})

	t.Run("CorruptFileRefusedNamingPath", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		path := filepath.Join(hubregistry.HubDir(dir), hubregistry.RecordFileName)
		writeCorrupt(t, path)
		err := hostRecords(dir).Record(hubregistry.Entry{HubPath: newHub(t, root, "a", "aa"), Shortname: "aa", RecordedAt: now})
		if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "way forward") {
			t.Errorf("Record() error = %v; want a refusal naming %s and a way forward", err, path)
		}
	})
}

// TestLookup covers the one match, both refusals, hubs that drop out, an absent file, Live and a corrupt file.
// It also covers the Inside reading and an older binary's record.
func TestLookup(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

	t.Run("OneMatch", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		hub := newHub(t, root, "a", "aa")
		other := newHub(t, root, "b", "bb")
		for shortname, path := range map[string]string{"aa": hub, "bb": other} {
			record(t, records, path, shortname, now)
		}
		if got, err := records.Lookup("aa"); err != nil || got != hub {
			t.Errorf("Lookup(aa) = %q, %v; want %q", got, err, hub)
		}
	})

	t.Run("UnknownShortnameRefused", func(t *testing.T) {
		t.Parallel()
		_, err := hostRecords(t.TempDir()).Lookup("zz")
		if !errors.Is(err, hubregistry.ErrUnresolved) || !strings.Contains(err.Error(), "lym creel inbox") {
			t.Errorf("Lookup(zz) error = %v; want ErrUnresolved naming lym creel inbox", err)
		}
	})

	t.Run("CorruptOlderBinaryRecordRefusedNamingItsPath", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, hubregistry.RecordFileName)
		writeCorrupt(t, path)
		_, err := hostRecords(dir).Live()
		if err == nil || errors.Is(err, hubregistry.ErrUnresolved) || !strings.Contains(err.Error(), path) {
			t.Errorf("Live() error = %v; want a refusal naming %s that is not ErrUnresolved", err, path)
		}
	})

	t.Run("SharedShortnameRefusedNamingBothPaths", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		first := newHub(t, root, "first", "aa")
		second := newHub(t, root, "second", "aa")
		for _, path := range []string{first, second} {
			record(t, records, path, "aa", now)
		}
		_, err := records.Lookup("aa")
		if !errors.Is(err, hubregistry.ErrUnresolved) || !strings.Contains(err.Error(), first) || !strings.Contains(err.Error(), second) || !strings.Contains(err.Error(), "distinct shortnames") {
			t.Errorf("Lookup(aa) error = %v; want ErrUnresolved naming distinct shortnames and both paths", err)
		}
	})

	t.Run("ChangedAndRemovedHubsDropOut", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		changed := newHub(t, root, "changed", "aa")
		removed := newHub(t, root, "removed", "rr")
		kept := newHub(t, root, "kept", "kk")
		for shortname, path := range map[string]string{"aa": changed, "rr": removed, "kk": kept} {
			record(t, records, path, shortname, now)
		}
		if err := fabricengine.WriteShortname(fabriclayout.BoltDir(changed), "bb"); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(removed); err != nil {
			t.Fatal(err)
		}
		for _, shortname := range []string{"aa", "bb", "rr"} {
			if _, err := records.Lookup(shortname); !errors.Is(err, hubregistry.ErrUnresolved) {
				t.Errorf("Lookup(%s) error = %v; want ErrUnresolved", shortname, err)
			}
		}
		if got := recordedPaths(t, records); len(got) != 1 || got[0] != kept {
			t.Errorf("Live() paths = %v; want only %s", got, kept)
		}
	})

	t.Run("AbsentFileIsNoEntries", func(t *testing.T) {
		t.Parallel()
		if live, err := hostRecords(t.TempDir()).Live(); err != nil || len(live) != 0 {
			t.Errorf("Live() = %+v, %v; want none", live, err)
		}
	})

	t.Run("LiveIsInShortnameOrder", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		for _, shortname := range []string{"cc", "aa", "bb"} {
			record(t, records, newHub(t, root, shortname, shortname), shortname, now)
		}
		live, err := records.Live()
		if err != nil || len(live) != 3 || live[0].Shortname != "aa" || live[1].Shortname != "bb" || live[2].Shortname != "cc" {
			t.Errorf("Live() = %+v, %v; want aa, bb, cc in order", live, err)
		}
	})

	t.Run("CorruptFileIsNotUnresolved", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		records := hostRecords(dir)
		path := filepath.Join(hubregistry.HubDir(dir), hubregistry.RecordFileName)
		writeCorrupt(t, path)
		for name, call := range map[string]func() error{
			"Lookup": func() error { _, err := records.Lookup("aa"); return err },
			"Live":   func() error { _, err := records.Live(); return err },
		} {
			err := call()
			if err == nil || errors.Is(err, hubregistry.ErrUnresolved) || !strings.Contains(err.Error(), path) {
				t.Errorf("%s() error = %v; want a refusal naming %s that is not ErrUnresolved", name, err, path)
			}
		}
	})

	t.Run("InsideCountsAnEntryWithNoBoltShortname", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		bare := newHub(t, root, "bare", "")
		record(t, records, bare, "bb", now)
		if got := recordedPaths(t, records); len(got) != 0 {
			t.Errorf("Live() paths outside an area = %v; want none", got)
		}
		records.Inside = true
		if got := recordedPaths(t, records); len(got) != 1 || got[0] != bare {
			t.Errorf("Live() paths inside an area = %v; want only %s", got, bare)
		}
		if got, err := records.Lookup("bb"); err != nil || got != bare {
			t.Errorf("Lookup(bb) inside an area = %q, %v; want %q", got, err, bare)
		}
	})

	t.Run("OlderBinarysRecordFillsInOutsideAnArea", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		older := newHub(t, root, "older", "oo")
		both := newHub(t, root, "both", "bb")
		writeLegacyRecord(t, dir, now, map[string]string{older: "oo", both: "bb"})
		newer := hubregistry.Entry{HubPath: both, Shortname: "bb", SocketPath: "/run/creel/bb.sock", RecordedAt: now.Add(time.Hour)}
		if err := records.Record(newer); err != nil {
			t.Fatalf("Record() error = %v; want nil", err)
		}
		live, err := records.Live()
		wantOlder := hubregistry.Entry{HubPath: older, Shortname: "oo", RecordedAt: now}
		if err != nil || !slices.Equal(live, []hubregistry.Entry{newer, wantOlder}) {
			t.Errorf("Live() = %+v, %v; want %+v then %+v", live, err, newer, wantOlder)
		}
		if got, err := records.Lookup("oo"); err != nil || got != older {
			t.Errorf("Lookup(oo) = %q, %v; want %q", got, err, older)
		}
	})

	t.Run("OlderBinarysRecordIsIgnoredInsideAnArea", func(t *testing.T) {
		t.Parallel()
		dir, root := t.TempDir(), t.TempDir()
		records := hostRecords(dir)
		records.Inside = true
		older := newHub(t, root, "older", "oo")
		writeLegacyRecord(t, dir, now, map[string]string{older: "oo"})
		if got := recordedPaths(t, records); len(got) != 0 {
			t.Errorf("Live() paths = %v; want none", got)
		}
		if _, err := records.Lookup("oo"); !errors.Is(err, hubregistry.ErrUnresolved) {
			t.Errorf("Lookup(oo) error = %v; want ErrUnresolved", err)
		}
	})
}
