// remoteurl_test.go checks RemoteURL against `git remote get-url` over repositories whose config names remotes.

package gitexec_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestConfiguredRemoteURL_StartsNoGit sets an environment variable the in-process read does not follow.
// RemoteURL then asks git and answers, while ConfiguredRemoteURL refuses with ErrRemoteURLNeedsGit.
// Not parallel: it sets the environment.
func TestConfiguredRemoteURL_StartsNoGit(t *testing.T) {
	tiergate.Require(t, 1)
	root := t.TempDir()
	global := filepath.Join(root, "global.gitconfig")
	if err := os.WriteFile(global, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	repo := filepath.Join(root, "repo")
	gitkit.Git(t, root, "init", "-q", "repo")
	gitkit.Git(t, repo, "remote", "add", "origin", "https://example.org/a.git")
	t.Setenv("GIT_CONFIG_COUNT", "0")

	if got, err := gitexec.ConfiguredRemoteURL(nil, repo, "origin", false); !errors.Is(err, gitexec.ErrRemoteURLNeedsGit) {
		t.Errorf("ConfiguredRemoteURL() = %q, %v; want ErrRemoteURLNeedsGit", got, err)
	}
	if got, err := gitexec.RemoteURL(nil, repo, "origin", false); err != nil || got != "https://example.org/a.git" {
		t.Errorf("RemoteURL() = %q, %v; want https://example.org/a.git", got, err)
	}
}

// TestRemoteURL_MatchesGit asks each row's remote URL and push URL of RemoteURL and of git, and wants the same answer.
// Either both answer the same URL, or both refuse.
// The rows cover a URL and a push URL, insteadOf and pushInsteadOf rewrites, and a remote set outside the repository.
// They cover a remote an included file configures, and the configs RemoteURL leaves to git:
// a remote with no URL and a hasconfig include.
// Not parallel: each row places its global config through GIT_CONFIG_GLOBAL, which RemoteURL and git both read.
func TestRemoteURL_MatchesGit(t *testing.T) {
	tiergate.Require(t, 1)
	tests := []struct {
		name          string
		global, local string
		remote        string
		bare          bool
		want          string
		wantPush      string
	}{
		{
			name:  "AURLServesBoth",
			local: "[remote \"origin\"]\n\turl = https://example.org/a.git\n",
			want:  "https://example.org/a.git", wantPush: "https://example.org/a.git",
		},
		{
			name:  "APushURLServesAPush",
			local: "[remote \"origin\"]\n\turl = https://example.org/a.git\n\tpushurl = https://example.org/p.git\n",
			want:  "https://example.org/a.git", wantPush: "https://example.org/p.git",
		},
		{
			name: "TheLongestInsteadOfRewrites",
			local: "[remote \"origin\"]\n\turl = https://example.org/team/a.git\n" +
				"[url \"ssh://short/\"]\n\tinsteadOf = https://example.org/\n" +
				"[url \"ssh://long/\"]\n\tinsteadOf = https://example.org/team/\n",
			want: "ssh://long/a.git", wantPush: "ssh://long/a.git",
		},
		{
			name: "APushInsteadOfRewritesOnlyThePush",
			local: "[remote \"origin\"]\n\turl = https://example.org/a.git\n" +
				"[url \"ssh://push/\"]\n\tpushInsteadOf = https://example.org/\n",
			want: "https://example.org/a.git", wantPush: "ssh://push/a.git",
		},
		{
			name: "AnExplicitPushURLTakesInsteadOfAndNotPushInsteadOf",
			local: "[remote \"origin\"]\n\turl = https://example.org/a.git\n\tpushurl = https://example.org/p.git\n" +
				"[url \"ssh://fetch/\"]\n\tinsteadOf = https://example.org/\n" +
				"[url \"ssh://push/\"]\n\tpushInsteadOf = https://example.org/\n",
			want: "ssh://fetch/a.git", wantPush: "ssh://fetch/p.git",
		},
		{
			name:   "ARemoteOnlyTheGlobalConfigSetsIsNoRemote",
			global: "[remote \"origin\"]\n\turl = https://example.org/a.git\n",
		},
		{
			name:   "AGlobalURLServesARemoteTheRepositoryConfigures",
			global: "[remote \"origin\"]\n\turl = https://example.org/a.git\n",
			local:  "[remote \"origin\"]\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n",
			want:   "https://example.org/a.git", wantPush: "https://example.org/a.git",
		},
		{
			name:  "AnIncludedFileConfiguresTheRemote",
			local: "[include]\n\tpath = remote.inc\n",
			want:  "https://example.org/inc.git", wantPush: "https://example.org/inc.git",
		},
		{
			name:   "AnUnconfiguredNameIsNoRemote",
			local:  "[remote \"origin\"]\n\turl = https://example.org/a.git\n",
			remote: "upstream",
		},
		{
			name:  "ARemoteWithNoURLIsLeftToGit",
			local: "[remote \"origin\"]\n\tfetch = +refs/heads/*:refs/remotes/origin/*\n",
			want:  "origin", wantPush: "origin",
		},
		{
			name: "AHasconfigIncludeIsLeftToGit",
			local: "[remote \"origin\"]\n\turl = https://example.org/a.git\n" +
				"[includeIf \"hasconfig:remote.*.url:https://example.org/**\"]\n\tpath = rewrite.inc\n",
			want: "ssh://matched/a.git", wantPush: "ssh://matched/a.git",
		},
		{
			name:  "ABareRepositoryNamedByItsGitDir",
			local: "[remote \"origin\"]\n\turl = https://example.org/a.git\n",
			bare:  true,
			want:  "https://example.org/a.git", wantPush: "https://example.org/a.git",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			global := filepath.Join(root, "global.gitconfig")
			if err := os.WriteFile(global, []byte(tt.global), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GIT_CONFIG_GLOBAL", global)
			repo, gitDir, gitDirArgs := filepath.Join(root, "repo"), filepath.Join(root, "repo", ".git"), []string(nil)
			if tt.bare {
				gitkit.Git(t, root, "init", "-q", "--bare", "repo")
				gitDir, gitDirArgs = repo, []string{"--git-dir=."}
			} else {
				gitkit.Git(t, root, "init", "-q", "repo")
			}
			for name, content := range map[string]string{
				"remote.inc":  "[remote \"origin\"]\n\turl = https://example.org/inc.git\n",
				"rewrite.inc": "[url \"ssh://matched/\"]\n\tinsteadOf = https://example.org/\n",
			} {
				if err := os.WriteFile(filepath.Join(gitDir, name), []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			config, err := os.OpenFile(filepath.Join(gitDir, "config"), os.O_APPEND|os.O_WRONLY, 0o644)
			if err != nil {
				t.Fatal(err)
			}
			_, err = config.WriteString(tt.local)
			config.Close()
			if err != nil {
				t.Fatal(err)
			}
			remote := tt.remote
			if remote == "" {
				remote = "origin"
			}

			for _, push := range []bool{false, true} {
				want := tt.want
				args := slices.Concat(gitDirArgs, []string{"remote", "get-url"})
				if push {
					want = tt.wantPush
					args = append(args, "--push")
				}
				out, code := gitkit.GitWithEnv(t, repo, nil, append(args, remote)...)
				gitURL := strings.TrimSpace(out)
				if code != 0 {
					gitURL = ""
				}
				if gitURL != want {
					t.Fatalf("git %s %s = %q, exit %d; want %q", strings.Join(args, " "), remote, gitURL, code, want)
				}
				got, err := gitexec.RemoteURL(gitDirArgs, repo, remote, push)
				if (err != nil) != (want == "") || got != want {
					t.Errorf("RemoteURL(%q, %s, push %t) = %q, %v; want %q as git answers", gitDirArgs, remote, push, got, err, want)
				}
			}
		})
	}
}
