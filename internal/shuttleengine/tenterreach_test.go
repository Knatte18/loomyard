//go:build !windows

// tenterreach_test.go covers the check start's refusal of a tent that reaches a tmux socket or lym's guarded state.

package shuttleengine

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestTentReach pins that a launch, a replayed line and a code run outside every tent pass a socket check.
// Under a policy granting the user's tmux socket directory, or one socket file in it, the start is refused naming it.
// So is a start under a write grant over the strand identity or broker run directory.
// The same starts without such a grant go on, and a code run resolved inside a tent makes no socket check.
func TestTentReach(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		tenter  = "/opt/bin/lym"
		launch  = "launch"
		revival = "revival"
		codeRun = "code run"
	)
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() error = %v", err)
	}
	identityDir := filepath.Join(userStateDir, lymdirs.ReedIdentityDirName)
	brokerDir := filepath.Join(userStateDir, lymdirs.BrokerRunDirName)
	// grantedTmuxDir, grantedSocket and the state directories stand for the paths the fake policy grants.
	const (
		grantedTmuxDir = "tmux directory"
		grantedSocket  = "socket"
	)
	tests := []struct {
		name  string
		start string
		// grants names what the policy lets the start reach or write; empty grants nothing lym guards.
		grants string
		inside bool
		// wantRefused names the path the refusal names; empty wants the start to go on.
		wantRefused string
	}{
		{name: "ALaunchUnderAGrantOnTheTmuxDirectoryIsRefused", start: launch, grants: grantedTmuxDir, wantRefused: grantedTmuxDir},
		{name: "AReplayUnderAGrantOnTheTmuxDirectoryIsRefused", start: revival, grants: grantedTmuxDir, wantRefused: grantedTmuxDir},
		{name: "ACodeRunUnderAGrantOnTheTmuxDirectoryIsRefused", start: codeRun, grants: grantedTmuxDir, wantRefused: grantedTmuxDir},
		{name: "ALaunchWithoutTheGrantStarts", start: launch},
		{name: "AReplayWithoutTheGrantStarts", start: revival},
		{name: "ACodeRunWithoutTheGrantStarts", start: codeRun},
		{name: "AReplayUnderAWriteGrantOverTheIdentityDirectoryIsRefused", start: revival, grants: identityDir, wantRefused: identityDir},
		{name: "ALaunchUnderAGrantOnOneSocketFileIsRefused", start: launch, grants: grantedSocket, wantRefused: grantedSocket},
		{name: "ACodeRunInsideATentMakesNoCanary", start: codeRun, grants: grantedTmuxDir, inside: true},
		{name: "ALaunchUnderAWriteGrantOverTheIdentityDirectoryIsRefused", start: launch, grants: identityDir, wantRefused: identityDir},
		{name: "ALaunchUnderAWriteGrantOverTheBrokerRunDirectoryIsRefused", start: launch, grants: brokerDir, wantRefused: brokerDir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The test's TMUX_TMPDIR holds the user's socket directory, beside the one under /tmp.
			tmuxDir := filepath.Join(t.TempDir(), "tmux-"+strconv.Itoa(os.Getuid()))
			otherTmuxDir := filepath.Join(t.TempDir(), "tmux-"+strconv.Itoa(os.Getuid()))
			if err := os.Mkdir(tmuxDir, 0o700); err != nil {
				t.Fatalf("create %s: %v", tmuxDir, err)
			}
			// A plain file stands for the socket of a tmux server of the user's; the fake probe never connects.
			socket := filepath.Join(tmuxDir, "default")
			if err := os.WriteFile(socket, nil, 0o600); err != nil {
				t.Fatalf("write %s: %v", socket, err)
			}
			names := map[string]string{grantedTmuxDir: tmuxDir, grantedSocket: socket}
			named := func(key string) string {
				if path, ok := names[key]; ok {
					return path
				}
				return key
			}
			var probed *tenting.SocketProbe
			seams := tenterSeams{
				find:      func() string { return tenter },
				lymBinary: func() string { return fixtureLymBinary },
				tmuxSockets: func(string) ([]string, string) {
					return []string{tmuxDir, otherTmuxDir}, ""
				},
				inside: func() bool { return tt.inside },
				check: func(_ tenting.Confinement, _ string, guarded, _ []string) (tenting.Check, error) {
					var report tenting.Check
					if slices.Contains(guarded, tt.grants) {
						report.Writable = []string{tt.grants}
					}
					return report, nil
				},
				reach: func(_ tenting.Confinement, _ string, probe tenting.SocketProbe) ([]string, error) {
					probed = &probe
					var reached []string
					if tt.grants == grantedTmuxDir && slices.Contains(probe.Canaries, tmuxDir) {
						reached = append(reached, tmuxDir)
					}
					for _, dir := range probe.Listed {
						entries, _ := os.ReadDir(dir)
						for _, entry := range entries {
							if path := filepath.Join(dir, entry.Name()); tt.grants == grantedSocket && path == socket {
								reached = append(reached, path)
							}
						}
					}
					return reached, nil
				},
			}
			root := t.TempDir()

			var err error
			switch tt.start {
			case launch:
				tentingCfg := fastConfig
				tentingCfg.Tenting = true
				reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
				engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "launch-cmd", ResumeCmd: "resume-cmd", SessionID: "s1"}}
				fx := newFixture(t, reed, engine, withConfig(tentingCfg), withTenter(tenter))
				fx.Runner.tenter = seams
				readyStart(reed, engine)
				_, err = fx.Runner.Start(Spec{Prompt: "x", Role: "writer", OutputFiles: []string{"out.md"}})
			case revival:
				_, _, _, err = reviveLine(shell.Posix(), Config{Tenting: true}, root, root, root, "claude --resume s1", nil, nil, nil, seams)
			case codeRun:
				_, err = codeRunConfinement(Config{Tenting: true}, root, root, nil, nil, seams)
			}

			if tt.wantRefused != "" {
				if err == nil || !strings.Contains(err.Error(), named(tt.wantRefused)) || !strings.Contains(err.Error(), "way forward") {
					t.Fatalf("%s start error = %v; want a refusal naming %s and its way forward", tt.start, err, named(tt.wantRefused))
				}
				return
			}
			if err != nil {
				t.Fatalf("%s start error = %v; want it to go on", tt.start, err)
			}
			if tt.inside {
				if probed != nil {
					t.Errorf("%s start inside a tent made the socket check %+v; want none", tt.start, *probed)
				}
				return
			}
			if probed == nil || !slices.Contains(probed.Canaries, tmuxDir) || !slices.Contains(probed.Listed, tmuxDir) {
				t.Fatalf("%s start's socket check = %+v; want a canary in and a listing of %s", tt.start, probed, tmuxDir)
			}
			for _, dir := range []string{tmuxDir, otherTmuxDir, identityDir, brokerDir} {
				if !slices.Contains(probed.Bind, dir) {
					t.Errorf("%s start's socket check binds in %q; want %s among them", tt.start, probed.Bind, dir)
				}
			}
		})
	}
}
