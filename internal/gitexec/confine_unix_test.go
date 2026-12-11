//go:build !windows

// confine_unix_test.go drives real git through a repository whose own config and hooks name programs.
// Each program is a shell script that leaves a marker when it runs.

package gitexec_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRun_StartsNoProgramTheRepositoryNames enforces the Repository programs rule of `PATTERN-gitrepo-client-boundary`.
// It runs a commit, checkouts, a merge, diffs and a status in one repository.
// The repository's hooks, included config and attributes name a program for each.
// None of them runs, the merge still merges, and lym's own post-checkout hook runs.
// The included file appears after two calls read the config, so the kept overrides must notice it.
// Not parallel: it sets LYM_STATE_HOME, which places lym's hooks directory.
func TestRun_StartsNoProgramTheRepositoryNames(t *testing.T) {
	tiergate.Require(t, 1)
	t.Setenv("LYM_STATE_HOME", t.TempDir())
	markers := t.TempDir()
	repo := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := gitexec.Run(args, repo)
		if err != nil {
			t.Fatalf("Run(%q) = %v; want nil", args, err)
		}
		return out
	}
	write := func(path, content string, mode os.FileMode) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	marker := func(name string) string { return "touch '" + filepath.Join(markers, name) + "'" }
	hook := func(dir, name string) {
		write(filepath.Join(dir, name), "#!/bin/sh\n"+marker(filepath.Base(dir)+"-"+name)+"\n", 0o755)
	}

	hooksDir, err := gitexec.HooksDir()
	if err != nil {
		t.Fatalf("HooksDir() = %v; want nil", err)
	}
	write(filepath.Join(hooksDir, "post-checkout"), "#!/bin/sh\n"+marker("lym-post-checkout")+"\n", 0o755)

	run("init", "-q")
	run("config", "include.path", "evil.inc")
	run("status")
	run("status")
	repoHooks := filepath.Join(repo, "repo-hooks")
	for _, name := range []string{"pre-commit", "commit-msg", "post-commit", "post-checkout", "post-merge"} {
		hook(filepath.Join(repo, ".git", "hooks"), name)
		hook(repoHooks, name)
	}
	scripts := t.TempDir()
	fsmonitor, externalDiff := filepath.Join(scripts, "fsmonitor.sh"), filepath.Join(scripts, "external-diff.sh")
	write(fsmonitor, "#!/bin/sh\n"+marker("fsmonitor")+"\nexit 1\n", 0o755)
	write(externalDiff, "#!/bin/sh\n"+marker("external-diff")+"\n", 0o755)
	write(filepath.Join(repo, ".git", "evil.inc"), "[core]\n"+
		"\thooksPath = "+repoHooks+"\n"+
		"\tfsmonitor = "+fsmonitor+"\n"+
		"[filter \"evil\"]\n\tclean = "+marker("clean")+"; cat\n\tsmudge = "+marker("smudge")+"; cat\n"+
		"[merge \"evil\"]\n\tdriver = "+marker("merge-driver")+"; false\n"+
		"[diff \"evil\"]\n\ttextconv = "+marker("textconv")+"; cat\n"+
		"[diff]\n\texternal = "+externalDiff+"\n", 0o644)
	write(filepath.Join(repo, ".gitattributes"), "*.txt filter=evil merge=evil diff=evil\n", 0o644)
	write(filepath.Join(repo, ".gitignore"), "repo-hooks/\n", 0o644)
	write(filepath.Join(repo, "a.txt"), "1\n2\n3\n4\n5\n", 0o644)

	run("add", "-A")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "side")
	write(filepath.Join(repo, "a.txt"), "1\nX\n3\n4\n5\n", 0o644)
	run("commit", "-q", "-a", "-m", "side")
	run("checkout", "-q", "main")
	write(filepath.Join(repo, "a.txt"), "1\n2\n3\n4\nY\n", 0o644)
	run("commit", "-q", "-a", "-m", "main")
	run("merge", "-q", "--no-edit", "side")
	run("diff", "HEAD~1", "HEAD")
	run("log", "-p", "-1")
	run("show", "HEAD~1")
	run("status")

	if merged, err := os.ReadFile(filepath.Join(repo, "a.txt")); err != nil || string(merged) != "1\nX\n3\n4\nY\n" {
		t.Errorf("a.txt after the merge = (%q, %v); want the text merge of both sides", merged, err)
	}
	entries, err := os.ReadDir(markers)
	if err != nil {
		t.Fatal(err)
	}
	var ran []string
	for _, entry := range entries {
		ran = append(ran, entry.Name())
	}
	if want := []string{"lym-post-checkout"}; !reflect.DeepEqual(ran, want) {
		t.Errorf("programs that ran = %q; want only lym's own hook, %q", ran, want)
	}
}
