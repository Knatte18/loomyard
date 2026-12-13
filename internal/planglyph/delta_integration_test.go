// delta_integration_test.go covers Delta, and DetectDrift's gate one, against a real git fixture repository, spawning git through (*quarry.Repo).DeltaGit — the reason this file carries the integration build tag rather than running in the untagged tier.
// It also covers a git that gives no answer partway through Delta or EncloseAt.

package planglyph

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/quarry/quarry"
)

// deltaFixtureRepo is a throwaway git repository built fresh for one test under t.TempDir(), with
// a fixed identity and a fixed default branch name so no machine's global git configuration can
// change the fixture's behaviour.
type deltaFixtureRepo struct {
	t    *testing.T
	root string
}

// newDeltaFixtureRepo initializes a fresh git repository, skipping the whole test when no git
// binary is available on this machine.
func newDeltaFixtureRepo(t *testing.T) *deltaFixtureRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found on this machine")
	}

	f := &deltaFixtureRepo{t: t, root: t.TempDir()}
	f.git("init", "--quiet", "--initial-branch=main")
	f.git("config", "user.name", "planglyph-delta-fixture")
	f.git("config", "user.email", "planglyph-delta-fixture@example.com")
	return f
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

// TestGitThatGivesNoAnswerIsNoQuarryOutage makes a file read fail partway through a query without git rejecting it:
// git leaves PATH, or a signal ends it.
// Quarry alone reports such a read as a skipped file or a rejected target, not as a failed query.
// It is serial: it replaces PATH.
func TestGitThatGivesNoAnswerIsNoQuarryOutage(t *testing.T) {
	tiergate.Require(t, 1)
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in git is a shell script")
	}

	delta := func(root, from, to string) error {
		_, err := Delta(root, from, to)
		return err
	}
	encloseAt := func(root, _, to string) error {
		_, err := EncloseAt(root, to, []string{"sub/a.go:3"})
		return err
	}
	notStarted := func(err error) bool { return errors.Is(err, exec.ErrNotFound) }
	killed := func(err error) bool {
		var gitErr *gitexec.GitError
		return errors.As(err, &gitErr) && gitErr.ExitCode == -1
	}

	tests := []struct {
		name string
		// file is the one file both commits write, with before and then after.
		file, before, after string
		// onArg is the git argument at which the stand-in runs action, before it runs git.
		onArg, action string
		query         func(root, from, to string) error
		isWant        func(error) bool
	}{
		// A TypeScript unit is read from no listing, so the two blob reads are Delta's last git calls.
		// Quarry's own answer to a failed one is a success without the file.
		{"Delta, git gone", "sub/a.ts", "export const kept = 1;\n", "export function old() {}\n", "show", `/bin/rm "$0"`, delta, notStarted},
		{"Delta, git killed", "sub/a.ts", "export const kept = 1;\n", "export function old() {}\n", "show", "kill -KILL $$", delta, killed},
		{"EncloseAt, git gone", "sub/a.go", "package sub\n", "package sub\n\nfunc Old() {}\n", "--verify", `/bin/rm "$0"`, encloseAt, notStarted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newDeltaFixtureRepo(t)
			from := f.writeAndCommit(tt.file, tt.before, "first commit")
			to := f.writeAndCommit(tt.file, tt.after, "second commit")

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

			err = tt.query(f.root, from, to)
			if !tt.isWant(err) {
				t.Errorf("%s error = %v; want the failed git call's own error", tt.name, err)
			}
			if errors.Is(err, ErrQuarryUnavailable) {
				t.Errorf("%s error = %v; want no ErrQuarryUnavailable", tt.name, err)
			}
		})
	}
}

// TestRealGitDelta is one scenario over one real three-commit repository: the first commit is an empty package, the second adds Old and Kept, and the third renames Old to New.
// It covers Delta's revision echo, created symbols and bad-revision error.
// It checks that no program a repository's config plants runs during Delta.
// It drives the repository's real rename answer into DetectDrift's gate one from both sides.
//
// Gate one asks "is this rename some declared Rename card's own expected outcome?" by comparing quarry's RenamedPair.To.ID against resolveKeyFor(pair.New) — the plan format requires a symbol Rename's New side to be a plan: handle, while quarry reports the new symbol under its bare glyph, so the two spellings must be brought together or every declared rename is misread as drift and auto-"repaired": a plan-wide RewriteRefs plus an amendment recording work the plan had asked for.
// Every hand-built delta in the untagged tests supplies both sides of that comparison itself, so only a real quarry answer can show that quarry's own Symbol.ID spelling still matches.
//
// The rename step FAILS rather than skips when the answer carries no exact-tier pair, because a silent skip would restore exactly that blind spot.
func TestRealGitDelta(t *testing.T) {
	tiergate.Require(t, 1)
	// The steps share one git repository, and the rename steps read the delta the "rename delta" step produced, so no step runs in parallel.
	t.Parallel()

	f := newDeltaFixtureRepo(t)
	empty := f.writeAndCommit("sub/a.go", "package sub\n", "first commit")
	added := f.writeAndCommit("sub/a.go", "package sub\n\nfunc Old() {}\n\nfunc Kept() {}\n", "add Old and Kept")
	renamed := f.writeAndCommit("sub/a.go", "package sub\n\nfunc New() {}\n\nfunc Kept() {}\n", "rename Old to New")

	if !t.Run("delta echoes the revisions and lists created symbols", func(t *testing.T) {
		answer, err := Delta(f.root, empty, added)
		if err != nil {
			t.Fatalf("Delta(%q, %q, %q) returned error: %v", f.root, empty, added, err)
		}
		if answer.From != empty {
			t.Errorf("Delta(...).From = %q; want %q", answer.From, empty)
		}
		if answer.To == nil || *answer.To != added {
			t.Errorf("Delta(...).To = %v; want a pointer to %q", answer.To, added)
		}

		found := false
		for _, s := range answer.Created {
			if s.ID == "sub#Old" {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("Delta(...).Created = %+v; want %q present", answer.Created, "sub#Old")
		}
	}) {
		return
	}

	// quarry's git must take lym's config overrides: a program the repository's own config plants never runs.
	if !t.Run("delta runs no program the repository's config plants", func(t *testing.T) {
		planted := newDeltaFixtureRepo(t)
		from := planted.writeAndCommit("sub/a.go", "package sub\n", "first commit")
		if err := os.WriteFile(filepath.Join(planted.root, "sub", "a.go"), []byte("package sub\n\nfunc Old() {}\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// The working-tree form refreshes the index, which asks the file system monitor.
		// It also reads the modified file through its clean filter.
		markers := t.TempDir()
		fsmonitor := filepath.Join(t.TempDir(), "fsmonitor.sh")
		if err := os.WriteFile(fsmonitor, []byte("#!/bin/sh\ntouch '"+filepath.Join(markers, "fsmonitor")+"'\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		planted.git("config", "core.fsmonitor", fsmonitor)
		planted.git("config", "filter.planted.clean", "touch '"+filepath.Join(markers, "clean")+"'; cat")
		attributes := filepath.Join(planted.root, ".git", "info", "attributes")
		if err := os.MkdirAll(filepath.Dir(attributes), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(attributes, []byte("*.go filter=planted\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		if _, err := Delta(planted.root, from, ""); err != nil {
			t.Fatalf("Delta(%q, %q, %q) returned error: %v", planted.root, from, "", err)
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
	}) {
		return
	}

	if !t.Run("a bad revision is quarry unavailable", func(t *testing.T) {
		_, err := Delta(f.root, "does-not-exist-rev", empty)
		if !errors.Is(err, ErrQuarryUnavailable) {
			t.Errorf("Delta(%q, %q, %q) error = %v; want errors.Is(err, ErrQuarryUnavailable)", f.root, "does-not-exist-rev", empty, err)
		}
	}) {
		return
	}

	if !t.Run("Index.Delta on an unreadable range is quarry unavailable with a usable empty delta", func(t *testing.T) {
		got, err := index{matcher: fabricengine.NewReferenceRule(), loader: defaultTypesLoader}.Delta(f.root, "does-not-exist-rev", empty)
		if !errors.Is(err, ErrQuarryUnavailable) {
			t.Fatalf("Index.Delta error = %v; want errors.Is(err, ErrQuarryUnavailable)", err)
		}
		if got == nil {
			t.Fatal("Index.Delta returned a nil delta; want the empty delta")
		}
		findings, _, bindErr := got.BindHandles(&planparser.Plan{}, f.root, nil)
		if bindErr != nil || len(findings) != 0 {
			t.Errorf("BindHandles on the empty delta = (%+v, %v); want no findings and no error", findings, bindErr)
		}
	}) {
		return
	}

	var delta quarry.GitDeltaAnswer
	if !t.Run("rename delta carries the exact-tier pair", func(t *testing.T) {
		var err error
		delta, err = Delta(f.root, added, renamed)
		if err != nil {
			t.Fatalf("Delta(%q, %q, %q) returned error: %v", f.root, added, renamed, err)
		}

		var matched bool
		for _, pair := range delta.Renamed {
			if pair.From.ID == "sub#Old" && pair.To.ID == "sub#New" {
				matched = true
				break
			}
		}
		if !matched {
			t.Fatalf("real Delta answer carries no exact-tier rename sub#Old -> sub#New; Renamed = %+v. Either quarry no longer classifies this edit as an exact rename, or its Symbol.ID spelling has moved — both break gate one, which compares these IDs against resolveKeyFor's output", delta.Renamed)
		}
	}) {
		return
	}

	// Gate one must leave a declared rename alone: card 1's own Rename pair is the delta's outcome, not drift.
	// This step relies on the delta the previous step produced.
	if !t.Run("gate one recognizes a declared rename", func(t *testing.T) {
		dir, plan := writePlanFixture(t, map[int]string{
			1: "**Rename:**\n- `sub#Old` -> `plan:sub#New`\n\n**Intent:** one\n\n## Rename mechanic\n",
			2: "**Edit:**\n- `sub#Kept`\n\n**Uses:**\n- `plan:sub#New`\n\n**Intent:** two\n",
		})
		before := readCardFile(t, dir, 2, "card2")

		findings, err := DetectDrift(plan, plan, dir, f.root, delta, nil, "deadbeef", driftTestTimestamp)
		if err != nil {
			t.Fatalf("DetectDrift(...) returned error: %v", err)
		}
		if len(findings) != 0 {
			t.Errorf("findings = %+v; want none — the delta's rename is card 1's own declared outcome, not drift", findings)
		}

		if got := readCardFile(t, dir, 2, "card2"); got != before {
			t.Errorf("card 2 was rewritten:\n got %q\nwant %q (unchanged) — gate one must suppress the exact-tier repair for a declared rename", got, before)
		}
		if _, err := os.Stat(filepath.Join(dir, planparser.AmendmentsFileName)); !os.IsNotExist(err) {
			t.Errorf("an amendments file exists after a DECLARED rename; gate one must record no repair (stat err = %v)", err)
		}
	}) {
		return
	}

	// The companion: the same real answer against a plan declaring NO Rename card must auto-repair.
	// Together with the step above it pins gate one from both sides, so a change to quarry's Symbol.ID spelling or to resolveKeyFor breaks exactly one of the two.
	t.Run("gate one repairs an undeclared rename", func(t *testing.T) {
		dir, plan := writePlanFixture(t, map[int]string{
			1: "**Edit:**\n- `sub#Kept`\n\n**Uses:**\n- `sub#Old`\n\n**Intent:** one\n",
		})

		findings, err := DetectDrift(plan, plan, dir, f.root, delta, nil, "deadbeef", driftTestTimestamp)
		if err != nil {
			t.Fatalf("DetectDrift(...) returned error: %v", err)
		}
		if len(findings) != 0 {
			t.Fatalf("findings = %+v; want none for an auto-repaired exact-tier rename", findings)
		}

		requireExactTierRepair(t, dir, []string{"1-card1", "sub#Old", "sub#New", "exact", "deadbeef"})
	})
}
