// capadmission_test.go covers which processes a memory cap may move, over a fake proc tree.
// Every proc file is a recording of the host kernel.
// internal/testkit/prockit/testdata/SOURCES.md lists their sources.

package areaengine_test

import (
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/testkit/prockit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCapAdmission covers the processes the supervisor may cap, and the check that refuses each other one.
func TestCapAdmission(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The pids of the recorded parent chain, each the child of the next, and of a service outside it.
	const (
		leaf       = 2156141
		server     = 2155976
		launcher   = 2011960
		supervisor = 2010139
		outsider   = 1020
	)
	const key = "lym-hub-0123abcd"
	stats := map[int]string{
		leaf:       prockit.Recording(t, "stat-chain-cat.txt"),
		server:     prockit.Recording(t, "stat-chain-shell.txt"),
		launcher:   prockit.Recording(t, "stat-chain-claude.txt"),
		supervisor: prockit.Recording(t, "stat-chain-top.txt"),
		outsider:   prockit.Recording(t, "stat-service.txt"),
	}
	filtered := prockit.Recording(t, "status-with-filters.txt")
	noFilter := prockit.Recording(t, "status-no-filter.txt")
	paneScope := prockit.Recording(t, "cgroup-area-pane-scope.txt")
	supervisorScope := prockit.Recording(t, "cgroup-area-supervisor-scope.txt")
	attachScope := prockit.Recording(t, "cgroup-area-attach-scope.txt")
	session := prockit.Recording(t, "cgroup-session-scope.txt")

	tests := []struct {
		name      string
		pid       int
		status    string
		cgroup    string
		serverPID int
		// wantRefusal is a part of the refusal, empty for an admitted process.
		wantRefusal string
	}{
		{"PaneScopeDescendant", leaf, filtered, paneScope, server, ""},
		{"SupervisorScopeProcess", leaf, filtered, supervisorScope, server, ""},
		{"NoFilter", leaf, noFilter, paneScope, server, "carries no seccomp filter"},
		{"OutsideTheSupervisorsTree", outsider, filtered, paneScope, server, "does not descend from the supervisor"},
		{"Launcher", launcher, filtered, supervisorScope, server, "is the area's launcher"},
		{"TmuxServer", server, filtered, supervisorScope, server, "is the area's tmux server"},
		{"SupervisorScopeWithNoKnownServer", leaf, filtered, supervisorScope, 0, "tmux server cannot be told"},
		{"ChildInNoAreaScope", leaf, filtered, session, server, "is no scope of the area"},
		{"AttachScope", leaf, filtered, attachScope, server, "sits in the attach scope"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for pid, stat := range stats {
				prockit.WriteStat(t, root, strconv.Itoa(pid), stat)
			}
			prockit.WriteEntry(t, root, strconv.Itoa(tt.pid), tt.status, tt.cgroup)
			err := areaengine.Proc{Root: root}.CapAdmission(tt.pid, supervisor, launcher, tt.serverPID, key)
			switch {
			case tt.wantRefusal == "" && err != nil:
				t.Errorf("CapAdmission(%d) = %v; want nil", tt.pid, err)
			case tt.wantRefusal != "" && (err == nil || !strings.Contains(err.Error(), tt.wantRefusal)):
				t.Errorf("CapAdmission(%d) = %v; want a refusal holding %q", tt.pid, err, tt.wantRefusal)
			}
		})
	}
}
