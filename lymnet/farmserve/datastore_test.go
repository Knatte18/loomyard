// datastore_test.go covers how a hub's data files are kept by content and laid out below a run's home.
// It also covers what of a caller's list or data is refused.

package farmserve

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// dataFileOf returns the file at path that holds content.
func dataFileOf(path, content string) farmwire.DataFile {
	sum := sha256.Sum256([]byte(content))
	return farmwire.DataFile{Path: path, Size: int64(len(content)), Digest: hex.EncodeToString(sum[:])}
}

func TestDataStoreKeepsFilesByContentAndLaysOutCopies(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	store := newDataStore(t.TempDir(), "hub")
	first, second := dataFileOf("a.bin", "first"), dataFileOf("sub/b.bin", "second")
	copied := first
	copied.Path, copied.Executable = "sub/copy", true
	dirs := []farmwire.DataDir{
		{Path: ".local/share/recordings", Files: []farmwire.DataFile{first, second, copied, {Path: "latest", Link: "sub/b.bin"}}},
		{Path: "empty"},
	}
	wantMissing := []string{first.Digest, second.Digest}
	slices.Sort(wantMissing)
	missing, err := store.use(dirs)
	if err != nil || !slices.Equal(missing, wantMissing) {
		t.Fatalf("use() of an empty store = %q, %v; want each content once, %q", missing, err, wantMissing)
	}

	mustDo(t, store.receive(strings.NewReader("firstsecond"), []string{first.Digest, second.Digest}, dirs))

	if missing, err := store.use(dirs); err != nil || len(missing) != 0 {
		t.Errorf("use() after the files were kept = %q, %v; want none missing", missing, err)
	}
	changed := []farmwire.DataDir{{Path: "data", Files: []farmwire.DataFile{first, dataFileOf("sub/b.bin", "third!")}}}
	if missing, err := store.use(changed); err != nil || !slices.Equal(missing, []string{changed[0].Files[1].Digest}) {
		t.Errorf("use() of a changed file = %q, %v; want that file's content alone", missing, err)
	}
	// The second home is laid out after a run rewrote every file of the first.
	for range 2 {
		home := t.TempDir()
		mustDo(t, store.layOut(dirs, home))
		recordings := filepath.Join(home, ".local", "share", "recordings")
		wants := map[string]string{"a.bin": "first", "sub/b.bin": "second", "sub/copy": "first", "latest": "second"}
		for name, want := range wants {
			if got, err := os.ReadFile(filepath.Join(recordings, filepath.FromSlash(name))); err != nil || string(got) != want {
				t.Errorf("%s = %q, %v; want %q", name, got, err, want)
			}
		}
		// Every file is read before any is rewritten, since the link and its target are one file.
		for name := range wants {
			mustDo(t, os.WriteFile(filepath.Join(recordings, filepath.FromSlash(name)), []byte("rewritten"), 0o644))
		}
		if info, err := os.Stat(filepath.Join(recordings, "sub", "copy")); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("stat of the executable file = %v, %v; want mode 0755", info, err)
		}
		if entries, err := os.ReadDir(filepath.Join(home, "empty")); err != nil || len(entries) != 0 {
			t.Errorf("the empty directory = %v, %v; want it there", entries, err)
		}
	}
}

func TestDataStoreRefusesWhatLeavesTheHomeOrIsNotWhatItsDigestSays(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	good := dataFileOf("a", "abc")
	outside := t.TempDir()
	tests := []struct {
		name string
		dirs []farmwire.DataDir
		// stream is what arrives as the content of digest.
		stream, digest string
	}{
		{name: "ADirectoryAboveTheHome", dirs: []farmwire.DataDir{{Path: "../x"}}},
		{name: "AnAbsoluteDirectory", dirs: []farmwire.DataDir{{Path: "/etc"}}},
		{name: "TheHomeItself", dirs: []farmwire.DataDir{{Path: "."}}},
		{name: "AFileAboveItsDirectory", dirs: []farmwire.DataDir{{Path: "d", Files: []farmwire.DataFile{dataFileOf("../../a", "abc")}}}},
		{name: "ADigestThatIsAPath", dirs: []farmwire.DataDir{{Path: "d", Files: []farmwire.DataFile{{Path: "a", Size: 3, Digest: "../a"}}}}},
		{name: "AContentOfAnotherDigest", dirs: []farmwire.DataDir{{Path: "d", Files: []farmwire.DataFile{good}}}, stream: "abd", digest: good.Digest},
		{name: "AContentThatEndsShort", dirs: []farmwire.DataDir{{Path: "d", Files: []farmwire.DataFile{good}}}, stream: "ab", digest: good.Digest},
		{name: "AContentTheLeaseDoesNotList", dirs: []farmwire.DataDir{{Path: "d", Files: []farmwire.DataFile{good}}},
			stream: "xyz", digest: dataFileOf("b", "xyz").Digest},
		{name: "AFileBelowALink", stream: "abc", digest: good.Digest, dirs: []farmwire.DataDir{{Path: "d", Files: []farmwire.DataFile{
			{Path: "out", Link: outside}, dataFileOf("out/a", "abc"),
		}}}},
		{name: "AFileTheStoreLacks", dirs: []farmwire.DataDir{{Path: "d", Files: []farmwire.DataFile{good}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := newDataStore(t.TempDir(), "hub")
			_, err := store.use(tt.dirs)
			if err == nil && tt.digest != "" {
				err = store.receive(strings.NewReader(tt.stream), []string{tt.digest}, tt.dirs)
			}
			if err == nil {
				err = store.layOut(tt.dirs, t.TempDir())
			}
			if err == nil {
				t.Error("the data directories were laid out; want a refusal")
			}
			if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
				t.Errorf("the directory outside the home = %v, %v; want it empty", entries, err)
			}
		})
	}
}
