// mirror_test.go tests the plugin mirror.

package lymrelease_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymrelease"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMirrorFiles_ReplacesTargetWithExactlyTheListedFiles verifies the mirror copies the listed files with their mode.
// It drops files outside the plugin and removes whatever the cache held before, a stale built binary included.
func TestMirrorFiles_ReplacesTargetWithExactlyTheListedFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	root := t.TempDir()
	write := func(rel string, mode os.FileMode) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(rel), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("plugins/ly/SKILL.md", 0o644)
	write("plugins/ly/bin/run.sh", 0o755)
	write("plugins/other/x.md", 0o644)

	target := filepath.Join(t.TempDir(), "ly", "1.0.0")
	if err := os.MkdirAll(filepath.Join(target, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "bin", "stale"), []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}

	files := []string{"plugins/ly/SKILL.md", "plugins/ly/bin/run.sh", "plugins/other/x.md"}
	if err := lymrelease.MirrorFiles(root, "plugins/ly", files, target); err != nil {
		t.Fatalf("MirrorFiles error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(target, "bin", "stale")); !os.IsNotExist(err) {
		t.Errorf("stale cache file survived the mirror (stat err %v)", err)
	}
	if _, err := os.Stat(filepath.Join(target, "x.md")); !os.IsNotExist(err) {
		t.Errorf("a file outside the plugin's source was mirrored (stat err %v)", err)
	}
	if got, err := os.ReadFile(filepath.Join(target, "SKILL.md")); err != nil || string(got) != "plugins/ly/SKILL.md" {
		t.Errorf("SKILL.md = %q, %v; want the source content", got, err)
	}
	info, err := os.Stat(filepath.Join(target, "bin", "run.sh"))
	if err != nil {
		t.Fatalf("bin/run.sh not mirrored: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		t.Errorf("bin/run.sh mode = %v; want the executable bit preserved", info.Mode().Perm())
	}
}
