// datadirs_test.go covers what is sent of the directories below the home that a farm run needs, and what is refused.

package farmcaller_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmcaller"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// The SHA-256 of the contents "abc" and "".
const (
	abcDigest   = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	emptyDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// writeHomeFile writes content to the slash path name below home, with its parents.
func writeHomeFile(t *testing.T, home, name, content string) {
	t.Helper()
	file := filepath.Join(home, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDataDirsSendTheListedFilesAloneAndRefuseWhatLeadsOut(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	home := t.TempDir()
	writeHomeFile(t, home, "data/a.bin", "abc")
	writeHomeFile(t, home, "data/sub/empty", "")
	writeHomeFile(t, home, "data/sub/key.secret", "made up")
	writeHomeFile(t, home, "beside", "never listed")
	links := map[string]string{
		"data/latest": "a.bin", "linked": "data",
		"out/up": "../beside", "absolute/file": filepath.Join(home, "absolute", "real"), "dangling/link": "gone",
	}
	writeHomeFile(t, home, "absolute/real", "abc")
	for name, target := range links {
		link := filepath.Join(home, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	secret := func(name string) bool { return strings.HasSuffix(name, ".secret") }

	data, err := farmcaller.ReadDataDirs(home, []string{"data"}, secret)

	if err != nil {
		t.Fatalf("ReadDataDirs() error = %v", err)
	}
	want := []farmwire.DataDir{{Path: "data", Files: []farmwire.DataFile{
		{Path: "a.bin", Size: 3, Digest: abcDigest}, {Path: "latest", Link: "a.bin"}, {Path: "sub/empty", Digest: emptyDigest},
	}}}
	if !reflect.DeepEqual(data.Dirs, want) {
		t.Errorf("Dirs = %+v; want %+v", data.Dirs, want)
	}
	if !slices.Equal(data.KeptHome, []string{"~/data/sub/key.secret"}) {
		t.Errorf("KeptHome = %q; want the file with a secret's name alone", data.KeptHome)
	}
	var sent bytes.Buffer
	if err := data.Write(&sent, []string{emptyDigest, abcDigest}); err != nil || sent.String() != "abc" {
		t.Errorf("Write() = %q, %v; want the two contents in order", sent.String(), err)
	}
	if names, err := data.Names([]string{abcDigest}); err != nil || !slices.Equal(names, []string{"~/data/a.bin"}) {
		t.Errorf("Names() = %q, %v; want ~/data/a.bin", names, err)
	}
	if _, err := data.Names([]string{strings.Repeat("0", 64)}); err == nil {
		t.Error("Names() of a content no listed file has = no error; want one")
	}
	for _, changed := range []string{"abd", "ab"} {
		writeHomeFile(t, home, "data/a.bin", changed)
		if err := data.Write(&sent, []string{abcDigest}); err == nil {
			t.Errorf("Write() of a file that now holds %q = no error; want one", changed)
		}
	}

	for _, refused := range []string{"missing", "beside", "linked", "out", "absolute", "dangling"} {
		if got, err := farmcaller.ReadDataDirs(home, []string{refused}, secret); err == nil || !strings.Contains(err.Error(), `"~/`+refused+`"`) {
			t.Errorf("ReadDataDirs(%q) = %+v, %v; want an error that names the directory", refused, got.Dirs, err)
		}
	}
}
