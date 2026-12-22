// parity_test.go holds the differential-parity harness that checks gitrepo against the git CLI oracle.
// It has fixture builders, repo-shaping helpers and comparison helpers.
// A comparison helper reports the oracle's value and gitrepo's value on a divergence.
// That makes a failing case diagnosable without re-running it under a debugger.
// The linked-worktree parity cases are in gogit_test.go.

package gitrepo_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/gitrepo/internal/gitoracle"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newEmptyRepoFixture builds a repo with an unborn HEAD via `git init -b main`.
func newEmptyRepoFixture(t *testing.T) (dir string) {
	t.Helper()

	dir = t.TempDir()
	gitkit.MustRun(t, dir, "git", "init", "-b", "main")
	return dir
}

// assertParitySHA fails the test unless the CLI oracle and gitrepo return the same SHA.
func assertParitySHA(t *testing.T, oracle, impl string) {
	t.Helper()

	if oracle != impl {
		t.Errorf("SHA parity mismatch: oracle (CLI) = %q; gitrepo = %q", oracle, impl)
	}
}

// assertParityBool fails the test unless the CLI oracle and gitrepo return the same boolean.
func assertParityBool(t *testing.T, oracle, impl bool) {
	t.Helper()

	if oracle != impl {
		t.Errorf("bool parity mismatch: oracle (CLI) = %v; gitrepo = %v", oracle, impl)
	}
}

// assertParityFileList fails the test unless the CLI oracle and gitrepo return the same set of file paths.
// Order is not part of the contract: no consumer relies on it, so both lists are sorted before comparison.
func assertParityFileList(t *testing.T, oracle, impl []string) {
	t.Helper()

	oracleSorted := append([]string(nil), oracle...)
	implSorted := append([]string(nil), impl...)
	sort.Strings(oracleSorted)
	sort.Strings(implSorted)

	if len(oracleSorted) != len(implSorted) {
		t.Errorf("file list parity mismatch: oracle (CLI) = %v; gitrepo = %v", oracleSorted, implSorted)
		return
	}
	for i := range oracleSorted {
		if oracleSorted[i] != implSorted[i] {
			t.Errorf("file list parity mismatch: oracle (CLI) = %v; gitrepo = %v", oracleSorted, implSorted)
			return
		}
	}
}

// assertParityErrClass fails the test unless oracleErr and implErr belong to the same error class:
// both nil, or each satisfies errors.Is against its own package's sentinel.
// The oracle and gitrepo define independent sentinels for the same condition.
// The oracle must not import gitrepo's, because that would couple it to the code it checks.
// So a single shared target cannot match both sides.
func assertParityErrClass(t *testing.T, oracleErr, oracleTarget, implErr, implTarget error) {
	t.Helper()

	oracleIs := errors.Is(oracleErr, oracleTarget)
	implIs := errors.Is(implErr, implTarget)
	if oracleIs != implIs {
		t.Errorf("error class parity mismatch: oracle errors.Is(%v, %v) = %v; gitrepo errors.Is(%v, %v) = %v",
			oracleErr, oracleTarget, oracleIs, implErr, implTarget, implIs)
	}
}

// assertParityErrPresence fails the test unless oracleErr and implErr are either both nil or both non-nil.
// Use it where neither side defines a typed sentinel, such as a detached-HEAD failure.
// Only error-versus-no-error agreement is meaningful there.
func assertParityErrPresence(t *testing.T, oracleErr, implErr error) {
	t.Helper()

	if (oracleErr == nil) != (implErr == nil) {
		t.Errorf("error presence parity mismatch: oracle err = %v; gitrepo err = %v", oracleErr, implErr)
	}
}

// assertParityString fails the test unless the CLI oracle and gitrepo return identical strings.
func assertParityString(t *testing.T, oracle, impl string) {
	t.Helper()

	if oracle != impl {
		t.Errorf("string parity mismatch: oracle (CLI) = %q; gitrepo = %q", oracle, impl)
	}
}

// resolveRevOrFatal resolves rev to its object SHA via `git rev-parse` and fails the test on any error.
// Use it for tree or blob SHAs, such as HEAD^{tree} or HEAD:<path>.
// The fixture builders return only commit SHAs.
func resolveRevOrFatal(t *testing.T, dir, rev string) string {
	t.Helper()

	stdout, stderr, code, err := runGit(t, dir, "rev-parse", rev)
	if err != nil {
		t.Fatalf("git rev-parse %s error = %v", rev, err)
	}
	if code != 0 {
		t.Fatalf("git rev-parse %s exited %d: %s", rev, code, stderr)
	}
	return strings.TrimSpace(stdout)
}

// gitRows runs `git args...` in dir and returns each line of its output split on NUL.
// A caller whose format puts %00 between fields gets one row of fields per line.
func gitRows(t *testing.T, dir string, args ...string) [][]string {
	t.Helper()

	var rows [][]string
	for _, line := range strings.Split(gitkit.Git(t, dir, args...), "\n") {
		if line != "" {
			rows = append(rows, strings.Split(line, "\x00"))
		}
	}
	return rows
}

// requireBranchExists reports whether branch exists in repo, and fails the test if the check errors.
func requireBranchExists(t *testing.T, repo *gitrepo.Repo, branch string) bool {
	t.Helper()

	exists, err := repo.BranchExists(branch)
	if err != nil {
		t.Fatalf("BranchExists(%s) error = %v", branch, err)
	}
	return exists
}

// TestParity runs the CLI oracle and gitrepo over one committed repository.
// It asserts they agree on the SHA, branch, changed-file, geometry and ref reads.
// The steps run in one fixed order.
// The file-list steps each take their own base commit and add commits on main,
// and the detached-HEAD step runs before the orphan step because both leave HEAD off main.
// The top-level test calls t.Parallel; no step does, because the steps share the repository.
func TestParity(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	writeFile(t, dir, "a.txt", "initial")
	commitAll(t, dir, "init")

	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		// This case checks gitrepo.CurrentSHA, which reads through go-git, against the oracle on a committed repository.
		{"CurrentSHA agrees on a committed repo", func(t *testing.T) {
			oracleSHA, oracleErr := gitoracle.CurrentSHA(t, dir)
			if oracleErr != nil {
				t.Fatalf("gitoracle.CurrentSHA() error = %v", oracleErr)
			}
			implSHA, implErr := repo.CurrentSHA()
			if implErr != nil {
				t.Fatalf("CurrentSHA() error = %v", implErr)
			}

			assertParitySHA(t, oracleSHA, implSHA)
		}},
		// A well-formed but absent SHA and a non-hex string both report false.
		// Neither side treats the lookup itself as a failure worth surfacing.
		// A tree or blob SHA is a valid-hex object name but not a commit, so it reports false, never true.
		// The `^{commit}` peel is what makes this so.
		// The missing and non-hex rows cannot show it, since neither of those SHAs resolves to any object.
		{"SHAExists agrees on committed, missing, non-hex, tree and blob shas", func(t *testing.T) {
			tests := []struct {
				name string
				sha  string
			}{
				{"CommittedSHA", requireCurrentSHA(t, repo)},
				{"MissingSHA", "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef"},
				{"NonHexSHA", "not-a-sha!!"},
				{"TreeSHA", resolveRevOrFatal(t, dir, "HEAD^{tree}")},
				{"BlobSHA", resolveRevOrFatal(t, dir, "HEAD:a.txt")},
			}
			for _, tt := range tests {
				assertParityBool(t, gitoracle.SHAExists(t, dir, tt.sha), repo.SHAExists(tt.sha))
			}
			if !repo.SHAExists(tests[0].sha) {
				t.Error("SHAExists(committed sha) = false; want true")
			}
			for _, tt := range tests[1:] {
				if repo.SHAExists(tt.sha) {
					t.Errorf("SHAExists(%s %q) = true; want false", tt.name, tt.sha)
				}
			}
		}},
		{"CurrentBranch agrees on an ordinary branch", func(t *testing.T) {
			oracleBranch, oracleErr := gitoracle.CurrentBranch(t, dir)
			if oracleErr != nil {
				t.Fatalf("gitoracle.CurrentBranch() error = %v", oracleErr)
			}
			implBranch, implErr := repo.CurrentBranch()
			if implErr != nil {
				t.Fatalf("CurrentBranch() error = %v", implErr)
			}
			assertParityString(t, oracleBranch, implBranch)
			if implBranch != "main" {
				t.Errorf("CurrentBranch() = %q, want %q", implBranch, "main")
			}
		}},
		// The linked worktree's git dir sits under the primary's common dir,
		// so the two reads differ there and agree on the primary.
		{"GitDir and CommonDir agree on the primary and on a linked worktree", func(t *testing.T) {
			linkedDir := filepath.Join(t.TempDir(), "linked")
			gitkit.MustRun(t, dir, "git", "worktree", "add", "-b", "linked-geometry", linkedDir)

			for _, checkout := range []struct {
				name string
				dir  string
			}{{"primary", dir}, {"linked", linkedDir}} {
				handle := gitrepo.New(checkout.dir)
				reads := []struct {
					name   string
					oracle func(testing.TB, string) (string, error)
					impl   func() (string, error)
				}{
					{"GitDir", gitoracle.GitDir, handle.GitDir},
					{"CommonDir", gitoracle.CommonDir, handle.CommonDir},
				}
				for _, read := range reads {
					oracleValue, oracleErr := read.oracle(t, checkout.dir)
					if oracleErr != nil {
						t.Fatalf("gitoracle.%s() on the %s checkout error = %v", read.name, checkout.name, oracleErr)
					}
					implValue, implErr := read.impl()
					if implErr != nil {
						t.Fatalf("%s() on the %s checkout error = %v", read.name, checkout.name, implErr)
					}
					assertParityString(t, oracleValue, implValue)
				}
			}

			linked := gitrepo.New(linkedDir)
			linkedGitDir, _ := linked.GitDir()
			linkedCommonDir, _ := linked.CommonDir()
			if linkedGitDir == linkedCommonDir {
				t.Errorf("linked worktree GitDir() = CommonDir() = %q; want them to differ", linkedGitDir)
			}
		}},
		{"BranchExists, RefSHA, RefTree and HeadRef agree on branches, tags and missing refs", func(t *testing.T) {
			gitkit.MustRun(t, dir, "git", "tag", "parity-tag")

			for _, branch := range []string{"main", "linked-geometry", "missing-branch"} {
				assertParityBool(t, gitoracle.BranchExists(t, dir, branch), requireBranchExists(t, repo, branch))
			}
			if !requireBranchExists(t, repo, "main") || requireBranchExists(t, repo, "missing-branch") {
				t.Error("BranchExists(main, missing-branch) did not answer true, false")
			}

			for _, ref := range []string{"refs/heads/main", "refs/tags/parity-tag", "refs/heads/missing-branch"} {
				oracleSHA, oracleFound := gitoracle.RefSHA(t, dir, ref)
				implSHA, implErr := repo.RefSHA(ref)
				if oracleFound != (implErr == nil) {
					t.Fatalf("RefSHA(%s): oracle found = %v; gitrepo error = %v", ref, oracleFound, implErr)
				}
				if !oracleFound {
					if !errors.Is(implErr, gitrepo.ErrRefNotFound) {
						t.Errorf("RefSHA(%s) error = %v; want gitrepo.ErrRefNotFound", ref, implErr)
					}
					continue
				}
				assertParitySHA(t, oracleSHA, implSHA)
			}

			for _, ref := range []string{"HEAD", "main", "parity-tag", requireCurrentSHA(t, repo)} {
				oracleTree, oracleErr := gitoracle.RefTree(t, dir, ref)
				if oracleErr != nil {
					t.Fatalf("gitoracle.RefTree(%s) error = %v", ref, oracleErr)
				}
				implTree, implErr := repo.RefTree(ref)
				if implErr != nil {
					t.Fatalf("RefTree(%s) error = %v", ref, implErr)
				}
				assertParityString(t, oracleTree, implTree)
			}
			if _, err := repo.RefTree("missing-branch"); !errors.Is(err, gitrepo.ErrRefNotFound) {
				t.Errorf("RefTree(missing) error = %v; want gitrepo.ErrRefNotFound", err)
			}

			oracleBranch, oracleDetached, oracleErr := gitoracle.HeadRef(t, dir)
			implBranch, implDetached, implErr := repo.HeadRef()
			if oracleErr != nil || implErr != nil {
				t.Fatalf("HeadRef() errors: oracle = %v; gitrepo = %v", oracleErr, implErr)
			}
			assertParityString(t, oracleBranch, implBranch)
			assertParityBool(t, oracleDetached, implDetached)
			if implBranch != "main" || implDetached {
				t.Errorf("HeadRef() = (%q, %v); want (%q, false)", implBranch, implDetached, "main")
			}
		}},
		{"Upstream agrees with and without a configured upstream", func(t *testing.T) {
			remote := t.TempDir()
			gitkit.MustRun(t, remote, "git", "init", "--bare", "-b", "main")
			gitkit.MustRun(t, dir, "git", "remote", "add", "origin", remote)
			gitkit.MustRun(t, dir, "git", "push", "-u", "origin", "main")
			gitkit.MustRun(t, dir, "git", "branch", "no-upstream")

			for _, tt := range []struct {
				branch string
				wantOK bool
			}{{"main", true}, {"no-upstream", false}, {"missing-branch", false}} {
				oracleSHA, oracleOK := gitoracle.Upstream(t, dir, tt.branch)
				implSHA, implOK, implErr := repo.Upstream(tt.branch)
				if implErr != nil {
					t.Fatalf("Upstream(%s) error = %v", tt.branch, implErr)
				}
				assertParityBool(t, oracleOK, implOK)
				assertParitySHA(t, oracleSHA, implSHA)
				if implOK != tt.wantOK {
					t.Errorf("Upstream(%s) ok = %v; want %v", tt.branch, implOK, tt.wantOK)
				}
			}
		}},
		// A branch whose upstream names a namespaced origin ref reads the tracking ref the fetch refspec maps,
		// and a branch merging a ref no refspec maps has no upstream, as git's own @{upstream} says.
		{"Upstream agrees on a namespaced upstream", func(t *testing.T) {
			remote := t.TempDir()
			gitkit.MustRun(t, remote, "git", "init", "--bare", "-b", "main")
			gitkit.MustRun(t, dir, "git", "remote", "add", "namespaced", remote)
			gitkit.MustRun(t, dir, "git", "config", "--replace-all", "remote.namespaced.fetch", "+refs/lym/heads/*:refs/remotes/namespaced/*")
			gitkit.MustRun(t, dir, "git", "push", "namespaced", "main:refs/lym/heads/main")
			gitkit.MustRun(t, dir, "git", "fetch", "namespaced")
			gitkit.MustRun(t, dir, "git", "branch", "namespaced-upstream", "main")
			gitkit.MustRun(t, dir, "git", "config", "branch.namespaced-upstream.remote", "namespaced")
			gitkit.MustRun(t, dir, "git", "config", "branch.namespaced-upstream.merge", "refs/lym/heads/main")
			gitkit.MustRun(t, dir, "git", "branch", "unmapped-upstream", "main")
			gitkit.MustRun(t, dir, "git", "config", "branch.unmapped-upstream.remote", "namespaced")
			gitkit.MustRun(t, dir, "git", "config", "branch.unmapped-upstream.merge", "refs/heads/main")

			for _, tt := range []struct {
				branch string
				wantOK bool
			}{{"namespaced-upstream", true}, {"unmapped-upstream", false}} {
				oracleSHA, oracleOK := gitoracle.Upstream(t, dir, tt.branch)
				implSHA, implOK, implErr := repo.Upstream(tt.branch)
				if implErr != nil {
					t.Fatalf("Upstream(%s) error = %v", tt.branch, implErr)
				}
				assertParityBool(t, oracleOK, implOK)
				assertParitySHA(t, oracleSHA, implSHA)
				if implOK != tt.wantOK {
					t.Errorf("Upstream(%s) ok = %v; want %v", tt.branch, implOK, tt.wantOK)
				}
			}
		}},
		// The ref reads answer in process, and each answer must equal git's own.
		// The fixture adds an annotated tag, a symbolic ref under refs/remotes, branches whose names share a prefix,
		// and a linked worktree with a commit of its own, so it has reflogs in both kinds of git directory.
		{"ref listings, branch checkouts, reflogs and commit probes agree with git", func(t *testing.T) {
			gitkit.MustRun(t, dir, "git", "worktree", "prune")
			gitkit.MustRun(t, dir, "git", "tag", "-a", "-m", "annotated", "parity-annotated")
			gitkit.MustRun(t, dir, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
			gitkit.MustRun(t, dir, "git", "branch", "pair")
			gitkit.MustRun(t, dir, "git", "branch", "pair-sibling")
			linkedDir := filepath.Join(t.TempDir(), "checkout")
			gitkit.MustRun(t, dir, "git", "worktree", "add", "-b", "parity-linked", linkedDir)
			gitkit.CommitFile(t, linkedDir, "linked.txt", "linked", "linked commit")
			head := resolveRevOrFatal(t, dir, "HEAD")

			// Each worktree has a per-worktree ref of its own, and two worktrees hold one branch.
			gitkit.MustRun(t, dir, "git", "update-ref", "refs/bisect/parity-main", "HEAD")
			gitkit.MustRun(t, linkedDir, "git", "update-ref", "refs/worktree/parity-linked", "HEAD")
			gitkit.MustRun(t, dir, "git", "worktree", "add", "--force", filepath.Join(t.TempDir(), "second"), "main")
			var wantOwnTips []gitrepo.RefTip
			for _, row := range gitRows(t, linkedDir, "for-each-ref", "--format=%(refname)%00%(objectname)") {
				wantOwnTips = append(wantOwnTips, gitrepo.RefTip{Name: row[0], Object: row[1]})
			}
			if got, err := gitrepo.New(linkedDir).RefTips(); err != nil || !slices.Equal(got, wantOwnTips) {
				t.Errorf("RefTips() in %s = (%+v, %v); want (%+v, nil)", linkedDir, got, err, wantOwnTips)
			}

			// Both worktrees hold a ref of one per-worktree name, each at its own commit.
			gitkit.MustRun(t, dir, "git", "update-ref", "refs/bisect/parity-both", "HEAD")
			gitkit.MustRun(t, linkedDir, "git", "update-ref", "refs/bisect/parity-both", "HEAD")
			if got, err := gitrepo.New(linkedDir).VerifyCommit("refs/bisect/parity-both"); err != nil ||
				got != resolveRevOrFatal(t, linkedDir, "HEAD") {
				t.Errorf("VerifyCommit(refs/bisect/parity-both) in %s = (%q, %v); want its own HEAD", linkedDir, got, err)
			}

			patternSets := [][]string{
				nil,
				{"refs/"},
				{"refs/heads"},
				{"refs/heads/pair"},
				{"refs/heads/pair/"},
				{"refs/heads/pair", "refs/tags/parity-annotated"},
				{"refs/heads/missing"},
				{"refs/remotes/origin"},
				{"refs/tags"},
				{"refs/heads/pair*"},
			}
			for _, patterns := range patternSets {
				var wantEntries []gitrepo.RefEntry
				for _, row := range gitRows(t, dir, append([]string{"for-each-ref",
					"--format=%(refname)%00%(objecttype)%00%(objectname)%00%(*objecttype)%00%(*objectname)"}, patterns...)...) {
					wantEntries = append(wantEntries,
						gitrepo.RefEntry{Name: row[0], Type: row[1], Object: row[2], PeeledType: row[3], PeeledObject: row[4]})
				}
				gotEntries, err := repo.ForEachRef(patterns...)
				if err != nil || !slices.Equal(gotEntries, wantEntries) {
					t.Errorf("ForEachRef(%q) = (%+v, %v); want (%+v, nil)", patterns, gotEntries, err, wantEntries)
				}

				var wantTips []gitrepo.RefTip
				for _, row := range gitRows(t, dir,
					append([]string{"for-each-ref", "--format=%(refname)%00%(objectname)"}, patterns...)...) {
					wantTips = append(wantTips, gitrepo.RefTip{Name: row[0], Object: row[1]})
				}
				gotTips, err := repo.RefTips(patterns...)
				if err != nil || !slices.Equal(gotTips, wantTips) {
					t.Errorf("RefTips(%q) = (%+v, %v); want (%+v, nil)", patterns, gotTips, err, wantTips)
				}
			}

			pair, err := repo.ForEachRef("refs/heads/pair")
			if err != nil || len(pair) != 1 || pair[0].Name != "refs/heads/pair" {
				t.Errorf("ForEachRef(refs/heads/pair) = (%+v, %v); want only refs/heads/pair, not refs/heads/pair-sibling", pair, err)
			}
			annotated, err := repo.ForEachRef("refs/tags/parity-annotated")
			if err != nil || len(annotated) != 1 || annotated[0].Type != "tag" ||
				annotated[0].PeeledType != "commit" || annotated[0].PeeledObject != head {
				t.Errorf("ForEachRef(parity-annotated) = (%+v, %v); want a tag peeling to the commit %s", annotated, err, head)
			}
			if got, found, err := repo.RefObject("refs/remotes/origin/HEAD"); err != nil || !found ||
				got != resolveRevOrFatal(t, dir, "refs/remotes/origin/main") {
				t.Errorf("RefObject(refs/remotes/origin/HEAD) = (%q, %v, %v); want the object of origin/main", got, found, err)
			}

			for _, checkout := range []string{dir, linkedDir} {
				var wantBranches []gitrepo.BranchCheckout
				for _, row := range gitRows(t, checkout,
					"for-each-ref", "--format=%(refname:lstrip=2)%00%(worktreepath)", "refs/heads") {
					wantBranches = append(wantBranches, gitrepo.BranchCheckout{Name: row[0], WorktreePath: row[1]})
				}
				gotBranches, err := gitrepo.New(checkout).BranchCheckouts()
				if err != nil || !slices.Equal(gotBranches, wantBranches) {
					t.Errorf("BranchCheckouts() in %s = (%+v, %v); want (%+v, nil)", checkout, gotBranches, err, wantBranches)
				}
				if !slices.ContainsFunc(wantBranches, func(b gitrepo.BranchCheckout) bool {
					return b.Name == "parity-linked" && b.WorktreePath != ""
				}) {
					t.Errorf("git lists no worktree for parity-linked in %s: %+v", checkout, wantBranches)
				}
			}

			for _, tt := range []struct{ checkout, ref string }{
				{dir, "refs/heads/main"},
				{dir, "refs/heads/pair"},
				{dir, "HEAD"},
				{linkedDir, "HEAD"},
				{linkedDir, "refs/heads/parity-linked"},
			} {
				var wantEntries []gitrepo.ReflogEntry
				for _, row := range gitRows(t, tt.checkout, "reflog", "show", "--format=%H%x00%gs", tt.ref, "--") {
					wantEntries = append(wantEntries, gitrepo.ReflogEntry{Value: row[0], Subject: row[1]})
				}
				gotEntries, err := gitrepo.New(tt.checkout).Reflog(tt.ref)
				if err != nil || len(wantEntries) == 0 || !slices.Equal(gotEntries, wantEntries) {
					t.Errorf("Reflog(%s) in %s = (%+v, %v); want (%+v, nil)", tt.ref, tt.checkout, gotEntries, err, wantEntries)
				}
			}

			for _, rev := range []string{
				"HEAD", "refs/heads/main", "refs/heads/pair", "refs/tags/parity-annotated",
				"refs/tags/parity-annotated^{commit}", head, head[:12], "main", "refs/heads/missing",
				strings.Repeat("d", 40), resolveRevOrFatal(t, dir, "HEAD^{tree}"), "refs/heads/../heads/main",
			} {
				stdout, _, code, err := runGit(t, dir, "rev-parse", "--verify", "--end-of-options", rev+"^{commit}")
				if err != nil {
					t.Fatalf("git rev-parse %s^{commit} error = %v", rev, err)
				}
				wantFound, wantSHA := code == 0, strings.TrimSpace(stdout)
				if !wantFound {
					wantSHA = ""
				}
				gotSHA, verifyErr := repo.VerifyCommit(rev)
				if (verifyErr == nil) != wantFound || gotSHA != wantSHA {
					t.Errorf("VerifyCommit(%s) = (%q, %v); want (%q, error = %v)", rev, gotSHA, verifyErr, wantSHA, !wantFound)
				}

				_, _, catCode, err := runGit(t, dir, "cat-file", "-e", rev+"^{commit}")
				if err != nil {
					t.Fatalf("git cat-file -e %s^{commit} error = %v", rev, err)
				}
				if has, err := repo.HasCommit(rev); err != nil || has != (catCode == 0) {
					t.Errorf("HasCommit(%s) = (%v, %v); want (%v, nil)", rev, has, err, catCode == 0)
				}
			}
		}},
		// ChangedPaths answers in process for two commits with no filter and plain pathspecs, and through git elsewhere.
		// Each answer, in order, must equal git's own, whichever side gave it.
		// The repository is this step's own, so the steps after it see the shared one as it was.
		{"ChangedPaths agrees with git on commits, trees, filters and pathspecs", func(t *testing.T) {
			diffDir, diffRepo := newRepo(t)
			for _, name := range []string{"keep.txt", "edit.txt", "gone.txt", "run.sh", "becomes-dir", "nested/deep/old.txt"} {
				writeFile(t, diffDir, name, name)
			}
			commitAll(t, diffDir, "before")
			before := resolveRevOrFatal(t, diffDir, "HEAD")

			writeFile(t, diffDir, "edit.txt", "edited")
			if err := os.Remove(filepath.Join(diffDir, "gone.txt")); err != nil {
				t.Fatalf("remove gone.txt: %v", err)
			}
			if err := os.Chmod(filepath.Join(diffDir, "run.sh"), 0o755); err != nil {
				t.Fatalf("make run.sh executable: %v", err)
			}
			if err := os.Remove(filepath.Join(diffDir, "becomes-dir")); err != nil {
				t.Fatalf("remove becomes-dir: %v", err)
			}
			for _, name := range []string{"becomes-dir/inner.txt", "nested/deep/new.txt", "a-b.txt", "a/b.txt", "a0.txt"} {
				writeFile(t, diffDir, name, name)
			}
			gitkit.MustRun(t, diffDir, "git", "add", "-A")
			gitkit.MustRun(t, diffDir, "git", "commit", "-m", "after")
			after := resolveRevOrFatal(t, diffDir, "HEAD")

			tests := []struct {
				name     string
				from, to string
				q        gitrepo.DiffQuery
			}{
				{"Commits", before, after, gitrepo.DiffQuery{}},
				{"Reversed", after, before, gitrepo.DiffQuery{}},
				{"Head", before, "HEAD", gitrepo.DiffQuery{}},
				{"BranchRef", before, "refs/heads/main", gitrepo.DiffQuery{}},
				{"SameCommit", before, before, gitrepo.DiffQuery{}},
				{"Tree", before, resolveRevOrFatal(t, diffDir, "HEAD^{tree}"), gitrepo.DiffQuery{}},
				{"ShortBranchName", before, "main", gitrepo.DiffQuery{}},
				{"DirectoryPathspec", before, after, gitrepo.DiffQuery{Pathspec: []string{"nested"}}},
				{"SlashPathspec", before, after, gitrepo.DiffQuery{Pathspec: []string{"nested/deep/"}}},
				{"FilePathspecs", before, after, gitrepo.DiffQuery{Pathspec: []string{"edit.txt", "missing.txt", "becomes-dir"}}},
				{"GlobPathspec", before, after, gitrepo.DiffQuery{Pathspec: []string{"*.txt"}}},
				{"Filter", before, after, gitrepo.DiffQuery{Filter: "D"}},
			}
			for _, tt := range tests {
				args := []string{"diff", "--name-only", "-z", "--no-renames", "--ignore-submodules=none"}
				if tt.q.Filter != "" {
					args = append(args, "--diff-filter="+tt.q.Filter)
				}
				args = append(append(args, tt.from, tt.to, "--"), tt.q.Pathspec...)
				want := strings.FieldsFunc(gitkit.Git(t, diffDir, args...), func(r rune) bool { return r == 0 })
				got, err := diffRepo.ChangedPaths(tt.from, tt.to, tt.q)
				if err != nil || !slices.Equal(got, want) {
					t.Errorf("%s: ChangedPaths(%s, %s, %+v) = (%q, %v); want (%q, nil)", tt.name, tt.from, tt.to, tt.q, got, err, want)
				}
			}
		}},
		// gitrepo returns ErrInvalidSHA before it resolves or diffs anything.
		{"ChangedFilesSince rejects a non-hex sha", func(t *testing.T) {
			if _, err := repo.ChangedFilesSince("not-a-sha!!"); !errors.Is(err, gitrepo.ErrInvalidSHA) {
				t.Errorf("ChangedFilesSince(non-hex) error = %v, want gitrepo.ErrInvalidSHA", err)
			}
		}},
		// Both return a non-ASCII filename verbatim: the on-disk literal, never core.quotePath's C-quoted escape form.
		// The two results agree with each other.
		{"ChangedFilesSince returns a non-ASCII path verbatim on both sides", func(t *testing.T) {
			since := requireCurrentSHA(t, repo)
			const filename = "å.txt"
			writeFile(t, dir, filename, "berries")
			commitAll(t, dir, "add non-ascii filename")

			oracleFiles, oracleErr := gitoracle.ChangedFilesSince(t, dir, since)
			if oracleErr != nil {
				t.Fatalf("gitoracle.ChangedFilesSince() error = %v", oracleErr)
			}
			if !slices.Contains(oracleFiles, filename) {
				t.Fatalf("gitoracle.ChangedFilesSince() = %v, want it to contain verbatim %q", oracleFiles, filename)
			}

			implFiles, implErr := repo.ChangedFilesSince(since)
			if implErr != nil {
				t.Fatalf("ChangedFilesSince() error = %v", implErr)
			}
			if !slices.Contains(implFiles, filename) {
				t.Fatalf("ChangedFilesSince() = %v, want it to contain verbatim %q", implFiles, filename)
			}

			assertParityFileList(t, oracleFiles, implFiles)
		}},
		// A pure rename (identical content) is one entry under git's default rename detection.
		// Both sides instead report it as two entries: the old path as deleted, the new path as added.
		// Both must apply the --no-renames convention, and they agree with each other.
		{"ChangedFilesSince reports both sides of a rename on both sides", func(t *testing.T) {
			const oldName, newName = "old.txt", "new.txt"
			writeFile(t, dir, oldName, "content that stays identical")
			commitAll(t, dir, "add old.txt")
			since := requireCurrentSHA(t, repo)
			gitkit.MustRun(t, dir, "git", "mv", oldName, newName)
			gitkit.MustRun(t, dir, "git", "commit", "-m", "rename")

			oracleFiles, oracleErr := gitoracle.ChangedFilesSince(t, dir, since)
			if oracleErr != nil {
				t.Fatalf("gitoracle.ChangedFilesSince() error = %v", oracleErr)
			}
			implFiles, implErr := repo.ChangedFilesSince(since)
			if implErr != nil {
				t.Fatalf("ChangedFilesSince() error = %v", implErr)
			}

			for _, files := range [][]string{oracleFiles, implFiles} {
				if !slices.Contains(files, oldName) {
					t.Errorf("ChangedFilesSince() = %v, want it to contain the deleted old path %q", files, oldName)
				}
				if !slices.Contains(files, newName) {
					t.Errorf("ChangedFilesSince() = %v, want it to contain the added new path %q", files, newName)
				}
			}
			assertParityFileList(t, oracleFiles, implFiles)
		}},
		// A detached HEAD must be an error, never an empty string:
		// a caller never mistakes "no branch captured" for a legitimate branch name.
		{"CurrentBranch agrees on a detached HEAD", func(t *testing.T) {
			gitkit.MustRun(t, dir, "git", "checkout", "--detach", requireCurrentSHA(t, repo))

			_, oracleErr := gitoracle.CurrentBranch(t, dir)
			_, implErr := repo.CurrentBranch()
			assertParityErrPresence(t, oracleErr, implErr)
			if implErr == nil {
				t.Error("CurrentBranch() on detached HEAD error = nil, want non-nil")
			}

			oracleBranch, oracleDetached, oracleHeadErr := gitoracle.HeadRef(t, dir)
			implBranch, implDetached, implHeadErr := repo.HeadRef()
			if oracleHeadErr != nil || implHeadErr != nil {
				t.Fatalf("HeadRef() errors on detached HEAD: oracle = %v; gitrepo = %v", oracleHeadErr, implHeadErr)
			}
			assertParityString(t, oracleBranch, implBranch)
			assertParityBool(t, oracleDetached, implDetached)
			if implBranch != "" || !implDetached {
				t.Errorf("HeadRef() on detached HEAD = (%q, %v); want (%q, true)", implBranch, implDetached, "")
			}
		}},
		// Relies on the detached HEAD the previous step leaves: an orphan branch is started from it.
		{"CurrentBranch agrees on an orphan branch", func(t *testing.T) {
			gitkit.MustRun(t, dir, "git", "checkout", "--orphan", "orphan-branch")
			gitkit.MustRun(t, dir, "git", "rm", "-rf", "--cached", ".")
			gitkit.CommitFile(t, dir, "orphan.txt", "unrelated root", "orphan root")

			oracleBranch, oracleErr := gitoracle.CurrentBranch(t, dir)
			if oracleErr != nil {
				t.Fatalf("gitoracle.CurrentBranch() on orphan branch error = %v, want nil", oracleErr)
			}
			implBranch, implErr := repo.CurrentBranch()
			if implErr != nil {
				t.Fatalf("CurrentBranch() on orphan branch error = %v, want nil", implErr)
			}
			assertParityString(t, oracleBranch, implBranch)
			if implBranch != "orphan-branch" {
				t.Errorf("CurrentBranch() on orphan branch = %q, want %q", implBranch, "orphan-branch")
			}
		}},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

// TestParity_UnbornHEAD asserts the oracle and gitrepo agree on an unborn HEAD.
// Each side's CurrentSHA maps an unborn HEAD to its own sentinel:
// gitoracle.ErrNoCommits for the oracle, gitrepo.ErrNoCommits for gitrepo.
// The test compares error classes, never raw strings, since the two sides never produce byte-identical errors.
// That class comparison is what proves agreement.
// CurrentBranch succeeds on an unborn HEAD and prints the branch name even with no commit yet.
func TestParity_UnbornHEAD(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := newEmptyRepoFixture(t)
	repo := gitrepo.New(dir)

	_, oracleErr := gitoracle.CurrentSHA(t, dir)
	_, implErr := repo.CurrentSHA()

	assertParityErrClass(t, oracleErr, gitoracle.ErrNoCommits, implErr, gitrepo.ErrNoCommits)
	if !errors.Is(oracleErr, gitoracle.ErrNoCommits) {
		t.Errorf("gitoracle.CurrentSHA() on unborn HEAD error = %v, want gitoracle.ErrNoCommits", oracleErr)
	}
	if !errors.Is(implErr, gitrepo.ErrNoCommits) {
		t.Errorf("CurrentSHA() on unborn HEAD error = %v, want gitrepo.ErrNoCommits", implErr)
	}

	oracleBranch, oracleErr := gitoracle.CurrentBranch(t, dir)
	if oracleErr != nil {
		t.Fatalf("gitoracle.CurrentBranch() on unborn HEAD error = %v, want nil", oracleErr)
	}
	implBranch, implErr := repo.CurrentBranch()
	if implErr != nil {
		t.Fatalf("CurrentBranch() on unborn HEAD error = %v, want nil", implErr)
	}
	assertParityString(t, oracleBranch, implBranch)
	if implBranch != "main" {
		t.Errorf("CurrentBranch() on unborn HEAD = %q, want %q", implBranch, "main")
	}

	oracleHead, oracleDetached, oracleHeadErr := gitoracle.HeadRef(t, dir)
	implHead, implDetached, implHeadErr := repo.HeadRef()
	if oracleHeadErr != nil || implHeadErr != nil {
		t.Fatalf("HeadRef() errors on unborn HEAD: oracle = %v; gitrepo = %v", oracleHeadErr, implHeadErr)
	}
	assertParityString(t, oracleHead, implHead)
	assertParityBool(t, oracleDetached, implDetached)
	if implHead != "main" || implDetached {
		t.Errorf("HeadRef() on unborn HEAD = (%q, %v); want (%q, false)", implHead, implDetached, "main")
	}

	oracleSHA, oracleOK := gitoracle.Upstream(t, dir, "main")
	implSHA, implOK, implUpstreamErr := repo.Upstream("main")
	if implUpstreamErr != nil {
		t.Fatalf("Upstream() on unborn HEAD error = %v", implUpstreamErr)
	}
	assertParityBool(t, oracleOK, implOK)
	assertParitySHA(t, oracleSHA, implSHA)
	if implOK {
		t.Error("Upstream() on the unborn branch ok = true; want false")
	}
}

// forcePackIndexFreeze makes repo's go-git handle build and freeze its internal packfile index.
// The index is built against whatever packs exist on disk at the moment of the call.
// The call drives one object-lookup miss through the exported SHAExists.
// Every "hard variant" mixed-backend case builds on this shared setup step:
// a subsequent commit-then-repack sequence produces a packfile-only object the frozen index predates,
// so a later read resolves it only because readGoGit rebuilds the index before a read once the pack set changed.
func forcePackIndexFreeze(t *testing.T, repo *gitrepo.Repo) {
	t.Helper()

	if repo.SHAExists("deadbeefdeadbeefdeadbeefdeadbeefdeadbeef") {
		t.Fatal("SHAExists(fabricated sha) = true; want false (sanity check for the freeze helper)")
	}
}

// TestMixedBackend_PreWarmedHandleSeesCLICommit asserts that the trailing r.CurrentSHA() call sees the CLI commit.
// StageAndCommit and StageAllAndCommit end with that call, a go-git ref read.
// That call must see the commit even when the Repo's go-git handle was warmed before that commit landed.
// A stale answer would hand a wrong SHA to any caller that records the return value as the checkout's new baseline.
// The rows run serially against one repository and one warmed handle.
func TestMixedBackend_PreWarmedHandleSeesCLICommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repo := newRepo(t)
	writeFile(t, dir, "a.txt", "initial")
	commitAll(t, dir, "init")

	if _, err := repo.CurrentSHA(); err != nil {
		t.Fatalf("CurrentSHA() (warm handle) error = %v", err)
	}

	tests := []struct {
		name   string
		commit func() (string, bool, error)
	}{
		{"StageAndCommit", func() (string, bool, error) { return repo.StageAndCommit("commit a", []string{"a.txt"}) }},
		{"StageAllAndCommit", func() (string, bool, error) { return repo.StageAllAndCommit("commit all") }},
	}
	for i, tt := range tests {
		if !t.Run(tt.name, func(t *testing.T) {
			writeFile(t, dir, "a.txt", fmt.Sprintf("changed %d", i))
			sha, committed, err := tt.commit()
			if err != nil {
				t.Fatalf("%s() error = %v; want nil", tt.name, err)
			}
			if !committed {
				t.Fatalf("%s() committed = false; want true", tt.name)
			}

			want := resolveRevOrFatal(t, dir, "HEAD")
			if sha != want {
				t.Errorf("%s() sha = %q; want %q (the commit its own CLI write just created)", tt.name, sha, want)
			}
		}) {
			return
		}
	}
}

// TestMixedBackend_RepackBetweenCommitAndRead is the hard variant of the mixed-backend interop cases:
// Each row's go-git handle is frozen, via forcePackIndexFreeze, against a pack-less on-disk state.
// A second commit lands, and `git repack -d` with `git prune-packed` leaves it packfile-only before the row's one read.
// That is the shape Push's own pull --rebase retry can produce in production.
// Every row builds its own repository and Repo.
// The first row's read rebuilds the index of its repository's object store.
// A shared fixture would therefore let every later row pass even if its method bypassed that rebuild.
// SHAExists' failure-swallowing posture means its row would fail silently (report false forever), never loudly.
func TestMixedBackend_RepackBetweenCommitAndRead(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// check makes the row's one read against a frozen, now-stale handle.
		// When the read is about the worktree, check first dirties it.
		check func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string)
	}{
		{"SHAExists", func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string) {
			if !repo.SHAExists(secondSHA) {
				t.Errorf("SHAExists(%q) after repack = false; want true", secondSHA)
			}
		}},
		{"UntrackedFiles", func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string) {
			writeFile(t, dir, "untracked.txt", "new")
			got, err := repo.UntrackedFiles()
			if err != nil {
				t.Fatalf("UntrackedFiles() error = %v; want nil", err)
			}
			requireSameFiles(t, "UntrackedFiles()", got, "untracked.txt")
		}},
		{"WorktreeChangedFiles", func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string) {
			writeFile(t, dir, "a.txt", "changed")
			got, err := repo.WorktreeChangedFiles()
			if err != nil {
				t.Fatalf("WorktreeChangedFiles() error = %v; want nil", err)
			}
			requireSameFiles(t, "WorktreeChangedFiles()", got, "a.txt")
		}},
		{"ChangedFilesSince", func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string) {
			got, err := repo.ChangedFilesSince(initSHA)
			if err != nil {
				t.Fatalf("ChangedFilesSince() error = %v; want nil", err)
			}
			requireSameFiles(t, "ChangedFilesSince()", got, "b.txt")
		}},
		{"HeadContains", func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string) {
			got, err := repo.HeadContains(secondSHA)
			if err != nil || !got {
				t.Errorf("HeadContains(%q) = (%v, %v); want (true, nil)", secondSHA, got, err)
			}
		}},
		{"PathRevisions", func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string) {
			got, err := repo.PathRevisions("b.txt", 0)
			if err != nil || !slices.Equal(got, []string{secondSHA}) {
				t.Errorf("PathRevisions(b.txt) = (%v, %v); want ([%s], nil)", got, err, secondSHA)
			}
		}},
		{"CommitParents", func(t *testing.T, dir string, repo *gitrepo.Repo, initSHA, secondSHA string) {
			got, err := repo.CommitParents(secondSHA)
			if err != nil || !slices.Equal(got, []string{initSHA}) {
				t.Errorf("CommitParents(%q) = (%v, %v); want ([%s], nil)", secondSHA, got, err, initSHA)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dir, repo := newRepo(t)
			writeFile(t, dir, "a.txt", "initial")
			commitAll(t, dir, "init")
			initSHA := resolveRevOrFatal(t, dir, "HEAD")

			forcePackIndexFreeze(t, repo)

			writeFile(t, dir, "b.txt", "second")
			commitAll(t, dir, "second commit")
			secondSHA := resolveRevOrFatal(t, dir, "HEAD")

			gitkit.MustRun(t, dir, "git", "repack", "-d")
			gitkit.MustRun(t, dir, "git", "prune-packed")

			tc.check(t, dir, repo, initSHA, secondSHA)
		})
	}
}

// TestSHAExists_MixedBackend_CrossInstanceReindexSeesWriteFromOtherRepo pins a write made beside another Repo:
// a read through one Repo sees an object that was committed and packed by `git gc` while a second Repo was in use.
// The index is built against the pack-less on-disk state before that write,
// and the object store both Repos share rebuilds it because the pack set changed.
func TestSHAExists_MixedBackend_CrossInstanceReindexSeesWriteFromOtherRepo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir, repoA := newRepo(t)
	writeFile(t, dir, "a.txt", "initial")
	commitAll(t, dir, "init")

	forcePackIndexFreeze(t, repoA)

	// A separate Repo value on the same path is built below.
	// Nothing below touches repoA's own handle.
	repoB := gitrepo.New(dir)
	writeFile(t, dir, "b.txt", "from repoB")
	commitAll(t, dir, "commit via repoB's path")
	sha, err := repoB.CurrentSHA()
	if err != nil {
		t.Fatalf("CurrentSHA() (repoB) error = %v", err)
	}
	gitkit.MustRun(t, dir, "git", "gc")

	if !repoA.SHAExists(sha) {
		t.Errorf("repoA.SHAExists(%q) = false; want true (the shared store's rebuild must see a write+repack made beside a separate *Repo)", sha)
	}
}
