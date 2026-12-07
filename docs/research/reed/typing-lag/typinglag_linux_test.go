// typinglag_linux_test.go measures the time from a key written to an outer terminal to its echo drawn back to it.
// The outer terminal is a pty whose master the test reads, with a tmux client attached on its slave.
// The pane runs the study's pane program, which redraws a screen on each key the way Claude Code does.
// It compares a plain tmux server with a reed server, and the reed server with its options changed one at a time.
// It opens the pty through /dev/ptmx and reads CPU times and the load from /proc, so it builds on Linux only.

package typinglag

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testkit/tmuxkit"
	"golang.org/x/sys/unix"
)

const (
	// keysPerCase is the number of keys each case types.
	keysPerCase = 200

	// interKeyGap is how long the test waits after a key's echo before it types the next key.
	interKeyGap = 30 * time.Millisecond

	// keyTimeout bounds the wait for one key's echo; a key not echoed by then counts as a timeout.
	keyTimeout = 2 * time.Second

	// readyTimeout bounds the wait for the pane program's first frame after the client attaches.
	readyTimeout = 30 * time.Second

	// settleTime is how long the test drains the terminal after an attach or an option change, before it types.
	settleTime = time.Second

	// lymTimeout bounds each lym verb the test runs.
	lymTimeout = 60 * time.Second

	// clientCols and clientRows are the outer terminal's size, a maximized terminal window on a laptop screen.
	clientCols = 200
	clientRows = 50

	// outerTerm and outerColorTerm are the TERM and COLORTERM the outer terminal announces, as Konsole sets them.
	outerTerm      = "xterm-256color"
	outerColorTerm = "truecolor"

	// plainSession is the session of the plain server.
	plainSession = "typist"

	// typistStrand is the role segment of the pane program's strand on the reed server.
	typistStrand = "typist"

	// statusLines is the number of status-format lines a reed server pins.
	statusLines = 3

	// extraSessions is the number of sessions the sessions case adds to the reed server, standing in for a hub's tasks.
	extraSessions = 8

	// extraSessionCommand is what each added session runs.
	extraSessionCommand = "sleep 600"

	// clockTicksPerSecond is the unit of the CPU times in /proc/<pid>/stat, USER_HZ, which Linux fixes at 100.
	clockTicksPerSecond = 100

	// sampleKey is the key whose bytes, from its write to its echo, each case logs.
	sampleKey = keysPerCase / 2

	// sampleLimit caps the logged sample, in bytes.
	sampleLimit = 1500

	// anyMotionTracking is the sequence that asks the outer terminal to report every mouse motion (mode 1003).
	anyMotionTracking = "\x1b[?1003h"

	// motionInterval is the interval between the mouse motion reports the motion case sends.
	// They stand in for a pointer moving over the window.
	motionInterval = 10 * time.Millisecond

	// childSampleInterval is the interval at which a case samples the server's children.
	childSampleInterval = 20 * time.Millisecond

	// busyWindows is the number of busy program windows a busy case opens, standing in for agents at work.
	busyWindows = 4
)

var (
	// statusJobPattern matches a status-format `#()` job whose command is a user option's value, as every job reed pins is.
	statusJobPattern = regexp.MustCompile(`#\(#\{E:@[a-z_]+\}\)`)

	// privateModePattern matches a DEC private mode set or reset, such as a mouse tracking mode tmux turns on.
	privateModePattern = regexp.MustCompile(`\x1b\[\?[0-9;]+[hl]`)
)

// privateModes returns the distinct DEC private mode sets and resets in raw, in the order they first appear.
func privateModes(raw []byte) []string {
	var modes []string
	for _, mode := range privateModePattern.FindAll(raw, -1) {
		if !slices.Contains(modes, string(mode)) {
			modes = append(modes, string(mode))
		}
	}
	return modes
}

// result is one case's measurement.
type result struct {
	// load1 is the 1-minute load average when the case started.
	load1 string
	// latencies holds each echoed key's time from its write to the read that completed its echo.
	latencies []time.Duration
	// timeouts counts the keys not echoed within keyTimeout.
	timeouts int
	// echoBytes sums the bytes read from each key's write to its echo.
	// keyBytes sums those read from each key's write to the next key's.
	echoBytes, keyBytes int
	// syncUpdates counts the synchronized updates tmux opened toward the outer terminal.
	syncUpdates int
	// serverCPU and clientCPU are the CPU time the tmux server and the tmux client spent during the case.
	serverCPU, clientCPU time.Duration
	// sample is what tmux wrote to the outer terminal from sampleKey's write to its echo.
	sample []byte
	// modes holds the distinct DEC private mode sets and resets tmux wrote during the case.
	modes []string
	// childStarts counts the processes the server started during the case, such as its status jobs, as sampling saw them.
	childStarts int
	// serverRead is the bytes the server read per second during the case.
	serverRead int64
}

// String renders r as the one log line the study's report reads.
func (r result) String() string {
	keys := len(r.latencies) + r.timeouts
	sorted := slices.Sorted(slices.Values(r.latencies))
	var sum time.Duration
	for _, latency := range sorted {
		sum += latency
	}
	percentile := func(p float64) time.Duration {
		return sorted[max(0, int(math.Ceil(p*float64(len(sorted))))-1)]
	}
	ms := func(d time.Duration) string {
		return strconv.FormatFloat(float64(d)/float64(time.Millisecond), 'f', 2, 64)
	}
	return fmt.Sprintf("load1 %s, echoed %d of %d, latency ms median %s p90 %s p99 %s max %s mean %s, "+
		"bytes per key to echo %d, bytes per key %d, sync updates %d, server CPU %v, client CPU %v, server child starts %d, "+
		"server reads %d B/s, modes %q",
		r.load1, len(r.latencies), keys,
		ms(percentile(0.5)), ms(percentile(0.9)), ms(percentile(0.99)), ms(sorted[len(sorted)-1]), ms(sum/time.Duration(len(sorted))),
		r.echoBytes/keys, r.keyBytes/keys, r.syncUpdates, r.serverCPU.Round(time.Millisecond), r.clientCPU.Round(time.Millisecond),
		r.childStarts, r.serverRead, r.modes)
}

// serverChildren returns the processes pid's threads have started and not yet reaped.
func serverChildren(pid int) map[int]bool {
	children := map[int]bool{}
	tasks, _ := filepath.Glob("/proc/" + strconv.Itoa(pid) + "/task/*/children")
	for _, task := range tasks {
		listed, err := os.ReadFile(task)
		if err != nil {
			continue
		}
		for _, field := range strings.Fields(string(listed)) {
			if child, err := strconv.Atoi(field); err == nil {
				children[child] = true
			}
		}
	}
	return children
}

// countChildStarts samples pid's children every childSampleInterval until stop closes.
// It then sends the number of children it saw that were not there at its start.
func countChildStarts(pid int, stop <-chan struct{}, started chan<- int) {
	seen := serverChildren(pid)
	count := 0
	ticker := time.NewTicker(childSampleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			started <- count
			return
		case <-ticker.C:
			for child := range serverChildren(pid) {
				if !seen[child] {
					seen[child] = true
					count++
				}
			}
		}
	}
}

// chunk is one read from the outer terminal's pty master and the time it returned.
type chunk struct {
	at   time.Time
	data []byte
}

// The states of textStripper.
const (
	stripText = iota
	stripEscape
	stripCSI
	stripString
	stripStringEscape
	stripCharset
)

// textStripper drops terminal control sequences from a byte stream and keeps its printable text.
// It keeps its state between feeds, so a sequence split across two reads is still dropped whole.
type textStripper struct {
	state int
}

// feed appends the printable text of data to text.
func (s *textStripper) feed(data []byte, text *bytes.Buffer) {
	for _, b := range data {
		switch s.state {
		case stripText:
			switch {
			case b == 0x1b:
				s.state = stripEscape
			case b >= 0x20 && b != 0x7f:
				text.WriteByte(b)
			}
		case stripEscape:
			switch b {
			case '[':
				s.state = stripCSI
			case ']', 'P', '_', '^', 'X':
				s.state = stripString
			case '(', ')', '*', '+', '#', '%':
				s.state = stripCharset
			default:
				s.state = stripText
			}
		case stripCSI:
			if b >= 0x40 && b <= 0x7e {
				s.state = stripText
			}
		case stripString:
			switch b {
			case 0x07:
				s.state = stripText
			case 0x1b:
				s.state = stripStringEscape
			}
		case stripStringEscape:
			if b == '\\' {
				s.state = stripText
			} else {
				s.state = stripString
			}
		case stripCharset:
			s.state = stripText
		}
	}
}

// outerTerminal is a tmux client running on a pty, standing in for the terminal emulator the operator types into.
// It answers none of the queries the client sends, so tmux detects no terminal feature from a reply.
type outerTerminal struct {
	master *os.File
	cmd    *exec.Cmd
	// chunks carries every read from the master, in order, and is closed when a read fails.
	chunks chan chunk
	strip  textStripper
	// raw holds the bytes consumed since the last reset.
	raw bytes.Buffer
	// typed counts the keys typed into the terminal, which is the count the pane program's token follows.
	typed int
}

// startOuterTerminal opens a pty sized clientCols by clientRows.
// It starts argv in dir with the pty as its controlling terminal.
// The environment is the test's, without the engines' variables or an enclosing tmux client.
// It carries the outer terminal's TERM and COLORTERM.
// The process and the master are torn down in t.Cleanup.
func startOuterTerminal(t *testing.T, dir string, argv []string) *outerTerminal {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open /dev/ptmx: %v", err)
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		master.Close()
		t.Fatalf("clear the pty lock: %v", err)
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		master.Close()
		t.Fatalf("read the pty number: %v", err)
	}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Col: clientCols, Row: clientRows}); err != nil {
		master.Close()
		t.Fatalf("size the pty: %v", err)
	}
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(number), os.O_RDWR, 0)
	if err != nil {
		master.Close()
		t.Fatalf("open the pty slave: %v", err)
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.Env = append(slices.DeleteFunc(tmuxkit.ServerEnviron(os.Environ()), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return name == "TMUX" || name == "TMUX_PANE" || name == "TERM" || name == "COLORTERM"
	}), "TERM="+outerTerm, "COLORTERM="+outerColorTerm)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	startErr := cmd.Start()
	slave.Close()
	if startErr != nil {
		master.Close()
		t.Fatalf("start %v on the pty: %v", argv, startErr)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
		_ = master.Close()
	})

	terminal := &outerTerminal{master: master, cmd: cmd, chunks: make(chan chunk, 4096)}
	go func() {
		defer close(terminal.chunks)
		buf := make([]byte, 64*1024)
		for {
			n, err := master.Read(buf)
			if n > 0 {
				terminal.chunks <- chunk{at: time.Now(), data: bytes.Clone(buf[:n])}
			}
			if err != nil {
				return
			}
		}
	}()
	return terminal
}

// consume records c in the terminal's raw bytes and appends its printable text to text.
func (o *outerTerminal) consume(c chunk, text *bytes.Buffer) {
	o.raw.Write(c.data)
	o.strip.feed(c.data, text)
}

// waitForText reads the terminal until the text read since the call holds want, or until timeout passes.
// It returns the time the read that completed want returned, the bytes read, the text read, and whether want arrived.
func (o *outerTerminal) waitForText(want string, timeout time.Duration) (at time.Time, read int, text string, found bool) {
	var printable bytes.Buffer
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case c, open := <-o.chunks:
			if !open {
				return time.Time{}, read, printable.String(), false
			}
			read += len(c.data)
			o.consume(c, &printable)
			if strings.Contains(printable.String(), want) {
				return c.at, read, printable.String(), true
			}
		case <-deadline.C:
			return time.Time{}, read, printable.String(), false
		}
	}
}

// drainFor reads the terminal for d and returns the bytes read.
func (o *outerTerminal) drainFor(d time.Duration) int {
	var discard bytes.Buffer
	read := 0
	deadline := time.NewTimer(d)
	defer deadline.Stop()
	for {
		select {
		case c, open := <-o.chunks:
			if !open {
				return read
			}
			read += len(c.data)
			o.consume(c, &discard)
			discard.Reset()
		case <-deadline.C:
			return read
		}
	}
}

// awaitReady waits for the pane program's frame to reach the terminal, then drains it for settleTime.
// It returns the distinct DEC private mode sets and resets tmux wrote from its start to then.
func awaitReady(t *testing.T, terminal *outerTerminal) []string {
	t.Helper()
	if _, _, text, found := terminal.waitForText(readyText, readyTimeout); !found {
		t.Fatalf("the pane program's frame never reached the outer terminal within %v; its text ends %q", readyTimeout, tail(text, 600))
	}
	terminal.drainFor(settleTime)
	return privateModes(terminal.raw.Bytes())
}

// sendMouseMotion writes an SGR mouse motion report with no button held to the terminal every motionInterval.
// It stops when stop closes.
// The pointer sweeps across the middle row of the window.
// It closes done when it returns.
func sendMouseMotion(terminal *outerTerminal, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	ticker := time.NewTicker(motionInterval)
	defer ticker.Stop()
	for column := 0; ; column = (column + 1) % clientCols {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if _, err := fmt.Fprintf(terminal.master, "\x1b[<35;%d;%dM", column+1, clientRows/2); err != nil {
				return
			}
		}
	}
}

// tail returns at most the last n bytes of s.
func tail(s string, n int) string {
	return s[max(0, len(s)-n):]
}

// measureTyping types keysPerCase keys into the terminal, one after another, and measures each key's echo.
// serverPID is the tmux server's process.
// With motion set, the terminal reports a mouse moving over the window all through the case.
func measureTyping(t *testing.T, terminal *outerTerminal, serverPID int, motion bool) result {
	t.Helper()
	r := result{load1: load1(t)}
	terminal.raw.Reset()
	serverStart, clientStart := processCPU(t, serverPID), processCPU(t, terminal.cmd.Process.Pid)
	readStart, began := serverReadBytes(t, serverPID), time.Now()
	stopSampling, childStarts := make(chan struct{}), make(chan int)
	go countChildStarts(serverPID, stopSampling, childStarts)
	if motion {
		stop, done := make(chan struct{}), make(chan struct{})
		go sendMouseMotion(terminal, stop, done)
		defer func() {
			close(stop)
			<-done
		}()
	}
	for k := range keysPerCase {
		sampleStart := terminal.raw.Len()
		sent := time.Now()
		if _, err := terminal.master.Write([]byte{byte('a' + terminal.typed%26)}); err != nil {
			t.Fatalf("type key %d: %v", k, err)
		}
		terminal.typed++
		at, read, _, found := terminal.waitForText(tokenFor(terminal.typed), keyTimeout)
		r.echoBytes += read
		r.keyBytes += read
		if k == sampleKey {
			r.sample = bytes.Clone(terminal.raw.Bytes()[sampleStart:])
		}
		if !found {
			r.timeouts++
			continue
		}
		r.latencies = append(r.latencies, at.Sub(sent))
		r.keyBytes += terminal.drainFor(interKeyGap)
	}
	close(stopSampling)
	r.childStarts = <-childStarts
	r.serverRead = int64(float64(serverReadBytes(t, serverPID)-readStart) / time.Since(began).Seconds())
	r.serverCPU = processCPU(t, serverPID) - serverStart
	r.clientCPU = processCPU(t, terminal.cmd.Process.Pid) - clientStart
	r.syncUpdates = bytes.Count(terminal.raw.Bytes(), []byte(syncBegin))
	r.modes = privateModes(terminal.raw.Bytes())
	if len(r.latencies) == 0 || r.timeouts > keysPerCase/10 {
		t.Fatalf("%d of %d keys were not echoed within %v", r.timeouts, keysPerCase, keyTimeout)
	}
	return r
}

// logResult logs r as the case's line and its sample key's bytes.
func logResult(t *testing.T, name string, r result) {
	t.Helper()
	t.Logf("%s: %s", name, r)
	t.Logf("%s: key %d wrote %d bytes before its echo, first %d: %q", name, sampleKey, len(r.sample), min(len(r.sample), sampleLimit), r.sample[:min(len(r.sample), sampleLimit)])
}

// load1 returns the 1-minute load average.
func load1(t *testing.T) string {
	t.Helper()
	loadavg, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		t.Fatalf("read the load average: %v", err)
	}
	return strings.Fields(string(loadavg))[0]
}

// processCPU returns the user and system CPU time pid has spent so far.
func processCPU(t *testing.T, pid int) time.Duration {
	t.Helper()
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		t.Fatalf("read the stat of %d: %v", pid, err)
	}
	// The command name in parentheses may hold spaces, so the fields are counted from its closing parenthesis.
	// After it come state, then 10 fields, then utime and stime.
	_, rest, _ := strings.Cut(string(stat), ") ")
	fields := strings.Fields(rest)
	utime, uerr := strconv.ParseInt(fields[11], 10, 64)
	stime, serr := strconv.ParseInt(fields[12], 10, 64)
	if uerr != nil || serr != nil {
		t.Fatalf("parse the CPU times of %d: %v %v", pid, uerr, serr)
	}
	return time.Duration(utime+stime) * time.Second / clockTicksPerSecond
}

// tmuxOn runs one tmux command on the server key and returns its output, failing t when it fails.
func tmuxOn(t *testing.T, tmux, key string, args ...string) string {
	t.Helper()
	cmd := exec.Command(tmux, append([]string{"-L", key}, args...)...)
	cmd.Env = slices.DeleteFunc(tmuxkit.ServerEnviron(os.Environ()), func(entry string) bool {
		return strings.HasPrefix(entry, "TMUX=") || strings.HasPrefix(entry, "TMUX_PANE=")
	})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// serverPID returns the process of the tmux server on key.
func serverPID(t *testing.T, tmux, key string) int {
	t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(tmuxOn(t, tmux, key, "display-message", "-p", "#{pid}")))
	if err != nil {
		t.Fatalf("parse the server pid: %v", err)
	}
	return pid
}

// runLym runs the lym binary with args in dir and fails t unless it exits zero.
func runLym(t *testing.T, lym, dir string, args ...string) {
	t.Helper()
	out, code, err := lymbin.Run(lym, dir, lymTimeout, args...)
	if err != nil || code != 0 {
		t.Fatalf("lym %s = %d, %v; output: %s", strings.Join(args, " "), code, err, out)
	}
}

// paneProgramCommand returns the shell line that runs this test binary as the pane program role names.
func paneProgramCommand(t *testing.T, role string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("resolve the test binary: %v", err)
	}
	sh := shell.ForGOOS()
	return sh.WithEnv(typistEnv, role, sh.Invoke(exe))
}

// serverReadBytes returns the bytes pid has read so far, most of them a tmux server's panes' output.
func serverReadBytes(t *testing.T, pid int) int64 {
	t.Helper()
	io, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/io")
	if err != nil {
		t.Fatalf("read the io of %d: %v", pid, err)
	}
	for _, line := range strings.Split(string(io), "\n") {
		if value, found := strings.CutPrefix(line, "rchar: "); found {
			read, err := strconv.ParseInt(value, 10, 64)
			if err != nil {
				t.Fatalf("parse the rchar of %d: %v", pid, err)
			}
			return read
		}
	}
	t.Fatalf("the io of %d holds no rchar", pid)
	return 0
}

// startBusyWindows opens busyWindows windows running the busy program in the session, none of them shown.
func startBusyWindows(t *testing.T, tmux, key, session, busy string) {
	t.Helper()
	for i := range busyWindows {
		tmuxOn(t, tmux, key, "new-window", "-d", "-t", "="+session+":", "-n", fmt.Sprintf("busy-%d", i), busy)
	}
}

// stopBusyWindows closes the windows startBusyWindows opened in the session.
func stopBusyWindows(t *testing.T, tmux, key, session string) {
	t.Helper()
	for i := range busyWindows {
		tmuxOn(t, tmux, key, "kill-window", "-t", fmt.Sprintf("=%s:busy-%d", session, i))
	}
}

// statusFormats returns the server's status-format lines, as tmux holds them.
func statusFormats(t *testing.T, tmux, key string) []string {
	t.Helper()
	formats := make([]string, statusLines)
	for line := range statusLines {
		option := fmt.Sprintf("status-format[%d]", line)
		formats[line] = strings.TrimSuffix(tmuxOn(t, tmux, key, "show-options", "-gv", option), "\n")
		if !strings.HasPrefix(formats[line], "#[") {
			t.Fatalf("%s reads %q; want the format itself, unquoted", option, tail(formats[line], 200))
		}
	}
	return formats
}

// setStatusFormats sets the server's status-format lines to formats.
func setStatusFormats(t *testing.T, tmux, key string, formats []string) {
	t.Helper()
	for line, format := range formats {
		tmuxOn(t, tmux, key, "set-option", "-g", fmt.Sprintf("status-format[%d]", line), format)
	}
}

// reedVariant is one change to the reed server a case measures, and the step that takes it back.
type reedVariant struct {
	name           string
	apply, restore func()
}

// TestTypingLag types into a pane program through a plain tmux server and through a reed server.
// It logs each case's echo times, and the terminal modes each attach turned on.
// The reed cases share one server and one attached client, and each changes one thing:
// reed as it boots, the mouse off, extraSessions more sessions, the status line's `#()` jobs removed, and busy windows.
// The busy windows are busyWindows hidden windows running the busy program.
// They run in one order and then in the reverse order, so a drift over the call weighs on every case alike.
// The plain case runs first and, after the reed server is down, last, each time without and with the busy windows.
// When the reed attach turned on any-motion mouse tracking, a further case types while a mouse moves over the window.
// The terminal then reports the motion, as a terminal in that mode does.
// Each call measures every case twice; the study's repeats are separate calls.
// It runs only by hand.
// Its cases run one after another, since a case measured beside another would count the other's load.
//
//lym:only darn-write
func TestTypingLag(t *testing.T) {
	tiergate.Require(t, 2)
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("tmux not on PATH")
	}
	t.Logf("tmux %s", strings.TrimSpace(mustOutput(t, tmux, "-V")))
	typist := paneProgramCommand(t, typistRole)
	busy := paneProgramCommand(t, busyRole)
	start := time.Now()
	measure := func(name string, terminal *outerTerminal, pid int, motion bool) {
		t.Helper()
		t.Logf("%s starts at +%v", name, time.Since(start).Round(time.Second))
		logResult(t, name, measureTyping(t, terminal, pid, motion))
	}

	plainKey := tmuxkit.Socket(t, tmux)
	tmuxOn(t, tmux, plainKey, "new-session", "-d", "-s", plainSession, "-x", strconv.Itoa(clientCols), "-y", strconv.Itoa(clientRows), typist)
	plain := startOuterTerminal(t, "", []string{tmux, "-L", plainKey, "attach-session", "-t", "=" + plainSession})
	t.Logf("plain attach modes: %q", awaitReady(t, plain))
	plainPID := serverPID(t, tmux, plainKey)
	measure("plain_1", plain, plainPID, false)
	startBusyWindows(t, tmux, plainKey, plainSession, busy)
	plain.drainFor(settleTime)
	measure("plain_busy_1", plain, plainPID, false)
	stopBusyWindows(t, tmux, plainKey, plainSession)

	lym := lymbin.Build(t)
	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := hub.PrimeWorktree()
	key := reedengine.ServerName(hub.Path)
	tmuxkit.KillOnCleanup(t, tmux, key)
	t.Cleanup(func() { _, _, _ = lymbin.Run(lym, prime, lymTimeout, "reed", "down") })
	runLym(t, lym, prime, "reed", "add", "--cmd", typist, "--name", typistStrand, "--focus")
	reed := startOuterTerminal(t, prime, []string{lym, "reed", "attach"})
	attachModes := awaitReady(t, reed)
	t.Logf("reed attach modes: %q", attachModes)
	pid := serverPID(t, tmux, key)
	for _, line := range strings.Split(tmuxOn(t, tmux, key, "show-options", "-g"), "\n") {
		if strings.HasPrefix(line, "mouse ") || strings.HasPrefix(line, "status") || (strings.HasPrefix(line, "@lym_") && strings.Contains(line, "_command ")) {
			t.Logf("reed server option: %s", line)
		}
	}
	formats := statusFormats(t, tmux, key)
	jobs := 0
	stripped := make([]string, len(formats))
	for line, format := range formats {
		jobs += len(statusJobPattern.FindAllString(format, -1))
		stripped[line] = statusJobPattern.ReplaceAllString(format, "")
	}
	if jobs == 0 {
		t.Fatal("the reed server's status-format lines hold no #() job; want the jobs reed pins")
	}
	t.Logf("the reed server's status-format lines hold %d #() jobs", jobs)

	if slices.Contains(attachModes, anyMotionTracking) {
		measure("reed_mouse_motion", reed, pid, true)
	} else {
		t.Logf("the reed attach turned on no any-motion mouse tracking, so no motion case runs")
	}

	variants := []reedVariant{
		{name: "reed", apply: func() {}, restore: func() {}},
		{
			name:    "reed_mouse_off",
			apply:   func() { tmuxOn(t, tmux, key, "set-option", "-g", "mouse", "off") },
			restore: func() { tmuxOn(t, tmux, key, "set-option", "-g", "mouse", "on") },
		},
		{
			name: "reed_sessions",
			apply: func() {
				for i := range extraSessions {
					tmuxOn(t, tmux, key, "new-session", "-d", "-s", fmt.Sprintf("extra-%d", i),
						"-x", strconv.Itoa(clientCols), "-y", strconv.Itoa(clientRows), extraSessionCommand)
				}
			},
			restore: func() {
				for i := range extraSessions {
					tmuxOn(t, tmux, key, "kill-session", "-t", fmt.Sprintf("=extra-%d", i))
				}
			},
		},
		{
			name:    "reed_no_jobs",
			apply:   func() { setStatusFormats(t, tmux, key, stripped) },
			restore: func() { setStatusFormats(t, tmux, key, formats) },
		},
		{
			name:    "reed_busy",
			apply:   func() { startBusyWindows(t, tmux, key, reedengine.SessionName(prime), busy) },
			restore: func() { stopBusyWindows(t, tmux, key, reedengine.SessionName(prime)) },
		},
	}
	reversed := slices.Clone(variants)
	slices.Reverse(reversed)
	order := slices.Concat(variants, reversed)
	for i, variant := range order {
		variant.apply()
		reed.drainFor(settleTime)
		measure(fmt.Sprintf("%s_%d", variant.name, i/len(variants)+1), reed, pid, false)
		variant.restore()
	}

	runLym(t, lym, prime, "reed", "down")
	startBusyWindows(t, tmux, plainKey, plainSession, busy)
	plain.drainFor(settleTime)
	measure("plain_busy_2", plain, plainPID, false)
	stopBusyWindows(t, tmux, plainKey, plainSession)
	plain.drainFor(settleTime)
	measure("plain_2", plain, plainPID, false)
}

// mustOutput runs name with args and returns its output, failing t when it fails.
func mustOutput(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		t.Fatalf("%s %s: %v", name, strings.Join(args, " "), err)
	}
	return string(out)
}
