// read_test.go covers the shim's reading of a git call into pass, forward or refuse, over literal lookups.

package gitshim_test

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitshim"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	store    = "/hub/store/.git"
	worktree = "/hub/task"
	// other is a second checkout of the code store, and foreign another repository.
	other    = "/hub/other"
	foreign  = "/tmp/foreign"
	adminDir = store + "/worktrees/task"
)

// realPath resolves the one symlink of the fake filesystem, task/link to the other checkout.
func realPath(path string) string {
	path = filepath.Clean(path)
	if rest, ok := strings.CutPrefix(path, worktree+"/link"); ok {
		return other + rest
	}
	return path
}

// repoOf locates a call as git would: a --git-dir makes the directory the worktree root.
func repoOf(at gitshim.RepoAt) gitshim.Repo {
	dir := realPath(at.Dir)
	if at.GitDir != "" {
		return gitshim.Repo{CommonDir: at.GitDir, Toplevel: dir}
	}
	for root, common := range map[string]string{worktree: store, other: store, foreign: foreign + "/.git"} {
		relative, err := filepath.Rel(root, dir)
		if err != nil || !filepath.IsLocal(relative) {
			continue
		}
		repo := gitshim.Repo{CommonDir: common, Toplevel: root}
		if relative != "." {
			repo.Prefix = relative + "/"
		}
		return repo
	}
	return gitshim.Repo{}
}

// aliases are the fake alias config, ci being found only by a call naming the repository or setting it.
func aliases(at gitshim.RepoAt, name string) (string, bool) {
	switch name {
	case "cm":
		return `commit -m 'two words'`, true
	case "sh":
		return "!git commit", true
	case "ci":
		return "commit", at.GitDir == store || slices.Contains(at.Config, "alias.ci=commit")
	}
	return "", false
}

func TestRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	stage := func(pathspecs ...string) gitshim.Operation {
		return gitshim.Operation{Op: "stage", Pathspecs: pathspecs}
	}
	stageAll := gitshim.Operation{Op: "stage", All: true}
	stageUpdate := gitshim.Operation{Op: "stage", Update: true}
	commit := func(messages ...string) gitshim.Operation {
		return gitshim.Operation{Op: "commit", Messages: messages}
	}
	reset := func(mode, rev string) gitshim.Operation {
		return gitshim.Operation{Op: "reset", Mode: mode, Rev: rev}
	}

	quiet := func(operation gitshim.Operation) gitshim.Operation {
		operation.Quiet = true
		return operation
	}
	pathspecVariable := func(name, value string) func(*gitshim.Env) {
		return func(env *gitshim.Env) { env.PathspecVariables = map[string]string{name: value} }
	}

	in := func(dir string) func(*gitshim.Env) {
		return func(env *gitshim.Env) { env.Cwd = dir }
	}
	hookAdd := func(dir string) func(*gitshim.Env) {
		return func(env *gitshim.Env) {
			env.Cwd = dir
			env.Location = map[string]string{"GIT_DIR": adminDir, "GIT_INDEX_FILE": adminDir + "/index"}
		}
	}

	tests := []struct {
		name string
		argv string
		env  func(*gitshim.Env)
		// want are a forwarded call's operations, and refusal the fragments of a refused one; neither means pass.
		want    []gitshim.Operation
		refusal []string
		// unrouted fails the row when any lookup is called.
		unrouted bool
	}{
		{name: "AddPaths", argv: "add a.go b/c.go", want: []gitshim.Operation{stage("a.go", "b/c.go")}},
		{name: "AddAll", argv: "add -A", want: []gitshim.Operation{stageAll}},
		{name: "AddAllOfPath", argv: "add -A dir", want: []gitshim.Operation{stage("dir")}},
		{name: "AddUpdate", argv: "add -u", want: []gitshim.Operation{stageUpdate}},
		{name: "AddNothing", argv: "add"},
		{name: "Commit", argv: "commit -m one", want: []gitshim.Operation{commit("one")}},
		{name: "CommitMessages", argv: "commit -mone --message=two -q", want: []gitshim.Operation{quiet(commit("one", "two"))}},
		{name: "CommitFile", argv: "commit -F msg", want: []gitshim.Operation{{Op: "commit", MessageFile: "msg"}}},
		{name: "CommitStdin", argv: "commit -F -", want: []gitshim.Operation{{Op: "commit", MessageFile: "-"}}},
		{name: "CommitAllMessage", argv: "commit -am x", want: []gitshim.Operation{stageUpdate, commit("x")}},
		{name: "CommitQuietMessage", argv: "commit -qm x", want: []gitshim.Operation{quiet(commit("x"))}},
		{name: "CommitQuietAllMessage", argv: "commit -qam x", want: []gitshim.Operation{stageUpdate, quiet(commit("x"))}},
		{
			name: "CommitAllowEmptyNoVerify", argv: "commit --allow-empty --no-verify -m x",
			want: []gitshim.Operation{{Op: "commit", Messages: []string{"x"}, AllowEmpty: true, NoVerify: true}},
		},
		{name: "ResetSoft", argv: "reset --soft HEAD~1", want: []gitshim.Operation{reset("soft", "HEAD~1")}},
		{name: "ResetMixed", argv: "reset --mixed", want: []gitshim.Operation{reset("mixed", "HEAD")}},
		{name: "ResetHard", argv: "reset --hard -q", want: []gitshim.Operation{quiet(reset("hard", "HEAD"))}},
		{name: "ResetNoMode", argv: "reset HEAD~1", want: []gitshim.Operation{reset("mixed", "HEAD~1")}},
		{name: "ResetHardTrailingDashes", argv: "reset --hard HEAD~1 --", want: []gitshim.Operation{reset("hard", "HEAD~1")}},
		{name: "ResetTrailingDashes", argv: "reset HEAD~1 --", want: []gitshim.Operation{reset("mixed", "HEAD~1")}},
		{name: "ResetPath", argv: "reset a.go"},
		{name: "ResetCommitPath", argv: "reset HEAD~1 -- a.go"},
		{name: "PathsFromSubdirectory", argv: "add a.go ../b.go /hub/task/c.go", env: in(worktree + "/sub"),
			want: []gitshim.Operation{stage("sub/a.go", "b.go", "c.go")}},
		{name: "DashCIntoStore", argv: "-C task -C sub add a.go", env: in("/hub"), want: []gitshim.Operation{stage("sub/a.go")}},
		{name: "DashCOutOfStore", argv: "-C " + foreign + " commit -m x"},
		{name: "SymlinkIntoOtherCheckout", argv: "-C link commit -m x", refusal: []string{other, "outside the session's worktree"}},
		{name: "Alias", argv: "cm", want: []gitshim.Operation{commit("two words")}},
		{name: "ShellAlias", argv: "sh"},
		{name: "ExternalCommand", argv: "lfs pull"},
		{name: "ForeignRepository", argv: "commit -m x", env: in(foreign)},
		{name: "NoCommonDir", argv: "update-ref HEAD abc", env: in("/tmp")},
		{name: "NoCodeStore", argv: "ci -m x", env: func(env *gitshim.Env) { env.CodeStore = "" }, unrouted: true},
		{name: "BuiltinOutsideTable", argv: "status", unrouted: true},
		{name: "Version", argv: "--version", unrouted: true},
		{
			name: "GitDirCommit", argv: "--git-dir=" + store + " commit -m x", env: in("/tmp"),
			refusal: []string{"--git-dir"},
		},
		{
			name: "GitDirResetSoft", argv: "--git-dir=" + store + " reset --soft HEAD~1", env: in("/tmp"),
			refusal: []string{"--git-dir"},
		},
		{
			name: "GitDirResetNoMode", argv: "--git-dir=" + store + " reset HEAD~1", env: in("/tmp"),
			refusal: []string{"--git-dir"},
		},
		{name: "GitDirAlias", argv: "--git-dir=" + store + " ci -m x", env: in("/tmp"), refusal: []string{"--git-dir"}},
		{name: "ConfigAlias", argv: "-c alias.ci=commit ci -m x", refusal: []string{"with -c"}},
		{name: "Config", argv: "-c user.name=x commit -m x", refusal: []string{"with -c"}},
		{name: "ConfigEnv", argv: "--config-env=k=V commit -m x", refusal: []string{"--config-env"}},
		{name: "NeutralOption", argv: "--no-optional-locks commit -m x", want: []gitshim.Operation{commit("x")}},
		{
			name: "LocationVariable", argv: "commit -m x", refusal: []string{"GIT_INDEX_FILE", "unset"},
			env: func(env *gitshim.Env) { env.Location = map[string]string{"GIT_INDEX_FILE": ""} },
		},
		{name: "HookAdd", argv: "add a.go", env: hookAdd(worktree + "/sub"), want: []gitshim.Operation{stage("sub/a.go")}},
		{name: "HookAddOutside", argv: "add a.go", env: hookAdd(foreign), refusal: []string{"outside the session's worktree"}},
		{name: "BranchList", argv: "branch -avv"},
		{name: "BranchDelete", argv: "branch -D x", refusal: []string{"branch -D", "host shell"}},
		{name: "TagDelete", argv: "tag -d v1", refusal: []string{"tag -d", "host shell"}},
		{name: "Stash", argv: "stash", refusal: []string{"stash", "commit the changes", "--no-verify"}},
		{name: "UpdateRef", argv: "update-ref HEAD abc", refusal: []string{"update-ref", "host shell"}},
		{name: "Merge", argv: "merge x", refusal: []string{"lym fabric merge-in"}},
		{name: "RevertNoCommit", argv: "revert --no-commit HEAD", refusal: []string{"revert", "git restore --source=<commit>~"}},
		{name: "RestoreFromACommit", argv: "restore --source=HEAD~ -- a.go"},
		{name: "Push", argv: "push", refusal: []string{"push", "lym's run"}},
		{name: "HashObjectWrite", argv: "hash-object -w a.go", refusal: []string{"hash-object -w", "host shell"}},
		{name: "ApplyIndex", argv: "apply --index p", refusal: []string{"apply --index", "git add"}},
		{name: "Amend", argv: "commit --amend -m x", refusal: []string{"--amend", "new commit"}},
		{name: "CommitPaths", argv: "commit -m x a.go", refusal: []string{"git add the paths"}},
		{name: "CommitNoMessage", argv: "commit", refusal: []string{"-m or -F"}},
		{name: "AddForce", argv: "add -f a.go", refusal: []string{"add -f", "never force-adds"}},
		{name: "PathspecMagic", argv: "add :/a.go", refusal: []string{":/a.go", "plainly"}},
		{
			name: "PathspecVariable", argv: "add a.go", env: pathspecVariable("GIT_LITERAL_PATHSPECS", "1"),
			refusal: []string{"GIT_LITERAL_PATHSPECS", "unset"},
		},
		{
			name: "PathspecVariableOff", argv: "add a.go", env: pathspecVariable("GIT_GLOB_PATHSPECS", "0"),
			want: []gitshim.Operation{stage("a.go")},
		},
		{name: "Stage", argv: "stage a.go", want: []gitshim.Operation{stage("a.go")}},
		{name: "CheckoutTrack", argv: "checkout -t origin/x", refusal: []string{"checkout -t", "host shell"}},
		{name: "SwitchTrack", argv: "switch --track origin/x", refusal: []string{"switch --track", "host shell"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := gitshim.Env{Cwd: worktree, CodeStore: store, Worktree: worktree, AdminDir: adminDir}
			if tt.env != nil {
				tt.env(&env)
			}
			called := func(lookup string) {
				if tt.unrouted {
					t.Errorf("Read(%q) called %s; want no lookup", tt.argv, lookup)
				}
			}
			look := gitshim.Lookups{
				Alias: func(at gitshim.RepoAt, name string) (string, bool, error) {
					called("Alias")
					expansion, found := aliases(at, name)
					return expansion, found, nil
				},
				Repo: func(at gitshim.RepoAt) (gitshim.Repo, error) {
					called("Repo")
					return repoOf(at), nil
				},
				IsCommit: func(at gitshim.RepoAt, rev string) bool {
					called("IsCommit")
					return rev == "HEAD~1" && repoOf(at).CommonDir == store
				},
				RealPath: realPath,
			}

			got, err := gitshim.Read(strings.Fields(tt.argv), env, look)
			if err != nil {
				t.Fatalf("Read(%q) error = %v", tt.argv, err)
			}
			wantKind := gitshim.Pass
			switch {
			case tt.want != nil:
				wantKind = gitshim.Forward
			case tt.refusal != nil:
				wantKind = gitshim.Refuse
			}
			if got.Kind != wantKind {
				t.Fatalf("Read(%q) = %s %q; want %s", tt.argv, got.Kind, got.Refusal, wantKind)
			}
			if !reflect.DeepEqual(got.Operations, tt.want) {
				t.Errorf("Read(%q) operations = %+v; want %+v", tt.argv, got.Operations, tt.want)
			}
			for _, fragment := range tt.refusal {
				if !strings.Contains(got.Refusal, fragment) {
					t.Errorf("Read(%q) refusal = %q; want it to hold %q", tt.argv, got.Refusal, fragment)
				}
			}
		})
	}
}
