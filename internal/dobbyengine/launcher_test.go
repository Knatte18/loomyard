// launcher_test.go pins when a dobby start adds the hub's desktop launcher and when a catch-up removes it.
// The tests share the desktop XDG_DESKTOP_DIR names, which is in the run directory,
// so each row keeps a shortname of its own there.

package dobbyengine

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeOwnersBoard writes a board.json whose prime owner is primeOwner in a new board directory.
// A beamOwner that is not empty adds a beam project named pay owned by it.
// It returns the directory.
func writeOwnersBoard(t *testing.T, primeOwner, beamOwner string) string {
	t.Helper()
	boardDir := filepath.Join(t.TempDir(), "board")
	if err := os.MkdirAll(boardDir, 0o755); err != nil {
		t.Fatal(err)
	}
	entries := ""
	if beamOwner != "" {
		entries = fmt.Sprintf(`{"id":1,"slug":"pay","title":"pay","kind":"project","beam":true,"owner_machine":%q}`, beamOwner)
	}
	board := fmt.Sprintf(`{"version":1,"entries":[%s],"prime_owner":%q}`, entries, primeOwner)
	if err := os.WriteFile(filepath.Join(boardDir, "board.json"), []byte(board), 0o644); err != nil {
		t.Fatal(err)
	}
	return boardDir
}

// testDesktop returns the desktop XDG_DESKTOP_DIR names, and removes the launcher of shortname when the test ends.
func testDesktop(t *testing.T, shortname string) desktoplauncher.Desktop {
	t.Helper()
	desktop, err := desktoplauncher.Locate()
	if err != nil {
		t.Fatalf("desktoplauncher.Locate() = %v; want the desktop testmain.Main set", err)
	}
	t.Cleanup(func() {
		if err := desktop.Remove(shortname); err != nil {
			t.Errorf("remove the launcher of %s: %v", shortname, err)
		}
	})
	return desktop
}

// hubsOf returns the one live hub shortname, whose full name is the shortname too.
func hubsOf(shortname string) []desktoplauncher.Hub {
	return []desktoplauncher.Hub{{Shortname: shortname, FullName: shortname}}
}

// launcherStands reports whether the launcher of shortname stands on desktop.
func launcherStands(t *testing.T, desktop desktoplauncher.Desktop, shortname string) bool {
	t.Helper()
	shortnames, err := desktop.Shortnames()
	if err != nil {
		t.Fatal(err)
	}
	return slices.Contains(shortnames, shortname)
}

// hubLauncherTexts returns the text of each hub launcher and the all-hubs one on desktop, by path.
func hubLauncherTexts(t *testing.T, desktop desktoplauncher.Desktop) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(desktop.Dir, "lym-hub*"))
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, path := range paths {
		text, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		texts[path] = string(text)
	}
	return texts
}

// The dev build row stamps the process-global build channel, so neither the test nor that row runs in parallel.
// The other rows wait until the test function has returned.
func TestRun_StartAddsTheDesktopLauncherOfAWorktreeOwnedHere(t *testing.T) {
	tiergate.Require(t, 0)
	here, err := machinename.ReadIdentity()
	if err != nil {
		t.Fatal(err)
	}

	// The board of each row but the dev build's has this machine own something the catch-up keeps the launcher for,
	// so the launcher stands afterwards only when the start added it.
	tests := []struct {
		name      string
		shortname string
		// owner and elsewhere are what the worktree's owner read answers.
		owner     string
		elsewhere bool
		// boardPrimeOwner and boardBeamOwner are the owners the hub's board records.
		boardPrimeOwner string
		boardBeamOwner  string
		// devBeside is another live hub whose launcher stands beside this hub's, both written by an installed lym;
		// setting it makes the dobby a dev build, which must leave every launcher as it is.
		devBeside string
		want      bool
	}{
		{name: "OwnedHere", shortname: "start-owned-here", owner: here.Name, boardPrimeOwner: here.Name, want: true},
		{name: "OwnedElsewhere", shortname: "start-owned-elsewhere", owner: "far-away", elsewhere: true, boardPrimeOwner: here.Name},
		{name: "NoRecordedOwner", shortname: "start-no-owner", boardPrimeOwner: here.Name},
		{name: "BeamOwnedHereUnderAPrimeOwnedElsewhere", shortname: "start-beam-here", owner: here.Name, boardPrimeOwner: "far-away", boardBeamOwner: here.Name, want: true},
		// The start would rewrite both launchers, and its catch-up would then remove this hub's.
		{name: "DevBuildBesideAnotherHub", shortname: "start-dev-build", owner: here.Name, boardPrimeOwner: "far-away", devBeside: "start-dev-beside", want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.devBeside == "" {
				t.Parallel()
			}
			desktop := testDesktop(t, tt.shortname)
			hubs := hubsOf(tt.shortname)
			var installed map[string]string
			if tt.devBeside != "" {
				testDesktop(t, tt.devBeside)
				hubs = append(hubs, hubsOf(tt.devBeside)...)
				for _, hub := range hubs {
					if err := desktop.Add("/opt/installed/lym", hub.Shortname, hubs); err != nil {
						t.Fatal(err)
					}
				}
				installed = hubLauncherTexts(t, desktop)
				channel := buildinfo.Channel
				t.Cleanup(func() { buildinfo.Channel = channel })
				buildinfo.Channel = buildinfo.ChannelDev
			}
			h := newLoopHarness(t, 1)
			h.geom.LymExecutable = "/opt/lym"
			h.deps.Owner = func() (string, bool, error) { return tt.owner, tt.elsewhere, nil }
			h.deps.CatchUp = fakeCatchUpDeps(func() error { return nil })
			h.deps.CatchUp.Launcher = Launcher{
				BoardDir:  writeOwnersBoard(t, tt.boardPrimeOwner, tt.boardBeamOwner),
				Shortname: tt.shortname,
				Hubs:      func() ([]desktoplauncher.Hub, error) { return hubs, nil },
			}

			if err := h.run(t); err != nil {
				t.Fatalf("Run() = %v; want nil", err)
			}

			if got := launcherStands(t, desktop, tt.shortname); got != tt.want {
				t.Errorf("launcher of %s stands after the start and its catch-up = %v; want %v", tt.shortname, got, tt.want)
			}
			if tt.devBeside != "" {
				if got := hubLauncherTexts(t, desktop); !maps.Equal(got, installed) {
					t.Errorf("launchers after a dev build's start = %q; want them as they stood, %q", got, installed)
				}
			}
		})
	}
}

//testtiming:keep pins the catch-up removing a launcher that stands, which the start test never plants
func TestCatchUp_RemovesTheDesktopLauncherOnceThisMachineOwnsNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	here, err := machinename.ReadIdentity()
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		shortname  string
		primeOwner string
		want       bool
	}{
		{name: "PrimeOwnedHere", shortname: "catch-up-owned-here", primeOwner: here.Name, want: true},
		{name: "OwnsNothing", shortname: "catch-up-owns-nothing", primeOwner: "far-away"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			desktop := testDesktop(t, tt.shortname)
			if err := desktop.Add("/opt/lym", tt.shortname, hubsOf(tt.shortname)); err != nil {
				t.Fatal(err)
			}
			deps := fakeCatchUpDeps(func() error { return nil })
			deps.Launcher = Launcher{BoardDir: writeOwnersBoard(t, tt.primeOwner, ""), Shortname: tt.shortname}

			if _, err := CatchUp(deps); err != nil {
				t.Fatalf("CatchUp() = %v; want nil", err)
			}

			if got := launcherStands(t, desktop, tt.shortname); got != tt.want {
				t.Errorf("launcher of %s stands after the catch-up = %v; want %v", tt.shortname, got, tt.want)
			}
		})
	}
}
