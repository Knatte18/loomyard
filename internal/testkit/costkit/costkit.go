// Package costkit measures what one test binary's run costs and prints it as the cost line `internal/testcost` declares.
//
// testmain.Main calls Start before the tests run and Report once they have run,
// so every package whose TestMain runs through it is measured.
// The kit counts what a run costs in terms that do not depend on the machine or its load:
//
//   - every git process started anywhere in the binary's process tree.
//     Start points git's trace2 event target at a datagram socket in the run directory,
//     and the kit counts each process's start event.
//     A git that sets its own event target, or runs with an environment that drops the variable, goes uncounted.
//   - every process a kit starts itself, through CountProcess, and every tmux server, through CountTmuxServer.
//     A test's own commands count this way too, built through the execkit kit.
//     A process the code under test starts outside git, or one a test starts around that kit, goes uncounted.
//   - the time the binary's goroutines spend in time.Sleep, sampled from their stacks once per sleepSamplePeriod.
//     The pollkit kit's polls wait in time.Sleep, so they count.
//     A wait on a timer inside a select or a channel receive is no sleep and goes uncounted,
//     such as a timeout that passes only when a test fails, or a window a test waits out to see nothing happen.
//
// Report adds the CPU time of the binary and of every child it waited for, on Linux and macOS, and prints the line.
// On Linux it also adds the counts the kernel keeps:
// the bytes and calls of read and write of the binary and every child it reaped,
// and the page faults and context switches of those children.
// The CPU time, page faults and context switches of a build handed to DiscountBuild are taken off them.
// They depend on the build cache.
// The build's I/O stays in, since the kernel keeps no reaped child's I/O apart.
// Snapshot reads the same figures without ending the measurement.
//
// On Linux, Start makes the binary a child subreaper.
// A daemon a test starts, such as a tmux server, is then reparented to the binary when its starter exits,
// and its figures join the binary's once it is reaped.
// The kernel hands such an orphan to the binary's main thread, and the kit keeps the main goroutine on that thread.
// No test runs on the main goroutine, so until Report the main thread's only children are adopted orphans.
// On each child's exit until Report the kit reaps the main thread's exited children,
// and it never takes a child a test started from that child's Wait.
// Where the kernel lists no thread's children, the binary is no subreaper,
// and an orphan's figures go to whichever process adopts it.
//
// A binary that inherits a trace2 event target leaves it as it is.
// Its git events then reach whoever set it, such as the parent of a test binary re-executed as a helper.
// Such a binary cannot count its git calls and prints no cost line.
// Nor does one off Windows whose socket did not open.
//
// A git census run passes the test binary the flag -costkit.git-census=<file>.
// The kit then writes four trace2 events of every git process it counts to the file, one event per line:
// start, cmd_name, def_repo and def_param, which give the process's argv, subcommand, repository and variables.
// The flag -costkit.git-census-env=<names> lists the environment variables each def_param event records.
// One such variable is a fixture marker, which tells fixture setup from code under test.
//
// The kit starts no process, so it is no exception to the Testkit Invariant's `os/exec` ban.
package costkit

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/testcost"
)

const (
	// traceSocketName is the datagram socket in the run directory that git's trace2 events go to.
	traceSocketName = "git-trace2.sock"
	// trace2EventEnv names git's trace2 event target.
	trace2EventEnv = "GIT_TRACE2_EVENT"
	// trace2EnvVarsEnv names git's list of environment variables each trace2 event target records.
	trace2EnvVarsEnv = "GIT_TRACE2_ENV_VARS"
	// traceDatagramLimit is the largest trace2 event the kit reads whole; a longer one is cut, its start kept.
	traceDatagramLimit = 64 << 10
	// traceDrain is how long Report goes on reading the events git sent before it, once no more are expected.
	traceDrain = 20 * time.Millisecond //lym:one-shot one read deadline per test binary, at its end
	// sleepSamplePeriod is how often the kit reads every goroutine's state.
	// A sleep shorter than it is caught in proportion to its length, so the sum stays true over many sleeps.
	sleepSamplePeriod = time.Second
	// stackBufferLimit caps the buffer a sample reads the goroutine stacks into; a sample past it counts what fits.
	stackBufferLimit = 64 << 20
)

// gitStartEvent marks the trace2 event a git process sends once as it starts.
var gitStartEvent = []byte(`"event":"start"`)

// censusEvents mark the trace2 events a git census writes:
// the process's argv, its subcommand, its repository and the environment variables it records.
var censusEvents = [][]byte{gitStartEvent, []byte(`"event":"cmd_name"`), []byte(`"event":"def_repo"`), []byte(`"event":"def_param"`)}

// The flags of a git census run; with gitCensusFile empty the run writes no census.
var (
	gitCensusFile = flag.String("costkit.git-census", "",
		"file a git census writes the start, cmd_name, def_repo and def_param trace2 events of every git process to")
	gitCensusEnv = flag.String("costkit.git-census-env", "",
		"comma-separated environment variables whose values a git census records for each git process")
)

// sleepingGoroutine marks a goroutine asleep in time.Sleep in a stack dump's header line, such as `goroutine 7 [sleep]:`.
var sleepingGoroutine = []byte(" [sleep")

var (
	processes   atomic.Int64
	gitCalls    atomic.Int64
	tmuxServers atomic.Int64
	// sleepNanos sums the sampled sleep of every goroutine, in nanoseconds.
	sleepNanos atomic.Int64
	// buildUserNanos and buildSystemNanos sum the CPU time of the discounted builds, in nanoseconds.
	buildUserNanos   atomic.Int64
	buildSystemNanos atomic.Int64

	// runningMu guards running, the measurement Start began and Report ends.
	runningMu sync.Mutex
	running   *measurement
)

// measurement is the readers one Start began.
type measurement struct {
	// trace is the socket git's trace2 events arrive on; nil where none was opened.
	trace     *net.UnixConn
	traceDone chan struct{}
	stop      chan struct{}
	sampled   chan struct{}
	// uncounted is set when git calls cannot be counted, so the run has no cost line.
	uncounted bool
	// census is the git census file and censusOut its writer; both nil outside a census run.
	census    *os.File
	censusOut *bufio.Writer
}

// Start begins measuring this test binary's run, with dir its run directory.
// It points git's trace2 event target at a socket in dir and starts the sleep sampler.
// An inherited target is left as it is, and no socket is opened.
// A socket that cannot be opened, as on Windows, leaves git calls uncounted and says so on stderr off Windows.
func Start(dir string) {
	runningMu.Lock()
	defer runningMu.Unlock()
	m := &measurement{traceDone: make(chan struct{}), stop: make(chan struct{}), sampled: make(chan struct{})}
	if os.Getenv(trace2EventEnv) != "" {
		m.uncounted = true
		close(m.traceDone)
	} else {
		m.openCensus()
		m.listen(filepath.Join(dir, traceSocketName))
	}
	if !m.uncounted {
		startReaping()
	}
	go m.sampleSleep()
	running = m
}

// openCensus opens the git census file a census run's flags name and sets the variables git's events record.
// It parses the test binary's flags, which the run would otherwise parse once its tests start.
// A file that cannot be created leaves the run without a census and says so on stderr.
func (m *measurement) openCensus() {
	if !flag.Parsed() {
		flag.Parse()
	}
	if *gitCensusFile == "" {
		return
	}
	file, err := os.Create(*gitCensusFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "costkit: no git census is written: %v\n", err)
		return
	}
	m.census = file
	m.censusOut = bufio.NewWriter(file)
	if *gitCensusEnv != "" {
		os.Setenv(trace2EnvVarsEnv, *gitCensusEnv)
	}
}

// writeCensus writes event to the git census when it is one of censusEvents.
func (m *measurement) writeCensus(event []byte) {
	for _, kind := range censusEvents {
		if bytes.Contains(event, kind) {
			m.censusOut.Write(bytes.TrimRight(event, "\n"))
			m.censusOut.WriteByte('\n')
			return
		}
	}
}

// closeCensus flushes and closes the git census file, and unsets the variables openCensus set.
func (m *measurement) closeCensus() {
	if m.census == nil {
		return
	}
	if err := m.censusOut.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "costkit: write the git census: %v\n", err)
	}
	if err := m.census.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "costkit: close the git census: %v\n", err)
	}
	if *gitCensusEnv != "" {
		os.Unsetenv(trace2EnvVarsEnv)
	}
}

// listen opens the trace socket at path, points git's event target at it and starts its reader.
func (m *measurement) listen(path string) {
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err == nil {
		m.trace = conn
		os.Setenv(trace2EventEnv, "af_unix:dgram:"+path)
		go m.readTrace()
		return
	}
	if runtime.GOOS != "windows" {
		m.uncounted = true
		fmt.Fprintf(os.Stderr, "costkit: git calls go uncounted, so no cost line is printed, since the trace socket did not open: %v\n", err)
	}
	close(m.traceDone)
}

// CountProcess counts one process a kit starts itself.
func CountProcess() {
	processes.Add(1)
}

// CountTmuxServer counts one tmux server a kit starts, which is a process too.
func CountTmuxServer() {
	tmuxServers.Add(1)
	processes.Add(1)
}

// DiscountBuild takes the CPU time of build, a finished build the binary waited for, off the run's CPU time.
// On Linux it also takes the build's page faults and context switches off the run's.
// Those figures include the build's own waited children, and depend on what the build cache already holds.
func DiscountBuild(build *os.ProcessState) {
	buildUserNanos.Add(int64(build.UserTime()))
	buildSystemNanos.Add(int64(build.SystemTime()))
	discountBuildKernel(build)
}

// Snapshot returns what the run has cost so far, its CPU time included.
func Snapshot() testcost.Cost {
	user, system := cpuSeconds()
	return testcost.Cost{
		Counts: testcost.Counts{
			Processes:    int(processes.Load()),
			GitCalls:     int(gitCalls.Load()),
			TmuxServers:  int(tmuxServers.Load()),
			SleepSeconds: time.Duration(sleepNanos.Load()).Seconds(),
			Kernel:       kernelCounts(),
		},
		UserSeconds:   max(0, user-time.Duration(buildUserNanos.Load()).Seconds()),
		SystemSeconds: max(0, system-time.Duration(buildSystemNanos.Load()).Seconds()),
	}
}

// Report ends the measurement Start began and writes the cost line to w.
// It stops the sampler, reads the trace2 events already sent and unsets the event target Start set.
// It reaps the orphans that have exited, so their figures are in the line, and then stops reaping.
// A measurement that could not count git calls writes nothing.
func Report(w io.Writer) {
	runningMu.Lock()
	m := running
	running = nil
	runningMu.Unlock()
	if m != nil {
		m.end()
		if m.uncounted {
			return
		}
	}
	data, err := json.Marshal(Snapshot())
	if err != nil {
		panic(fmt.Sprintf("costkit: encode the cost line: %v", err))
	}
	fmt.Fprintf(w, "%s%s\n", testcost.Prefix, data)
}

// end stops the sampler and the trace reader, the reader once it has read what git sent before now.
func (m *measurement) end() {
	close(m.stop)
	<-m.sampled
	if m.trace != nil {
		_ = m.trace.SetReadDeadline(time.Now().Add(traceDrain))
		<-m.traceDone
		m.trace.Close()
		os.Unsetenv(trace2EventEnv)
	}
	m.closeCensus()
	stopReaping()
}

// readTrace counts the start event of every git process until the socket's read deadline passes or it closes.
func (m *measurement) readTrace() {
	defer close(m.traceDone)
	event := make([]byte, traceDatagramLimit)
	for {
		n, err := m.trace.Read(event)
		if err != nil {
			return
		}
		if bytes.Contains(event[:n], gitStartEvent) {
			gitCalls.Add(1)
			processes.Add(1)
		}
		if m.censusOut != nil {
			m.writeCensus(event[:n])
		}
	}
}

// sampleSleep adds sleepSamplePeriod for every goroutine asleep at each sample, until stop closes.
func (m *measurement) sampleSleep() {
	defer close(m.sampled)
	ticker := time.NewTicker(sleepSamplePeriod)
	defer ticker.Stop()
	stacks := make([]byte, 1<<20)
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			var n int
			stacks, n = readStacks(stacks)
			sleepNanos.Add(int64(bytes.Count(stacks[:n], sleepingGoroutine)) * int64(sleepSamplePeriod))
		}
	}
}

// readStacks reads every goroutine's stack into buffer, growing it up to stackBufferLimit until the dump fits.
// It returns the buffer it read into and the length of the dump.
func readStacks(buffer []byte) ([]byte, int) {
	for {
		n := runtime.Stack(buffer, true)
		if n < len(buffer) || len(buffer) >= stackBufferLimit {
			return buffer, n
		}
		buffer = make([]byte, 2*len(buffer))
	}
}
