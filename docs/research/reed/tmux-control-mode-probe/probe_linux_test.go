// probe_linux_test.go measures what timed tmux reads of four strand panes cost a hub's tmux server.
// It sets that against one tmux control-mode client that reads the same panes' events for the same time.
// The polling arm replays, as one fresh tmux process per read, the reads lym's timers make, on their default schedule.
// It reads CPU times from /proc, so it builds on Linux only.

package tmuxcontrolprobe

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
)

const (
	// measureWindow is how long each arm reads the server.
	// It stays below a minute so one arm's run, warmup and setup included, fits a test package's 60 s time budget.
	measureWindow = 50 * time.Second

	// warmup lets the panes' output reach its steady rate before an arm starts measuring.
	warmup = 3 * time.Second

	// sessionName is the one session that holds the strand panes and the shell pane below them.
	sessionName = "probe"

	// strandCount is the number of strand panes; the first stands for the orch strand.
	strandCount = 4

	// clockTicksPerSecond is the unit of the CPU times in /proc/<pid>/stat, USER_HZ, which Linux fixes at 100.
	clockTicksPerSecond = 100

	// strandWorkload stands for an agent's terminal UI: it rewrites one 120-byte status line ten times a second.
	strandWorkload = `sh -c 'i=0; while :; do i=$((i+1)); printf "\033[2K\rstrand busy %08d %s\n" "$i" ` +
		`"................................................................................................"; sleep 0.1; done'`

	// The list formats of lym's status read, as its tmux calls spell them.
	sessionPaneWindowFormat = "#{pane_id} #{window_id}"
	paneListFormat          = "#{pane_id} #{pane_dead} #{pane_top} #{pane_width} #{pane_height} #{pane_pid} #{pane_title}\t#{pane_current_command}\t#{pane_start_command}"
	windowPaneFormat        = "#{window_id} #{?#{@lym_own},1,0} #{?#{@lym_group},#{@lym_group},-} #{pane_id} #{pane_dead} #{pane_pid} #{pane_title}\t#{pane_current_command}\t#{pane_start_command}"
	paneGenerationFormat    = "#{session_id}|#{pid}|#{session_created}"

	// subscriptionFormat is what the control client subscribes to for every pane: the facts a status read lists.
	subscriptionFormat = "#{pane_dead} #{pane_pid} #{pane_title} #{pane_current_command}"
)

// reading is one arm's measurement over measureWindow.
type reading struct {
	// tmuxProcesses counts the tmux client processes the arm started.
	tmuxProcesses int
	// clientCPU sums the user and system CPU time of those processes.
	clientCPU time.Duration
	// serverCPU is the CPU time the tmux server spent during the window.
	serverCPU time.Duration
	// callWall sums the wall time of the polling arm's tmux calls, and callWallMax is the longest of them.
	callWall    time.Duration
	callWallMax time.Duration
	// bytesRead counts what the arm read from tmux's standard output.
	bytesRead int64
	// notifications counts the control client's lines by their first word.
	notifications map[string]int
}

// String renders r as the one log line the study's report reads.
func (r reading) String() string {
	line := fmt.Sprintf("tmux processes %d, client CPU %v, server CPU %v, bytes read %d",
		r.tmuxProcesses, r.clientCPU.Round(time.Millisecond), r.serverCPU.Round(time.Millisecond), r.bytesRead)
	if r.tmuxProcesses > 1 {
		line += fmt.Sprintf(", call wall %v (max %v)", r.callWall.Round(time.Millisecond), r.callWallMax.Round(time.Microsecond))
	}
	if r.notifications != nil {
		kinds := make([]string, 0, len(r.notifications))
		for _, kind := range slices.Sorted(maps.Keys(r.notifications)) {
			kinds = append(kinds, fmt.Sprintf("%s=%d", kind, r.notifications[kind]))
		}
		line += ", notifications " + strings.Join(kinds, " ")
	}
	return line
}

// probeServer is one hermetic tmux server holding the study's session.
type probeServer struct {
	tmux string
	key  string
	// pid is the server process.
	pid int
	// window is the id of the window that holds the strand panes.
	window string
}

// startProbeServer starts a server with one session: strandCount panes running strandWorkload above one idle shell pane.
func startProbeServer(t *testing.T, tmux string) probeServer {
	t.Helper()
	server := probeServer{tmux: tmux, key: tmuxkit.Socket(t, tmux)}
	server.mustRun(t, "new-session", "-d", "-s", sessionName, "-x", "200", "-y", "60")
	for range strandCount {
		server.mustRun(t, "split-window", "-d", "-b", "-t", "="+sessionName+":", strandWorkload)
	}
	server.mustRun(t, "select-layout", "-t", "="+sessionName+":", "even-vertical")
	server.window = strings.TrimSpace(server.mustRun(t, "display-message", "-p", "-t", "="+sessionName+":", "#{window_id}"))
	pid, err := strconv.Atoi(strings.TrimSpace(server.mustRun(t, "display-message", "-p", "#{pid}")))
	if err != nil {
		t.Fatalf("parse the server pid: %v", err)
	}
	server.pid = pid
	return server
}

// command returns a tmux command on the server, with an environment that names no enclosing tmux client.
func (s probeServer) command(args ...string) *exec.Cmd {
	cmd := exec.Command(s.tmux, append([]string{"-L", s.key}, args...)...)
	cmd.Env = slices.DeleteFunc(tmuxkit.ServerEnviron(os.Environ()), func(entry string) bool {
		return strings.HasPrefix(entry, "TMUX=") || strings.HasPrefix(entry, "TMUX_PANE=")
	})
	return cmd
}

// mustRun runs a tmux command on the server and returns its output, failing t when it fails.
func (s probeServer) mustRun(t *testing.T, args ...string) string {
	t.Helper()
	out, err := s.command(args...).Output()
	if err != nil {
		t.Fatalf("tmux %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

// cpu returns the server's user and system CPU time so far.
func (s probeServer) cpu(t *testing.T) time.Duration {
	t.Helper()
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(s.pid) + "/stat")
	if err != nil {
		t.Fatalf("read the server's stat: %v", err)
	}
	// The command name in parentheses may hold spaces, so the fields are counted from its closing parenthesis.
	// After it come state, then 10 fields, then utime and stime.
	_, rest, _ := strings.Cut(string(stat), ") ")
	fields := strings.Fields(rest)
	utime, uerr := strconv.ParseInt(fields[11], 10, 64)
	stime, serr := strconv.ParseInt(fields[12], 10, 64)
	if err := errors.Join(uerr, serr); err != nil {
		t.Fatalf("parse the server's CPU times: %v", err)
	}
	return time.Duration(utime+stime) * time.Second / clockTicksPerSecond
}

// statusRead is lym's status read of one session, in the order lym makes its six tmux calls.
// They read the bindings stamp, check the session, read the pane generation and look up the shell window.
// Then they list the shell window's panes and the session's panes.
func (s probeServer) statusRead() [][]string {
	session := "=" + sessionName
	return [][]string{
		{"display-message", "-p", "#{@lym_bindings_build}"},
		{"has-session", "-t", session},
		{"display-message", "-p", "-t", session + ":", paneGenerationFormat},
		{"list-panes", "-s", "-t", session, "-F", sessionPaneWindowFormat},
		{"list-panes", "-t", s.window, "-F", paneListFormat},
		{"list-panes", "-s", "-t", session, "-F", windowPaneFormat},
	}
}

// nameRepairRead is the watchdog's pane-title check of one session, in the order lym makes its five tmux calls.
// They check the session, read the pane generation and look up the shell window.
// Then they list the shell window's panes and the session's panes.
func (s probeServer) nameRepairRead() [][]string {
	session := "=" + sessionName
	return [][]string{
		{"has-session", "-t", session},
		{"display-message", "-p", "-t", session + ":", paneGenerationFormat},
		{"list-panes", "-s", "-t", session, "-F", sessionPaneWindowFormat},
		{"list-panes", "-t", s.window, "-F", paneListFormat},
		{"list-panes", "-s", "-t", session, "-F", windowPaneFormat},
	}
}

// readsDueAt returns the reads lym's timers make in second second of a minute, at their default intervals.
// The orch watcher reads status every 2 s.
// Each other strand's wait loop reads status every 10 s, the loops offset from each other.
// The watchdog sits at its 60 s back-off ceiling.
// Once a minute it reads status for its memory watch, checks pane titles and lists the sessions.
func (s probeServer) readsDueAt(second int) [][]string {
	var reads [][]string
	if second%2 == 0 {
		reads = append(reads, s.statusRead()...)
	}
	for strand := 1; strand < strandCount; strand++ {
		if second%10 == strand*3 {
			reads = append(reads, s.statusRead()...)
		}
	}
	if second == 30 {
		reads = append(reads, s.statusRead()...)
		reads = append(reads, s.nameRepairRead()...)
		reads = append(reads, []string{"list-sessions", "-F", "#{session_name}"})
	}
	return reads
}

// measurePolling runs the reads lym's timers make for measureWindow, each as a fresh tmux process.
func measurePolling(t *testing.T, server probeServer) reading {
	t.Helper()
	var r reading
	serverStart := server.cpu(t)
	start := time.Now()
	for second := range int(measureWindow / time.Second) {
		time.Sleep(time.Until(start.Add(time.Duration(second) * time.Second)))
		for _, args := range server.readsDueAt(second) {
			cmd := server.command(args...)
			called := time.Now()
			out, err := cmd.Output()
			wall := time.Since(called)
			if err != nil {
				t.Fatalf("tmux %s: %v", strings.Join(args, " "), err)
			}
			r.tmuxProcesses++
			r.clientCPU += cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
			r.callWall += wall
			r.callWallMax = max(r.callWallMax, wall)
			r.bytesRead += int64(len(out))
		}
	}
	time.Sleep(time.Until(start.Add(measureWindow)))
	r.serverCPU = server.cpu(t) - serverStart
	return r
}

// measureControlMode attaches one control-mode client for measureWindow and counts what it reads.
// The client subscribes to every pane's status facts.
func measureControlMode(t *testing.T, server probeServer) reading {
	t.Helper()
	r := reading{tmuxProcesses: 1, notifications: map[string]int{}}
	cmd := server.command("-C", "attach-session", "-t", "="+sessionName)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("control client stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("control client stdout: %v", err)
	}
	serverStart := server.cpu(t)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start the control client: %v", err)
	}
	read := make(chan error, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			r.bytesRead += int64(len(line)) + 1
			kind, _, _ := strings.Cut(line, " ")
			r.notifications[kind]++
		}
		read <- scanner.Err()
	}()
	if _, err := io.WriteString(stdin, "refresh-client -B 'strands:%*:"+subscriptionFormat+"'\n"); err != nil {
		t.Fatalf("subscribe the control client: %v", err)
	}
	time.Sleep(measureWindow)
	// End of input detaches a control client, which then exits.
	if err := stdin.Close(); err != nil {
		t.Fatalf("close the control client's input: %v", err)
	}
	if err := <-read; err != nil {
		t.Fatalf("read the control client: %v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("control client: %v", err)
	}
	r.serverCPU = server.cpu(t) - serverStart
	r.clientCPU = cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	return r
}

// TestPollingAgainstControlMode measures both arms twice, alternating, each on a fresh server, and logs each reading.
// It runs only by hand: each arm reads for most of a minute.
// Its subtests run one after another, since a measurement taken beside another would count the other's load.
//
//lym:only darn-write
func TestPollingAgainstControlMode(t *testing.T) {
	tiergate.Require(t, 2)
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not on PATH")
	}
	arms := []struct {
		name    string
		measure func(*testing.T, probeServer) reading
	}{
		{"poll", measurePolling},
		{"control", measureControlMode},
	}
	for run := 1; run <= 2; run++ {
		for _, arm := range arms {
			t.Run(fmt.Sprintf("%s_%d", arm.name, run), func(t *testing.T) {
				server := startProbeServer(t, tmux)
				time.Sleep(warmup)
				r := arm.measure(t, server)
				if r.tmuxProcesses == 1 && r.notifications["%output"] == 0 {
					t.Errorf("control client read no %%output line in %v; want the strands' output", measureWindow)
				}
				t.Logf("%s_%d: %s", arm.name, run, r)
			})
		}
	}
}
