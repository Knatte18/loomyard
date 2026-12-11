// tentcredentials_test.go covers the refusal of a start whose tent could read lym's or gh's credentials.

package shuttleengine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestCheckStart_RefusesATentThatCanReadCredentials pins which starts a session launch and a revival refuse.
// They refuse a start whose tent could read lym's credential directory.
// They refuse one whose tent could read a token file an older lym left in lym's config directory too.
// An old-place file's way forward is deploying the current lym, and any other path's is granting no path that covers it.
// Inside a closed area they refuse one whose tent could read the area's token, which no listing of the directory finds.
// A credential directory the tent cannot read, with no old-place file, starts the session.
// The check runs the real probe outside tenter with this user's own reach, so file modes decide what is readable.
func TestCheckStart_RefusesATentThatCanReadCredentials(t *testing.T) {
	tiergate.Require(t, 1)
	// Not parallel: every case sets the environment variables that place the credential paths, through t.Setenv.
	if runtime.GOOS != "linux" || os.Geteuid() == 0 {
		t.Skip("file modes decide readability only for a non-root user on Linux, where tenter runs")
	}
	const tenter = "/opt/bin/lym"
	tentingCfg := fastConfig
	tentingCfg.Tenting = true
	probeWithOwnReach := func(_ tenting.Confinement, dir string, _, readGuarded []string) (tenting.Check, error) {
		return tenting.Confinement{}.Check(dir, nil, readGuarded)
	}
	const oldPlaceName = "lym"
	// credentialName is the credential directory under the state base the cases set, root/state.
	credentialName := filepath.Join("state", "lym", lymdirs.CredentialDirName)
	leaveOldPlaceTokens := func(t *testing.T, root string) {
		t.Helper()
		areaDir := filepath.Join(root, oldPlaceName, lymdirs.AreaTokenDirPrefix+"k")
		if err := os.MkdirAll(areaDir, 0o755); err != nil {
			t.Fatalf("create %s: %v", areaDir, err)
		}
		for _, path := range []string{filepath.Join(root, oldPlaceName, "credentials.json"), filepath.Join(areaDir, lymdirs.AreaTokenFileName)} {
			if err := os.WriteFile(path, []byte("token"), 0o600); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
		}
	}
	makeCredentialDirUnreadable := func(t *testing.T, root string) {
		t.Helper()
		dir := filepath.Join(root, credentialName)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
		permkit.Chmod(t, dir, 0o000)
	}

	tests := []struct {
		name string
		// setup prepares the credential places under root.
		setup func(t *testing.T, root string)
		// revive drives a revival of a stored line instead of a session launch.
		revive bool
		// wantErrPaths holds the paths a refusal names, relative to the root.
		wantErrPaths []string
		// wantErrText holds the other texts a refusal names; with no path either, the start goes on.
		wantErrText []string
	}{
		{
			// The credential directory cannot be locked, so the check's own migration leaves the old-place files.
			name: "OldPlaceTokenFilesLeftReadableRefuseTheLaunch",
			setup: func(t *testing.T, root string) {
				leaveOldPlaceTokens(t, root)
				makeCredentialDirUnreadable(t, root)
			},
			wantErrPaths: []string{
				filepath.Join(oldPlaceName, "credentials.json"),
				filepath.Join(oldPlaceName, lymdirs.AreaTokenDirPrefix+"k", lymdirs.AreaTokenFileName),
			},
			wantErrText: []string{"deploy the current lym to every hub of the machine"},
		},
		{
			name:         "AReadableCredentialDirectoryRefusesTheLaunch",
			setup:        func(*testing.T, string) {},
			wantErrPaths: []string{credentialName},
			wantErrText:  []string{"grant no path that covers it"},
		},
		{
			// The credential directory and the old place can be passed through but not listed, as inside a closed area.
			name: "AReadableAreaTokenRefusesTheLaunch",
			setup: func(t *testing.T, root string) {
				dir := filepath.Join(root, credentialName)
				tokenFile := filepath.Join(dir, lymdirs.AreaTokenDirPrefix+"k", lymdirs.AreaTokenFileName)
				if err := os.MkdirAll(filepath.Dir(tokenFile), 0o700); err != nil {
					t.Fatalf("create %s: %v", filepath.Dir(tokenFile), err)
				}
				if err := os.WriteFile(tokenFile, []byte("token"), 0o600); err != nil {
					t.Fatalf("write %s: %v", tokenFile, err)
				}
				githubclient.InstallAreaToken(tokenFile)
				t.Cleanup(func() { githubclient.InstallAreaToken("") })
				permkit.Chmod(t, dir, 0o100)
				oldPlace := filepath.Join(root, oldPlaceName)
				if err := os.MkdirAll(oldPlace, 0o700); err != nil {
					t.Fatalf("create %s: %v", oldPlace, err)
				}
				permkit.Chmod(t, oldPlace, 0o100)
			},
			wantErrPaths: []string{
				filepath.Join(credentialName, lymdirs.AreaTokenDirPrefix+"k"),
				filepath.Join(credentialName, lymdirs.AreaTokenDirPrefix+"k", lymdirs.AreaTokenFileName),
			},
			wantErrText: []string{"grant no path that covers it"},
		},
		{
			name:  "AnUnreadableCredentialDirectoryAndNoOldPlaceFileStartsTheSession",
			setup: makeCredentialDirUnreadable,
		},
		{
			name:         "AReadableCredentialDirectoryRefusesTheRevivalAndReplaysNothing",
			setup:        func(*testing.T, string) {},
			revive:       true,
			wantErrPaths: []string{credentialName},
			wantErrText:  []string{"grant no path that covers it"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", root)
			t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
			t.Setenv("HOME", root)
			t.Setenv("GH_CONFIG_DIR", filepath.Join(root, "gh-missing"))
			tt.setup(t, root)

			var err error
			var line string
			reed := &fakeReed{AddStrandResult: reedengine.Strand{GUID: "strand-1"}}
			if tt.revive {
				paneDir := t.TempDir()
				seams := quietTentSockets(t, tenterSeams{find: func() string { return tenter }, check: probeWithOwnReach})
				line, _, _, err = reviveLine(shell.Posix(), Config{Tenting: true}, paneDir, paneDir, paneDir, "claude --resume s1", nil, nil, nil, seams)
			} else {
				engine := &fakeEngine{PrepareLaunch: Launch{Cmd: "launch-cmd", ResumeCmd: "resume-cmd", SessionID: "s1"}}
				fx := newFixture(t, reed, engine, withConfig(tentingCfg), withTenter(tenter))
				fx.Runner.tenter.check = probeWithOwnReach
				readyStart(reed, engine)
				_, err = fx.Runner.Start(Spec{Prompt: "x", Role: "writer", OutputFiles: []string{"out.md"}})
			}

			if len(tt.wantErrText) == 0 && len(tt.wantErrPaths) == 0 {
				if err != nil {
					t.Fatalf("Start() error = %v; want the session to start", err)
				}
				if len(reed.AddStrandCalls) != 1 {
					t.Errorf("AddStrand calls = %d; want 1", len(reed.AddStrandCalls))
				}
				return
			}
			if err == nil {
				t.Fatalf("start error = nil; want a refusal naming %q and %q", tt.wantErrPaths, tt.wantErrText)
			}
			wanted := append([]string{}, tt.wantErrText...)
			for _, path := range tt.wantErrPaths {
				wanted = append(wanted, filepath.Join(root, path))
			}
			for _, want := range wanted {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("start error = %q; want it to name %q", err, want)
				}
			}
			if line != "" {
				t.Errorf("revival line = %q; want nothing replayed", line)
			}
			if len(reed.AddStrandCalls) != 0 {
				t.Errorf("AddStrand calls = %d; want 0", len(reed.AddStrandCalls))
			}
		})
	}
}
