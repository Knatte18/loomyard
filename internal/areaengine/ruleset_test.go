// ruleset_test.go covers the rules an area's launcher and attach client hand tenter.

package areaengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/tenter/tenter"
	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRuleset(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The Landlock rights each rule takes, as the kernel header numbers them.
	const (
		read     = 1<<2 | 1<<3
		readFile = 1 << 2
		execFile = 1<<0 | 1<<2
		// writeExec is every right of Landlock ABI 9 but connecting.
		writeExec = 1<<16 - 1
		// writeDir is every right of Landlock ABI 9 but connecting and executing.
		writeDir = 1<<16 - 2
		// deviceFile is what a write and ioctl grant leaves on a single file: write, read, truncate and ioctl.
		deviceFile = 1<<1 | 1<<2 | 1<<14 | 1<<15
		connect    = 1 << 16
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
		{"/s/reed-identity", read, "derived", true},
		{"/usr/share", read, "file", true},
		{"/usr/bin/tmux", execFile, "file", false},
		{"/home/u/Code/hub", writeExec, "derived", true},
		{"/tmp/lyma-1000-0123abcd", writeExec, "derived", true},
		{"/home/u/Code/hub/state/area/gocache", writeExec, "derived", true},
		{"/home/u/Code/hub/state/area/gomodcache", writeExec, "derived", true},
		{"/s/claude-accounts", writeExec, "derived", true},
		{"/srv/scratch", writeExec, "file", true},
		{"/tmp/lym-1000/creel/lym-hub-0123abcd", writeDir, "derived", true},
		{"/dev/null", deviceFile, "derived", false},
		{"/dev/pts", writeDir, "derived", true},
		{"/dev/ptmx", deviceFile, "derived", false},
		{"/s/area/lym-hub-0123abcd/supervisor.sock", connect, "derived", false},
		{"/run/user/1000/gcr/ssh", connect, "derived", false},
		{"/run/area.sock", connect, "file", false},
		{"/run/dir", connect, "file", true},
		{"/dev/tty", deviceFile, "grant", false},
		{"/home/u/.gitconfig", readFile, "grant", false},
		{"/tmp/lym-1000/creel", connect, "grant", true},
	}
	var want []tenter.Rule
	for _, row := range rows {
		want = append(want, tenter.Rule{Path: row.path, Access: row.access, Source: row.source, Dir: row.dir})
	}

	got := areaengine.Ruleset(geometryOfHub(), file)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Ruleset() mismatch (-want +got):\n%s", diff)
	}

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

	t.Run("AnAttachClientAddsConnectOnTheTmuxSocketDirectory", func(t *testing.T) {
		t.Parallel()
		hubRules := []tenter.Rule{{Path: "/proc", Access: read, Source: "derived", Dir: true}}
		wantAttach := []tenter.Rule{
			{Path: "/proc", Access: read, Source: "derived", Dir: true},
			{Path: "/tmp/lyma-1000-0123abcd/tmux-1000", Access: connect, Source: "derived", Dir: true},
		}
		if diff := cmp.Diff(wantAttach, areaengine.AttachRuleset(hubRules, "/tmp/lyma-1000-0123abcd/tmux-1000")); diff != "" {
			t.Errorf("AttachRuleset() mismatch (-want +got):\n%s", diff)
		}
		if len(hubRules) != 1 {
			t.Errorf("AttachRuleset() changed the hub's rules to %v; want them as they were", hubRules)
		}
	})
}
