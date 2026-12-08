// grants_test.go covers the area's grant list: its load and check, and what a grant makes of the area.

package areaengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// loadGrants writes body as a grant list file under a new temp directory and loads it.
func loadGrants(t *testing.T, body string) (map[string]areaengine.Grant, error) {
	t.Helper()
	path := areaengine.GrantsFilePath(t.TempDir(), "lym-hub-0123abcd")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return areaengine.LoadGrants(path)
}

// loadHubConfig writes body as the area config of a board under a new temp directory and loads it.
func loadHubConfig(t *testing.T, body string) (areaengine.Config, error) {
	t.Helper()
	board := t.TempDir()
	path := configengine.ConfigFile(board, areaengine.ConfigModule)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return areaengine.LoadConfig(configengine.Dirs{Board: board})
}

func TestGrants(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("AFileGrantAddsToTheDefaults", func(t *testing.T) {
		t.Parallel()
		grants, err := loadGrants(t, "grants:\n  extra:\n    kind: path\n    path: /srv/extra\n    access: [read]\n")
		if err != nil {
			t.Fatalf("LoadGrants() error = %v; want nil", err)
		}
		want := areaengine.Grant{Kind: areaengine.GrantKindPath, Path: "/srv/extra", Access: []string{"read"}}
		if diff := cmp.Diff(want, grants["extra"]); diff != "" {
			t.Errorf("LoadGrants() grant extra mismatch (-want +got):\n%s", diff)
		}
		for _, name := range []string{"dev-tty", "ssh-config", "ssh-public-keys", "machine-id", "creel-approved-hubs", "shell-rc", "path-from-exec", "lym-variables", "claude-state-home"} {
			if _, found := grants[name]; !found {
				t.Errorf("LoadGrants() holds no default grant %s beside the file's own", name)
			}
		}
	})

	t.Run("AnAbsentFileHoldsTheDefaults", func(t *testing.T) {
		t.Parallel()
		grants, err := areaengine.LoadGrants(filepath.Join(t.TempDir(), "absent.grants.yaml"))
		if err != nil {
			t.Fatalf("LoadGrants() error = %v; want nil", err)
		}
		want := areaengine.Grant{Kind: areaengine.GrantKindPath, Path: "/dev/tty", Access: []string{"read", "write", "ioctl"}}
		if diff := cmp.Diff(want, grants["dev-tty"]); diff != "" {
			t.Errorf("LoadGrants() grant dev-tty mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("TheAreaConfigHoldsNoGrantList", func(t *testing.T) {
		t.Parallel()
		cfg, err := loadHubConfig(t, "enabled: true\ngrants:\n  extra:\n    kind: path\n    path: /srv/extra\n    access: [read]\n")
		if err != nil || !cfg.Enabled {
			t.Errorf("LoadConfig() = %+v, %v; want the switch on and the retired grant list read by no one", cfg, err)
		}
	})

	t.Run("TheAreaWriteDirsAreTheWriteGrantsInTheAreaDirectory", func(t *testing.T) {
		t.Parallel()
		grants, err := loadGrants(t, "grants:\n"+
			"  area-logs:\n    kind: path\n    path: '{area}/logs/*.log'\n    access: [write]\n"+
			"  area-notes:\n    kind: path\n    path: '{area}/notes'\n    access: [read]\n"+
			"  outside:\n    kind: path\n    path: /srv/out\n    access: [write]\n")
		if err != nil {
			t.Fatalf("LoadGrants() error = %v; want nil", err)
		}
		want := []string{"/h/.lym/area/claude-state"}
		if diff := cmp.Diff(want, areaengine.AreaWriteDirs(grants, "/h/.lym/area")); diff != "" {
			t.Errorf("AreaWriteDirs() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("AFileTheLoadRefusesNamesItsFault", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name string
			body string
			want string
		}{
			{"UnknownKind", "grants:\n  bad:\n    kind: socket\n", "grant bad"},
			{"PathWithNoAccess", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n", "grant bad"},
			{"UnknownAccess", "grants:\n  bad:\n    kind: path\n    path: /srv/x\n    access: [own]\n", "grant bad"},
			{"RelativePath", "grants:\n  bad:\n    kind: path\n    path: srv/x\n    access: [read]\n", "grant bad"},
			{"UnknownPlaceholder", "grants:\n  bad:\n    kind: path\n    path: '{hub}/x'\n    access: [read]\n", "grant bad"},
			{"ShellRCWithRelativeHistory", "grants:\n  bad:\n    kind: shell_rc\n    history: history\n", "grant bad"},
			{"KeptVariableOutsideLym", "grants:\n  bad:\n    kind: env_keep\n    names: [GH_TOKEN]\n", "grant bad"},
			{"UnknownTopLevelKey", "enabled: true\n", "not valid"},
			{"UnknownGrantKey", "grants:\n  bad:\n    kind: path\n    mode: 0644\n", "not valid"},
			{"TwoDocuments", "grants: {}\n---\ngrants: {}\n", "more than one YAML document"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				_, err := loadGrants(t, tt.body)
				if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "way forward") {
					t.Errorf("LoadGrants() error = %v; want one naming %q and the way forward", err, tt.want)
				}
			})
		}
	})

	t.Run("ExpandGrantPath", func(t *testing.T) {
		t.Parallel()
		places := areaengine.GrantPlaces{Home: "/home/u", AreaDir: "/h/.lym/area", LymConfig: "/home/u/.config/lym", CreelRoot: "/tmp/lym-1000/creel"}
		tests := []struct {
			path    string
			want    string
			wantErr bool
		}{
			{"/dev/tty", "/dev/tty", false},
			{"~/.ssh/config", "/home/u/.ssh/config", false},
			{"~", "/home/u", false},
			{"{area}/shell/history", "/h/.lym/area/shell/history", false},
			{"{lym_config}/machine.json", "/home/u/.config/lym/machine.json", false},
			{"{creel_root}", "/tmp/lym-1000/creel", false},
			{"~u/.ssh", "", true},
			{"{area}x/y", "", true},
			{"", "", true},
		}
		for _, tt := range tests {
			got, err := areaengine.ExpandGrantPath(tt.path, places)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("ExpandGrantPath(%q) = %q, %v; want %q and an error %v", tt.path, got, err, tt.want, tt.wantErr)
			}
		}
	})

	t.Run("AreaPathKeepsTheHostsExecutableDirectories", func(t *testing.T) {
		t.Parallel()
		host := "/usr/local/bin:/usr/bin:/home/u/go/bin:/home/u/.local/bin:relative:/usr/bin/"
		got := areaengine.AreaPath(host, []string{"/usr", "/home/u/.local/bin/claude"})
		if want := "/usr/local/bin:/usr/bin:/home/u/.local/bin"; got != want {
			t.Errorf("AreaPath(%q) = %q; want %q", host, got, want)
		}
	})

	t.Run("ShellRCSetsThePromptHistoryAndPath", func(t *testing.T) {
		t.Parallel()
		got := areaengine.ShellRC(`(area) \u:\w\$ `, "/h/.lym/area/shell/history", "/usr/bin:/opt/it's")
		want := "# The rc file of a shell inside this hub's closed area; the area's start writes it again.\n" +
			`PS1='(area) \u:\w\$ '` + "\n" +
			"HISTFILE='/h/.lym/area/shell/history'\n" +
			`PATH='/usr/bin:/opt/it'\''s'` + "\nexport PATH\n"
		if got != want {
			t.Errorf("ShellRC() = %q; want %q", got, want)
		}
	})

	t.Run("KeptNamesJoinEveryEnvKeepGrant", func(t *testing.T) {
		t.Parallel()
		grants := map[string]areaengine.Grant{
			"a": {Kind: areaengine.GrantKindEnvKeep, Names: []string{"LYM_TRACE", "LYM_LOG_LEVEL"}},
			"b": {Kind: areaengine.GrantKindEnvKeep, Names: []string{"LYM_REED_CLAUDE", "LYM_TRACE"}},
			"c": {Kind: areaengine.GrantKindPath, Path: "/srv", Access: []string{"read"}},
		}
		want := []string{"LYM_LOG_LEVEL", "LYM_REED_CLAUDE", "LYM_TRACE"}
		if diff := cmp.Diff(want, areaengine.KeptNames(grants)); diff != "" {
			t.Errorf("KeptNames() mismatch (-want +got):\n%s", diff)
		}
	})
}
