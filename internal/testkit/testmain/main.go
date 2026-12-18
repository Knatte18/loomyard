// Package testmain is the entry point every test package's TestMain runs its tests through.
//
// Main first refuses a test binary started with a positional first argument: it writes the refusal and returns 2.
// A pane, tmux job, binding or child that names the test binary in place of lym starts it that way,
// and the binary would otherwise run its whole suite, which could start the same command again in every session.
// Only the first argument is read, since a later word may be a flag's value.
// A package's TestMain dispatches its own helper roles before it calls Main.
//
// Main points `TMUX_TMPDIR` at a private directory,
// so no test reaches the caller's own tmux server or leaves a socket in the default directory.
// Main also unsets `LYM_REED_TMUX_CONF`,
// so every reed.yaml a test renders from the template resolves `reed.tmux_conf` to empty,
// and no operator tmux config reaches a server a test starts.
// RegisterKey records a `-L` key a test may start a server on, and KillServer kills one server by its key.
// The tmux kit calls both for each server it starts.
//
// Main runs in the process run directory of `internal/lymtemp` and points `TMPDIR` at it,
// so every temp file a test creates lands there.
// It measures the run through costkit and prints the cost line on stdout once the tests have run, before its sweep.
// Every tmux command the kit runs counts as a process.
// It also sets `GIT_CEILING_DIRECTORIES` to the directory,
// so no repository discovery from a temp fixture climbs above it.
// After the run it sweeps the servers, killing every process their panes' sessions still hold.
// On Linux it scans `/proc` for any process whose cwd, executable or argv references the directory;
// it kills it and fails the package.
// A process that started before the test binary is the exception: it is killed and reported as a machine finding.
// A descendant that the scan finds through an unbroken chain of found parents is treated the same way.
// Such a process belongs to an earlier binary whose run directory had the same name.
// That binary was killed before its own sweep, and a later start's sweep removed its directory.
// On every platform it then removes the directory, Windows included.
// It first gives every directory in it owner write permission, so a test's read-only directories do not bar the removal.
// A removal that fails is reported without changing the exit code,
// and a binary killed before it removes its directory leaves it for the next start's sweep.
// Main also checks for a `.git` that appears during its run directly in a shared temp directory:
// the lym temp root or the system temp directory above it, both shared by every test binary on the machine.
// Such an entry makes go's VCS stamping and git's repository discovery treat everything below it as one repository.
// It watches both directories through fswatch, and on Linux it reads /proc the moment such an entry appears.
// It fails the package only when the package's own binary or one of its descendants was working in that directory then.
// Otherwise it reports a machine finding and keeps the exit code;
// the finding names the other test binaries running then and every process working in the directory.
// The binaries it names are candidates running at that moment, not the writer.
// It removes the entry when it is an empty directory and names it for removal by hand otherwise.
// Bound: the finding never fails the package off Linux.
// It never does so either when the process table does not hold the binary itself.
// It never does so when no watch saw the entry appear.
// A writer that exits before the snapshot, or is no test binary, such as a daemon a finished test left, fails no package.
// A test binary re-executed as a helper inherits that environment,
// and its own run directory is made beside the inherited one, never inside it,
// so its socket paths do not grow past the limit.
// A socket on a reed capability-probe key is no finding in a run whose tier selection holds tier2 or tier3.
// A reed watchdog daemon is killed without failing the package.
// It idles out on its own schedule, after the test that spawned it.
// Before the sweep it also fails the package for a socket it finds.
// It fails on any socket in a run whose tier selection holds neither tier2 nor tier3;
// in a run holding either, it fails only on a socket whose key no test registered.
// The `/proc` probes behind that scan are exported for tests that look for processes themselves.
// All are read-only: `Pids`, `ProcArgv`, `ProcCwd`, `ProcExe`, `ProcPPID`, `ProcState`, `ProcComm` and `IsWatchdog`.
// BindStaleSocket leaves a socket file that refuses every stream connection.
// It is for tests of the code that removes dead sockets.
// KillPushersOnCleanup kills the detached lym pushers that a test's lym commands leave in a directory the test owns.
//
// Every test binary links this package, so it imports few lym packages, and none of them reaches lym's directory names:
// the temp root, process signals, the file watch, the cost measure and the tier selection.
// A change to any other lym package then reaches only the test binaries whose code imports it.
//
// It is exempt from the Testkit Invariant's `os/exec` ban.
// The exemption is bounded to running `tmux` against sockets under the kit's own directory or registered keys.
// It also covers the `/proc` scan and the kill of a leftover it finds.
// A test binary killed by a panic or timeout skips Main's sweep and leaves its servers.
package testmain

import (
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/costkit"
)

// lymStateHomeEnv names lym's own state base variable.
// The state package's tests run through this kit, so the kit cannot import that package's constant.
const lymStateHomeEnv = "LYM_STATE_HOME"

// tentedEnv names the mark of a session inside a tent.
// Packages its owner imports run their tests through this kit, so the kit cannot import the owner's constant.
const tentedEnv = "LYM_TENTED"

const (
	// maxSocketPath is the longest usable socket path: sockaddr_un's 108-byte sun_path less its terminating NUL.
	maxSocketPath = 107

	// maxKeyBytes is the longest `-L` key reed forms (`reedengine.ServerName`).
	maxKeyBytes = 61

	dirPrefix = "lym"

	// deadSocketWait bounds how long removeDeadSocket waits for a killed server to stop accepting connections.
	deadSocketWait = 2 * time.Second

	deadSocketPoll = 10 * time.Millisecond

	// leftoverGrace bounds how long afterRun waits for a process referencing the package's directory to exit after the sweep.
	leftoverGrace = 2 * time.Second

	leftoverPoll = 50 * time.Millisecond
)

var (
	// registryMu guards registeredKeys.
	registryMu sync.Mutex
	// registeredKeys holds every `-L` key a test registered with the kit, for the end-of-package check.
	registeredKeys = map[string]bool{}

	// runStart is the test binary's own start in clock ticks since boot, set by Main before any test runs.
	runStart uint64
)

// Main runs m inside the process run directory and returns the run's exit code.
// Off Windows the run directory is also the isolated tmux socket directory.
// A package calls it as `os.Exit(testmain.Main(m))` after its own setup.
// On Windows (psmux) the tests run unchanged, apart from the temp variables pointing at the run directory.
// A binary started with a positional first argument runs no test and returns 2.
// It first removes the run directory its TestMain's setup made, so a refused process leaves nothing behind.
func Main(m *testing.M) int {
	if refusesReexec(os.Stderr, os.Args[1:]) {
		if err := lymtemp.Remove(); err != nil {
			fmt.Fprintf(os.Stderr, "testmain: %v\n", err)
		}
		return refusedReexecExit
	}
	dir, err := lymtemp.Dir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "testmain: %v\n", err)
		return 1
	}

	shared := sharedTempDirs(dir)
	runStart, _ = procStartTicks(os.Getpid())

	if runtime.GOOS == "windows" {
		setTempEnv(dir)
		costkit.Start(dir)
		code := runCheckingGitEntries(os.Stderr, shared, snapshotProcesses, m.Run)
		costkit.Report(os.Stdout)
		return afterRun(os.Stderr, dir, code, runStart, leftoverGrace, func() {}, removeRunDirectory)
	}

	if err := checkSocketPath(dir, os.Getuid()); err != nil {
		fmt.Fprintf(os.Stderr, "testmain: %v\n", err)
		_ = lymtemp.Remove()
		return 1
	}
	setEnv(dir)

	costkit.Start(dir)
	code := runCheckingGitEntries(os.Stderr, shared, snapshotProcesses, m.Run)
	costkit.Report(os.Stdout)

	return afterRun(os.Stderr, dir, code, runStart, leftoverGrace, func() { sweep(dir, os.Getuid()) }, removeRunDirectory)
}

// RegisterKey records the `-L` key key as one a test of this package may start a tmux server on.
// The end-of-package check then names no socket left on the key in a run whose tier selection allows tmux.
func RegisterKey(key string) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registeredKeys[key] = true
}

// Registered reports whether a test of this package registered the `-L` key key.
func Registered(key string) bool {
	registryMu.Lock()
	defer registryMu.Unlock()
	return registeredKeys[key]
}

// KillServer kills the tmux server on the `-L` key key, with every process its panes' sessions still hold.
// It then removes the key's one socket file under the current `TMUX_TMPDIR`'s per-user directory.
// It removes the file only once the socket refuses connections.
// tmux is the binary to run.
func KillServer(tmux, key string) {
	killServer(tmux, socketPath(key), "-L", key)
}

// removeRunDirectory removes the process run directory.
// It first gives every directory in it owner write permission, ignoring failures.
// A test's read-only directories, such as an extracted Go module's, would otherwise bar the removal of their entries.
func removeRunDirectory() error {
	if dir, err := lymtemp.Dir(); err == nil {
		_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
	}
	return lymtemp.Remove()
}

// afterRun finishes a package's run: it checks the sockets under dir, then sweeps the servers.
// On Linux it kills every process still referencing dir.
// It fails the run for each one that is neither a reed watchdog daemon nor an earlier run's.
// Last it calls remove to delete dir.
// runStart is the test binary's start in clock ticks since boot.
// A process started before it belongs to an earlier run whose directory had the same path.
// So does a child of such a process that references dir.
// Each of these is named on w as a machine finding and fails nothing.
// The socket check runs before the sweep, because the sweep removes the socket files the check reads.
// A process of this run that outlives its sweep gets up to grace to exit on its own first.
// It returns code unless a socket finding or a leftover forces 1, and names each on w.
// A failed remove is named on w and leaves the code unchanged, since the next start's sweep removes the directory.
func afterRun(w io.Writer, dir string, code int, runStart uint64, grace time.Duration, sweep func(), remove func() error) int {
	if findings := checkSockets(dir, tmuxAllowed()); len(findings) > 0 {
		for _, finding := range findings {
			fmt.Fprintln(w, finding)
		}
		code = 1
	}
	sweep()
	if runtime.GOOS == "linux" {
		var left []leftover
		ofThisRun := func(l leftover) bool { return !l.earlier }
		for deadline := time.Now().Add(grace); ; time.Sleep(leftoverPoll) {
			left = leftovers(dir, runStart)
			if !slices.ContainsFunc(left, ofThisRun) || time.Now().After(deadline) {
				break
			}
		}
		for _, l := range left {
			_ = proc.KillPID(l.pid)
			switch {
			case l.earlier:
				fmt.Fprintf(w, "testmain: machine finding, this package is not failed for it: process %d in %s belongs to a process tree older than this test binary, so an earlier run whose directory had this path left it; it is killed: %q\n", l.pid, l.cwd, l.argv)
			case IsWatchdog(l.argv):
			default:
				fmt.Fprintf(w, "testmain: process %d left running by the package in %s: %q\n", l.pid, l.cwd, l.argv)
				code = 1
			}
		}
	}
	if err := remove(); err != nil {
		fmt.Fprintf(w, "testmain: remove run directory %s: %v; the next start's sweep removes it\n", dir, err)
	}
	return code
}

// checkSockets returns one finding per tmux server socket under dir's per-user socket directory that outlived the run.
// With allowed false every socket is a finding; with it true only a socket whose key no test registered is.
// A finding names the key and the way forward:
// make the starting test a tier2 test, or register the key through tmuxkit's Socket, KillOnCleanup or PackageServer.
func checkSockets(dir string, allowed bool) []string {
	registryMu.Lock()
	defer registryMu.Unlock()
	var findings []string
	for _, sock := range listSockets(dir, os.Getuid()) {
		key := filepath.Base(sock)
		switch {
		case !allowed:
			findings = append(findings, fmt.Sprintf("testmain: a tmux server on key %q outlived the run in a run selecting neither tier2 nor tier3; make the test that starts it a tier2 test with tiergate.Require(t, 2)", key))
		case isReedProbeKey(key):
		case !registeredKeys[key]:
			findings = append(findings, fmt.Sprintf("testmain: a tmux server on unregistered key %q outlived the run; register the key through tmuxkit's Socket, KillOnCleanup or PackageServer, or make the test a tier2 test", key))
		}
	}
	return findings
}

// isReedProbeKey reports whether key has the form reed gives its capability probe's private socket:
// `lym-p` and seven hex digits.
// A test that kills a reed process mid-probe leaves that server for the sweep, so such a key is no test's leak.
func isReedProbeKey(key string) bool {
	digits, ok := strings.CutPrefix(key, "lym-p")
	if !ok || len(digits) != 7 {
		return false
	}
	_, err := strconv.ParseUint(digits, 16, 32)
	return err == nil
}

// leftover is a process that references a package's private directory.
// Its cwd names the test fixture it was started in.
type leftover struct {
	pid  int
	cwd  string
	argv []string
	// earlier marks a process that no test of this run can have started:
	// one started before the test binary, or descending from such a process.
	earlier bool
}

// leftovers returns every process other than the caller whose cwd or executable lies under dir or whose argv carries dir.
// It marks earlier each one whose start, in clock ticks since boot, precedes runStart,
// and each one whose parent is a returned process marked earlier.
func leftovers(dir string, runStart uint64) []leftover {
	var found []leftover
	for _, pid := range Pids() {
		if pid == os.Getpid() {
			continue
		}
		argv, argvOK := ProcArgv(pid)
		cwd, _ := ProcCwd(pid)
		exe, _ := ProcExe(pid)
		if !argvOK || !referencesDir(dir, cwd, exe, argv) {
			continue
		}
		started, startOK := procStartTicks(pid)
		found = append(found, leftover{pid: pid, cwd: cwd, argv: argv, earlier: startOK && started < runStart})
	}
	markDescendantsOfEarlier(found)
	return found
}

// markDescendantsOfEarlier marks earlier every process of found whose parent is a process of found marked earlier.
// It repeats until no mark changes.
// A process of this run descends from the test binary, which found never holds, so it never inherits the mark.
func markDescendantsOfEarlier(found []leftover) {
	earlier := make(map[int]bool, len(found))
	for _, l := range found {
		earlier[l.pid] = l.earlier
	}
	for changed := true; changed; {
		changed = false
		for i := range found {
			if found[i].earlier {
				continue
			}
			if ppid, ok := ProcPPID(found[i].pid); ok && earlier[ppid] {
				found[i].earlier, earlier[found[i].pid] = true, true
				changed = true
			}
		}
	}
}

// referencesDir reports whether cwd or exe lies under dir or any argv element contains dir.
func referencesDir(dir, cwd, exe string, argv []string) bool {
	if underDir(dir, cwd) || underDir(dir, exe) {
		return true
	}
	for _, arg := range argv {
		if strings.Contains(arg, dir) {
			return true
		}
	}
	return false
}

// underDir reports whether path is dir or inside it.
func underDir(dir, path string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// sweep kills the tmux server behind every socket under dir's per-user socket directory, with its panes' process trees.
// It does nothing when tmux is not on PATH.
func sweep(dir string, uid int) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		return
	}
	for _, sock := range listSockets(dir, uid) {
		killServer(tmux, sock, "-S", sock)
	}
}

// killServer kills the tmux server that address names, a `-L` or `-S` flag and its value.
// It then removes its socket file sock once it refuses connections,
// and it kills every process still in a session one of its panes led.
// Each pane leads its own session.
// The hangup that tmux sends on exit misses some processes:
// a process that ignores SIGHUP, or one the pane forked outside the terminal's foreground,
// so `kill-server` alone can leave such a process running.
func killServer(tmux, sock string, address ...string) {
	panes := panePIDs(tmux, address...)
	costkit.CountProcess()
	_ = exec.Command(tmux, append(address, "kill-server")...).Run()
	removeDeadSocket(sock, deadSocketWait)
	killSessionMembers(panes)
}

// panePIDs returns the pid of every pane on the server address names, none when the server is not running.
func panePIDs(tmux string, address ...string) []int {
	costkit.CountProcess()
	out, err := exec.Command(tmux, append(address, "list-panes", "-a", "-F", "#{pane_pid}")...).Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, field := range strings.Fields(string(out)) {
		if pid, err := strconv.Atoi(field); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids
}

// killSessionMembers force-kills every process whose session id is one of sessions.
func killSessionMembers(sessions []int) {
	if len(sessions) == 0 {
		return
	}
	wanted := make(map[int]bool, len(sessions))
	for _, sid := range sessions {
		wanted[sid] = true
	}
	for _, pid := range Pids() {
		if sid, ok := procSession(pid); ok && wanted[sid] {
			_ = proc.KillPID(pid)
		}
	}
}

// socketPath returns the path of the socket file tmux creates for the `-L` server key.
// The directory is `TMUX_TMPDIR` when it is set, and `/tmp` otherwise.
func socketPath(key string) string {
	base := os.Getenv("TMUX_TMPDIR")
	if base == "" {
		base = "/tmp"
	}
	return filepath.Join(socketDir(base, os.Getuid()), key)
}

// removeDeadSocket removes path when it is a socket that refuses connections, and leaves anything else alone.
// A live server's socket accepts the probe connection and stays.
// A server that `kill-server` was just sent to keeps listening for a moment, so a refusal is awaited for up to wait.
func removeDeadSocket(path string, wait time.Duration) {
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSocket == 0 {
		return
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(deadSocketPoll) {
		conn, err := net.Dial("unix", path)
		if err != nil {
			_ = os.Remove(path)
			return
		}
		conn.Close()
		if time.Now().After(deadline) {
			return
		}
	}
}

// socketDir returns the per-user directory, `tmux-<uid>` under dir, where tmux keeps its sockets.
func socketDir(dir string, uid int) string {
	return filepath.Join(dir, "tmux-"+strconv.Itoa(uid))
}

// checkSocketPath returns an error when a socket under dir would have a path over the socket path limit.
// The path is sized for a key of maxKeyBytes bytes, the longest key.
// The error asks the operator to set `TMPDIR` to a shorter path.
func checkSocketPath(dir string, uid int) error {
	longest := filepath.Join(socketDir(dir, uid), string(make([]byte, maxKeyBytes)))
	if len(longest) > maxSocketPath {
		return fmt.Errorf("socket directory %q is too long: its longest socket path would be %d bytes, over the %d-byte limit; set TMPDIR to a shorter path", dir, len(longest), maxSocketPath)
	}
	return nil
}

// setTempEnv points every temporary file at dir: `TMPDIR`, and on Windows `TMP` and `TEMP`.
// It also makes dir the `GIT_CEILING_DIRECTORIES` ceiling.
// Git and a repository-root walk then cannot climb above dir to a `.git` the test did not create.
// `XDG_STATE_HOME` and `XDG_CONFIG_HOME`, and on Windows `LOCALAPPDATA`, point at dir too,
// so no process a test starts, a `lym creel daemon` included, writes the operator's per-user state or machine file;
// a test that sets the variable itself still wins.
// It clears lym's own state base variable, which would win over `XDG_STATE_HOME`.
// It clears the mark of a session inside a tent, under which no daemon or pusher a test expects would start.
// `XDG_DESKTOP_DIR` points at dir on every platform.
// So no dobby a test starts writes a launcher on the operator's desktop.
func setTempEnv(dir string) {
	os.Setenv("TMPDIR", dir)
	os.Setenv("GIT_CEILING_DIRECTORIES", dir)
	os.Setenv("XDG_STATE_HOME", dir)
	os.Unsetenv(lymStateHomeEnv)
	os.Unsetenv(tentedEnv)
	os.Setenv("XDG_CONFIG_HOME", dir)
	os.Setenv("XDG_DESKTOP_DIR", dir)
	if runtime.GOOS == "windows" {
		os.Setenv("TMP", dir)
		os.Setenv("TEMP", dir)
		os.Setenv("LOCALAPPDATA", dir)
	}
}

// setEnv points tmux and every temporary file at dir.
// It detaches the process from any enclosing tmux session.
// It clears `LYM_REED_TMUX_CONF`, the variable that names an operator's tmux config for reed.
func setEnv(dir string) {
	os.Setenv("TMUX_TMPDIR", dir)
	setTempEnv(dir)
	os.Unsetenv("TMUX")
	os.Unsetenv("TMUX_PANE")
	os.Unsetenv("LYM_REED_TMUX_CONF")
}

// listSockets returns the socket files under dir's per-user socket directory, and nothing outside it.
func listSockets(dir string, uid int) []string {
	entries, err := os.ReadDir(socketDir(dir, uid))
	if err != nil {
		return nil
	}
	var socks []string
	for _, e := range entries {
		if e.Type()&os.ModeSocket != 0 {
			socks = append(socks, filepath.Join(socketDir(dir, uid), e.Name()))
		}
	}
	return socks
}
