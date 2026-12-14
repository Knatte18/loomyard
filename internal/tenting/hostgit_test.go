// hostgit_test.go covers the confinement of a host git child and the shipped policy it runs under.

package tenting_test

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestInCodeStore is not parallel, nor are its rows: they set environment variables.
func TestInCodeStore(t *testing.T) {
	tiergate.Require(t, 0)
	// A linked worktree of one repository and a separate sandbox repository, both written by hand.
	root := t.TempDir()
	worktree := filepath.Join(root, "linked")
	store := filepath.Join(root, "main", ".git")
	adminDir := filepath.Join(store, "worktrees", "linked")
	sandbox := filepath.Join(root, "sandbox")
	for _, dir := range []string{worktree, adminDir, filepath.Join(sandbox, ".git")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(worktree, ".git"):        "gitdir: " + adminDir + "\n",
		filepath.Join(adminDir, "commondir"):   "../..\n",
		filepath.Join(adminDir, "HEAD"):        "ref: refs/heads/linked\n",
		filepath.Join(sandbox, ".git", "HEAD"): "ref: refs/heads/main\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name   string
		tented string
		store  string
		dir    string
		want   bool
	}{
		{"OutsideATent", "", store, worktree, false},
		{"ALinkedWorktreeOfTheNamedStore", "1", store, worktree, true},
		{"ASandboxRepositoryOfAnotherStore", "1", store, sandbox, false},
		{"AnUnsetStore", "1", "", worktree, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tenting.InsideEnv, tt.tented)
			t.Setenv(tenting.CodeStoreEnv, tt.store)
			if got := tenting.InCodeStore(tt.dir); got != tt.want {
				t.Errorf("InCodeStore(%s) = %v; want %v", tt.dir, got, tt.want)
			}
		})
	}
}

func TestForHostGit(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// A linked worktree written by hand: its .git file, the admin dir it names and the common dir that dir names.
	root := t.TempDir()
	worktree := filepath.Join(root, "linked")
	commonDir := filepath.Join(root, "main", ".git")
	adminDir := filepath.Join(commonDir, "worktrees", "linked")
	stageDir := filepath.Join(root, "stage")
	configDir := filepath.Join(root, "config")
	for _, dir := range []string{worktree, adminDir, stageDir, configDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range map[string]string{
		filepath.Join(worktree, ".git"):                  "gitdir: " + adminDir + "\n",
		filepath.Join(adminDir, "commondir"):             "../..\n",
		filepath.Join(adminDir, "HEAD"):                  "ref: refs/heads/linked\n",
		filepath.Join(configDir, tenting.GrantsFileName): "grants: {}\n",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("FillsThePlaceholdersAndWrapsAStartUnderThem", func(t *testing.T) {
		t.Parallel()
		confinement, err := tenting.ForHostGit("/opt/bin/lym", configDir, worktree, stageDir)
		if err != nil {
			t.Fatalf("ForHostGit() = %v; want nil", err)
		}
		want := tenting.Confinement{
			Tenter:    "/opt/bin/lym",
			ConfigDir: configDir,
			Values:    map[string]string{"worktree": worktree, "git_dir": adminDir, "git_common_dir": commonDir, "stage_dir": stageDir},
		}
		if !reflect.DeepEqual(confinement, want) {
			t.Errorf("ForHostGit() = %+v; want %+v", confinement, want)
		}

		program, args, env := confinement.Wrap("git", []string{"add"})

		wantArgs := []string{"tenter", "run",
			"--set", "git_common_dir=" + commonDir, "--set", "git_dir=" + adminDir,
			"--set", "stage_dir=" + stageDir, "--set", "worktree=" + worktree,
			"--", "git", "add"}
		wantEnv := []string{"TENTER_CONFIG_DIR=" + configDir}
		if program != "/opt/bin/lym" || !slices.Equal(args, wantArgs) || !slices.Equal(env, wantEnv) {
			t.Errorf("Wrap(git add) = %q, %q, %q; want %q, %q, %q", program, args, env, "/opt/bin/lym", wantArgs, wantEnv)
		}
	})

	t.Run("RefusesAConfigDirWithoutThePolicy", func(t *testing.T) {
		t.Parallel()
		empty := t.TempDir()

		_, err := tenting.ForHostGit("/opt/bin/lym", empty, worktree, stageDir)

		approve := "TENTER_CONFIG_DIR=" + empty + " lym tenter approve"
		if err == nil || !strings.Contains(err.Error(), "hostgitpolicy/grants.yaml") || !strings.Contains(err.Error(), approve) {
			t.Errorf("ForHostGit(no grants file) = %v; want a refusal naming hostgitpolicy/grants.yaml and %q", err, approve)
		}
	})

	t.Run("ShippedPolicyDeclaresThePlaceholdersTheStartFills", func(t *testing.T) {
		t.Parallel()
		policy := parsePolicyFile(t, filepath.Join("hostgitpolicy", tenting.GrantsFileName))

		if err := tenter.CheckEnv(policy.Env); err != nil {
			t.Errorf("CheckEnv() = %v; want nil", err)
		}
		if err := tenter.CheckNetwork(policy.Network, policy.Placeholders); err != nil {
			t.Errorf("CheckNetwork() = %v; want nil", err)
		}
		got := slices.Sorted(maps.Keys(policy.Placeholders))
		if want := []string{"git_common_dir", "git_dir", "stage_dir", "worktree"}; !slices.Equal(got, want) {
			t.Errorf("placeholders = %q; want %q", got, want)
		}
	})
}
