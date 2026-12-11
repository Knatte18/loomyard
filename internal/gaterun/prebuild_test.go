// prebuild_test.go covers the prebuilt lym store over plain files.
// It tests the content-derived name, reuse of a stored binary, refreshing a missing entry and pruning by last use.
// It also tests a destination another run published first and a store that cannot be created.
// It tests the lookup of a binary through its source index entry too, and the hold a run keeps on a stored binary.

package gaterun

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStorePrebuilt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 10, 20, 12, 0, 0, 0, time.UTC)
	// writeAged writes content to path with its modification time age before now.
	writeAged := func(t *testing.T, path, content string, age time.Duration) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}

	// builtContent is the build's content.
	// contentName is the store entry name its SHA-256 gives: `lym-` and the first 16 hex digits.
	const builtContent, contentName = "built lym", "lym-e6717f894100bad1"

	tests := []struct {
		name string
		// stored is the store's content before the call, entry name to age.
		stored map[string]time.Duration
		// storeIsFile makes the store path a regular file, so the store cannot be created and the call must fail.
		storeIsFile bool
		// wantKept and wantPruned name entries of stored that must survive and must be gone.
		wantKept, wantPruned []string
	}{
		{name: "EmptyStore"},
		{
			name:     "EntryPublishedBeforeTheCallIsKept",
			stored:   map[string]time.Duration{contentName: 10 * time.Minute},
			wantKept: []string{contentName},
		},
		{name: "StoreDirIsARegularFile", storeIsFile: true},
		{
			name:       "OtherEntriesPrunedPastRetention",
			stored:     map[string]time.Duration{"lym-0000000000000000": prebuiltRetention + time.Minute, "lym-1111111111111111": prebuiltRetention - time.Minute, "lym-2222222222222222.partial-1": 3 * prebuiltRetention},
			wantKept:   []string{"lym-1111111111111111"},
			wantPruned: []string{"lym-0000000000000000", "lym-2222222222222222.partial-1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			buildDir, storeDir := t.TempDir(), filepath.Join(t.TempDir(), "prebuilt")
			bin := filepath.Join(buildDir, "lym")
			writeAged(t, bin, builtContent, 0)
			if tt.storeIsFile {
				writeAged(t, storeDir, "not a directory", 0)
				if stored, err := storePrebuilt(bin, storeDir, now); err == nil {
					t.Errorf("storePrebuilt() = %q, nil; want an error for a store path that is a regular file", stored)
				}
				return
			}
			if err := os.MkdirAll(storeDir, 0o755); err != nil {
				t.Fatal(err)
			}
			for name, age := range tt.stored {
				content := name
				if name == contentName {
					// An entry another run published under the content name holds the same build.
					content = builtContent
				}
				writeAged(t, filepath.Join(storeDir, name), content, age)
			}

			stored, err := storePrebuilt(bin, storeDir, now)
			if err != nil {
				t.Fatalf("storePrebuilt() error = %v", err)
			}
			if want := filepath.Join(storeDir, contentName); stored != want {
				t.Errorf("storePrebuilt() = %q; want %q", stored, want)
			}
			if got, err := os.ReadFile(stored); err != nil || string(got) != builtContent {
				t.Errorf("stored binary = (%q, %v); want the build's content", got, err)
			}
			if staging, err := filepath.Glob(filepath.Join(storeDir, "*.partial-*")); err != nil || len(staging) != 0 {
				t.Errorf("staging files after the call = (%q, %v); want none", staging, err)
			}
			for _, name := range tt.wantKept {
				if _, err := os.Stat(filepath.Join(storeDir, name)); err != nil {
					t.Errorf("entry %s: stat error %v; want it kept", name, err)
				}
			}
			for _, name := range tt.wantPruned {
				if _, err := os.Stat(filepath.Join(storeDir, name)); !os.IsNotExist(err) {
					t.Errorf("entry %s: stat error %v; want it pruned", name, err)
				}
			}

			// A later run of the same build an hour on reuses the entry and refreshes its last use.
			later := now.Add(time.Hour)
			again, err := storePrebuilt(bin, storeDir, later)
			if err != nil || again != stored {
				t.Fatalf("storePrebuilt() again = (%q, %v); want (%q, nil)", again, err, stored)
			}
			info, err := os.Stat(stored)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(later) {
				t.Errorf("stored binary mod time = %v; want the reuse time %v", info.ModTime(), later)
			}
		})
	}

	// A destination that cannot be replaced stands for one another run published first:
	// rename fails and the destination exists.
	t.Run("CopyIntoPlaceKeepsADestinationPublishedFirst", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		src := filepath.Join(dir, "lym")
		writeAged(t, src, builtContent, 0)
		dst := filepath.Join(dir, contentName)
		if err := os.Mkdir(dst, 0o755); err != nil {
			t.Fatal(err)
		}
		writeAged(t, filepath.Join(dst, "occupant"), "published first", 0)

		if err := copyIntoPlace(src, dst, now); err != nil {
			t.Fatalf("copyIntoPlace() error = %v; want nil for a destination that exists", err)
		}
		if got, err := os.ReadFile(filepath.Join(dst, "occupant")); err != nil || string(got) != "published first" {
			t.Errorf("destination occupant = (%q, %v); want it untouched", got, err)
		}
		if staging, err := filepath.Glob(filepath.Join(dir, "*.partial-*")); err != nil || len(staging) != 0 {
			t.Errorf("staging files after the call = (%q, %v); want none", staging, err)
		}
	})

	// An entry a concurrent prune removed reports as not refreshed with no error, so the caller publishes it again.
	t.Run("RefreshStoredReportsAMissingEntryAsNotRefreshed", func(t *testing.T) {
		t.Parallel()

		refreshed, err := refreshStored(filepath.Join(t.TempDir(), contentName), now)
		if refreshed || err != nil {
			t.Errorf("refreshStored() = (%v, %v); want (false, nil) for a missing entry", refreshed, err)
		}
	})

	t.Run("StoredBySource", func(t *testing.T) {
		t.Parallel()

		const key = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		tests := []struct {
			name string
			// index is the content of the key's index entry; empty writes none.
			index string
			// binaryStored writes the binary entry contentName before the call.
			binaryStored bool
			want         bool
		}{
			{name: "IndexNamesAStoredBinary", index: contentName, binaryStored: true, want: true},
			{name: "NoIndexEntry", binaryStored: true},
			{name: "IndexNamesAPrunedBinary", index: contentName},
			{name: "IndexNamesNoBinaryEntry", index: "../" + contentName, binaryStored: true},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				storeDir := t.TempDir()
				if tt.binaryStored {
					writeAged(t, filepath.Join(storeDir, contentName), builtContent, time.Hour)
				}
				if tt.index != "" {
					if err := indexSource(storeDir, key, tt.index); err != nil {
						t.Fatalf("indexSource() error = %v", err)
					}
				}

				stored, found := storedBySource(storeDir, key, now)
				if found != tt.want {
					t.Fatalf("storedBySource() = (%q, %t); want found %t", stored, found, tt.want)
				}
				if !tt.want {
					return
				}
				if want := filepath.Join(storeDir, contentName); stored != want {
					t.Errorf("storedBySource() = %q; want %q", stored, want)
				}
				// The lookup marks the last use of the binary and of its index entry, so a prune spares both.
				for _, path := range []string{stored, sourceIndexPath(storeDir, key)} {
					if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(now) {
						t.Errorf("stat %s = (%v, %v); want the mod time %v", path, info, err, now)
					}
				}
			})
		}
	})

	// A run's hold keeps its binary past the retention, as across a hibernate, and a prune removes it once released.
	t.Run("PruneSparesAHeldEntryUntilItsHoldIsReleased", func(t *testing.T) {
		t.Parallel()

		storeDir := t.TempDir()
		held := filepath.Join(storeDir, contentName)
		writeAged(t, held, builtContent, 0)
		release, ok, err := holdStored(held, now)
		if err != nil || !ok {
			t.Fatalf("holdStored() = (%t, %v); want (true, nil)", ok, err)
		}

		later := now.Add(3 * prebuiltRetention)
		pruneStore(storeDir, "", later)
		if _, err := os.Stat(held); err != nil {
			release()
			t.Fatalf("held entry after a prune past its retention: stat error %v; want it kept", err)
		}

		release()
		pruneStore(storeDir, "", later)
		if entries, err := os.ReadDir(storeDir); err != nil || len(entries) != 0 {
			t.Errorf("store after the hold was released and a prune ran = (%v, %v); want it empty", entries, err)
		}
	})

	t.Run("LostPrebuiltLineNamesOnlyAMissingBinary", func(t *testing.T) {
		t.Parallel()

		bin := filepath.Join(t.TempDir(), contentName)
		line := LostPrebuiltLine("tier2", bin)
		if tier, found := gateslot.FindPrebuiltLostNotice(line); !found || tier != "tier2" {
			t.Errorf("LostPrebuiltLine() for a missing binary = %q; want the prebuilt-lost notice of tier2", line)
		}
		writeAged(t, bin, builtContent, 0)
		if line := LostPrebuiltLine("tier2", bin); line != "" {
			t.Errorf("LostPrebuiltLine() for a present binary = %q; want empty", line)
		}
	})

	t.Run("HoldStoredReportsAMissingEntryAsNotHeld", func(t *testing.T) {
		t.Parallel()

		release, held, err := holdStored(filepath.Join(t.TempDir(), contentName), now)
		if held || err != nil || release != nil {
			t.Errorf("holdStored() = (release set %t, %t, %v); want (false, false, nil) for a missing entry", release != nil, held, err)
		}
	})

	t.Run("CopyIntoPlaceFailsOnAMissingSource", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		dst := filepath.Join(dir, contentName)
		if err := copyIntoPlace(filepath.Join(dir, "absent"), dst, now); err == nil {
			t.Error("copyIntoPlace() error = nil; want one for a source that does not exist")
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
			t.Errorf("directory after the failed copy = (%v, %v); want it empty", entries, err)
		}
	})
}
