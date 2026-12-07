// ruleset_test.go covers the pure ruleset, the write-grant checks and the marketplace checks.

package areaengine_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// geometryOfHub is a fixed geometry for the hub /home/u/Code/hub of a user whose home is /home/u.
func geometryOfHub() areaengine.Geometry {
	return areaengine.Geometry{
		HubRoot:           "/home/u/Code/hub",
		AreaRoot:          "/tmp/lyma-1000-0123abcd",
		GoBuildCache:      "/home/u/Code/hub/state/area/gocache",
		GoModCache:        "/home/u/Code/hub/state/area/gomodcache",
		HostTempRoot:      "/tmp/lym-1000",
		CreelRoot:         "/tmp/lym-1000/creel",
		HubCreelDir:       "/tmp/lym-1000/creel/lym-hub-0123abcd",
		SupervisorSocket:  "/s/area/lym-hub-0123abcd/supervisor.sock",
		HubDir:            "/s/hubs",
		TokenDir:          "/c/lym/area-token-lym-hub-0123abcd",
		SlackDir:          "/s/area/lym-hub-0123abcd/slack",
		ClaudeAccountsDir: "/s/claude-accounts",
		SSHAgentSocket:    "/run/user/1000/gcr/ssh",
		Home:              "/home/u",
		Files:             []string{"/usr/bin/tmux", "/run/area.sock"},
		Grants: []areaengine.PathGrant{
			{Path: "/dev/tty", Access: areaengine.GrantAccess([]string{"read", "write", "ioctl"}), Device: true},
			{Path: "/home/u/.gitconfig", Access: areaengine.GrantAccess([]string{"read"})},
			{Path: "/tmp/lym-1000/creel", Access: areaengine.GrantAccess([]string{"connect"}), Dir: true},
		},
		HostInputs: []string{
			"/usr", "/opt/lym/bin", "/home/u/.claude", "/home/u/.codex", "/home/u/.config", "/home/u/.gitconfig", "/home/u/.local",
			"/tmp/lym-1000", "/tmp/tmux-1000", "/s/hubs", "/s/area", "/c/lym", "/home/u/Code/other",
		},
	}
}

// TestRuleset covers the exact rules of a fixed geometry and area file.
func TestRuleset(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The rights, as the kernel header numbers them.
	const (
		readFile = 1 << 2
		read     = 1<<2 | 1<<3
		writable = 1<<16 - 1
		creelDir = 1<<9 | 1<<5
		devPts   = read | 1<<1 | 1<<15
		devNull  = readFile | 1<<1 | 1<<15
		devPtmx  = 1<<1 | 1<<15
		// A write grant on a file takes every file right but executing: write, read, truncate and ioctl.
		devTTY = 1<<1 | 1<<2 | 1<<14 | 1<<15
	)
	file := areaengine.File{
		Read:      []string{"/usr/share"},
		Write:     []string{"/srv/scratch"},
		Exec:      []string{"/usr/bin/tmux"},
		Connect:   []string{"/run/area.sock", "/run/dir"},
		Shortname: "hub",
	}
	rows := []struct {
		path   string
		access uint64
		source string
		dir    bool
	}{
		{"/proc", read, "derived", true},
		{"/sys", read, "derived", true},
		{"/dev", read, "derived", true},
		{"/run", read, "derived", true},
		{"/s/hubs", read, "derived", true},
		{"/c/lym/area-token-lym-hub-0123abcd", read, "derived", true},
		{"/s/area/lym-hub-0123abcd/slack", read, "derived", true},
		{"/usr/share", read, "file", true},
		{"/usr/bin/tmux", readFile | 1<<0, "file", false},
		{"/home/u/Code/hub", writable, "derived", true},
		{"/tmp/lyma-1000-0123abcd", writable, "derived", true},
		{"/home/u/Code/hub/state/area/gocache", writable, "derived", true},
		{"/home/u/Code/hub/state/area/gomodcache", writable, "derived", true},
		{"/s/claude-accounts", writable, "derived", true},
		{"/srv/scratch", writable, "file", true},
		{"/tmp/lym-1000/creel/lym-hub-0123abcd", creelDir, "derived", true},
		{"/dev/null", devNull, "derived", false},
		{"/dev/pts", devPts, "derived", true},
		{"/dev/ptmx", devPtmx, "derived", false},
		{"/s/area/lym-hub-0123abcd/supervisor.sock", areaengine.AccessResolveUnix, "derived", false},
		{"/run/user/1000/gcr/ssh", areaengine.AccessResolveUnix, "derived", false},
		{"/run/area.sock", areaengine.AccessResolveUnix, "file", false},
		{"/run/dir", areaengine.AccessResolveUnix, "file", true},
		{"/dev/tty", devTTY, "config", false},
		{"/home/u/.gitconfig", readFile, "config", false},
		{"/tmp/lym-1000/creel", areaengine.AccessResolveUnix, "config", true},
	}
	var want []areaengine.Rule
	for _, row := range rows {
		want = append(want, areaengine.Rule{Path: row.path, Access: row.access, Source: row.source, Dir: row.dir})
	}

	got := areaengine.Ruleset(geometryOfHub(), file)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Ruleset() mismatch (-want +got):\n%s", diff)
	}

	t.Run("ContractOf", func(t *testing.T) {
		t.Parallel()
		contract := areaengine.ContractOf(got)

		wantInside := areaengine.InsideContract{
			Read: []string{
				"/proc", "/sys", "/dev", "/run", "/s/hubs", "/c/lym/area-token-lym-hub-0123abcd", "/s/area/lym-hub-0123abcd/slack",
				"/usr/share", "/home/u/.gitconfig",
			},
			Execute: []string{"/usr/bin/tmux"},
			Write: []string{
				"/home/u/Code/hub", "/tmp/lyma-1000-0123abcd", "/home/u/Code/hub/state/area/gocache", "/home/u/Code/hub/state/area/gomodcache",
				"/s/claude-accounts", "/srv/scratch", "/dev/null", "/dev/pts", "/dev/ptmx", "/dev/tty",
			},
			Sockets: []string{"/tmp/lym-1000/creel/lym-hub-0123abcd"},
		}
		if diff := cmp.Diff(wantInside, contract.Inside); diff != "" {
			t.Errorf("ContractOf().Inside mismatch (-want +got):\n%s", diff)
		}
		wantConnect := []string{"/s/area/lym-hub-0123abcd/supervisor.sock", "/run/user/1000/gcr/ssh", "/run/area.sock", "/run/dir", "/tmp/lym-1000/creel"}
		if diff := cmp.Diff(wantConnect, contract.Outside.Connect); diff != "" {
			t.Errorf("ContractOf().Outside.Connect mismatch (-want +got):\n%s", diff)
		}

		t.Run("HostExitsAreEveryVerbOpenInside", func(t *testing.T) {
			t.Parallel()
			listed := map[areaengine.Verb]int{}
			for _, exit := range contract.Outside.HostExits {
				listed[exit.Verb]++
				if exit.Does == "" {
					t.Errorf("ContractOf() host exit %q says nothing of what it does", exit.Verb)
				}
			}
			for _, verb := range areaengine.ServedVerbs {
				want := 1
				// The supervisor refuses an attach scope to every caller with a seccomp filter, so no process inside gets one.
				if verb == areaengine.VerbAttachScope {
					want = 0
				}
				if listed[verb] != want {
					t.Errorf("ContractOf() lists the host exit %q %d times; want %d", verb, listed[verb], want)
				}
			}
			if len(contract.Outside.HostExits) != len(areaengine.ServedVerbs)-1 {
				t.Errorf("ContractOf() lists %d host exits; want every served verb but attach-scope", len(contract.Outside.HostExits))
			}
		})
	})

	t.Run("EmptyHostPathGetsNoRule", func(t *testing.T) {
		t.Parallel()
		geom := geometryOfHub()
		geom.SSHAgentSocket = ""
		for _, rule := range areaengine.Ruleset(geom, file) {
			if rule.Path == "" || strings.HasSuffix(rule.Path, "gcr/ssh") {
				t.Errorf("Ruleset() holds the rule %+v; want none for a path the geometry leaves empty", rule)
			}
		}
	})
}

// TestCheckWrites covers the write grants the start refuses, and the marketplace paths it refuses.
func TestCheckWrites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	gitconfigWrite := areaengine.PathGrant{Path: "/home/u/.gitconfig", Access: areaengine.GrantAccess([]string{"read", "write"})}
	tests := []struct {
		name    string
		hubRoot string
		write   []string
		grants  []areaengine.PathGrant
		wantErr string
	}{
		{"ConfigWriteGrantOnGitconfig", "/home/u/Code/hub", nil, []areaengine.PathGrant{gitconfigWrite}, "/home/u/.gitconfig"},
		{"ConfigWriteGrantOnADeviceUnderDev", "/home/u/Code/hub", nil, nil, ""},
		{"WriteRowOnHome", "/home/u/Code/hub", []string{"/home/u"}, nil, "/home/u"},
		{"WriteRowAboveHome", "/home/u/Code/hub", []string{"/home"}, nil, "/home"},
		{"WriteRowOnDotConfig", "/home/u/Code/hub", []string{"/home/u/.config"}, nil, "/home/u/.config"},
		{"WriteRowOnInstalledLymDirectory", "/home/u/Code/hub", []string{"/opt/lym/bin"}, nil, "/opt/lym/bin"},
		{"WriteRowOnTmp", "/home/u/Code/hub", []string{"/tmp"}, nil, "/tmp"},
		{"WriteRowOnHostTempRoot", "/home/u/Code/hub", []string{"/tmp/lym-1000"}, nil, "/tmp/lym-1000"},
		{"WriteRowOnGitconfig", "/home/u/Code/hub", []string{"/home/u/.gitconfig"}, nil, "/home/u/.gitconfig"},
		{"WriteRowOnLocalBin", "/home/u/Code/hub", []string{"/home/u/.local/bin"}, nil, "/home/u/.local"},
		{"WriteRowUnderDotConfig", "/home/u/Code/hub", []string{"/home/u/.config/autostart"}, nil, "/home/u/.config"},
		{"WriteRowOnAnotherHubRoot", "/home/u/Code/hub", []string{"/home/u/Code/other"}, nil, "/home/u/Code/other"},
		{"WriteRowAboveAnotherHubRoot", "/home/u/Code/hub", []string{"/home/u/Code"}, nil, "/home/u/Code/other"},
		{"HubRootAboveDotConfig", "/home/u", nil, nil, "/home/u"},
		{"HubRootAboveAnotherHubRoot", "/home/u/Code", nil, nil, "/home/u/Code/other"},
		{"NoWriteRowUnderCode", "/home/u/Code/hub", nil, nil, ""},
		{"WriteRowBesideAnInput", "/home/u/Code/hub", []string{"/usrx"}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			geom := geometryOfHub()
			geom.HubRoot = tt.hubRoot
			geom.HostInputs = append(geom.HostInputs, "/dev")
			if tt.grants != nil {
				geom.Grants = tt.grants
			}
			file := areaengine.File{Write: tt.write, Shortname: "hub"}
			err := areaengine.CheckWrites(geom, file)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("CheckWrites() error = %v; want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), "way forward") {
				t.Errorf("CheckWrites() error = %v; want one naming %q and a way forward", err, tt.wantErr)
			}
		})
	}

	t.Run("OwnCreelAndClaudeAccountDirectoriesUnderHostInputsPass", func(t *testing.T) {
		t.Parallel()
		geom := geometryOfHub()
		geom.HostInputs = append(geom.HostInputs, "/s")
		if err := areaengine.CheckWrites(geom, areaengine.File{Shortname: "hub"}); err != nil {
			t.Errorf("CheckWrites() error = %v; want nil, since the hub's own creel directory and the Claude account directory are exempt", err)
		}
	})

	const known = `{
  "local": {"source": {"source": "directory", "path": "/home/u/Code/hub/market"}, "installLocation": "/home/u/Code/hub/market"},
  "cloned": {"source": {"source": "github", "repo": "o/r"}, "installLocation": "/home/u/Code/hub/clone", "lastUpdated": "2026-01-01"},
  "outside": {"source": {"source": "github", "repo": "o/s"}, "installLocation": "/home/u/.claude/plugins/marketplaces/s"}
}`
	marketplaces := []struct {
		name    string
		json    string
		wantErr string
	}{
		{"DirectoryMarketplaceInsideHub", `{"local": {"source": {"source": "directory", "path": "/home/u/Code/hub/market"}}}`, "/home/u/Code/hub/market"},
		{"GithubMarketplaceInstalledInsideHub", `{"cloned": {"source": {"source": "github"}, "installLocation": "/home/u/Code/hub/clone"}}`, "/home/u/Code/hub/clone"},
		{"GithubMarketplaceInstalledOutsideHub", `{"outside": {"source": {"source": "github"}, "installLocation": "/home/u/.claude/plugins/marketplaces/s"}}`, ""},
		{"RecordedFileWithUnknownKeys", known, "/home/u/Code/hub/"},
	}
	for _, tt := range marketplaces {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dirs, err := areaengine.MarketplaceDirs([]byte(tt.json))
			if err != nil {
				t.Fatalf("MarketplaceDirs() error = %v; want nil", err)
			}
			err = areaengine.CheckMarketplaces("/home/u/Code/hub", dirs)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("CheckMarketplaces() error = %v; want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), "way forward") {
				t.Errorf("CheckMarketplaces() error = %v; want one naming %q and a way forward", err, tt.wantErr)
			}
		})
	}

	t.Run("MarketplaceDirsAnswersSortedPaths", func(t *testing.T) {
		t.Parallel()
		got, err := areaengine.MarketplaceDirs([]byte(known))
		want := []string{"/home/u/.claude/plugins/marketplaces/s", "/home/u/Code/hub/clone", "/home/u/Code/hub/market"}
		if err != nil || cmp.Diff(want, got) != "" {
			t.Errorf("MarketplaceDirs() = %v, %v; want %v, nil", got, err, want)
		}
	})
}
