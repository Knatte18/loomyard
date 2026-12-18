// config_git_test.go checks ListConfig against `git config --list --show-scope` over config files on disk.

package dotgit_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// configLayout is one row's files on disk, for ListConfig and for git alike.
// It holds the directory git runs in, the git directory it names, and where the system and global files lie.
type configLayout struct {
	root, dir, gitDir string
	sources           dotgit.ConfigSources
	env               []string
}

// newConfigLayout places the system file, the XDG global file and the home global file under root, none of them written.
func newConfigLayout(root string) configLayout {
	home, xdg, system := filepath.Join(root, "home"), filepath.Join(root, "xdg"), filepath.Join(root, "system.gitconfig")
	return configLayout{
		root: root,
		sources: dotgit.ConfigSources{
			System: system,
			Global: []string{filepath.Join(xdg, "git", "config"), filepath.Join(home, ".gitconfig")},
			Home:   home,
		},
		env: []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_NOSYSTEM", "GIT_CONFIG_SYSTEM=" + system, "HOME=" + home, "XDG_CONFIG_HOME=" + xdg},
	}
}

// appendConfig appends content to the file at path, creating it and its directory first.
func appendConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

// includeIf renders an includeIf section that includes a file setting cond.<name>, and writes that file under root.
func includeIf(t *testing.T, root, condition, name string) string {
	t.Helper()
	included := filepath.Join(root, "inc", name+".inc")
	appendConfig(t, included, "[cond]\n\t"+name+" = yes\n")
	return "[includeIf \"" + condition + "\"]\n\tpath = " + included + "\n"
}

// gitConfigListing lists the config git sees in the layout's directory, as entries with no file.
func gitConfigListing(t *testing.T, layout configLayout) []dotgit.ConfigEntry {
	t.Helper()
	var args []string
	if layout.gitDir != "" {
		args = append(args, "--git-dir="+layout.gitDir)
	}
	out, code := gitkit.GitWithEnv(t, layout.dir, layout.env, append(args, "config", "--list", "--show-scope", "-z")...)
	if code != 0 {
		t.Fatalf("git config --list in %s: exit %d", layout.dir, code)
	}
	fields := strings.Split(out, "\x00")
	var entries []dotgit.ConfigEntry
	for i := 0; i+1 < len(fields); i += 2 {
		key, value, hasValue := strings.Cut(fields[i+1], "\n")
		entries = append(entries, dotgit.ConfigEntry{Scope: fields[i], Key: key, Value: value, HasValue: hasValue})
	}
	return entries
}

// TestListConfig_MatchesGit lists the config of each layout in process and compares it with git's own listing.
// The rows cover the file syntax, includes, the gitdir and onbranch conditions and a linked worktree's own config.
// They also cover a bare repository found from inside it or named by its git directory, and a directory in no repository.
// present and absent name keys an included file sets, so each row pins which includes took effect.
// A row with refused set holds a construct only git answers, and its read must fail with ErrConfigUnsupported.
func TestListConfig_MatchesGit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	initRepository := func(t *testing.T, layout *configLayout, name string) string {
		t.Helper()
		gitkit.Git(t, layout.root, "init", "-q", name)
		layout.dir = filepath.Join(layout.root, name)
		return filepath.Join(layout.dir, ".git", "config")
	}
	initBare := func(t *testing.T, layout *configLayout) string {
		t.Helper()
		gitkit.Git(t, layout.root, "init", "-q", "--bare", "bare.git")
		bare := filepath.Join(layout.root, "bare.git")
		appendConfig(t, filepath.Join(bare, "config"), "[bare]\n\tkey = yes\n")
		return bare
	}
	tests := []struct {
		name            string
		build           func(t *testing.T, layout *configLayout)
		present, absent []string
		refused         bool
	}{
		{
			name: "TheSyntaxOfAFile",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				appendConfig(t, local, "# a comment\n; another\n"+
					"[Section \"Sub \\\"Quoted\\\" \\\\ Sec\"]\n"+
					"\tKey-One = plain  value  # trailing comment\n"+
					"\tquoted = \"  spaced \\\"inner\\\" ; kept \"\n"+
					"\tescapes = tab\\there\\nnewline back\\\\slash\n"+
					"\tcontinued = first \\\nsecond\n"+
					"\tnovalue\n\tempty =\n"+
					"[legacy.SubSection]\n\tMixed = Case\n"+
					"[first] a = 1\n[second]\n\tb = \"x\"y\"z\"\n")
				appendConfig(t, layout.sources.System, "[crlf]\r\n\tkey = value\r\n")
				appendConfig(t, layout.sources.Global[0], "\xef\xbb\xbf[bom]\n\tkey = v\n")
			},
			present: []string{"legacy.subsection.mixed", "first.a", "crlf.key", "bom.key"},
		},
		{
			name: "IncludesInPlace",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				appendConfig(t, layout.sources.Global[1], "[include]\n\tpath = ~/home.inc\n")
				appendConfig(t, filepath.Join(layout.sources.Home, "home.inc"), "[from]\n\thome = yes\n")
				absolute := filepath.Join(layout.root, "abs.inc")
				appendConfig(t, absolute, "[from]\n\tabs = yes\n")
				appendConfig(t, local, "[include]\n\tpath = rel.inc\n\tpath = missing.inc\n\tpath = "+absolute+"\n[after]\n\tkey = yes\n")
				appendConfig(t, filepath.Join(layout.dir, ".git", "rel.inc"), "[from]\n\trel = yes\n[include]\n\tpath = nested/inner.inc\n")
				appendConfig(t, filepath.Join(layout.dir, ".git", "nested", "inner.inc"), "[from]\n\tnested = yes\n")
			},
			present: []string{"from.home", "from.rel", "from.nested", "from.abs", "after.key"},
		},
		{
			name: "GitdirConditions",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "Repo")
				root := layout.root
				appendConfig(t, local, includeIf(t, root, "gitdir:"+root+"/Repo/", "trailing")+
					includeIf(t, root, "gitdir:Repo/.git", "relative")+
					includeIf(t, root, "gitdir:"+root+"/R?po/.git", "question")+
					includeIf(t, root, "gitdir:"+root+"/[P-S]epo/.git", "bracket")+
					includeIf(t, root, "gitdir:"+root+"/[!R]epo/.git", "negated")+
					includeIf(t, root, "gitdir:"+root+"/*/.git", "star")+
					includeIf(t, root, "gitdir:"+root+"/**/.git", "starstar")+
					includeIf(t, root, "gitdir/i:**/REPO/.GIT", "fold")+
					includeIf(t, root, "gitdir:**/REPO/.GIT", "cased")+
					includeIf(t, root, "gitdir:"+root+"/other/", "other")+
					includeIf(t, root, "unknown:anything", "unknown"))
				appendConfig(t, layout.sources.System, includeIf(t, root, "gitdir:./Repo/", "dotslash"))
			},
			present: []string{"cond.trailing", "cond.relative", "cond.question", "cond.bracket", "cond.star", "cond.starstar", "cond.fold", "cond.dotslash"},
			absent:  []string{"cond.negated", "cond.cased", "cond.other", "cond.unknown"},
		},
		{
			name: "OnbranchConditions",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				gitkit.Git(t, layout.dir, "symbolic-ref", "HEAD", "refs/heads/feat/x")
				appendConfig(t, local, includeIf(t, layout.root, "onbranch:main", "main")+
					includeIf(t, layout.root, "onbranch:feat/", "feat")+
					includeIf(t, layout.root, "onbranch:feat/*", "featstar")+
					includeIf(t, layout.root, "onbranch:feat", "bare"))
			},
			present: []string{"cond.feat", "cond.featstar"},
			absent:  []string{"cond.main", "cond.bare"},
		},
		{
			name: "ALinkedWorktreesOwnConfig",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				gitkit.CommitFile(t, layout.dir, "a.txt", "one", "first")
				gitkit.Git(t, layout.dir, "config", "extensions.worktreeConfig", "true")
				gitkit.Git(t, layout.dir, "worktree", "add", "-q", "-b", "linked", filepath.Join(layout.root, "linked"))
				appendConfig(t, filepath.Join(layout.dir, ".git", "worktrees", "linked", "config.worktree"), "[wt]\n\town = yes\n")
				appendConfig(t, local, includeIf(t, layout.root, "gitdir:**/worktrees/linked", "linked"))
				layout.dir = filepath.Join(layout.root, "linked", "sub")
				if err := os.MkdirAll(layout.dir, 0o755); err != nil {
					t.Fatal(err)
				}
			},
			present: []string{"wt.own", "cond.linked"},
		},
		{
			name: "ABareRepositoryFoundFromInside",
			build: func(t *testing.T, layout *configLayout) {
				layout.dir = filepath.Join(initBare(t, layout), "refs")
			},
			present: []string{"bare.key"},
		},
		{
			name: "ABareRepositoryNamedByItsGitDir",
			build: func(t *testing.T, layout *configLayout) {
				layout.dir, layout.gitDir = initBare(t, layout), "."
			},
			present: []string{"bare.key"},
		},
		{
			name: "ADirectoryInNoRepository",
			build: func(t *testing.T, layout *configLayout) {
				layout.dir = filepath.Join(layout.root, "plain")
				if err := os.MkdirAll(layout.dir, 0o755); err != nil {
					t.Fatal(err)
				}
				appendConfig(t, layout.sources.System, "[sys]\n\tkey = yes\n")
				appendConfig(t, layout.sources.Global[0], "[xdg]\n\tkey = yes\n")
				appendConfig(t, layout.sources.Global[1], "[home]\n\tkey = yes\n")
			},
			present: []string{"sys.key", "xdg.key", "home.key"},
		},
		{
			name: "ACeilingStopsTheWalk",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				appendConfig(t, local, "[local]\n\tkey = yes\n")
				ceiling := filepath.Join(layout.dir, "sub")
				layout.dir = filepath.Join(ceiling, "deeper")
				if err := os.MkdirAll(layout.dir, 0o755); err != nil {
					t.Fatal(err)
				}
				layout.sources.Ceilings = []string{ceiling}
				layout.env = append(layout.env, "GIT_CEILING_DIRECTORIES="+ceiling)
			},
			absent: []string{"local.key"},
		},
		{
			name: "AHasconfigConditionIsLeftToGit",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				appendConfig(t, local, includeIf(t, layout.root, "hasconfig:remote.*.url:https://example.org/**", "remote"))
			},
			refused: true,
		},
		{
			name: "ATabBetweenWordsIsLeftToGit",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				appendConfig(t, local, "[words]\n\tkey = one\ttwo\n")
			},
			refused: true,
		},
		{
			name: "AFileGitRefusesIsLeftToGit",
			build: func(t *testing.T, layout *configLayout) {
				local := initRepository(t, layout, "repo")
				appendConfig(t, local, "[broken\n")
			},
			refused: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			layout := newConfigLayout(root)
			tt.build(t, &layout)

			listing, err := dotgit.ListConfig(layout.dir, layout.gitDir, layout.sources)
			if tt.refused {
				if !errors.Is(err, dotgit.ErrConfigUnsupported) {
					t.Fatalf("ListConfig(%s) = %v; want ErrConfigUnsupported", layout.dir, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ListConfig(%s) = %v; want nil", layout.dir, err)
			}
			var got []dotgit.ConfigEntry
			var keys []string
			for _, entry := range listing.Entries {
				got = append(got, dotgit.ConfigEntry{Scope: entry.Scope, Key: entry.Key, Value: entry.Value, HasValue: entry.HasValue})
				keys = append(keys, entry.Key)
			}
			if diff := cmp.Diff(gitConfigListing(t, layout), got); diff != "" {
				t.Errorf("ListConfig(%s) mismatch with git (-git +ListConfig):\n%s", layout.dir, diff)
			}
			for _, key := range tt.present {
				if !slices.Contains(keys, key) {
					t.Errorf("ListConfig(%s) lacks %s; want it", layout.dir, key)
				}
			}
			for _, key := range tt.absent {
				if slices.Contains(keys, key) {
					t.Errorf("ListConfig(%s) holds %s; want it absent", layout.dir, key)
				}
			}
		})
	}
}
