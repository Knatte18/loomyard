package gitkit

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestMain wires up the hermetic git environment before any test spawns git, then runs the tests under testmain.Main.
func TestMain(m *testing.M) {
	HermeticGitEnv()
	os.Exit(testmain.Main(m))
}

// TestHermeticGitEnv_QuietAndPinned verifies Layer B: a bare git init reads fsmonitor and branch
// from the hermetic env config, not the operator's config.
func TestHermeticGitEnv_QuietAndPinned(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := t.TempDir()
	MustRun(t, dir, "git", "init")

	// The file is integration-tagged, so a direct exec.Command is legal here for these two read-only assertions.
	cmd := exec.Command("git", "config", "core.fsmonitor")
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git config core.fsmonitor: %v; output: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "false" {
		t.Errorf("core.fsmonitor = %q; want %q", got, "false")
	}

	cmd = exec.Command("git", "config", "gc.autoDetach")
	cmd.Dir = dir
	output, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git config gc.autoDetach: %v; output: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "false" {
		t.Errorf("gc.autoDetach = %q; want %q", got, "false")
	}

	cmd = exec.Command("git", "symbolic-ref", "HEAD")
	cmd.Dir = dir
	output, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git symbolic-ref HEAD: %v; output: %s", err, output)
	}
	if got := strings.TrimSpace(string(output)); got != "refs/heads/main" {
		t.Errorf("symbolic-ref HEAD = %q; want %q", got, "refs/heads/main")
	}
}

// inheritedOverridesEnv marks the re-executed test binary that inherits transport overrides from its parent.
const inheritedOverridesEnv = "GITKIT_INHERITED_OVERRIDES_HELPER"

// TestHermeticGitEnv_AllowsOnlyTheFileTransportAndNoPrompts verifies the test binary's git transports and prompts.
// The prompt variables hold their hermetic values, and no inherited GIT_ALLOW_PROTOCOL overrides the transport keys.
// git refuses an https and a plain http origin before it connects.
// In a repository AllowHTTPTransport widened, git reaches a refused loopback http port.
// A test binary that inherits transport overrides clears them and keeps the other entries of a GIT_CONFIG_COUNT list.
// The environment is checked first, so an environment that still allows a prompt fails before git reaches GitHub.
func TestHermeticGitEnv_AllowsOnlyTheFileTransportAndNoPrompts(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	for name, want := range map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
		"GIT_ASKPASS":         "",
		"SSH_ASKPASS":         "",
	} {
		if got, set := os.LookupEnv(name); !set || got != want {
			t.Fatalf("os.LookupEnv(%q) = %q, %v; want %q, true", name, got, set, want)
		}
	}
	if got, set := os.LookupEnv("GIT_ALLOW_PROTOCOL"); set {
		t.Fatalf("os.LookupEnv(%q) = %q, true; want it unset", "GIT_ALLOW_PROTOCOL", got)
	}
	if os.Getenv(inheritedOverridesEnv) != "" {
		output, err := exec.Command("git", "config", "--get", "gitkit.kept").CombinedOutput()
		if err != nil || strings.TrimSpace(string(output)) != "yes" {
			t.Errorf("git config --get gitkit.kept = %v, %q; want %q", err, output, "yes")
		}
	}

	tests := []struct {
		name    string
		url     string
		widened bool
		// want is a phrase of git's lower-cased output.
		want string
	}{
		{"HTTPSIsRefused", "https://github.com/example/unreachable.git", false, "transport 'https' not allowed"},
		{"HTTPIsRefused", "http://127.0.0.1:1/x", false, "transport 'http' not allowed"},
		{"WidenedHTTPReachesTheRefusedPort", "http://127.0.0.1:1/x", true, "failed to connect to 127.0.0.1 port 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tt.widened {
				MustRun(t, dir, "git", "init")
				AllowHTTPTransport(t, dir)
			}

			cmd := exec.Command("git", "ls-remote", tt.url)
			cmd.Dir = dir
			output, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(strings.ToLower(string(output)), tt.want) {
				t.Errorf("git ls-remote %s = %v, %q; want a failure naming %q", tt.url, err, output, tt.want)
			}
		})
	}

	// The helper's -test.run filter selects HTTPIsRefused alone, so it never re-executes again.
	parentName := t.Name()
	t.Run("InheritedOverridesAreCleared", func(t *testing.T) {
		t.Parallel()

		cmd := execkit.Command(os.Args[0], "-test.run=^"+parentName+"$/^HTTPIsRefused$", "-test.v")
		cmd.Env = append(os.Environ(),
			inheritedOverridesEnv+"=1",
			"GIT_ALLOW_PROTOCOL=file:http",
			"GIT_CONFIG_PARAMETERS='protocol.allow'='always'",
			"GIT_CONFIG_COUNT=2",
			"GIT_CONFIG_KEY_0=protocol.http.allow",
			"GIT_CONFIG_VALUE_0=always",
			"GIT_CONFIG_KEY_1=gitkit.kept",
			"GIT_CONFIG_VALUE_1=yes",
		)
		output, err := cmd.CombinedOutput()
		// A filter that matched no row would exit 0 too, so the row's own pass line is required.
		if err != nil || !strings.Contains(string(output), "--- PASS: "+parentName+"/HTTPIsRefused") {
			t.Errorf("helper = %v; want HTTPIsRefused to pass; output:\n%s", err, output)
		}
	})
}

// TestCopiedRepoScenario drives one CopyRepo fixture through the fixture and query helpers.
// The steps run serially in one order and share the fixture's repository state.
// The query steps start on the fixture's main branch,
// and the branches-and-ancestry step switches the checkout to the side branch last.
// The top-level test calls t.Parallel; no step does, because the steps share the fixture.
func TestCopiedRepoScenario(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	fixture := CopyRepo(t)
	repo := fixture.Repo

	if !t.Run("repo and origin are the copy's own", func(t *testing.T) {
		MustRun(t, repo, "git", "rev-parse", "HEAD")

		// Origin points at the copied bare, not the template.
		// Normalize to forward slashes: git returns forward-slash paths on Windows; filepath.Join uses backslashes.
		gotURL := filepath.ToSlash(Git(t, repo, "remote", "get-url", "origin"))
		if gotURL != filepath.ToSlash(fixture.Bare) {
			t.Errorf("origin URL = %q; want %q", gotURL, filepath.ToSlash(fixture.Bare))
		}
	}) {
		return
	}

	// Layer A: Copy* fixtures carry the fixture keys in their own config, independent of the hermetic env.
	if !t.Run("fixture config keys", func(t *testing.T) {
		tests := []struct {
			dir  string
			key  string
			want string
		}{
			{repo, "user.name", "Test"},
			{repo, "user.email", "test@test.com"},
			{repo, "core.fsmonitor", "false"},
			{repo, "maintenance.auto", "false"},
			{repo, "gc.auto", "0"},
			{fixture.Bare, "core.fsmonitor", "false"},
			{fixture.Bare, "maintenance.auto", "false"},
			{fixture.Bare, "gc.auto", "0"},
		}
		for _, tt := range tests {
			if got := Git(t, tt.dir, "config", "--local", "--get", tt.key); got != tt.want {
				t.Errorf("git config --local --get %s in %s = %q; want %q", tt.key, tt.dir, got, tt.want)
			}
		}

		// A bare repository takes no commits, so it gets no identity.
		out, code, err := gitExit(fixture.Bare, "config", "--local", "--get", "user.name")
		if err != nil {
			t.Fatalf("git config --local --get user.name in %s: %v", fixture.Bare, err)
		}
		if code != 1 {
			t.Errorf("git config --local --get user.name in %s exited %d with %q; want exit 1", fixture.Bare, code, out)
		}
	}) {
		return
	}

	if !t.Run("git returns trimmed stdout", func(t *testing.T) {
		if got := Git(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); got != "main" {
			t.Errorf("Git rev-parse --abbrev-ref HEAD = %q; want main", got)
		}
	}) {
		return
	}

	if !t.Run("commit file", func(t *testing.T) {
		base := RevParse(t, repo, "HEAD")

		sha := CommitFile(t, repo, "dir/file.txt", "content", "add file")
		if got := RevParse(t, repo, "HEAD"); got != sha {
			t.Errorf("RevParse(HEAD) = %q; CommitFile returned %q", got, sha)
		}
		if got := RevListCount(t, repo, base+"..HEAD"); got != 1 {
			t.Errorf("RevListCount(base..HEAD) = %d; want 1", got)
		}
		if got := LsFiles(t, repo, "dir"); !slices.Equal(got, []string{"dir/file.txt"}) {
			t.Errorf("LsFiles(dir) = %v; want [dir/file.txt]", got)
		}
	}) {
		return
	}

	if !t.Run("exclude lines of a linked worktree", func(t *testing.T) {
		wt := filepath.Join(t.TempDir(), "wt")
		Git(t, repo, "worktree", "add", "-b", "linked", wt)

		infoDir := filepath.Join(repo, ".git", "info")
		if err := os.MkdirAll(infoDir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", infoDir, err)
		}
		if err := os.WriteFile(filepath.Join(infoDir, "exclude"), []byte("one\n\ntwo\n"), 0o644); err != nil {
			t.Fatalf("write exclude: %v", err)
		}

		if got := ExcludeLines(t, wt); !slices.Equal(got, []string{"one", "two"}) {
			t.Errorf("ExcludeLines(linked worktree) = %v; want [one two]", got)
		}
	}) {
		return
	}

	// Relies on the earlier steps leaving the checkout on main with the commit from "commit file".
	if !t.Run("branches and ancestry", func(t *testing.T) {
		base := RevParse(t, repo, "HEAD")

		if got := CurrentBranch(t, repo); got != "main" {
			t.Errorf("CurrentBranch = %q; want main", got)
		}
		if !BranchExists(t, repo, "main") {
			t.Error("BranchExists(main) = false; want true")
		}
		if BranchExists(t, repo, "missing") {
			t.Error("BranchExists(missing) = true; want false")
		}

		Git(t, repo, "branch", "side")
		tip := CommitFileOnBranch(t, repo, "side", "a/b.txt", "x", "side commit")

		if got := CurrentBranch(t, repo); got != "side" {
			t.Errorf("CurrentBranch after CommitFileOnBranch = %q; want side", got)
		}
		if !IsAncestor(t, repo, base, tip) {
			t.Error("IsAncestor(base, tip) = false; want true")
		}
		if IsAncestor(t, repo, tip, base) {
			t.Error("IsAncestor(tip, base) = true; want false")
		}
	}) {
		return
	}

	// A second copy never sees a file committed to the first.
	t.Run("copies are isolated", func(t *testing.T) {
		other := CopyRepo(t)
		if _, err := os.Stat(filepath.Join(other.Repo, "dir", "file.txt")); err == nil {
			t.Errorf("second copy has dir/file.txt committed to the first")
		}
	})
}

// TestRevParse_HeadReadFromFilesMatchesGit checks where RevParse answers HEAD from the repository's files.
// In each worktree the files answer, the answer must equal `git rev-parse HEAD`;
// an unborn branch and a bare repository leave the answer to git.
func TestRevParse_HeadReadFromFilesMatchesGit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	repo := CopyRepo(t).Repo
	CommitFile(t, repo, "sub/f.txt", "x", "second")
	linked := filepath.Join(t.TempDir(), "linked")
	Git(t, repo, "worktree", "add", "-b", "linked", linked)
	detached := filepath.Join(t.TempDir(), "detached")
	Git(t, repo, "worktree", "add", "--detach", detached, "HEAD~1")
	Git(t, repo, "pack-refs", "--all")
	// The commit after pack-refs leaves a loose ref for linked beside its stale packed one.
	CommitFile(t, linked, "g.txt", "y", "on linked")

	symlinked := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, symlinked); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	unborn := t.TempDir()
	MustRun(t, unborn, "git", "init", "-b", "main")
	bare := filepath.Join(t.TempDir(), "bare")
	MustRun(t, filepath.Dir(bare), "git", "init", "--bare", bare)

	tests := []struct {
		name      string
		dir       string
		fromFiles bool
	}{
		{"PackedBranchInTheMainWorktree", repo, true},
		{"Subdirectory", filepath.Join(repo, "sub"), true},
		{"LooseRefShadowsPackedRef", linked, true},
		{"DetachedHead", detached, true},
		{"SymlinkedWorktree", symlinked, true},
		{"UnbornBranch", unborn, false},
		{"BareRepository", bare, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if _, ok := headCommit(tt.dir); ok != tt.fromFiles {
				t.Fatalf("headCommit(%s) ok = %t; want %t", tt.dir, ok, tt.fromFiles)
			}
			if !tt.fromFiles {
				return
			}
			if got, want := RevParse(t, tt.dir, "HEAD"), Git(t, tt.dir, "rev-parse", "HEAD"); got != want {
				t.Errorf("RevParse(%s, HEAD) = %q; want %q", tt.dir, got, want)
			}
		})
	}
}

// TestFixtureGitMarker_ReachesHelperChildren verifies that git spawned by Git carries the fixture marker.
// The marker is read back through git's trace2 env-var events.
// It sets process environment variables through t.Setenv, so it does not call t.Parallel.
func TestFixtureGitMarker_ReachesHelperChildren(t *testing.T) {
	tiergate.Require(t, 1)
	traceDir := t.TempDir()
	t.Setenv("GIT_TRACE2_EVENT", traceDir)
	t.Setenv("GIT_TRACE2_ENV_VARS", FixtureGitEnv)

	Git(t, t.TempDir(), "version")

	files, err := os.ReadDir(traceDir)
	if err != nil {
		t.Fatalf("read trace dir: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("trace dir holds %d event files; want 1", len(files))
	}
	events, err := os.ReadFile(filepath.Join(traceDir, files[0].Name()))
	if err != nil {
		t.Fatalf("read event file: %v", err)
	}

	var found bool
	for _, line := range strings.Split(string(events), "\n") {
		if strings.Contains(line, `"event":"def_param"`) && strings.Contains(line, `"param":"`+FixtureGitEnv+`"`) && strings.Contains(line, `"value":"1"`) {
			found = true
		}
	}
	if !found {
		t.Errorf("trace2 events carry no def_param for %s=1:\n%s", FixtureGitEnv, events)
	}
}

// TestMustRun_Failure verifies that MustRun calls tb.Fatalf on failure.
// It re-runs itself as a subprocess to confirm the non-zero exit.
func TestMustRun_Failure(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// Subprocess mode: called by the parent test; run the failing command and exit.
	// MustRun calls t.Fatalf which causes runtime.Goexit and a non-zero exit code.
	if os.Getenv("GO_TEST_SUBPROCESS") == "MUSTRUN_FAILURE" {
		dir := os.Getenv("GO_TEST_SUBPROCESS_DIR")
		MustRun(t, dir, "git", "rev-parse", "no-such-ref-xyz")
		return
	}

	// Build a fixture so the subprocess has a valid git repo to run against.
	fixture := CopyRepo(t)

	// Re-invoke this test binary as a subprocess, so it runs with the same build tags.
	cmd := execkit.Command(os.Args[0], "-test.run=^TestMustRun_Failure$", "-test.v")
	cmd.Env = append(os.Environ(),
		"GO_TEST_SUBPROCESS=MUSTRUN_FAILURE",
		"GO_TEST_SUBPROCESS_DIR="+fixture.Repo,
	)
	err := cmd.Run()
	if err == nil {
		t.Errorf("subprocess passed; expected MustRun to call Fatalf and exit non-zero")
	}
}

// TestCopyDirRecursive_RefusesSymlinks verifies that copyDirRecursive returns an error for a symlink in the source tree.
func TestCopyDirRecursive_RefusesSymlinks(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	src := t.TempDir()
	target := filepath.Join(src, "target.txt")
	if err := os.WriteFile(target, []byte("target"), 0o644); err != nil {
		t.Fatalf("WriteFile target: %v", err)
	}

	link := filepath.Join(src, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	dest := filepath.Join(t.TempDir(), "dest")
	err := copyDirRecursive(src, dest)
	if err == nil {
		t.Fatal("copyDirRecursive: expected error for symlink in source tree, got nil")
	}
	if !strings.Contains(err.Error(), "symlink not allowed") {
		t.Errorf("copyDirRecursive error = %q; want it to mention symlink refusal", err.Error())
	}
}

// TestSeedConfig verifies that SeedConfig writes config files and commits them.
func TestSeedConfig(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tmpDir := t.TempDir()
	MustRun(t, tmpDir, "git", "init", "-b", "main")
	MustRun(t, tmpDir, "git", "config", "user.email", "test@test.com")
	MustRun(t, tmpDir, "git", "config", "user.name", "Test")

	configContent := "test_key: test_value\n"
	SeedConfig(t, tmpDir, map[string]string{
		"module1": configContent,
		"module2": "other: value\n",
	})

	module1Path := configengine.ConfigFile(tmpDir, "module1")
	content1, err := os.ReadFile(module1Path)
	if err != nil {
		t.Fatalf("read module1.yaml: %v", err)
	}
	if string(content1) != configContent {
		t.Errorf("module1 content = %q; want %q", string(content1), configContent)
	}

	module2Path := configengine.ConfigFile(tmpDir, "module2")
	content2, err := os.ReadFile(module2Path)
	if err != nil {
		t.Fatalf("read module2.yaml: %v", err)
	}
	if string(content2) != "other: value\n" {
		t.Errorf("module2 content = %q; want %q", string(content2), "other: value\n")
	}

	cmd := exec.Command("git", "ls-files")
	cmd.Dir = tmpDir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git ls-files: %v; output: %s", err, output)
	}
	lsOutput := string(output)
	if !strings.Contains(lsOutput, "_lym/config/module1.yaml") {
		t.Errorf("module1.yaml not in git ls-files: %s", lsOutput)
	}
	if !strings.Contains(lsOutput, "_lym/config/module2.yaml") {
		t.Errorf("module2.yaml not in git ls-files: %s", lsOutput)
	}

	cmd = exec.Command("git", "status", "--porcelain")
	cmd.Dir = tmpDir
	output, err = cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git status: %v", err)
	}
	if string(output) != "" {
		t.Errorf("git status not clean after SeedConfig: %s", string(output))
	}
}
