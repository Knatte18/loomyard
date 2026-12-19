// releasesource_test.go covers the read of a release's commit and plugin files from a real git checkout.

package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/lymrelease"
)

// TestReadReleaseSource_TarsTheReleasePluginsTrackedFiles holds what a release read from a checkout carries.
// That is the given commit, the marketplace's release plugin and a tar of that plugin's git-tracked files alone.
func TestReadReleaseSource_TarsTheReleasePluginsTrackedFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=deploy", "-c", "user.email=deploy@example.com",
			"-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "--quiet", "--initial-branch", "main")
	write(".claude-plugin/marketplace.json",
		`{"name":"loomyard","plugins":[{"name":"ly","version":"1.0.0","source":"./plugins/ly"}]}`)
	write("plugins/ly/skill.md", "tracked\n")
	git("add", "--all")
	git("commit", "--quiet", "--message", "plugin")
	commit := git("rev-parse", "HEAD")
	write("plugins/ly/untracked.md", "untracked\n")

	source, err := readReleaseSource(root, commit)
	if err != nil {
		t.Fatalf("readReleaseSource() error: %v", err)
	}

	if source.commit != commit {
		t.Errorf("readReleaseSource() commit = %s; want %s", source.commit, commit)
	}
	if want := (lymrelease.PluginRef{Marketplace: "loomyard", Name: "ly", Version: "1.0.0"}); source.plugin != want {
		t.Errorf("readReleaseSource() plugin = %+v; want %+v", source.plugin, want)
	}
	archive := tar.NewReader(bytes.NewReader(source.pluginTar))
	header, err := archive.Next()
	if err != nil {
		t.Fatalf("read the plugin tar: %v", err)
	}
	content, err := io.ReadAll(archive)
	if err != nil {
		t.Fatalf("read %s from the plugin tar: %v", header.Name, err)
	}
	if header.Name != "skill.md" || string(content) != "tracked\n" {
		t.Errorf("plugin tar holds %s = %q; want skill.md = %q", header.Name, content, "tracked\n")
	}
	if next, err := archive.Next(); !errors.Is(err, io.EOF) {
		t.Errorf("plugin tar holds a second entry %v (error %v); want the tracked file alone", next, err)
	}
}
