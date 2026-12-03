//go:build !windows

// placewindowchild_integration_test.go runs the detached placement child of a built binary against real hubs.
// It also resolves a placement request, the retile's request and the retile's mode lookup over a real hub.
// One test runs the retile verb outside a hub.
// The child's PATH holds no program reaching a desktop.
// The window command is POSIX shell, so Windows is left out.

package reedcli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const (
	markerFile  = "marker"
	releaseFile = "release"
)

// setMachineDesktop sets the desktop keys of the hub's machine layer.
func setMachineDesktop(t *testing.T, h *hubforge.Hub, pairs ...yamlengine.KV) {
	t.Helper()
	board := fabriclayout.BoltDir(h.Location.HubPath)
	if err := os.MkdirAll(configengine.ScratchDir(board), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v", configengine.ScratchDir(board), err)
	}
	dirs := configengine.Dirs{Board: board, Anchor: h.Location.AnchorPath()}
	if _, err := configengine.Set(dirs, desktophook.ConfigSpec(), configengine.LayerMachine, pairs); err != nil {
		t.Fatalf("set the machine's desktop keys: %v", err)
	}
}

// upsertBoardEntry writes the entry holding fields to the hub's board, with no git, and returns it as stored.
func upsertBoardEntry(t *testing.T, h *hubforge.Hub, fields map[string]any) boardengine.Task {
	t.Helper()
	config, err := boardengine.LoadConfig(configengine.Dirs{Board: h.BoardDir()}, "board")
	if err != nil {
		t.Fatalf("load board config: %v", err)
	}
	config.Path, config.SkipGit = h.BoardDir(), true
	entry, err := boardengine.New(config).UpsertTask(fields)
	if err != nil {
		t.Fatalf("upsert the board entry %v: %v", fields["slug"], err)
	}
	return entry
}

// upsertTaskWithWindowPlacement writes the board entry of the task slug, whose run_settings set its window placement.
func upsertTaskWithWindowPlacement(t *testing.T, h *hubforge.Hub, slug, mode string) {
	t.Helper()
	upsertBoardEntry(t, h, map[string]any{"slug": slug, "kind": "task", "title": slug, "labels": []string{"bug"},
		"run_settings": map[string]any{dobbyengine.ConfigSpec().Name: map[string]any{dobbyengine.WindowPlacementKey: mode}}})
}

// eventually polls until done reports true, failing the test after a minute.
func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.After(time.Minute)
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for !done() {
		select {
		case <-deadline:
			t.Fatalf("still waiting for %s after a minute", what)
		case <-tick.C:
		}
	}
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// logsHold reports whether any log of the logs directory dir holds every one of the wanted texts on one line.
func logsHold(dir string, wanted ...string) bool {
	logs, _ := filepath.Glob(filepath.Join(dir, "*"))
	return slices.ContainsFunc(logs, func(log string) bool {
		data, _ := os.ReadFile(log)
		return slices.ContainsFunc(strings.Split(string(data), "\n"), func(line string) bool {
			return !slices.ContainsFunc(wanted, func(text string) bool { return !strings.Contains(line, text) })
		})
	})
}

// roleRecords returns the live records of role registered under owner in the hub.
func roleRecords(t *testing.T, hubPath, owner, role string) []runproc.Record {
	t.Helper()
	records, err := runproc.List(fabriclayout.RunProcDir(hubPath), owner)
	if err != nil {
		t.Fatalf("List(%s) = %v", owner, err)
	}
	return slices.DeleteFunc(records, func(record runproc.Record) bool { return record.Role != role })
}

// TestArmWindowVerb_NamesNoScriptForAWorktreeThatDoesNotResolve is not parallel: it captures the process-wide logger.
func TestArmWindowVerb_NamesNoScriptForAWorktreeThatDoesNotResolve(t *testing.T) {
	tiergate.Require(t, 1)

	logs := logcapture.Capture(t)
	t.Cleanup(func() { logger.SetDurableSinkDir("") })
	var out bytes.Buffer
	// A recorded anchor that escapes its worktree keeps the worktree from resolving.
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task")
	if err := os.WriteFile(filepath.Join(h.PairRecordsSibling("task"), lymcwd.AnchorFileName), []byte(".."), 0o644); err != nil {
		t.Fatal(err)
	}

	code := clihelp.Execute(Command(), &out, []string{kwinplace.ArmVerbName,
		"--" + kwinplace.ChildHubFlag, h.Location.HubPath, "--" + kwinplace.ChildWorktreeFlag, "task",
		"--" + kwinplace.ChildTitleFlag, "title"})

	if code != 0 {
		t.Fatalf("arm-window = exit %d, %q; want exit 0", code, out.String())
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	if got["ok"] != true || got["worktree"] != "task" || got[kwinplace.ArmedField] != "" {
		t.Errorf("arm-window envelope = %v; want ok, worktree task and an empty armed field", got)
	}
	if want := "the worktree does not resolve"; !strings.Contains(logs.String(), want) {
		t.Errorf("logs = %q; want them to hold %q", logs.String(), want)
	}
}

func settled(hubPath, worktree string) bool {
	entry, found := kwinplace.ReadPlaces(kwinplace.PlacesPath(fabriclayout.BoltDir(hubPath)))[worktree]
	return found && entry.Settled()
}

// TestPlacementRequestAndRetileWindowMode runs over one hub.
// It resolves the prime's window, a task's under it and a task's under a beam.
// It then reads the prime's retile mode and a task's.
// The retile read runs last: it records the task as the prime's parent, which the placement reads must not see.
func TestPlacementRequestAndRetileWindowMode(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task")
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, "member", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
	beam := upsertBoardEntry(t, h, map[string]any{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}})
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b"}, Beam: true}); err != nil {
		t.Fatalf("flag b as a beam: %v", err)
	}
	shortname, found := fabricengine.ReadShortname(fabriclayout.BoltDir(h.Location.HubPath))
	if !found {
		t.Fatal("the hub records no shortname")
	}
	setMachineDesktop(t, h, yamlengine.KV{Key: "window_placement", Value: "same"})
	upsertTaskWithWindowPlacement(t, h, "task", "next")
	primeName := h.Location.WorktreeName
	wantWorktrees := []string{primeName, "task", "b", "member"}
	slices.Sort(wantWorktrees)

	tests := []struct {
		name       string
		worktree   string
		prime      bool
		wantParent string
		// wantParentTitle is the title the parent's window opens with.
		wantParentTitle string
		wantMode        string
	}{
		{name: "PrimeTakesTheMachinesMode", worktree: primeName, prime: true, wantMode: "same"},
		{name: "TaskTakesItsOwnModeUnderThePrime", worktree: "task", wantParent: primeName,
			wantParentTitle: "ORCH [" + shortname + ":P0] root", wantMode: "next"},
		{name: "TaskUnderABeamIsTitledByTheBeam", worktree: "member", wantParent: "b",
			wantParentTitle: "ORCH [" + shortname + ":" + beam.Handle + "] b", wantMode: "same"},
	}
	// The group returns once its parallel cases have finished, so the retile read below sees them done.
	t.Run("PlacementRequest", func(t *testing.T) {
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				location, err := lymcwd.NamedWorktree(h.Location.HubPath, tt.worktree)
				if err != nil {
					t.Fatal(err)
				}
				window := handedWindow{hubPath: h.Location.HubPath, worktree: tt.worktree, title: "title", pid: 7, prime: tt.prime, armed: "armed-plugin"}

				got, err := placementRequest(location, fabricengine.ConfigDirs(location), window)
				if err != nil {
					t.Fatalf("placementRequest() error = %v", err)
				}
				if got.Parent != tt.wantParent || got.Mode != tt.wantMode || got.Armed != "armed-plugin" {
					t.Errorf("placementRequest() = parent %q, mode %q, armed %q; want %q, %q, %q",
						got.Parent, got.Mode, got.Armed, tt.wantParent, tt.wantMode, "armed-plugin")
				}
				if mode, err := got.ModeOf("task"); err != nil || mode != "next" {
					t.Errorf("ModeOf(task) = %q, %v; want next", mode, err)
				}
				if got.PrimeWorktree != primeName {
					t.Errorf("placementRequest() prime worktree = %q; want %q", got.PrimeWorktree, primeName)
				}
				if got.ParentTitle != tt.wantParentTitle {
					t.Errorf("placementRequest() parent title = %q; want %q", got.ParentTitle, tt.wantParentTitle)
				}
				worktrees, err := got.Worktrees()
				slices.Sort(worktrees)
				if err != nil || !slices.Equal(worktrees, wantWorktrees) {
					t.Errorf("Worktrees() = %q, %v; want %q", worktrees, err, wantWorktrees)
				}
			})
		}
	})

	// The prime records the task as its parent, so a prime read under its own name would take the task's mode.
	t.Run("RetileWindowMode", func(t *testing.T) {
		// A parent's place reads its worktree's own files, so a prime read under its own name finds the mode there.
		taskDirs := configengine.Dirs{Board: fabriclayout.BoltDir(h.Location.HubPath), Anchor: h.PairCodeWorktree("task")}
		if _, err := configengine.Set(taskDirs, dobbyengine.ConfigSpec(), configengine.LayerWorktree,
			[]yamlengine.KV{{Key: dobbyengine.WindowPlacementKey, Value: "next"}}); err != nil {
			t.Fatalf("set the task's beam key: %v", err)
		}
		if err := fabricengine.WriteOrigin(nil, h.Location, primeName, fabriclayout.Origin{ParentWorktree: "task", ParentBranch: "task"}); err != nil {
			t.Fatalf("WriteOrigin(%q): %v", primeName, err)
		}
		mode := retileWindowMode(h.Location, primeName, "same")

		for worktree, want := range map[string]string{primeName: "same", "task": "next"} {
			if got, err := mode(worktree); err != nil || got != want {
				t.Errorf("mode(%q) = %q, %v; want %q", worktree, got, err, want)
			}
		}
	})
}

func TestRetileVerb_RefusesOutsideAHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	dir := t.TempDir()
	gitkit.MustRun(t, dir, "git", "init")
	var out bytes.Buffer

	code := clihelp.ExecuteIn(Command(), dir, &out, []string{"retile"})

	var envelope struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &envelope); err != nil {
		t.Fatalf("decode %q: %v", out.String(), err)
	}
	want := "retile: the working directory belongs to no hub; way forward: run it from a worktree of the hub whose windows are to be retiled"
	if code != 1 || envelope.OK || envelope.Error != want {
		t.Errorf("retile = exit %d, %q; want exit 1 and error %q", code, out.String(), want)
	}
}

// TestPlaceWindowChild runs a child whose placement cannot reach a desktop, for each kind of window.
// It is not parallel: PATH and the run mark of the environment are process-global.
func TestPlaceWindowChild(t *testing.T) {
	tiergate.Require(t, 1)

	lym := lymbin.Build(t)
	tools := map[string]string{}
	for _, name := range []string{"sh", "git", "sleep"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Skipf("no %s on PATH: %v", name, err)
		}
		tools[name] = path
	}
	// The command writes its pid to the marker, then waits for its release file to go.
	// Its own bound of three minutes outlasts every wait of this test.
	command := fmt.Sprintf("echo $$ > %s; i=0; while [ -e %s ] && [ $i -lt 1800 ]; do %s 0.1; i=$((i+1)); done",
		markerFile, releaseFile, tools["sleep"])
	windowKeys := []yamlengine.KV{
		{Key: "window_command", Value: command},
		{Key: "window_wait_ms", Value: "600000"},
	}

	boardkit.InstallReplay(t)
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	for _, slug := range []string{"task", "unmarked", "refused"} {
		hubforge.AddPair(t, h, slug)
	}
	setMachineDesktop(t, h, windowKeys...)
	refusedMachine := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	setMachineDesktop(t, refusedMachine, append(windowKeys, yamlengine.KV{Key: "window_placement", Value: "sideways"})...)
	upsertTaskWithWindowPlacement(t, h, "refused", "sideways")

	window := exec.Command(tools["sleep"], "60")
	if err := window.Start(); err != nil {
		t.Fatalf("start the window's process: %v", err)
	}
	t.Cleanup(func() {
		_ = window.Process.Kill()
		_ = window.Wait()
	})

	bin := t.TempDir()
	for _, name := range []string{"sh", "git"} {
		if err := os.Symlink(tools[name], filepath.Join(bin, name)); err != nil {
			t.Fatalf("link %s: %v", name, err)
		}
	}
	t.Setenv("PATH", bin)

	tests := []struct {
		name     string
		hub      *hubforge.Hub
		worktree string
		prime    bool
		mark     string
		// held keeps the window command waiting while the run records are read.
		held        bool
		wantRecords int
		noMarker    bool
		wantLog     string
		// handed starts the child through handTerminalWindow, told the window's directory.
		handed bool
		// signalled sends the child SIGTERM while its window command is held.
		signalled bool
	}{
		{name: "TaskWindow", hub: h, worktree: "task", mark: pauserecord.RunProcessMarked, held: true, wantRecords: 1, handed: true, signalled: true},
		{name: "PrimeWindow", hub: h, worktree: h.Location.WorktreeName, prime: true, mark: pauserecord.RunProcessMarked, handed: true},
		{name: "UnmarkedTaskWindow", hub: h, worktree: "unmarked", held: true},
		{name: "RefusedTaskMode", hub: h, worktree: "refused", wantLog: "lym config beam --set window_placement="},
		{name: "RefusedMachineMode", hub: refusedMachine, worktree: refusedMachine.Location.WorktreeName, prime: true,
			noMarker: true, wantLog: "lym config desktop --layer machine --set window_placement="},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(pauserecord.RunProcessEnv, tt.mark)
			hubPath := tt.hub.Location.HubPath
			dir := tt.hub.PairCodeWorktree(tt.worktree)
			release := filepath.Join(dir, releaseFile)
			if tt.held {
				if err := os.WriteFile(release, nil, 0o644); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Remove(release) })
			}

			if tt.handed {
				if err := handTerminalWindow(lym, dir, "title", window.Process.Pid, ""); err != nil {
					t.Fatalf("handTerminalWindow() = %v", err)
				}
			} else if err := kwinplace.Spawn(lym, hubPath, tt.worktree, "title", window.Process.Pid, tt.prime, ""); err != nil {
				t.Fatalf("Spawn() = %v", err)
			}

			if !tt.noMarker {
				eventually(t, "the window command's marker", func() bool { return fileExists(filepath.Join(dir, markerFile)) })
			}
			eventually(t, "the settled entry", func() bool { return settled(hubPath, tt.worktree) })
			entry := kwinplace.ReadPlaces(kwinplace.PlacesPath(fabriclayout.BoltDir(hubPath)))[tt.worktree]
			if entry.Title != "title" || entry.PID != window.Process.Pid {
				t.Errorf("entry = %+v; want title %q and pid %d", entry, "title", window.Process.Pid)
			}
			if tt.wantLog != "" {
				// The child's trace goes among the logs of the window's worktree.
				location, err := lymcwd.NamedWorktree(hubPath, tt.worktree)
				if err != nil {
					t.Fatal(err)
				}
				eventually(t, "a warning naming "+tt.wantLog, func() bool { return logsHold(logger.LogsDir(location), "WARN", tt.wantLog) })
			}
			owners := []string{tt.worktree}
			if tt.prime {
				owners = append(owners, runproc.HubOwner)
			}
			for _, owner := range owners {
				if got := len(roleRecords(t, hubPath, owner, runproc.RolePlacement)); got != tt.wantRecords {
					t.Errorf("placement records of %s = %d; want %d", owner, got, tt.wantRecords)
				}
			}
			if tt.noMarker && fileExists(filepath.Join(dir, markerFile)) {
				t.Error("the window command ran; want its config refused")
			}
			if tt.signalled {
				var commandPID int
				eventually(t, "the window command's pid", func() bool {
					content, err := os.ReadFile(filepath.Join(dir, markerFile))
					// The newline marks the pid as written whole.
					if err != nil || !strings.HasSuffix(string(content), "\n") {
						return false
					}
					commandPID, err = strconv.Atoi(strings.TrimSpace(string(content)))
					return err == nil
				})
				records, err := runproc.List(fabriclayout.RunProcDir(hubPath), tt.worktree)
				if err != nil || len(records) != 1 {
					t.Fatalf("List(%s) = %+v, %v; want the child's record", tt.worktree, records, err)
				}
				// The child alone is signalled, so only its own handling of the signal can end the command.
				// The release file still holds the command.
				if err := syscall.Kill(records[0].PID, syscall.SIGTERM); err != nil {
					t.Fatalf("signal the child: %v", err)
				}
				eventually(t, "the window command's process to end", func() bool { return !proc.IsAlive(commandPID) })
			}
		})
	}
}
