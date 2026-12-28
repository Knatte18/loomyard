// trim_test.go covers which cache items a trim removes, and how each kind of item is removed.

package farmserve

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestChooseTrim(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	at := func(minute int) time.Time { return time.Unix(int64(minute)*60, 0) }
	// Every row's bound is 80 bytes, so a trim's target is the literal 60 unless the root is short of more.
	tests := []struct {
		name  string
		items []cacheItem
		short int64
		want  []string
	}{
		{"TheLeastRecentlyUsedGoUntilTheTargetHolds", []cacheItem{
			{path: "new", bytes: 30, lastUse: at(3)},
			{path: "old", bytes: 40, lastUse: at(1)},
			{path: "mid", bytes: 30, lastUse: at(2)},
		}, 0, []string{"old"}},
		{"ABinaryInUseStays", []cacheItem{
			{path: "new", bytes: 30, lastUse: at(3)},
			{path: "old", bytes: 40, lastUse: at(1), inUse: true},
			{path: "mid", bytes: 30, lastUse: at(2)},
		}, 0, []string{"mid", "new"}},
		{"NothingGoesUnderTheTarget", []cacheItem{
			{path: "old", bytes: 20, lastUse: at(1)},
			{path: "new", bytes: 30, lastUse: at(2)},
		}, 0, nil},
		{"HoldingLessThanTheBoundButMoreThanTheTargetTrims", []cacheItem{
			{path: "new", bytes: 25, lastUse: at(3)},
			{path: "old", bytes: 20, lastUse: at(1)},
			{path: "mid", bytes: 25, lastUse: at(2)},
		}, 0, []string{"old"}},
		{"AShortRootTrimsUnderTheTargetUntilTheShortageIsFreed", []cacheItem{
			{path: "new", bytes: 20, lastUse: at(3)},
			{path: "old", bytes: 20, lastUse: at(1)},
			{path: "mid", bytes: 10, lastUse: at(2)},
		}, 25, []string{"old", "mid"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, item := range chooseTrim(tt.items, 80, tt.short, time.Time{}) {
				got = append(got, item.path)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("chooseTrim(bound 80, short %d) = %q; want %q", tt.short, got, tt.want)
			}
		})
	}
}

// makeWritable opens every directory below dir for writing, so that the read-only modules there can be removed.
func makeWritable(dir string) {
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o755)
		}
		return nil
	})
}

// writeAged writes size bytes to the file at path, below directories it creates, and sets its modification time to when.
func writeAged(t *testing.T, path string, size int, when time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func TestTrimLeavesTheCachesBehindSharedCacheLinks(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	at := func(minute int) time.Time { return time.Unix(int64(minute)*60, 0) }
	rootDir, shared := t.TempDir(), t.TempDir()
	sharedFiles := []string{
		filepath.Join(shared, netdirs.FarmGoCacheDirName, "ab", "entry"),
		filepath.Join(shared, netdirs.FarmGoModCacheDirName, "example.com", "m@v1.0.0", "m.go"),
		filepath.Join(shared, netdirs.FarmNuGetPackagesDirName, "newtonsoft.json", "13.0.3", "lib", "x.dll"),
	}
	// Each shared file is older than the log, so a trim that listed it would remove it first.
	for _, path := range sharedFiles {
		writeAged(t, path, 100<<10, at(1))
	}
	logFile := filepath.Join(rootDir, netdirs.FarmLogName)
	// The bound is 1 MB, so the log alone holds more than the 768 KB target and the trim reaches it.
	writeAged(t, logFile, 800<<10, at(2))
	root := &storageRoot{dir: rootDir, boundMB: 1, sharedCaches: shared}
	peer, err := root.peer("neve")
	mustDo(t, err)

	root.trim(0)

	if info, err := os.Stat(logFile); err != nil || info.Size() != 0 {
		t.Fatalf("stat of the log after the trim = %v, %v; want it present and empty, the trim having run", info, err)
	}
	for _, path := range sharedFiles {
		if info, err := os.Stat(path); err != nil || info.Size() != 100<<10 {
			t.Errorf("stat of %s after the trim = %v, %v; want it kept whole", path, info, err)
		}
	}
	for _, name := range languageCacheDirNames() {
		if info, err := os.Lstat(filepath.Join(peer.stores, name)); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("Lstat(the peer's %s) after the trim = %v, %v; want the link kept", name, info, err)
		}
	}
}

func TestCacheItemsOfPythonMarkersSharingAWheelGiveItToTheMarkerUsedLast(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	at := func(minute int) time.Time { return time.Unix(int64(minute)*60, 0) }
	const wheelName = "mcp-1.17.0-py3-none-any.whl"
	const listing = wheelName + "\n"
	dir := t.TempDir()
	wheelRoot := filepath.Join(dir, uvLockDir)
	wheelFile := filepath.Join(wheelRoot, "wheels", wheelName)
	writeAged(t, wheelFile, 100, at(1))
	for minute, tag := range []string{"cp312", "cp313"} {
		marker := filepath.Join(wheelRoot, "held", "mcp", "1.17.0", tag)
		mustDo(t, os.MkdirAll(filepath.Dir(marker), 0o755))
		mustDo(t, os.WriteFile(marker, []byte(listing), 0o644))
		mustDo(t, os.Chtimes(marker, at(minute+2), at(minute+2)))
	}

	items, err := mustLanguage(t, "python").cacheItems(dir)

	if err != nil {
		t.Fatalf("cacheItems() error = %v; want nil", err)
	}
	type owned struct {
		parts []string
		bytes int64
	}
	got := map[string]owned{}
	for _, item := range items {
		got[filepath.Base(item.path)] = owned{item.parts, item.bytes}
	}
	want := map[string]owned{
		"cp312": {nil, int64(len(listing))},
		"cp313": {[]string{wheelFile}, int64(len(listing)) + 100},
	}
	if !maps.EqualFunc(got, want, func(a, b owned) bool { return slices.Equal(a.parts, b.parts) && a.bytes == b.bytes }) {
		t.Errorf("cacheItems() parts and bytes by marker = %v; want %v, the wheel owned by the marker used last", got, want)
	}
}

func TestCacheItemsOfEachLanguage(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	type item struct {
		kind  int
		bytes int64
	}
	const goModules = netdirs.FarmGoModCacheDirName
	const nugetPackages = netdirs.FarmNuGetPackagesDirName
	const pythonWheels = uvLockDir
	const wheelListing = "cffi-2.0.0-cp312-cp312-manylinux_2_17_x86_64.whl\ncffi-2.0.0-cp313-cp313-manylinux_2_17_x86_64.whl\n"
	tests := []struct {
		name string
		lang *language
		// files are the sizes of the files, by slash path below the RAM root, that the caches hold.
		files map[string]int
		// listings are the contents of the files, by slash path below the RAM root, that list other files.
		listings map[string]string
		// want are the items by slash path below the RAM root.
		want map[string]item
	}{
		{"PythonKeepsAPackageVersionsMarkerWithTheWheelsItListsAsOneItem", mustLanguage(t, "python"),
			map[string]int{
				pythonWheels + "/wheels/cffi-2.0.0-cp312-cp312-manylinux_2_17_x86_64.whl": 10,
				pythonWheels + "/wheels/cffi-2.0.0-cp313-cp313-manylinux_2_17_x86_64.whl": 20,
				pythonWheels + "/wheels/stray-1.0-py3-none-any.whl":                       3,
			},
			map[string]string{pythonWheels + "/held/cffi/2.0.0/cp312": wheelListing},
			map[string]item{
				pythonWheels + "/held/cffi/2.0.0/cp312":             {itemHeldParts, int64(len(wheelListing)) + 30},
				pythonWheels + "/wheels/stray-1.0-py3-none-any.whl": {itemFile, 3},
			}},
		{"TypeScriptKeepsEachTarballAsOneItem", mustLanguage(t, "typescript"),
			map[string]int{tarballFile: 7},
			nil,
			map[string]item{tarballFile: {itemFile, 7}}},
		{"GoKeepsEachDownloadedFileAnItemAnExtractedModuleOneAndEachBuildCacheFileABuildFile", mustLanguage(t, "go"),
			map[string]int{
				goModules + "/cache/download/example.com/m/@v/v1.0.0.mod": 10,
				goModules + "/cache/download/example.com/m/@v/v1.0.0.zip": 10,
				goModules + "/example.com/m@v1.0.0/m.go":                  10,
				netdirs.FarmGoCacheDirName + "/ab/entry-d":                5,
			},
			nil,
			map[string]item{
				goModules + "/cache/download/example.com/m/@v/v1.0.0.mod": {itemFile, 10},
				goModules + "/cache/download/example.com/m/@v/v1.0.0.zip": {itemFile, 10},
				goModules + "/example.com/m@v1.0.0":                       {itemModuleDir, 10},
				netdirs.FarmGoCacheDirName + "/ab/entry-d":                {itemBuildFile, 5},
			}},
		{"DotnetKeepsAPackageVersionDirectoryAsOneItemOfItsFilesBytes", mustLanguage(t, "dotnet"),
			map[string]int{
				nugetPackages + "/newtonsoft.json/13.0.3/lib/x.dll":         4,
				nugetPackages + "/newtonsoft.json/13.0.3/.nupkg.metadata":   6,
				nugetPackages + "/newtonsoft.json/12.0.1/newtonsoft.nuspec": 8,
				nugetPackages + "/stray":                                    3,
			},
			nil,
			map[string]item{
				nugetPackages + "/newtonsoft.json/13.0.3": {itemModuleDir, 10},
				nugetPackages + "/newtonsoft.json/12.0.1": {itemModuleDir, 8},
				nugetPackages + "/stray":                  {itemFile, 3},
			}},
		{"RustKeepsACrateDirectoryAsOneItemOfItsFilesBytesAndEachLooseFileAsOne", mustLanguage(t, "rust"),
			map[string]int{
				cargoLockDir + "/serde-1.0.0/.cargo-checksum.json": 2,
				cargoLockDir + "/serde-1.0.0/src/lib.rs":           8,
				cargoLockDir + "/tokio-1.0.0/Cargo.toml":           3,
				cargoLockDir + "/stray.txt":                        3,
			},
			nil,
			map[string]item{
				cargoLockDir + "/serde-1.0.0": {itemModuleDir, 10},
				cargoLockDir + "/tokio-1.0.0": {itemModuleDir, 3},
				cargoLockDir + "/stray.txt":   {itemFile, 3},
			}},
		{"RustWithAnAbsentCacheHoldsNoItem", mustLanguage(t, "rust"), nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for name, size := range tt.files {
				writeAged(t, filepath.Join(root, filepath.FromSlash(name)), size, time.Unix(60, 0))
			}
			for name, listing := range tt.listings {
				path := filepath.Join(root, filepath.FromSlash(name))
				mustDo(t, os.MkdirAll(filepath.Dir(path), 0o755))
				mustDo(t, os.WriteFile(path, []byte(listing), 0o644))
			}

			items, err := tt.lang.cacheItems(root)
			if err != nil {
				t.Fatalf("cacheItems() error = %v", err)
			}

			got := map[string]item{}
			for _, held := range items {
				relative, err := filepath.Rel(root, held.path)
				mustDo(t, err)
				got[filepath.ToSlash(relative)] = item{held.kind, held.bytes}
			}
			if !maps.Equal(got, tt.want) {
				t.Errorf("cacheItems() kinds and bytes by path = %v; want %v", got, tt.want)
			}
		})
	}

	t.Run("ADirectoryRemovedDuringTheListingIsLeftOut", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		gone, kept := filepath.Join(dir, "gone"), filepath.Join(dir, "kept")
		for _, whole := range []string{gone, kept} {
			writeAged(t, filepath.Join(whole, "file"), 4, time.Unix(60, 0))
		}

		items, err := itemsBelow(dir, func(path string) bool {
			if path == gone {
				mustDo(t, os.RemoveAll(gone))
			}
			return true
		})

		if err != nil || len(items) != 1 || items[0].path != kept {
			t.Errorf("itemsBelow() = %+v, %v; want %s alone", items, err, kept)
		}
	})
}

func TestRunningBinariesHoldsTheTestProcessExecutable(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(executable)
	mustDo(t, err)

	if !runningBinaries()[fileIDOf(info)] {
		t.Errorf("runningBinaries() lacks %s, the executable of this live process", executable)
	}
}
