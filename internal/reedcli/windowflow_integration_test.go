// windowflow_integration_test.go drives what reedcli wires around a worktree's terminal window over real hubs.
// It covers the window verb with its title, hand-off and command, and it covers placement and retile.
// It also covers enter-session, end-pair-processes and the OOM notice.

package reedcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/desktophook"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/kwinplace"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/creelfake"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

const (
	markerFile  = "marker"
	releaseFile = "release"
)

// runOnPOSIX runs run as the named subtest, which is not generated on Windows, where its shell command cannot run.
func runOnPOSIX(t *testing.T, name string, run func(t *testing.T)) {
	t.Helper()
	if runtime.GOOS != "windows" {
		t.Run(name, run)
	}
}

func TestWindowVerbs_OnAHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newRigHub(t)
	hubforge.AddPair(t, h, "task")

	t.Run("TheWindowVerbOpensAndHandsOnTheWorktreesWindow", func(t *testing.T) {
		t.Parallel()
		prime := h.PrimeWorktree()
		var handed []string
		c := &reedCLI{
			lymBinary: func() (string, error) { return "/stand-in/lym", nil },
			openTerminal: func(dir, title, lymPath string) (kwinplace.OpenedWindow, error) {
				return kwinplace.OpenedWindow{PID: 4242, Placed: true}, nil
			},
			handPlacement: func(lymPath, dir, title string, pid int, armed string) error {
				handed = append(handed, dir)
				return nil
			},
			placeWindow: func(dir string) error {
				t.Errorf("window command run for %q; want the window handed to the placement child", dir)
				return nil
			},
		}
		var out bytes.Buffer

		code := clihelp.ExecuteIn(c.windowCmd(), prime, &out, []string{prime})

		var got struct {
			OK    bool   `json:"ok"`
			Dir   string `json:"dir"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("decode %q: %v", out.String(), err)
		}
		if code != 0 || !got.OK || got.Dir != prime || got.Title != "ORCH [tst:P0] root" {
			t.Errorf("window = exit %d, %q; want exit 0, dir %q and title %q", code, out.String(), prime, "ORCH [tst:P0] root")
		}
		if !slices.Equal(handed, []string{prime}) {
			t.Errorf("hand-offs = %q; want %q", handed, []string{prime})
		}
	})

	t.Run("TheTerminalWindowTitle", func(t *testing.T) {
		t.Parallel()
		for dir, want := range map[string]string{
			h.PrimeWorktree():          "ORCH [tst:P0] root",
			h.PairCodeWorktree("task"): "[tst] task",
		} {
			if got := terminalWindowTitle(dir); got != want {
				t.Errorf("terminalWindowTitle(%q) = %q; want %q", dir, got, want)
			}
		}
	})

	t.Run("ADirectoryInNoHubIsHandedNothing", func(t *testing.T) {
		t.Parallel()
		parent := t.TempDir()
		dir := filepath.Join(parent, "checkout")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		gitkit.MustRun(t, dir, "git", "init")

		// A started child would fail on this path.
		if err := handTerminalWindow("/nonexistent/lym", dir, "title", 1, ""); !errors.Is(err, errNoHub) {
			t.Errorf("handTerminalWindow() = %v; want %v, with nothing handed", err, errNoHub)
		}
		if bolt := fabriclayout.BoltDir(parent); fileExists(bolt) {
			t.Errorf("%s was created; want nothing written beside the directory", bolt)
		}
	})

	runOnPOSIX(t, "TheMachinesWindowCommandRunsInAWorktreeOnly", func(t *testing.T) {
		t.Parallel()
		setMachineDesktop(t, h,
			yamlengine.KV{Key: "window_command", Value: "pwd > " + markerFile},
			yamlengine.KV{Key: "window_wait_ms", Value: "0"})

		for dir, wantRun := range map[string]bool{t.TempDir(): false, h.PrimeWorktree(): true} {
			if err := placeTerminalWindow(dir); err != nil {
				t.Fatalf("placeTerminalWindow(%q) = %v; want nil", dir, err)
			}
			marker, err := os.ReadFile(filepath.Join(dir, markerFile))
			switch {
			case !wantRun && !errors.Is(err, fs.ErrNotExist):
				t.Errorf("read marker error = %v; want it absent, since the directory is in no worktree", err)
			case wantRun && err != nil:
				t.Fatalf("read marker: %v; want the command to have written it", err)
			case wantRun && strings.TrimSpace(string(marker)) != dir:
				t.Errorf("command ran in %q; want %q", strings.TrimSpace(string(marker)), dir)
			}
		}
	})

	runOnPOSIX(t, "PlacementAndRetileReadTheHub", func(t *testing.T) {
		t.Parallel()
		placementAndRetileReadTheHub(t)
	})

	runOnPOSIX(t, "TheRetileVerbRefusesOutsideAHub", func(t *testing.T) {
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
	})

	t.Run("EnterSessionDrivesTheToldTmux", func(t *testing.T) {
		t.Parallel()
		enterSessionDrivesTheToldTmux(t)
	})
}

// placementAndRetileReadTheHub resolves the placement request of the prime's window, a task's and one under a beam.
// It then reads the prime's retile mode and a task's.
// The retile read runs last: it records the task as the prime's parent, which the placement reads must not see.
func placementAndRetileReadTheHub(t *testing.T) {
	boardkit.InstallReplay(t)
	h := newRigHub(t)
	hubforge.AddPair(t, h, "task")
	hubforge.AddPairWith(t, h, "b", fabricengine.AddOptions{SkipPush: true, Beam: true})
	hubforge.AddPairWith(t, h, "member", fabricengine.AddOptions{SkipPush: true, Parent: "b"})
	upsertBoardEntry(t, h, map[string]any{"slug": "b", "kind": "project", "title": "b", "labels": []string{"bug"}})
	machine, err := machinename.Name()
	if err != nil {
		t.Fatalf("machine name: %v", err)
	}
	if _, err := boardengine.SetOwners(h.BoardDir(), boardengine.OwnerRequest{Machine: machine, Slugs: []string{"b"}, Beam: true}); err != nil {
		t.Fatalf("flag b as a beam: %v", err)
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
		wantMode   string
	}{
		{name: "PrimeTakesTheMachinesMode", worktree: primeName, prime: true, wantMode: "same"},
		{name: "TaskTakesItsOwnModeUnderThePrime", worktree: "task", wantParent: primeName, wantMode: "next"},
		{name: "TaskUnderABeamCountsFromTheBeam", worktree: "member", wantParent: "b", wantMode: "same"},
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
				if (got.ParentClients == nil) != tt.prime {
					t.Errorf("placementRequest() lists the parent orch's clients = %v; want %v", got.ParentClients != nil, !tt.prime)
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
	// The mode is therefore set in the parent's own worktree files, where such a read finds it.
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
}

// enterSessionDrivesTheToldTmux seeds the prime's config that names one tmux path and sets watchdog to off.
// It asserts that the entered session's engine drives a different told path and starts no name-repair loop,
// and that the OOM watch's first read is done once the wait for the session's goroutines returns.
func enterSessionDrivesTheToldTmux(t *testing.T) {
	h := newRigHub(t)
	prime := h.PrimeWorktree()
	location, err := lymcwd.ResolveWorktree(prime)
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	scratch := t.TempDir()
	cfg.Tmux = filepath.Join(scratch, "configured-tmux")
	cfg.Watchdog = "off"
	seeded, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	hubforge.SeedBoltConfig(t, h, map[string]string{"reed": string(seeded)})

	// The OOM watch's first strand read creates this file under the worktree.
	opLock := filepath.Join(location.AnchorPath(), lymdirs.DotLymDirName, "reed.lock")
	if _, err := os.Stat(opLock); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("os.Stat(%q) before enterSession = %v; want fs.ErrNotExist", opLock, err)
	}

	told := filepath.Join(scratch, "told-tmux")
	ws, err := enterSession(h.Path, told, reedengine.SessionName(prime), watchdogDefaultTiming())
	if err != nil {
		t.Fatalf("enterSession: %v", err)
	}
	t.Cleanup(func() { stopWatchedSession(t, ws) })
	if got := ws.eng.TmuxPath(); got != told {
		t.Errorf("engine TmuxPath() = %q, want the told path %q", got, told)
	}
	if ws.repairsNames {
		t.Error("enterSession with watchdog: off started the name-repair loop; want none")
	}
	stopWatchedSession(t, ws)
	if _, err := os.Stat(opLock); err != nil {
		t.Errorf("os.Stat(%q) after the wait = %v; want the file the OOM watch's first read creates", opLock, err)
	}
}

// TestWindowVerbsSerial_OnAHub holds the subtests that set process-global state, so none of it is parallel.
// That state includes the strand name and run mark environment variables.
// It also includes PATH, the pause gate, and the logger's output and durable sink directory.
func TestWindowVerbsSerial_OnAHub(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("APaneOOMNoticeReachesTheParentOrchsCreelMailbox", paneOOMNoticeReachesTheParentOrch)
	runOnPOSIX(t, "ThePlacementChildRunsTheWindowCommand", placementChildRunsTheWindowCommand)
	t.Run("EndPairProcessesMakesNoNetworkCall", endPairProcessesMakesNoNetworkCall)
	runOnPOSIX(t, "ArmWindowNamesNoScriptForAWorktreeThatDoesNotResolve", func(t *testing.T) {
		logs := logcapture.Capture(t)
		t.Cleanup(func() { logger.SetDurableSinkDir("") })
		var out bytes.Buffer
		// A recorded anchor that escapes its worktree keeps the worktree from resolving.
		h := newRigHub(t)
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
	})
}

// paneOOMNoticeReachesTheParentOrch fakes the strand, kill count and journal reads.
// It posts the notice and reads the mail from a creel daemon run in process.
func paneOOMNoticeReachesTheParentOrch(t *testing.T) {
	t.Setenv(agentname.StrandNameEnv, "")

	h := newRigHub(t)
	hubforge.AddPair(t, h, "oom-task")
	receiver := startHubOrchDaemon(t, h)
	task, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("oom-task"))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	// engineOOMBoundaries reads its engine only in strands, which this test replaces.
	boundaries := engineOOMBoundaries(nil, task)
	boundaries.strands = func() ([]reedengine.StrandStatus, error) {
		return []reedengine.StrandStatus{{Name: "ly:darn", PaneID: "%7", PanePID: 7}}, nil
	}
	boundaries.paneKills = func(int) (string, int, error) { return "/app.slice/lym-pane-7.scope", 1, nil }
	boundaries.journalKills = func(string) ([]proc.OOMKill, error) { return []proc.OOMKill{{PID: 11, Name: "script"}}, nil }

	if !reportPaneOOMKills(h.Path, "oom-task", boundaries, paneOOMKills{}) {
		t.Fatal("reportPaneOOMKills() = false; want the notice posted")
	}

	reader, err := creelcli.NewProgramClient(h.Location, "CHECK")
	if err != nil {
		t.Fatalf("NewProgramClient: %v", err)
	}
	entries, err := reader.Log(creelengine.LogFilter{})
	if err != nil {
		t.Fatalf("Log: %v", err)
	}
	var posted []creelengine.LogEntry
	for _, entry := range entries {
		if entry.Event == "posted" {
			posted = append(posted, entry)
		}
	}
	const wantLine = "reed: the kernel's OOM killer ended script (pid 11) at the memory cap of strand ly:darn, pane %7, in worktree oom-task; the pane lives on"
	if len(posted) != 1 {
		t.Fatalf("posted mails = %+v; want exactly one", posted)
	}
	if posted[0].To != receiver || posted[0].Subject != wantLine {
		t.Errorf("posted mail = to %q subject %q; want to %q subject %q", posted[0].To, posted[0].Subject, receiver, wantLine)
	}
}

// startHubOrchDaemon records a prime orch strand for the hub and runs creel's daemon in process with that strand live.
// It returns the strand's name.
func startHubOrchDaemon(t *testing.T, h *hubforge.Hub) string {
	t.Helper()
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		t.Fatalf("ProcessRoot() = %v", err)
	}
	geometry, err := hubgeom.CreelGeometry(h.Path, root.Path())
	if err != nil {
		t.Fatalf("CreelGeometry() = %v", err)
	}
	if err := hubgeom.MakeCreelSocketDir(geometry.SocketPath); err != nil {
		t.Fatalf("MakeCreelSocketDir() = %v", err)
	}
	receiver := geometry.Shortname + ":orch-held"
	if err := orchengine.SaveState(orchcli.PrimePaths(h.Location), orchengine.State{Phase: orchengine.PhaseIdle, Strand: "g1"}); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	reedState := &reedengine.ReedState{Strands: []reedengine.Strand{{GUID: "g1", Name: receiver}}}
	if err := reedengine.SaveState(filepath.Join(h.Location.AnchorPath(), lymdirs.DotLymDirName), reedState); err != nil {
		t.Fatalf("reedengine.SaveState: %v", err)
	}

	delivery := creelfake.NewDelivery()
	delivery.SetStrands(creelfake.LiveStrand(receiver))
	// Busy, so a posted mail is not carried into the pane and marked read before the test reads the log.
	delivery.SetIdle(receiver, false)
	epoch := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	ready := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- creelengine.Run(ctx, creelengine.Options{
			Geometry: geometry, Delivery: delivery, Clock: creelfake.NewClock(epoch), PollClock: creelfake.NewClock(epoch),
			ParentPID: proc.ParentPID, Ready: func() { close(ready) },
		})
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("the creel daemon ended before it listened: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the creel daemon did not listen")
	}
	return receiver
}

// placementChildRunsTheWindowCommand runs the detached placement child of a built binary for each kind of window.
// The child's PATH holds no program that reaches a desktop.
func placementChildRunsTheWindowCommand(t *testing.T) {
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
	h := newRigHub(t)
	for _, slug := range []string{"task", "unmarked", "refused"} {
		hubforge.AddPair(t, h, slug)
	}
	setMachineDesktop(t, h, windowKeys...)
	refusedMachine := newRigHub(t)
	setMachineDesktop(t, refusedMachine, append(windowKeys, yamlengine.KV{Key: "window_placement", Value: "sideways"})...)
	upsertTaskWithWindowPlacement(t, h, "refused", "sideways")

	window := execkit.Command(tools["sleep"], "60")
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
		// handed starts the child as the window hand-off does, told the window's directory.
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
				pollkit.WaitFor(t, windowTimeout, windowPollInterval, "the window command's marker", func() bool { return fileExists(filepath.Join(dir, markerFile)) })
			}
			pollkit.WaitFor(t, windowTimeout, windowPollInterval, "the settled entry", func() bool { return settled(hubPath, tt.worktree) })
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
				what := "a warning naming " + tt.wantLog
				pollkit.WaitFor(t, windowTimeout, windowPollInterval, what, func() bool { return logsHold(logger.LogsDir(location), "WARN", tt.wantLog) })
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
				pollkit.WaitFor(t, windowTimeout, windowPollInterval, "the window command's pid", func() bool {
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
				child, err := os.FindProcess(records[0].PID)
				if err != nil {
					t.Fatalf("find the child: %v", err)
				}
				if err := child.Signal(syscall.SIGTERM); err != nil {
					t.Fatalf("signal the child: %v", err)
				}
				pollkit.WaitFor(t, windowTimeout, windowPollInterval, "the window command's process to end", func() bool { return !proc.IsAlive(commandPID) })
			}
		})
	}
}

// endPairProcessesMakesNoNetworkCall installs a pause gate over the hub's record holding a live hub entry.
// It does so once for a pair and once for the prime, which ends nothing and reads no pair.
// The gate's Sleep fails the test, so any network call would be held and fail it.
func endPairProcessesMakesNoNetworkCall(t *testing.T) {
	gate := func(t *testing.T, recordPath string) {
		t.Helper()
		now := time.Now()
		if _, err := pauserecord.Update(recordPath, now, func(r *pauserecord.Record) error {
			r.Live = []pauserecord.Entry{{Scope: pauserecord.ScopeHub, PausedAt: now}}
			return nil
		}); err != nil {
			t.Fatalf("write the hub pause: %v", err)
		}
		t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
			Geometry: pauserecord.Geometry{RecordPath: recordPath},
			Notify:   func(string) {},
			Sleep: func(context.Context, time.Duration) error {
				t.Error("endPairProcesses made a network call, which the pause held")
				return errors.New("held")
			},
		}))
	}

	h := newRigHub(t)
	hubforge.AddPair(t, h, "pair")

	for name, worktree := range map[string]string{"Pair": h.PairCodeWorktree("pair"), "Prime": h.PrimeWorktree()} {
		t.Run(name, func(t *testing.T) {
			location, err := lymcwd.ResolveWorktree(worktree)
			if err != nil {
				t.Fatalf("ResolveWorktree: %v", err)
			}
			geometry, err := hubgeom.PauseGeometry(location)
			if err != nil {
				t.Fatalf("PauseGeometry: %v", err)
			}
			gate(t, geometry.RecordPath)

			c := &reedCLI{anchorPath: location.AnchorPath()}
			ended, err := c.endPairProcesses(context.Background())
			if err != nil {
				t.Fatalf("endPairProcesses() error = %v, want none", err)
			}
			if len(ended) != 0 {
				t.Errorf("endPairProcesses() = %v, want an empty list", ended)
			}
		})
	}
}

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

// The timeout and poll interval of the waits on the window command's processes and files.
const (
	windowTimeout      = time.Minute
	windowPollInterval = 20 * time.Millisecond
)

// fileExists reports whether path can be stat'ed.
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

// settled reports whether the placement entry of the hub's worktree has settled.
func settled(hubPath, worktree string) bool {
	entry, found := kwinplace.ReadPlaces(kwinplace.PlacesPath(fabriclayout.BoltDir(hubPath)))[worktree]
	return found && entry.Settled()
}
