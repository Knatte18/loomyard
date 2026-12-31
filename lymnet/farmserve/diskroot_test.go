// diskroot_test.go covers what a clean-up of the disk root removes, and that the root's measure counts its runs' files.

package farmserve

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestACleanUpOfTheDiskRootRemovesWhatNoRunUsedForADayAndWhatItsOrdersName(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	now := time.Unix(1_000_000_000, 0)
	const day, recent, moved, stayed, other = "day-old", "recent", "moved hub's build", "staying hub's build", "other peer's file"
	off := peerengine.DiskRootSettings{Off: true}
	// The two hubs share a short name, and their origins alone tell them apart.
	movedHub := hubDirName(farmwire.Pairing{Hub: "hub", Origin: "https://example.invalid/moved.git"})
	stayedHub := hubDirName(farmwire.Pairing{Hub: "hub", Origin: "https://example.invalid/stayed.git"})
	tests := []struct {
		name     string
		settings peerengine.DiskRootSettings
		// running says the server cleaned the root up before the settings took effect.
		running bool
		// hubMoved says the hub movedHub of the peer neve keeps its files in RAM now.
		hubMoved bool
		// granted is how long ago the oldest run on the root was granted its slots, zero for no run.
		granted time.Duration
		// during says that run is granted while the clean-up works.
		during bool
		// unlisted says the peer septim holds 2 MB beside a directory that cannot be listed.
		unlisted bool
		// trimmed says the root is trimmed of all it may remove, in place of a clean-up.
		trimmed    bool
		want       []string
		wantHeldMB int64
		// wantDue says something an order names is left, or no clean-up ran, so one is due once no run is left.
		wantDue bool
	}{
		{name: "NoOrder", want: []string{day}, wantHeldMB: 3},
		{name: "AnOrderToEmptyTheRoot", settings: peerengine.DiskRootSettings{EmptyBefore: now.Add(-time.Minute)},
			want: []string{day, recent, moved, stayed, other}, wantHeldMB: 3},
		{name: "AnOrderGivenToARunningServerRemovesWhatWasUsedAfterIt",
			settings: peerengine.DiskRootSettings{EmptyBefore: now.Add(-3 * time.Hour)}, running: true,
			want: []string{day, recent, moved, stayed, other}, wantHeldMB: 3},
		{name: "AnOrderGivenBesideARunTakesOnlyWhatWasUsedBeforeIt",
			settings: peerengine.DiskRootSettings{EmptyBefore: now.Add(-3 * time.Hour)}, running: true, granted: 30 * time.Minute,
			want: []string{day}, wantHeldMB: 3, wantDue: true},
		{name: "AMachineThatAllowsNoDisk", settings: off, want: []string{day, recent, moved, stayed, other}, wantHeldMB: 3},
		// The caches of a peer do not tell its hubs apart, so they go with the hub.
		{name: "AHubThatMovedToRAM", hubMoved: true, want: []string{day, recent, moved}, wantHeldMB: 3},
		{name: "AnOrderBesideARunKeepsWhatTheRunMayUse", settings: off, granted: 90 * time.Minute,
			want: []string{day}, wantHeldMB: 3, wantDue: true},
		{name: "ARunGrantedWhileTheCleanUpWorksKeepsWhatItMayUse", settings: off, granted: 90 * time.Minute, during: true,
			want: []string{day}, wantHeldMB: 3, wantDue: true},
		{name: "ARunOlderThanADayKeepsWhatItMayUse", granted: 30 * time.Hour, wantHeldMB: 3},
		{name: "APeerThatCannotBeListedStillCounts", settings: off, unlisted: true,
			want: []string{day, recent, moved, stayed}, wantHeldMB: 5},
		{name: "ATrimPassesOverAPeerItCannotList", unlisted: true, trimmed: true,
			want: []string{day, recent, moved, stayed}, wantHeldMB: 5, wantDue: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var settings peerengine.DiskRootSettings
			root, err := openDiskRoot(filepath.Join(t.TempDir(), "disk"), "",
				func() peerengine.DiskRootSettings { return settings }, func() time.Time { return now })
			mustDo(t, err)
			if tt.running {
				root.clean(func() time.Time { return time.Time{} })
			}
			settings = tt.settings
			neve, septim := root.peerAt("neve"), root.peerAt("septim")
			builds := filepath.Join(neve.dir, netdirs.FarmBuildStoreDirName)
			paths := map[string]string{
				day:    filepath.Join(neve.stores, netdirs.FarmGoCacheDirName, "ab", "old"),
				recent: filepath.Join(neve.stores, netdirs.FarmGoCacheDirName, "ab", "recent"),
				moved:  filepath.Join(builds, movedHub, "call"),
				stayed: filepath.Join(builds, stayedHub, "call"),
				other:  filepath.Join(septim.stores, netdirs.FarmGoCacheDirName, "ab", "recent"),
			}
			used := now.Add(-2 * time.Hour)
			writeAged(t, paths[day], 10, now.Add(-25*time.Hour))
			writeAged(t, paths[recent], 10, used)
			writeAged(t, paths[other], 10, used)
			for _, build := range []string{paths[moved], paths[stayed]} {
				writeAged(t, filepath.Join(build, "app"), 10, used)
				mustDo(t, os.Chtimes(build, used, used))
			}
			// The files of a run count toward the bound and are no item.
			runFile := filepath.Join(neve.dir, "ab12", netdirs.FarmRunTmpName, "big")
			writeAged(t, runFile, 3<<20, now.Add(-48*time.Hour))
			mustDo(t, root.holdHub("neve", movedHub))
			if tt.hubMoved {
				root.leaveHub("neve", movedHub)
			}
			if tt.unlisted {
				caches := filepath.Join(septim.stores, netdirs.FarmGoCacheDirName)
				writeAged(t, filepath.Join(caches, "ab", "big"), 2<<20, used)
				locked := filepath.Join(caches, "locked")
				mustDo(t, os.Mkdir(locked, 0o000))
				t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
				if _, err := os.ReadDir(locked); err == nil {
					t.Skip("this user lists a directory of mode 000")
				}
			}
			var granted time.Time
			if tt.granted > 0 {
				granted = now.Add(-tt.granted)
			}
			asked := 0
			oldest := func() time.Time {
				asked++
				if tt.during && asked == 1 {
					return time.Time{}
				}
				return granted
			}

			if tt.trimmed {
				root.trim(100)
			} else {
				root.clean(oldest)
			}

			var gone []string
			for _, name := range []string{day, recent, moved, stayed, other} {
				if _, err := os.Stat(paths[name]); os.IsNotExist(err) {
					gone = append(gone, name)
				}
			}
			if !slices.Equal(gone, tt.want) {
				t.Errorf("the clean-up removed %q; want %q", gone, tt.want)
			}
			if _, err := os.Stat(runFile); err != nil || root.heldMB != tt.wantHeldMB {
				t.Errorf("the run's file = %v and the root holds %d MB; want the file kept and %d MB counted",
					err, root.heldMB, tt.wantHeldMB)
			}
			if due := root.cleanDue(false); due != tt.wantDue {
				t.Errorf("cleanDue() once no run is left = %v; want %v", due, tt.wantDue)
			}
		})
	}
}
