//go:build !windows

// start_integration_test.go covers how `lym machine start` hands the windows it places to the real placement child.
// The hub is real, the windows open through kwinplace's opener over a recorded KDE session, and lym is built.
// The child's PATH holds no program reaching a desktop, so its placement fails and settles each window's entry.
// The fixture links POSIX tools into that PATH, so Windows is left out.

package machinecli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/termwindow"
	"github.com/Knatte18/loomyard/internal/testkit/kdekit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// handOff is one window a start handed to the placement child.
type handOff struct {
	hubPath  string
	worktree string
	title    string
	pid      int
	prime    bool
}

// awaitSettledEntry polls the hub's places file until the entry of worktree is settled, failing the test after a minute.
func awaitSettledEntry(t *testing.T, hubPath, worktree string) kwinplace.Entry {
	t.Helper()
	path := kwinplace.PlacesPath(fabriclayout.BoltDir(hubPath))
	var entry kwinplace.Entry
	if !pollkit.Until(time.Minute, 20*time.Millisecond, func() bool {
		var found bool
		entry, found = kwinplace.ReadPlaces(path)[worktree]
		return found && entry.Settled()
	}) {
		t.Fatalf("the places entry of %s is still not settled after a minute", worktree)
	}
	return entry
}

// awaitNoProcessIn polls until no process works in dir or under it, failing the test after a minute.
// A placement child goes on logging into its hub after it settles its entry, so the hub is removable only once it exits.
func awaitNoProcessIn(t *testing.T, dir string) {
	t.Helper()
	// A process's working directory reads with its symlinks resolved.
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("resolve %s: %v", dir, err)
	}
	var working []int
	if !pollkit.Until(time.Minute, 20*time.Millisecond, func() bool {
		working = nil
		for _, pid := range testmain.Pids() {
			cwd, ok := testmain.ProcCwd(pid)
			if ok && (cwd == resolved || strings.HasPrefix(cwd, resolved+string(filepath.Separator))) {
				working = append(working, pid)
			}
		}
		return len(working) == 0
	}) {
		t.Fatalf("processes %v still work in %s after a minute", working, dir)
	}
}

// recordedSessionOpener returns an opener of terminal windows from the recorded Plasma Wayland session.
// It opens each window through kwinplace's opener with the Konsole launcher, whose program is konsole.
func recordedSessionOpener(t *testing.T, konsole string) func(dir, title, lymPath string, arm func() string) (kwinplace.OpenedWindow, error) {
	t.Helper()
	session := kdekit.Session(t, kdekit.PlasmaWayland)
	launcher := termwindow.Konsole(konsole)
	return func(dir, title, lymPath string, arm func() string) (kwinplace.OpenedWindow, error) {
		return session.OpenWindow(launcher, dir, title, lymPath, arm)
	}
}

// TestStart_HandsEachPlacedWindowToThePlacementChild checks that each placed window reaches the placement child.
// The hand-off runs through a wrapper that records the call and passes it to kwinplace.Spawn.
// Its rows run in order over one hub, and a failed row ends the run.
// The failed hand-off goes first: it places nothing, so the hub's places file is empty for the row after it.
// It is not parallel: PATH and the run mark of the environment are process-global.
func TestStart_HandsEachPlacedWindowToThePlacementChild(t *testing.T) {
	tiergate.Require(t, 1)

	lym := lymbin.Build(t)
	// The window's program stands in for Konsole; lym reads only the process id of what it starts.
	konsole, err := exec.LookPath("true")
	if err != nil {
		t.Skipf("no true on PATH: %v", err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skipf("no git on PATH: %v", err)
	}
	bin := t.TempDir()
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		t.Fatalf("link git: %v", err)
	}
	t.Setenv("PATH", bin)
	t.Setenv(pauserecord.RunProcessEnv, "")
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "pay")
	hubPath, primeName := h.Location.HubPath, h.Location.WorktreeName

	tests := []struct {
		name string
		// missingLym hands the child a lym path that does not exist, so no child starts.
		missingLym bool
	}{
		{name: "AFailedHandOffWarnsAndTheWorktreeStaysStarted", missingLym: true},
		{name: "EachPlacedWindowReachesTheChild"},
	}
	for _, tt := range tests {
		if !t.Run(tt.name, func(t *testing.T) {
			d, _, _ := newStartDeps(t, t.TempDir(), hubFixture{
				shortname:  hubforge.TestShortname,
				path:       hubPath,
				primeName:  primeName,
				primeOwner: startHere,
				beamOwners: map[string]string{"pay": startHere},
			})
			lymPath := lym
			if tt.missingLym {
				lymPath = filepath.Join(t.TempDir(), "lym")
			}
			d.lymBinary = func() (string, error) { return lymPath, nil }
			opener := recordedSessionOpener(t, konsole)
			// opened maps each window's title to the process id it opened with.
			opened := map[string]int{}
			d.terminal = func() (func(dir, title, lymPath string, arm func() string) (kwinplace.OpenedWindow, error), error) {
				return func(dir, title, lymPath string, arm func() string) (kwinplace.OpenedWindow, error) {
					window, err := opener(dir, title, lymPath, arm)
					opened[title] = window.PID
					return window, err
				}, nil
			}
			var handed []handOff
			d.handPlacement = func(lymPath, hubPath, worktree, title string, pid int, prime bool, armed string) error {
				handed = append(handed, handOff{hubPath: hubPath, worktree: worktree, title: title, pid: pid, prime: prime})
				return kwinplace.Spawn(lymPath, hubPath, worktree, title, pid, prime, armed)
			}

			code, result, _ := runStartVerb(t, d)

			wantOutcomes := map[string]string{"prime": startStarted, "pay": startStarted}
			if got := outcomes(worktreesOf(result, hubforge.TestShortname)); code != 0 || !maps.Equal(got, wantOutcomes) {
				t.Errorf("start = exit %d, outcomes %v; want ok and %v", code, got, wantOutcomes)
			}
			want := []handOff{
				{hubPath: hubPath, worktree: primeName, title: boardengine.ConsoleWindowTitle(hubPath, primeName, primeName), prime: true},
				{hubPath: hubPath, worktree: "pay", title: boardengine.ConsoleWindowTitle(hubPath, primeName, "pay")},
			}
			withoutPIDs := make([]handOff, len(handed))
			for i, call := range handed {
				if want := opened[call.title]; call.pid != want || call.pid <= 0 {
					t.Errorf("hand-off of %s carries pid %d; want %d, the pid its window opened with", call.worktree, call.pid, want)
				}
				withoutPIDs[i] = call
				withoutPIDs[i].pid = 0
			}
			if !slices.Equal(withoutPIDs, want) {
				t.Fatalf("hand-offs = %+v; want %+v, each with its window's pid", handed, want)
			}

			warnings := result.Hubs[0].Warnings
			if tt.missingLym {
				if len(warnings) != len(want) || slices.ContainsFunc(warnings, func(w string) bool { return !strings.Contains(w, "was not handed to be placed") }) {
					t.Errorf("warnings = %q; want one failed hand-off per window", warnings)
				}
				if places := kwinplace.ReadPlaces(kwinplace.PlacesPath(fabriclayout.BoltDir(hubPath))); len(places) != 0 {
					t.Errorf("places = %+v; want none, since no child started", places)
				}
				awaitNoProcessIn(t, hubPath)
				return
			}
			if len(warnings) != 0 {
				t.Errorf("warnings = %q; want none", warnings)
			}
			for _, call := range handed {
				entry := awaitSettledEntry(t, hubPath, call.worktree)
				if entry.Title != call.title || entry.PID != call.pid {
					t.Errorf("places entry of %s = %+v; want title %q and pid %d, as handed", call.worktree, entry, call.title, call.pid)
				}
			}
			awaitNoProcessIn(t, hubPath)
		}) {
			return
		}
	}
}
