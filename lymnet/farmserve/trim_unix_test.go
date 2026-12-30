//go:build unix

// trim_unix_test.go covers how a trim removes each kind of item, with the job stand-in that unix alone builds.
// It also covers the bound the server's log has of its own.

package farmserve

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/filewatch"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/farmstart"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestTrimRemovesEveryKindOfItem(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	at := func(minute int) time.Time { return time.Unix(int64(minute)*60, 0) }
	root := &storageRoot{dir: t.TempDir(), boundMB: 1, jobs: farmstart.Jobs{}}
	// Registered after TempDir, so it runs before TempDir's removal.
	t.Cleanup(func() { makeWritable(root.dir) })
	dir := root.peerAt("neve").dir
	moduleDir := filepath.Join(dir, netdirs.FarmGoModCacheDirName, "example.com", "m@v1.0.0")
	cacheFile := filepath.Join(dir, netdirs.FarmGoCacheDirName, "ab", "entry")
	prebuiltFile := filepath.Join(prebuiltStoreDir(dir), "runner")
	logFile := filepath.Join(root.dir, netdirs.FarmLogName)
	// The bound is 1 MB, so the target is 768 KB: the log alone holds more, so the trim reaches it last.
	writeAged(t, filepath.Join(moduleDir, "m.go"), 100<<10, at(1))
	if err := os.Chtimes(moduleDir, at(1), at(1)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(moduleDir, 0o555); err != nil {
		t.Fatal(err)
	}
	// A crate's checksum file says that the farm holds the crate whole.
	crate := filepath.Join(dir, filepath.FromSlash(cargoLockDir), "serde-1.0.0")
	writeAged(t, filepath.Join(crate, "src", "lib.rs"), 100<<10, at(1))
	writeAged(t, filepath.Join(crate, farmlang.CrateChecksumName), 2, at(1))
	mustDo(t, os.Chtimes(crate, at(1), at(1)))
	// An earlier trim of the crate that was stopped midway left this part of it.
	stopped := filepath.Join(filepath.Dir(crate), ".gone-serde-1.0.0")
	writeAged(t, filepath.Join(stopped, "src", "lib.rs"), 100<<10, at(2))
	mustDo(t, os.Chtimes(stopped, at(2), at(2)))
	crateFiles, err := filewatch.Watch(crate, "src", farmlang.CrateChecksumName)
	mustDo(t, err)
	t.Cleanup(func() { _ = crateFiles.Close() })
	writeAged(t, cacheFile, 100<<10, at(2))
	const wheelName = "cffi-2.0.0-py3-none-any.whl"
	wheelFile := filepath.Join(dir, uvLockDir, "wheels", wheelName)
	wheelMarker := filepath.Join(dir, uvLockDir, "held", "cffi", "2.0.0", "cp312")
	writeAged(t, wheelFile, 100<<10, at(2))
	mustDo(t, os.MkdirAll(filepath.Dir(wheelMarker), 0o755))
	mustDo(t, os.WriteFile(wheelMarker, []byte(wheelName+"\n"), 0o644))
	mustDo(t, os.Chtimes(wheelMarker, at(2), at(2)))
	writeAged(t, prebuiltFile, 100<<10, at(3))
	// The kept build is another peer's, since one bound and one trim cover every peer.
	keptBuild := filepath.Join(root.peerAt("septim").dir, netdirs.FarmBuildStoreDirName, "ab", "call")
	writeAged(t, filepath.Join(keptBuild, "bin", "app"), 100<<10, at(3))
	if err := os.Chtimes(keptBuild, at(3), at(3)); err != nil {
		t.Fatal(err)
	}
	dataFile := filepath.Join(dir, netdirs.FarmDataStoreDirName, "ab", "digest")
	writeAged(t, dataFile, 100<<10, at(3))
	writeAged(t, logFile, 800<<10, at(4))
	// A prebuilt binary a run holds is the oldest item, and it stays with its hold file.
	heldBinary := filepath.Join(prebuiltStoreDir(dir), "held")
	writeAged(t, heldBinary, 100<<10, at(0))
	heldMark := heldBinary + ".hold"
	hold, err := filelock.AcquireShared(heldMark)
	mustDo(t, err)
	t.Cleanup(func() { _ = hold.Release() })
	mustDo(t, os.Chtimes(heldMark, at(0), at(0)))

	root.trim(0)

	for _, kept := range []string{heldBinary, heldMark} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("stat of %s after the trim = %v; want the held binary and its hold kept", kept, err)
		}
	}

	for _, gone := range []string{moduleDir, crate, stopped, cacheFile, wheelMarker, wheelFile, prebuiltFile, keptBuild, dataFile} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of %s after the trim = %v; want it removed", gone, err)
		}
	}
	// A trim that stops midway must not leave part of the crate under the name a run finds it by.
	select {
	case event := <-crateFiles.Events():
		t.Errorf("the trim's first change to the crate = %+v; want the crate's directory to lose its name before any entry goes", event)
	case <-crateFiles.Removed():
	case <-time.After(time.Minute):
		t.Error("the trim changed nothing of the crate within a minute")
	}
	if info, err := os.Stat(logFile); err != nil || info.Size() != 0 {
		t.Errorf("stat of the log after the trim = %v, %v; want it present and empty", info, err)
	}

	// With no trim to reach it, the log is emptied once it passes its own bound of 64 MB.
	log, err := os.OpenFile(logFile, os.O_WRONLY|os.O_APPEND, 0o600)
	mustDo(t, err)
	t.Cleanup(func() { _ = log.Close() })
	root.log = log
	for _, step := range []struct{ size, want int64 }{{64 << 20, 64 << 20}, {64<<20 + 1, 0}} {
		mustDo(t, log.Truncate(step.size))
		root.emptyLogPastBound()
		if info, err := os.Stat(logFile); err != nil || info.Size() != step.want {
			t.Errorf("stat of a log of %d bytes after its bound = %v, %v; want %d bytes", step.size, info, err, step.want)
		}
	}
}

func TestLiveTrimRemovesOnlyWhatARunningRunSurvivesLosingAndNoRunUsedSinceItsMark(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	at := func(minute int) time.Time { return time.Unix(int64(minute)*60, 0) }
	root := &storageRoot{dir: t.TempDir(), boundMB: 1, jobs: farmstart.Jobs{}}
	// Registered after TempDir, so it runs before TempDir's removal.
	t.Cleanup(func() { makeWritable(root.dir) })
	dir := root.peerAt("neve").dir
	// The oldest run holding slots was granted at minute 100, so a live trim keeps what was used since minute 40.
	oldBuildFile := filepath.Join(dir, netdirs.FarmGoCacheDirName, "ab", "old-d")
	recentBuildFile := filepath.Join(dir, netdirs.FarmGoCacheDirName, "cd", "recent-d")
	oldPrebuilt := filepath.Join(prebuiltStoreDir(dir), "runner")
	moduleDir := filepath.Join(dir, netdirs.FarmGoModCacheDirName, "example.com", "m@v1.0.0")
	logFile := filepath.Join(root.dir, netdirs.FarmLogName)
	// The bound is 1 MB, so the target is 768 KB, which the module, the recent file and the log alone pass.
	writeAged(t, filepath.Join(moduleDir, "m.go"), 300<<10, at(1))
	mustDo(t, os.Chtimes(moduleDir, at(1), at(1)))
	writeAged(t, oldBuildFile, 200<<10, at(2))
	writeAged(t, oldPrebuilt, 200<<10, at(3))
	writeAged(t, recentBuildFile, 200<<10, at(50))
	writeAged(t, logFile, 400<<10, at(99))

	root.trimLive(at(100), 0)

	for _, gone := range []string{oldBuildFile, oldPrebuilt} {
		if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat of %s after the live trim = %v; want it removed", gone, err)
		}
	}
	for _, kept := range []string{moduleDir, recentBuildFile} {
		if _, err := os.Stat(kept); err != nil {
			t.Errorf("stat of %s after the live trim = %v; want it kept", kept, err)
		}
	}
	if info, err := os.Stat(logFile); err != nil || info.Size() != 0 {
		t.Errorf("stat of the log after the live trim = %v, %v; want it present and empty", info, err)
	}
}
