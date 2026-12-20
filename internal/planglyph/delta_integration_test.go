// delta_integration_test.go holds the hostile-git test and the real-git rig's repository type.

package planglyph

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// deltaFixtureRepo is a throwaway git repository under a test's temporary directory, built by newGlyphChainRepo.
// Its methods fail the test t names.
type deltaFixtureRepo struct {
	t    *testing.T
	root string
}

// git runs one git invocation against the fixture's root, failing the test immediately on error.
func (f *deltaFixtureRepo) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.root}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// writeAndCommit writes content to path, repository-relative, and commits it, returning the
// resulting commit's SHA.
func (f *deltaFixtureRepo) writeAndCommit(path, content, message string) string {
	f.t.Helper()
	full := filepath.Join(f.root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatalf("mkdir %q: %v", filepath.Dir(full), err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		f.t.Fatalf("write %q: %v", full, err)
	}
	f.git("add", "-A")
	f.git("commit", "--quiet", "-m", message)
	return f.git("rev-parse", "HEAD")
}

// TestHostileGit_RunsNoPlantedCodeAndIsNoQuarryOutage turns git and the repository's config against the queries.
// A git that gives no answer partway through Delta or EncloseAt is the failed call's own error:
// quarry alone reports such a read as a skipped file or a rejected target, not as a failed query.
// A program the repository's config plants never runs during Delta.
// It is serial: it replaces PATH, since both queries reach git with no per-call seam.
func TestHostileGit_RunsNoPlantedCodeAndIsNoQuarryOutage(t *testing.T) {
	tiergate.Require(t, 1)
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in git and the planted programs are shell scripts")
	}

	f, _ := newGlyphChainRepo(t)
	tsFrom := f.writeAndCommit("sub/a.ts", "export const kept = 1;\n", "add a TypeScript unit")
	tsTo := f.writeAndCommit("sub/a.ts", "export function old() {}\n", "change the TypeScript unit")
	goTo := f.writeAndCommit("sub/a.go", "package sub\n\nfunc Old() {}\n", "add a Go unit")

	// A TypeScript unit is read from no listing, so the two blob reads are Delta's last git calls.
	// Quarry's own answer to a failed one is a success without the file.
	delta := func() error {
		_, err := Delta(f.root, tsFrom, tsTo)
		return err
	}
	encloseAt := func() error {
		_, err := EncloseAt(f.root, goTo, []string{"sub/a.go:3"})
		return err
	}
	notStarted := func(err error) bool { return errors.Is(err, exec.ErrNotFound) }
	killed := func(err error) bool {
		var gitErr *gitexec.GitError
		return errors.As(err, &gitErr) && gitErr.ExitCode == -1
	}

	tests := []struct {
		name string
		// onArg is the git argument at which the stand-in runs action, before it runs git.
		onArg, action string
		query         func() error
		isWant        func(error) bool
	}{
		{"Delta, git gone", "show", `/bin/rm "$0"`, delta, notStarted},
		{"Delta, git killed", "show", "kill -KILL $$", delta, killed},
		{"EncloseAt, git gone", "--verify", `/bin/rm "$0"`, encloseAt, notStarted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			realGit, err := exec.LookPath("git")
			if err != nil {
				t.Fatal(err)
			}
			bin := t.TempDir()
			script := "#!/bin/sh\ncase \" $* \" in *' " + tt.onArg + " '*) " + tt.action + " ;; esac\nexec '" + realGit + "' \"$@\"\n"
			if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin)

			err = tt.query()
			if !tt.isWant(err) {
				t.Errorf("%s error = %v; want the failed git call's own error", tt.name, err)
			}
			if errors.Is(err, ErrQuarryUnavailable) {
				t.Errorf("%s error = %v; want no ErrQuarryUnavailable", tt.name, err)
			}
		})
	}

	// quarry's git must take lym's config overrides.
	// The working-tree form of Delta refreshes the index, which asks the file system monitor.
	// It also reads the modified file through its clean filter.
	if err := os.WriteFile(filepath.Join(f.root, "sub", "a.go"), []byte("package sub\n\nfunc New() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	markers := t.TempDir()
	fsmonitor := filepath.Join(t.TempDir(), "fsmonitor.sh")
	if err := os.WriteFile(fsmonitor, []byte("#!/bin/sh\ntouch '"+filepath.Join(markers, "fsmonitor")+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.git("config", "core.fsmonitor", fsmonitor)
	f.git("config", "filter.planted.clean", "touch '"+filepath.Join(markers, "clean")+"'; cat")
	attributes := filepath.Join(f.root, ".git", "info", "attributes")
	if err := os.MkdirAll(filepath.Dir(attributes), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(attributes, []byte("*.go filter=planted\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := Delta(f.root, goTo, ""); err != nil {
		t.Fatalf("Delta(%q, %q, %q) returned error: %v", f.root, goTo, "", err)
	}
	entries, err := os.ReadDir(markers)
	if err != nil {
		t.Fatal(err)
	}
	var ran []string
	for _, entry := range entries {
		ran = append(ran, entry.Name())
	}
	if len(ran) != 0 {
		t.Errorf("planted programs that ran during Delta = %q; want none", ran)
	}
}
