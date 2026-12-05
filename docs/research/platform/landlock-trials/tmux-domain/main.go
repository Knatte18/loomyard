//go:build ignore

// tmux-domain tries a tmux server started inside one Landlock domain.
// The closed area runs a hub's server this way, with the operator's attach client in a sibling domain.
// The launcher starts the server through a restricted child that execs tmux.
// The server's pane reports its own restriction.
// The launcher then reaches the server unrestricted and from a sibling domain with no grant on the server's socket.
// It reaches it last from a sibling domain granted the socket's directory, which also attaches a client on a terminal.
// It detaches that client with `detach-client -E`, whose command reports the restriction it runs under.
// Every restricted process gets the area's grants on /dev/null, /dev/pts and /dev/ptmx.
// Run it through run.sh beside this directory.
// run.sh runs it in an empty temporary directory outside every hub and tmux server.
// It writes only under its working directory and ends its tmux server before it exits.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Landlock filesystem rights the trial names, with the kernel header's bit for each.
const (
	accessExecute   = uint64(1) << 0
	accessWriteFile = uint64(1) << 1
	accessReadFile  = uint64(1) << 2
	accessReadDir   = uint64(1) << 3
	accessIoctlDev  = uint64(1) << 15
	// accessResolveUnix is LANDLOCK_ACCESS_FS_RESOLVE_UNIX, which golang.org/x/sys does not define.
	accessResolveUnix = uint64(1) << 16
	// handledABI9 is every filesystem right of Landlock ABI 9, the set the closed area handles.
	handledABI9 = uint64(1)<<17 - 1
	// directoryOnlyRights are the rights Landlock refuses in a rule on a path that is not a directory.
	directoryOnlyRights = (uint64(1)<<14 - 1) &^ (accessExecute | accessWriteFile | accessReadFile)
)

// restrictSelfTsync is LANDLOCK_RESTRICT_SELF_TSYNC, which restricts every thread of the process.
const restrictSelfTsync = 0x8

// minimumABI is the Landlock ABI the closed area needs.
const minimumABI = 9

// sessionName is the tmux session the trial starts.
const sessionName = "trial"

// commandTimeout bounds every tmux command the launcher runs.
const commandTimeout = 20 * time.Second

// reportTimeout bounds the wait for a report file a pane or a detached client writes.
const reportTimeout = 15 * time.Second

// differences counts the checks whose result differs from the one the closed area's design expects.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	grantResolve := flag.String("grant-resolve", "", "for the domain role: a directory granted LANDLOCK_ACCESS_FS_RESOLVE_UNIX")
	socket := flag.String("socket", "", "for the report role: the tmux server's socket")
	out := flag.String("out", "", "for the report role: the file it writes its checks to")
	pid := flag.Int("pid", 0, "for the signal role: the process it sends signal 0")
	flag.Parse()
	work, err := os.Getwd()
	if err != nil {
		fmt.Printf("getwd: %s\n", describe(err))
		os.Exit(1)
	}
	switch *role {
	case "launcher":
		runLauncher(work)
	case "domain":
		runDomain(work, *grantResolve, flag.Args())
	case "report":
		runReport(work, *socket, *out)
	case "signal":
		fmt.Println(describe(unix.Kill(*pid, 0)))
		return
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// runLauncher starts the server in a domain and reaches it from outside every domain.
// It also reaches it from an ungranted sibling domain and from a granted one.
func runLauncher(work string) {
	if !reportKernel() {
		return
	}
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		fmt.Printf("the trial cannot run: %s\n", describe(err))
		return
	}
	version, _ := runCommand(tmux, "-V")
	fmt.Printf("tmux: %s\n", version)
	self, err := os.Executable()
	if err != nil {
		fmt.Printf("executable: %s\n", describe(err))
		os.Exit(1)
	}
	serverDir := filepath.Join(work, "server")
	if err := os.MkdirAll(serverDir, 0o700); err != nil {
		fmt.Printf("mkdir: %s\n", describe(err))
		os.Exit(1)
	}
	socket := filepath.Join(serverDir, "tmux.sock")
	defer runCommand(tmux, "-S", socket, "kill-server")

	paneReport := filepath.Join(work, "pane-report.txt")
	paneCommand := fmt.Sprintf("%s -role report -socket %s -out %s; sleep 600", self, socket, paneReport)
	inDomain := func(grant string, args ...string) []string {
		prefix := []string{self, "-role", "domain"}
		if grant != "" {
			prefix = append(prefix, "-grant-resolve", grant)
		}
		return append(append(prefix, "--"), args...)
	}

	output, err := runCommand(inDomain("", tmux, "-S", socket, "-f", "/dev/null", "new-session", "-d", "-s", sessionName, "-x", "80", "-y", "24", paneCommand)...)
	expectOutput("launcher", "start the server inside a domain", output, err, true)
	printReport("pane", paneReport)

	output, err = runCommand(tmux, "-S", socket, "list-sessions")
	expectOutput("launcher", "list sessions from outside every domain", output, err, true)
	serverPID, _ := runCommand(tmux, "-S", socket, "display-message", "-p", "-t", sessionName, "#{pid}")
	fmt.Printf("launcher: server pid %s\n", serverPID)

	output, err = runCommand(inDomain("", tmux, "-S", socket, "list-sessions")...)
	expectOutput("launcher", "list sessions from a sibling domain with no grant on the socket", output, err, false)
	output, _ = runCommand(inDomain("", self, "-role", "signal", "-pid", serverPID)...)
	check("launcher", "signal 0 to the server from a sibling domain", output, describe(unix.EPERM))
	output, err = runCommand(inDomain(serverDir, tmux, "-S", socket, "list-sessions")...)
	expectOutput("launcher", "list sessions from a sibling domain granted the socket's directory", output, err, true)

	attachThroughTerminal(tmux, socket, inDomain(serverDir, tmux, "-S", socket, "attach-session", "-t", sessionName), self, work)

	output, err = runCommand(tmux, "-S", socket, "kill-server")
	expectOutput("launcher", "end the server from outside every domain", output, err, true)
	if differences == 0 {
		fmt.Println("result: every check holds")
		return
	}
	fmt.Println("result: some check differs; see the lines marked DIFFERS")
}

// attachThroughTerminal runs attach on a new pseudo-terminal and checks that the server lists the client.
// It then detaches the client with `detach-client -E`, which runs a report in the client's place.
func attachThroughTerminal(tmux, socket string, attach []string, self, work string) {
	master, slave, err := openTerminal()
	if err != nil {
		fmt.Printf("launcher: open a pseudo-terminal: %s\n", describe(err))
		differences++
		return
	}
	defer master.Close()
	go io.Copy(io.Discard, master)

	client := exec.Command(attach[0], attach[1:]...)
	client.Env = append(os.Environ(), "TERM=xterm-256color")
	client.Stdin, client.Stdout, client.Stderr = slave, slave, slave
	client.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := client.Start(); err != nil {
		fmt.Printf("launcher: start the attach client: %s\n", describe(err))
		differences++
		return
	}
	slave.Close()
	exited := make(chan error, 1)
	go func() { exited <- client.Wait() }()

	clients := ""
	for deadline := time.Now().Add(reportTimeout); time.Now().Before(deadline) && clients == ""; time.Sleep(100 * time.Millisecond) {
		clients, _ = runCommand(tmux, "-S", socket, "list-clients", "-t", sessionName)
	}
	check("launcher", "the server lists the attach client of the granted sibling domain", strconv.FormatBool(clients != ""), "true")
	fmt.Printf("launcher: clients: %s\n", clients)

	detachReport := filepath.Join(work, "detach-report.txt")
	command := fmt.Sprintf("%s -role report -socket %s -out %s", self, socket, detachReport)
	output, err := runCommand(tmux, "-S", socket, "detach-client", "-s", sessionName, "-E", command)
	expectOutput("launcher", "detach the client with -E running a report in its place", output, err, true)
	printReport("detach -E command", detachReport)
	select {
	case err := <-exited:
		fmt.Printf("launcher: the attach client exited: %s\n", describe(err))
	case <-time.After(reportTimeout):
		fmt.Println("launcher: the attach client still runs; killing it")
		client.Process.Kill()
		<-exited
	}
}

// runDomain restricts itself with the area's grants for a tmux process, plus the socket grant, and execs args.
func runDomain(work, grantResolve string, args []string) {
	if len(args) == 0 {
		fmt.Println("domain: no command")
		os.Exit(2)
	}
	rules := []rule{
		{"/", accessExecute | accessReadFile | accessReadDir},
		{work, handledABI9 &^ accessResolveUnix},
		{"/dev/null", accessReadFile | accessWriteFile | accessIoctlDev},
		{"/dev/pts", accessReadFile | accessReadDir | accessWriteFile | accessIoctlDev},
		{"/dev/ptmx", accessWriteFile | accessIoctlDev},
	}
	if grantResolve != "" {
		rules = append(rules, rule{grantResolve, accessResolveUnix})
	}
	scoped := uint64(unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL)
	if err := restrictProcess(handledABI9, scoped, rules); err != nil {
		fmt.Printf("domain: restrict: %s\n", describe(err))
		os.Exit(1)
	}
	path, err := exec.LookPath(args[0])
	if err != nil {
		fmt.Printf("domain: %s\n", describe(err))
		os.Exit(1)
	}
	err = unix.Exec(path, args, os.Environ())
	fmt.Printf("domain: exec %s: %s\n", path, describe(err))
	os.Exit(1)
}

// runReport writes to out the restriction its process runs under.
// It records its NoNewPrivs and a write outside the working directory.
// It also connects to the server's socket and to the session bus.
func runReport(work, socket, out string) {
	var lines []string
	add := func(what, got, want string) {
		verdict := "holds"
		if got != want {
			verdict = "DIFFERS"
		}
		lines = append(lines, fmt.Sprintf("%s: %s (expected %s) %s", what, got, want, verdict))
	}
	add("NoNewPrivs", statusField("/proc/self/status", "NoNewPrivs"), "1")
	add("write beside the working directory", describe(tryWrite(filepath.Dir(work))), describe(unix.EACCES))
	add("connect to the server's socket", describe(connectUnix(socket)), "ok")
	bus := fmt.Sprintf("/run/user/%d/bus", os.Getuid())
	add("connect to the session bus", describe(connectUnix(bus)), describe(unix.EACCES))
	temporary := out + ".tmp"
	if err := os.WriteFile(temporary, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err == nil {
		os.Rename(temporary, out)
	}
}

// printReport waits for a report file and prints its lines under label, counting each that differs.
func printReport(label, path string) {
	var data []byte
	for deadline := time.Now().Add(reportTimeout); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		var err error
		if data, err = os.ReadFile(path); err == nil {
			break
		}
	}
	if data == nil {
		fmt.Printf("%s: no report within %s DIFFERS\n", label, reportTimeout)
		differences++
		return
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(data)), "\n") {
		fmt.Printf("%s: %s\n", label, line)
		if strings.HasSuffix(line, "DIFFERS") {
			differences++
		}
	}
}

// openTerminal opens a new pseudo-terminal pair with an 80 by 24 window.
func openTerminal() (*os.File, *os.File, error) {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("unlock: %w", err)
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		master.Close()
		return nil, nil, fmt.Errorf("terminal number: %w", err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80})
	return master, slave, nil
}

// runCommand runs args with a timeout and answers its trimmed combined output.
func runCommand(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, args[0], args[1:]...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// expectOutput prints a command's result against whether the design expects it to succeed.
func expectOutput(role, what, output string, err error, wantSuccess bool) {
	got := "ok"
	if err != nil {
		got = fmt.Sprintf("failed, %s", describe(err))
	}
	want := "ok"
	if !wantSuccess {
		want = "a failure"
	}
	if output != "" {
		got += ": " + strings.ReplaceAll(output, "\n", " | ")
	}
	printCheck(role, what, got, want, (err == nil) == wantSuccess)
}

// rule is one Landlock path rule: the path and the rights it grants beneath it.
type rule struct {
	path   string
	access uint64
}

// restrictProcess sets no_new_privs on the calling thread and restricts every thread with a new ruleset.
// The ruleset handles handled and scoped and grants each rule.
// A rule on a path that is not a directory loses the rights Landlock allows on directories only.
func restrictProcess(handled, scoped uint64, rules []rule) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no_new_privs: %w", err)
	}
	attr := unix.LandlockRulesetAttr{Access_fs: handled, Scoped: scoped}
	rulesetFD, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("create ruleset: %w", errno)
	}
	defer unix.Close(int(rulesetFD))
	for _, r := range rules {
		if err := addRule(int(rulesetFD), r); err != nil {
			return err
		}
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rulesetFD, restrictSelfTsync, 0); errno != 0 {
		return fmt.Errorf("restrict self: %w", errno)
	}
	return nil
}

func addRule(rulesetFD int, r rule) error {
	fd, err := unix.Open(r.path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", r.path, err)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return fmt.Errorf("stat %s: %w", r.path, err)
	}
	access := r.access
	if st.Mode&unix.S_IFMT != unix.S_IFDIR {
		access &^= directoryOnlyRights
	}
	attr := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(fd)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rulesetFD), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&attr)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("add rule %s: %w", r.path, errno)
	}
	return nil
}

// reportKernel prints the kernel release and its Landlock ABI, and reports whether the ABI reaches minimumABI.
func reportKernel() bool {
	var uname unix.Utsname
	if err := unix.Uname(&uname); err == nil {
		fmt.Printf("kernel: %s\n", unix.ByteSliceToString(uname.Release[:]))
	}
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 {
		fmt.Printf("Landlock ABI: none, %s; the trial cannot run\n", describe(errno))
		return false
	}
	fmt.Printf("Landlock ABI: %d\n", abi)
	if int(abi) < minimumABI {
		fmt.Printf("the trial cannot run: it needs Landlock ABI %d\n", minimumABI)
		return false
	}
	return true
}

func tryWrite(dir string) error {
	path := filepath.Join(dir, fmt.Sprintf("landlock-trial-write-%d", os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(path)
}

func connectUnix(path string) error {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Connect(fd, &unix.SockaddrUnix{Name: path})
}

func statusField(path, field string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return describe(err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, found := strings.CutPrefix(line, field+":"); found {
			return strings.TrimSpace(value)
		}
	}
	return "absent"
}

// check prints one check whose result is a value, against the value the design expects.
func check(role, what, got, want string) {
	printCheck(role, what, got, want, got == want)
}

func printCheck(role, what, got, want string, holds bool) {
	verdict := "holds"
	if !holds {
		verdict = "DIFFERS"
		differences++
	}
	fmt.Printf("%s: %s: %s (expected %s) %s\n", role, what, got, want, verdict)
}

func describe(err error) string {
	if err == nil {
		return "ok"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return fmt.Sprintf("%s (%v)", unix.ErrnoName(errno), errno)
	}
	return err.Error()
}
