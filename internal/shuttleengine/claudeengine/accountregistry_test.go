// accountregistry_test.go tests the machine-wide registry of Claude account numbers:
// its one-time seed from the account directories present, register with the shared entries it links, and unregister.

package claudeengine

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClaude_AccountRegistry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("a link to a file needs elevated privileges on Windows")
	}

	makeDirs := func(t testing.TB, home string, names ...string) {
		t.Helper()
		for _, name := range names {
			if err := os.MkdirAll(filepath.Join(home, name), 0o755); err != nil {
				t.Fatalf("create the directory %s: %v", name, err)
			}
		}
	}
	makeFiles := func(t testing.TB, home string, names ...string) {
		t.Helper()
		for _, name := range names {
			writeClaudeLayer(t, filepath.Join(home, name), "{}")
		}
	}

	tests := []struct {
		name string
		// setup builds the home directory and may preset the registry.
		setup func(t testing.TB, home string, engine *Claude)
		// act is the call under test;
		// nil only reads the registry.
		act func(engine *Claude) error
		// wantErr is the text the act's error holds;
		// empty means it succeeds.
		wantErr string
		// wantNumbers is the registered numbers afterwards.
		wantNumbers []int
		// account is the number whose directory is inspected;
		// 0 inspects none.
		account int
		// wantEntries lists, sorted, the names the account directory holds.
		wantEntries []string
		// wantLinks maps an entry of the account directory to the target it links to, relative to the home directory.
		wantLinks map[string]string
		// wantRegulars lists the entries of the account directory that must be regular files, not links.
		wantRegulars []string
		// wantMode is the account directory's permission bits;
		// 0 skips the check.
		wantMode os.FileMode
		// wantPlugins are the plugins of the default login and of each account; nil skips the check.
		wantPlugins *shuttleengine.InstalledPlugins
	}{
		{
			name: "RegisterSharesTheDefaultPluginsAndKeepsAnAccountsOwn",
			setup: func(t testing.TB, home string, engine *Claude) {
				writeClaudeLayer(t, filepath.Join(home, ".claude", installedPluginsPath),
					`{"plugins":{"b@m":[{"scope":"user","installPath":"/b"}],"a@m":[{"scope":"user","installPath":"/a"}],"p@m":[{"scope":"project","projectPath":"/repo","installPath":"/p"}]}}`)
				makeDirs(t, home, ".claude-account2/plugins")
				registerNumbers(t, engine, 2)
			},
			act:         func(engine *Claude) error { return engine.RegisterAccount(1) },
			wantNumbers: []int{1, 2},
			wantPlugins: &shuttleengine.InstalledPlugins{Default: []string{"a@m", "b@m"}, ByAccount: map[int][]string{1: {"a@m", "b@m"}, 2: nil}},
		},
		{
			name: "AnAbsentRecordSeedsFromTheAccountDirectoriesPresent",
			setup: func(t testing.TB, home string, _ *Claude) {
				makeDirs(t, home, ".claude", ".claude-account2", ".claude-account10", ".claude-account1", ".claude-accountx", ".claude-account02")
				makeFiles(t, home, ".claude-account5")
			},
			wantNumbers: []int{1, 2, 10},
		},
		{
			name: "AnAccountDirectoryLinkedToTheDefaultDirectoryIsNotSeeded",
			setup: func(t testing.TB, home string, _ *Claude) {
				makeDirs(t, home, ".claude", ".claude-account4")
				if err := os.Symlink(filepath.Join(home, ".claude"), filepath.Join(home, ".claude-account3")); err != nil {
					t.Fatalf("link account 3 to the default directory: %v", err)
				}
			},
			wantNumbers: []int{4},
		},
		{
			name: "APresentEmptyRecordSeedsNothing",
			setup: func(t testing.TB, home string, engine *Claude) {
				makeDirs(t, home, ".claude-account2")
				registerNumbers(t, engine)
			},
		},
		{
			name: "RegisterLinksOnlyTheAbsentSharedEntriesIntoAnExistingDirectory",
			setup: func(t testing.TB, home string, engine *Claude) {
				makeDirs(t, home, ".claude")
				makeFiles(t, home, ".claude/settings.json", ".claude/CLAUDE.md", ".claude-account2/keep.txt", ".claude-account2/CLAUDE.md")
				registerNumbers(t, engine, 1)
			},
			act:          func(engine *Claude) error { return engine.RegisterAccount(2) },
			wantNumbers:  []int{1, 2},
			account:      2,
			wantEntries:  []string{"CLAUDE.md", "keep.txt", "settings.json"},
			wantLinks:    map[string]string{"settings.json": ".claude/settings.json"},
			wantRegulars: []string{"CLAUDE.md", "keep.txt"},
		},
		{
			name: "RegisterRefusesANumberWhoseAccountPathIsNoDirectory",
			setup: func(t testing.TB, home string, engine *Claude) {
				makeFiles(t, home, ".claude-account2")
				registerNumbers(t, engine, 1)
			},
			act:         func(engine *Claude) error { return engine.RegisterAccount(2) },
			wantErr:     "is no directory",
			wantNumbers: []int{1},
		},
		{
			name: "RegisterCreatesAMissingDirectoryAndLinksEverySharedEntry",
			setup: func(t testing.TB, home string, engine *Claude) {
				makeDirs(t, home, ".claude/plugins")
				makeFiles(t, home, ".claude/settings.json", ".claude/CLAUDE.md")
				registerNumbers(t, engine, 1)
			},
			act:         func(engine *Claude) error { return engine.RegisterAccount(3) },
			wantNumbers: []int{1, 3},
			account:     3,
			wantEntries: []string{"CLAUDE.md", "plugins", "settings.json"},
			wantLinks: map[string]string{
				"CLAUDE.md":     ".claude/CLAUDE.md",
				"plugins":       ".claude/plugins",
				"settings.json": ".claude/settings.json",
			},
			wantMode: 0o700,
		},
		{
			name: "RegisterLinksOnlyTheSharedEntriesTheDefaultDirectoryHolds",
			setup: func(t testing.TB, home string, engine *Claude) {
				makeFiles(t, home, ".claude/settings.json", ".claude/other.json")
				registerNumbers(t, engine)
			},
			act:         func(engine *Claude) error { return engine.RegisterAccount(2) },
			wantNumbers: []int{2},
			account:     2,
			wantEntries: []string{"settings.json"},
			wantLinks:   map[string]string{"settings.json": ".claude/settings.json"},
			wantMode:    0o700,
		},
		{
			name: "RegisterRefusesANumberWhoseDirectoryIsTheDefaultDirectory",
			setup: func(t testing.TB, home string, engine *Claude) {
				makeDirs(t, home, ".claude")
				if err := os.Symlink(filepath.Join(home, ".claude"), filepath.Join(home, ".claude-account2")); err != nil {
					t.Fatalf("link account 2 to the default directory: %v", err)
				}
				registerNumbers(t, engine, 1)
			},
			act:         func(engine *Claude) error { return engine.RegisterAccount(2) },
			wantErr:     "resolves to the default config directory",
			wantNumbers: []int{1},
		},
		{
			name:        "RegisterRefusesANumberBelowOne",
			setup:       func(t testing.TB, home string, engine *Claude) { registerNumbers(t, engine, 1) },
			act:         func(engine *Claude) error { return engine.RegisterAccount(0) },
			wantErr:     "is no account number",
			wantNumbers: []int{1},
		},
		{
			name: "UnregisterRemovesTheNumberAndLeavesItsDirectory",
			setup: func(t testing.TB, home string, engine *Claude) {
				makeFiles(t, home, ".claude-account2/keep.txt")
				registerNumbers(t, engine, 1, 2)
			},
			act:         func(engine *Claude) error { return engine.UnregisterAccount(2) },
			wantNumbers: []int{1},
			account:     2,
			wantEntries: []string{"keep.txt"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			engine := New()
			engine.home = home
			engine.stateDir = t.TempDir()
			tt.setup(t, home, engine)

			if tt.act != nil {
				err := tt.act(engine)
				if (err != nil) != (tt.wantErr != "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
					t.Fatalf("the call error = %v; want one holding %q", err, tt.wantErr)
				}
			}
			numbers, err := engine.registeredNumbers()
			if err != nil || !slices.Equal(numbers, tt.wantNumbers) {
				t.Errorf("registeredNumbers() = %v, %v; want %v", numbers, err, tt.wantNumbers)
			}

			if tt.wantPlugins != nil {
				if plugins, err := engine.InstalledPlugins(); err != nil || !reflect.DeepEqual(plugins, *tt.wantPlugins) {
					t.Errorf("InstalledPlugins() = %+v, %v; want %+v", plugins, err, *tt.wantPlugins)
				}
			}

			if tt.account != 0 {
				dir := numberedConfigDir(home, tt.account)
				entries, err := os.ReadDir(dir)
				if err != nil {
					t.Fatalf("list the directory of account %d: %v", tt.account, err)
				}
				var names []string
				for _, entry := range entries {
					names = append(names, entry.Name())
				}
				if !slices.Equal(names, tt.wantEntries) {
					t.Errorf("account %d's directory holds %v; want %v", tt.account, names, tt.wantEntries)
				}
				for name, target := range tt.wantLinks {
					if got, err := os.Readlink(filepath.Join(dir, name)); err != nil || got != filepath.Join(home, target) {
						t.Errorf("link %s = %q, %v; want %q", name, got, err, filepath.Join(home, target))
					}
				}
				for _, name := range tt.wantRegulars {
					if info, err := os.Lstat(filepath.Join(dir, name)); err != nil || !info.Mode().IsRegular() {
						t.Errorf("entry %s = %v, %v; want a regular file left in place", name, info, err)
					}
				}
				if info, err := os.Stat(dir); tt.wantMode != 0 && (err != nil || info.Mode().Perm() != tt.wantMode) {
					t.Errorf("account %d's directory mode = %v, %v; want %v", tt.account, info, err, tt.wantMode)
				}
			}

			accountDirs, err := filepath.Glob(filepath.Join(home, numberedConfigDirPrefix+"*"))
			if err != nil {
				t.Fatalf("list the account directories: %v", err)
			}
			for _, dir := range accountDirs {
				if err := os.RemoveAll(dir); err != nil {
					t.Fatalf("remove %s: %v", dir, err)
				}
			}
			if again, err := engine.registeredNumbers(); err != nil || !slices.Equal(again, tt.wantNumbers) {
				t.Errorf("registeredNumbers() after the account directories went = %v, %v; want %v from the record", again, err, tt.wantNumbers)
			}
		})
	}
}
