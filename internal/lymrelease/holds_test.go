// holds_test.go tests the check that a machine has a release installed, over a plugin carried through the tar.

package lymrelease_test

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

var pluginRef = lymrelease.PluginRef{Marketplace: "loomyard", Name: "ly", Version: "1.0.0"}

const installedRecord = `{"version":2,"plugins":{"ly@loomyard":[{"version":"1.0.0"}]}}`

// The SHA-256 of the binary contents "lym build" and "lymfarm build".
const (
	lymBuildSHA256     = "4ba46e3c4bd68fc1c446030f93320a1be83259203b173bd64ea4b3fd785f53ce"
	lymfarmBuildSHA256 = "161cdd59aa2530039ae96413333cc275e4771aa9206becff46d806585a594315"
)

func writeFile(t *testing.T, file, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// pluginTar returns the tar of a small plugin with each file kind, and the files as they are to be hashed.
func pluginTar(t *testing.T) ([]byte, []lymrelease.TreeFile) {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "plugins", "ly", "SKILL.md"), "skill\n", 0o644)
	writeFile(t, filepath.Join(root, "plugins", "ly", "bin", "run.sh"), "#!/bin/sh\n", 0o755)
	if err := os.Symlink("SKILL.md", filepath.Join(root, "plugins", "ly", "link.md")); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	hashed, err := lymrelease.WritePluginTar(&archive, root, "plugins/ly", []lymrelease.PluginFile{
		{Path: "plugins/ly/SKILL.md", Mode: lymrelease.ModeRegular},
		{Path: "plugins/ly/bin/run.sh", Mode: lymrelease.ModeExecutable},
		{Path: "plugins/ly/link.md", Mode: lymrelease.ModeSymlink},
	})
	if err != nil {
		t.Fatal(err)
	}
	return archive.Bytes(), hashed
}

// mirrorTar unpacks the plugin tar and mirrors it into the plugin's cache directory under home.
func mirrorTar(t *testing.T, archive []byte, home string) {
	t.Helper()
	unpacked := t.TempDir()
	names, err := lymrelease.ExtractPluginTar(bytes.NewReader(archive), unpacked)
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range names {
		names[i] = path.Join(filepath.Base(unpacked), name)
	}
	cache := lymrelease.PluginCacheDir(home, pluginRef)
	if err := lymrelease.MirrorFiles(filepath.Dir(unpacked), filepath.Base(unpacked), names, cache); err != nil {
		t.Fatal(err)
	}
}

// installRelease builds a machine that holds the returned manifest.
// Its plugin is written to a tar, unpacked and mirrored into the cache, and named in the installed-plugins record.
func installRelease(t *testing.T) (lymrelease.Machine, lymrelease.Manifest) {
	t.Helper()
	archive, hashed := pluginTar(t)
	home, bin := t.TempDir(), t.TempDir()
	mirrorTar(t, archive, home)
	writeFile(t, filepath.Join(home, lymrelease.InstalledPluginsPath), installedRecord, 0o644)

	machine := lymrelease.Machine{Lym: filepath.Join(bin, "lym"), Lymfarm: filepath.Join(bin, "lymfarm"), Home: home}
	writeFile(t, machine.Lym, "lym build", 0o755)
	writeFile(t, machine.Lymfarm, "lymfarm build", 0o755)
	manifest := lymrelease.Manifest{
		Plugin:         pluginRef,
		PluginTreeHash: lymrelease.TreeHash(hashed),
		LymSHA256:      lymBuildSHA256,
		LymfarmSHA256:  lymfarmBuildSHA256,
	}
	return machine, manifest
}

func TestHolds(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	chmodAsUmask077 := func(t *testing.T, cache string) {
		err := filepath.WalkDir(cache, func(file string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			return os.Chmod(file, info.Mode().Perm()&0o700)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	removeCache := func(t *testing.T, cache string) {
		if err := os.RemoveAll(cache); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name   string
		change func(t *testing.T, machine lymrelease.Machine, cache string)
		want   bool
	}{
		{"AsInstalled", func(*testing.T, lymrelease.Machine, string) {}, true},
		{"FilesUnderUmask077", func(t *testing.T, _ lymrelease.Machine, cache string) { chmodAsUmask077(t, cache) }, true},
		{"LymDiffers", func(t *testing.T, machine lymrelease.Machine, _ string) {
			if err := os.WriteFile(machine.Lym, []byte("another build"), 0o755); err != nil {
				t.Fatal(err)
			}
		}, false},
		{"PluginNotInRecord", func(t *testing.T, machine lymrelease.Machine, cache string) {
			removeCache(t, cache)
			if err := os.Remove(filepath.Join(machine.Home, lymrelease.InstalledPluginsPath)); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"RecordedPluginMissing", func(t *testing.T, _ lymrelease.Machine, cache string) { removeCache(t, cache) }, false},
		{"MarkersOfClaudeCode", func(t *testing.T, _ lymrelease.Machine, cache string) {
			writeFile(t, filepath.Join(cache, ".in_use", "1234"), "session", 0o644)
			writeFile(t, filepath.Join(cache, ".orphaned_at"), "1", 0o644)
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			machine, manifest := installRelease(t)
			tt.change(t, machine, lymrelease.PluginCacheDir(machine.Home, manifest.Plugin))
			got, err := lymrelease.Holds(machine, manifest)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Holds() = %v; want %v", got, tt.want)
			}
		})
	}
}
