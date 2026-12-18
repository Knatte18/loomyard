// main_integration_linux_test.go holds the kit's tests that find processes through /proc, which only Linux has.

package testmain

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func requireTmux(t *testing.T) string {
	t.Helper()
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not on PATH")
	}
	return tmux
}

func hasServer(tmux, key string) bool {
	return execkit.Command(tmux, "-L", key, "has-session").Run() == nil
}

// TestSweep_KillsServersAndPaneTreesUnderItsDirectoryOnly pins the sweep's reach.
// The server under its directory goes, with a pane child that ignores the hangup `kill-server` sends.
// A server elsewhere stays.
func TestSweep_KillsServersAndPaneTreesUnderItsDirectoryOnly(t *testing.T) {
	tiergate.Require(t, 2)
	tmux := requireTmux(t)
	dir, err := lymtemp.MkdirTemp(dirPrefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	// A sleep length unique to this process names the pane child among every process on the host.
	payload := []string{"sleep", strconv.Itoa(1_000_000 + os.Getpid())}
	immune := fmt.Sprintf("trap '' HUP; %s & wait", strings.Join(payload, " "))
	start := execkit.Command(tmux, "-L", "swept", "new-session", "-d", "-s", "kit", "sh", "-c", immune)
	start.Env = append(os.Environ(), "TMUX_TMPDIR="+dir)
	if out, err := start.CombinedOutput(); err != nil {
		t.Fatalf("start server: %v\n%s", err, out)
	}
	has := execkit.Command(tmux, "-L", "swept", "has-session")
	has.Env = start.Env
	if err := has.Run(); err != nil {
		t.Fatalf("server not running before the sweep: %v", err)
	}
	runsPayload := func(pid int) bool {
		argv, ok := ProcArgv(pid)
		return ok && slices.Equal(argv, payload)
	}
	child := 0
	for deadline := time.Now().Add(5 * time.Second); child == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		for _, pid := range Pids() {
			if runsPayload(pid) {
				child = pid
				t.Cleanup(func() { _ = proc.KillPID(pid) })
			}
		}
	}
	if child == 0 {
		t.Fatalf("pane child %q never started", payload)
	}

	// The second server lives under this binary's own TMUX_TMPDIR, outside the swept directory.
	other := "lymsweep-" + strconv.Itoa(os.Getpid())
	RegisterKey(other)
	t.Cleanup(func() { KillServer(tmux, other) })
	if out, err := execkit.Command(tmux, "-f", os.DevNull, "-L", other, "new-session", "-d", "-s", "kit").CombinedOutput(); err != nil {
		t.Fatalf("start second server: %v\n%s", err, out)
	}

	sweep(dir, os.Getuid())

	after := execkit.Command(tmux, "-L", "swept", "has-session")
	after.Env = start.Env
	if after.Run() == nil {
		t.Error("server under the swept directory survived the sweep")
	}
	// A killed process lingers until the kernel delivers the signal, so its exit is awaited briefly.
	for deadline := time.Now().Add(2 * time.Second); runsPayload(child); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("pane child %d ignoring the hangup survived the sweep", child)
			break
		}
	}
	if !hasServer(tmux, other) {
		t.Error("the sweep killed a server outside its own directory")
	}
	if _, err := os.Lstat(filepath.Join(socketDir(dir, os.Getuid()), "swept")); !os.IsNotExist(err) {
		t.Errorf("socket file under the swept directory survived the sweep: %v", err)
	}
	if _, err := os.Lstat(socketPath(other)); err != nil {
		t.Errorf("the sweep removed a socket file outside its own directory: %v", err)
	}
}

func TestAfterRun_LeftoverProcesses(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	dir, err := lymtemp.MkdirTemp(dirPrefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	// Each process starts no child of its own:
	// a child forked after afterRun's last scan would outlive the kill of its parent and outlast the test.
	start := func(cmd *exec.Cmd) *exec.Cmd {
		cmd.Dir = dir
		if err := cmd.Start(); err != nil {
			t.Fatalf("start %v: %v", cmd.Args, err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd
	}
	stray := start(execkit.Command("sleep", "60"))
	// The watchdog stand-in blocks in the shell's read builtin on a pipe the test holds open.
	watchdogCmd := execkit.Command("sh", "-c", "read -r line", "x", "reed", "watchdog")
	hold, err := watchdogCmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hold.Close() })
	watchdog := start(watchdogCmd)

	var out strings.Builder
	code := afterRun(&out, dir, 0, 0, 100*time.Millisecond, func() {}, func() error { return os.RemoveAll(dir) })

	if code != 1 {
		t.Errorf("afterRun code = %d; want 1 for a stray process", code)
	}
	want := fmt.Sprintf("testmain: process %d left running by the package in %s: %q\n", stray.Process.Pid, dir, []string{"sleep", "60"})
	if !strings.Contains(out.String(), want) {
		t.Errorf("output %q does not name the stray process by pid, cwd and argv (want %q)", out.String(), want)
	}
	// The landing gate reruns a package failed by this line alone, so the gate's reader must know it.
	if !gateslot.IsLeakedProcessLine(want) {
		t.Errorf("gateslot.IsLeakedProcessLine(%q) = false; want the stray process's line read as a leaked process", want)
	}
	if strings.Contains(out.String(), fmt.Sprintf("process %d left running", watchdog.Process.Pid)) {
		t.Errorf("output %q names the watchdog process, which must not fail the package", out.String())
	}
	for name, cmd := range map[string]*exec.Cmd{"stray": stray, "watchdog": watchdog} {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("%s process exited cleanly; want it killed by afterRun", name)
			}
		case <-time.After(10 * time.Second):
			t.Errorf("%s process still running after afterRun", name)
		}
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("directory survived afterRun: %v", err)
	}

	for _, tt := range []struct {
		argv []string
		want bool
	}{
		{[]string{"lym", "reed", "watchdog", "--hub", "/x"}, true},
		{[]string{"sh", "-c", "sleep 60", "x", "reed", "watchdog"}, true},
		{[]string{"lym", "reed", "up"}, false},
		{[]string{"watchdog", "reed"}, false},
		{[]string{"reed"}, false},
		{nil, false},
	} {
		if got := IsWatchdog(tt.argv); got != tt.want {
			t.Errorf("IsWatchdog(%q) = %v; want %v", tt.argv, got, tt.want)
		}
	}
}

// TestAfterRun_ProcessOfAnEarlierRun pins which processes count as an earlier run's.
// One started before the run, and a child it forks later, are killed and named as machine findings.
// Neither fails the run, and the run does not wait for them to exit.
// One started in the run's own first tick fails the run.
func TestAfterRun_ProcessOfAnEarlierRun(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()

	const (
		earlierFinding = "testmain: machine finding, this package is not failed for it: process %d in %s belongs to a process tree older than this test binary, so an earlier run whose directory had this path left it; it is killed: %q\n"
		leftFinding    = "testmain: process %d left running by the package in %s: %q\n"
		// A wait on an earlier run's process lasts until that process exits by itself.
		// The output then leaves it unnamed.
		longGrace = 2 * time.Minute
	)
	sleeper := []string{"sleep", "60"}
	// The shell forks its lasting child several clock ticks after its own start,
	// and it blocks on a pipe the test holds open if that child is killed first.
	forker := []string{"sh", "-c", "sleep 0.1; sleep 60 & wait; read -r line"}

	tests := []struct {
		name string
		argv []string
		// forksSleeper makes the case wait for the sleeper child of argv's process.
		forksSleeper bool
		// ticksAfterStart is the run's start, counted from the start of argv's process.
		ticksAfterStart uint64
		grace           time.Duration
		wantCode        int
		wantFinding     string
	}{
		{"StartedBeforeTheRun", sleeper, false, 1, longGrace, 0, earlierFinding},
		{"ChildForkedAfterTheRunStarted", forker, true, 1, longGrace, 0, earlierFinding},
		{"StartedInTheRunStartTick", sleeper, false, 0, 100 * time.Millisecond, 1, leftFinding},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := lymtemp.MkdirTemp(dirPrefix)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(dir) })

			cmd := execkit.Command(tt.argv[0], tt.argv[1:]...)
			cmd.Dir = dir
			hold, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = hold.Close() })
			if err := cmd.Start(); err != nil {
				t.Fatalf("start %v: %v", cmd.Args, err)
			}
			t.Cleanup(func() { _ = cmd.Process.Kill() })
			started, ok := procStartTicks(cmd.Process.Pid)
			if !ok {
				t.Fatalf("procStartTicks(%d) found no start time", cmd.Process.Pid)
			}
			want := []string{fmt.Sprintf(tt.wantFinding, cmd.Process.Pid, dir, tt.argv)}

			child := 0
			if tt.forksSleeper {
				for deadline := time.Now().Add(10 * time.Second); child == 0; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("%v never forked %v", tt.argv, sleeper)
					}
					for _, pid := range Pids() {
						ppid, _ := ProcPPID(pid)
						if argv, _ := ProcArgv(pid); ppid == cmd.Process.Pid && slices.Equal(argv, sleeper) {
							child = pid
							t.Cleanup(func() { _ = proc.KillPID(pid) })
						}
					}
				}
				want = append(want, fmt.Sprintf(tt.wantFinding, child, dir, sleeper))
			}

			var out strings.Builder
			code := afterRun(&out, dir, 0, started+tt.ticksAfterStart, tt.grace, func() {}, func() error { return os.RemoveAll(dir) })

			if code != tt.wantCode {
				t.Errorf("afterRun code = %d; want %d", code, tt.wantCode)
			}
			// The scan lists processes in no order a test can rely on, so the lines are compared sorted.
			got := slices.Sorted(strings.Lines(out.String()))
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("afterRun output lines = %q; want %q", got, want)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err == nil {
					t.Errorf("%v exited cleanly; want it killed by afterRun", tt.argv)
				}
			case <-time.After(10 * time.Second):
				t.Errorf("%v still running after afterRun", tt.argv)
			}
			if child == 0 {
				return
			}
			// A killed process stays a zombie until its new parent reaps it.
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if state, ok := ProcState(child); !ok || state == "Z" {
					break
				}
				if time.Now().After(deadline) {
					t.Errorf("child %d of %v still running after afterRun", child, tt.argv)
					break
				}
			}
		})
	}
}

// TestProcStartTicks_FollowsTheUptimeClock pins the start time read against /proc/uptime:
// the test binary started before now, and a child started now reads a start time within the read around its launch.
// Linux counts both in 1/100 s since boot.
// It also pins that Main kept the binary's own start time as the run's start.
func TestProcStartTicks_FollowsTheUptimeClock(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	uptimeTicks := func() uint64 {
		raw, err := os.ReadFile("/proc/uptime")
		if err != nil {
			t.Fatal(err)
		}
		// The first field is seconds with two decimals, so dropping the point gives hundredths.
		seconds, _, _ := strings.Cut(string(raw), " ")
		ticks, err := strconv.ParseUint(strings.Replace(seconds, ".", "", 1), 10, 64)
		if err != nil {
			t.Fatalf("parse /proc/uptime %q: %v", raw, err)
		}
		return ticks
	}

	own, ok := procStartTicks(os.Getpid())
	before := uptimeTicks()
	if !ok || own == 0 || own > before {
		t.Errorf("procStartTicks(own pid) = %d, %v; want a nonzero start no later than %d", own, ok, before)
	}
	if runStart != own {
		t.Errorf("run start Main kept = %d; want the binary's own start %d", runStart, own)
	}
	child := execkit.Command("sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatalf("start %v: %v", child.Args, err)
	}
	t.Cleanup(func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	})
	got, ok := procStartTicks(child.Process.Pid)
	if after := uptimeTicks(); !ok || got < before || got > after {
		t.Errorf("procStartTicks(child) = %d, %v; want a start from %d to %d", got, ok, before, after)
	}
}
