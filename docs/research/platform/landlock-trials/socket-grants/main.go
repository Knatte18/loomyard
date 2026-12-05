//go:build ignore

// socket-grants tries the closed area's socket grants under LANDLOCK_ACCESS_FS_RESOLVE_UNIX.
// It finds which pathname Unix sockets a restricted process reaches by a directory grant, a file grant or no grant.
// The launcher, unrestricted, binds test sockets in its working directory and connects to each as a baseline.
// It also connects to the session bus, the system bus, the SSH agent and the journal.
// A restricted child then connects to each again, and through symlinks, a relative path and an O_PATH descriptor.
// It also sends a datagram to an ungranted and to a granted datagram socket.
// The launcher then binds a socket in the granted directory and replaces the granted socket file.
// The child connects to both.
// Last, the child binds a socket of its own.
// A grandchild connects to it before and after it nests a domain of its own.
// Run it through run.sh beside this directory.
// run.sh runs it in an empty temporary directory outside every hub and tmux server.
// It connects to every socket and closes it without sending a byte, bar its own datagram sockets.
// It writes only under its working directory.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Landlock filesystem rights the trial names, with the kernel header's bit for each.
const (
	accessExecute   = uint64(1) << 0
	accessWriteFile = uint64(1) << 1
	accessReadFile  = uint64(1) << 2
	accessReadDir   = uint64(1) << 3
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

// The trial's sockets, relative to its working directory.
const (
	grantedDir      = "granted-dir"
	dirSocket       = "granted-dir/before.sock"
	lateDirSocket   = "granted-dir/late.sock"
	dirDatagram     = "granted-dir/datagram.sock"
	fileSocket      = "granted-file.sock"
	ungranted       = "ungranted.sock"
	ungrantedDgram  = "ungranted-datagram.sock"
	linkUngranted   = "link-to-ungranted"
	linkOutOfGrant  = "granted-dir/link-out"
	childOwnSocket  = "child-own.sock"
	abstractPrefix  = "@landlock-trial-launcher-"
	journalSocket   = "/run/systemd/journal/socket"
	systemBusSocket = "/run/dbus/system_bus_socket"
)

// differences counts the checks whose result differs from the one the closed area's design expects.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	flag.Parse()
	work, err := os.Getwd()
	if err != nil {
		fmt.Printf("getwd: %s\n", describe(err))
		os.Exit(1)
	}
	switch *role {
	case "launcher":
		runLauncher(work)
	case "restricted":
		runRestricted(work)
	case "grandchild":
		runGrandchild(work)
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// target is a socket the trial connects to, with the errno the design expects under the restriction.
type target struct {
	name     string
	path     string
	datagram bool
	want     unix.Errno
}

// hostTargets are the machine's sockets the closed area grants nowhere.
func hostTargets() []target {
	targets := []target{
		{name: "the session bus", path: fmt.Sprintf("/run/user/%d/bus", os.Getuid()), want: unix.EACCES},
		{name: "the systemd user manager's private socket", path: fmt.Sprintf("/run/user/%d/systemd/private", os.Getuid()), want: unix.EACCES},
		{name: "the system bus", path: systemBusSocket, want: unix.EACCES},
		{name: "the journal, a datagram send", path: journalSocket, datagram: true, want: unix.EACCES},
	}
	if agent := os.Getenv("SSH_AUTH_SOCK"); agent != "" {
		targets = append(targets, target{name: "the SSH agent", path: agent, want: unix.EACCES})
	}
	return targets
}

// localTargets are the trial's own sockets bound before the restriction.
func localTargets(work string) []target {
	at := func(rel string) string { return filepath.Join(work, rel) }
	return []target{
		{name: "a socket in the granted directory", path: at(dirSocket)},
		{name: "the granted socket file", path: at(fileSocket)},
		{name: "an ungranted socket", path: at(ungranted), want: unix.EACCES},
		{name: "a symlink to the ungranted socket", path: at(linkUngranted), want: unix.EACCES},
		{name: "a symlink in the granted directory to the ungranted socket", path: at(linkOutOfGrant), want: unix.EACCES},
		{name: "an ungranted datagram socket, a datagram send", path: at(ungrantedDgram), datagram: true, want: unix.EACCES},
		{name: "a datagram socket in the granted directory, a datagram send", path: at(dirDatagram), datagram: true},
	}
}

// runLauncher binds the trial's sockets, takes the baseline and runs the restricted child.
// It changes the sockets between the child's phases.
func runLauncher(work string) {
	if !reportKernel() {
		return
	}
	if err := os.MkdirAll(filepath.Join(work, grantedDir), 0o700); err != nil {
		fmt.Printf("mkdir: %s\n", describe(err))
		os.Exit(1)
	}
	at := func(rel string) string { return filepath.Join(work, rel) }
	for _, rel := range []string{dirSocket, fileSocket, ungranted} {
		serveStream(at(rel))
	}
	for _, rel := range []string{dirDatagram, ungrantedDgram} {
		bindDatagram(at(rel))
	}
	mustSymlink(at(ungranted), at(linkUngranted))
	mustSymlink(at(ungranted), at(linkOutOfGrant))
	abstract := fmt.Sprintf("%s%d", abstractPrefix, os.Getpid())
	serveStream(abstract)

	for _, t := range append(localTargets(work), hostTargets()...) {
		reach := connectTarget(t)
		fmt.Printf("launcher: baseline %s, %s: %s\n", t.name, t.path, describe(reach))
	}

	restricted := startChild("restricted", abstract)
	restricted.waitFor("phase1")

	serveStream(at(lateDirSocket))
	replaced := at(fileSocket)
	if err := os.Remove(replaced); err != nil {
		fmt.Printf("remove %s: %s\n", replaced, describe(err))
	}
	serveStream(replaced)
	restricted.send("phase2")
	restricted.waitFor("own")
	expect("launcher", "connect to the socket the restricted child bound", connectUnix(at(childOwnSocket)), 0)
	restricted.finish()
	if differences == 0 && restricted.failed == 0 {
		fmt.Println("result: every check holds")
		return
	}
	fmt.Println("result: some check differs; see the lines marked DIFFERS")
	differences++
}

// runRestricted restricts itself with the area's socket grants, connects to every target, and runs the later phases.
func runRestricted(work string) {
	abstract := flag.Arg(0)
	at := func(rel string) string { return filepath.Join(work, rel) }
	rules := []rule{
		{"/", accessExecute | accessReadFile | accessReadDir},
		{work, handledABI9 &^ accessResolveUnix},
		{at(grantedDir), accessResolveUnix},
		{at(fileSocket), accessResolveUnix},
	}
	scoped := uint64(unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL)
	if err := restrictProcess(handledABI9, scoped, rules); err != nil {
		fmt.Printf("restricted: restrict: %s\n", describe(err))
		os.Exit(1)
	}
	for _, t := range localTargets(work) {
		expect("restricted", fmt.Sprintf("connect %s, %s", t.name, t.path), connectTarget(t), t.want)
	}
	// A host socket this machine lacks would fail its path lookup before Landlock judges it, so it proves nothing.
	for _, t := range hostTargets() {
		if _, err := os.Lstat(t.path); err != nil {
			fmt.Printf("restricted: connect %s, %s: skipped, the socket is absent (%s)\n", t.name, t.path, describe(err))
			continue
		}
		expect("restricted", fmt.Sprintf("connect %s, %s", t.name, t.path), connectTarget(t), t.want)
	}
	expect("restricted", "connect to the launcher's abstract socket", connectUnix(abstract), unix.EPERM)
	expect("restricted", "connect to the ungranted socket through /proc/self/fd of an O_PATH descriptor",
		connectThroughPathDescriptor(at(ungranted)), unix.EACCES)
	expect("restricted", "connect to the granted directory's socket by a relative path",
		connectRelative(at(grantedDir), filepath.Base(dirSocket)), 0)

	signalReady("phase1")
	readCommand()
	expect("restricted", "connect to a socket the launcher bound in the granted directory after the restriction", connectUnix(at(lateDirSocket)), 0)
	expect("restricted", "connect to the granted socket file after the launcher replaced it", connectUnix(at(fileSocket)), unix.EACCES)

	own := at(childOwnSocket)
	serveStream(own)
	expect("restricted", "connect to a socket it bound itself, in no grant", connectUnix(own), 0)
	grandchild := startChild("grandchild")
	grandchild.finish()
	if grandchild.failed > 0 {
		differences++
	}
	signalReady("own")
	waitForEOF()
}

// runGrandchild connects to the restricted child's own socket from the same domain.
// It then nests a domain with no socket grant and connects again.
func runGrandchild(work string) {
	own := filepath.Join(work, childOwnSocket)
	expect("grandchild", "connect to its parent's socket, made in the same domain", connectUnix(own), 0)
	rules := []rule{{"/", accessExecute | accessReadFile | accessReadDir}}
	expect("grandchild", "nest a domain that handles the socket right and grants it nowhere", restrictProcess(accessResolveUnix, 0, rules), 0)
	expect("grandchild", "connect to its parent's socket, made in the outer domain", connectUnix(own), unix.EACCES)
}

func connectTarget(t target) error {
	if t.datagram {
		return sendDatagram(t.path)
	}
	return connectUnix(t.path)
}

// connectThroughPathDescriptor opens path with O_PATH and connects through its /proc/self/fd link.
func connectThroughPathDescriptor(path string) error {
	fd, err := unix.Open(path, unix.O_PATH|unix.O_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("open O_PATH: %w", err)
	}
	defer unix.Close(fd)
	return connectUnix(fmt.Sprintf("/proc/self/fd/%d", fd))
}

// connectRelative connects to name relative to dir, from dir as the working directory.
func connectRelative(dir, name string) error {
	previous, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := os.Chdir(dir); err != nil {
		return err
	}
	defer os.Chdir(previous)
	return connectUnix(name)
}

// serveStream binds a stream socket at path and closes every connection it accepts.
// A path opening with @ names an abstract socket.
func serveStream(path string) {
	listener, err := net.Listen("unix", path)
	if err != nil {
		fmt.Printf("listen %s: %s\n", path, describe(err))
		os.Exit(1)
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
}

// bindDatagram binds a datagram socket at path and drains it.
func bindDatagram(path string) {
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		fmt.Printf("bind %s: %s\n", path, describe(err))
		os.Exit(1)
	}
	go io.Copy(io.Discard, conn)
}

// sendDatagram sends one empty datagram addressed to path from an unbound socket.
func sendDatagram(path string) error {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Sendto(fd, nil, 0, &unix.SockaddrUnix{Name: path})
}

func mustSymlink(target, link string) {
	if err := os.Symlink(target, link); err != nil {
		fmt.Printf("symlink %s: %s\n", link, describe(err))
		os.Exit(1)
	}
}

// child is a process the trial started, with its command pipe and its ready pipe.
type child struct {
	role   string
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	ready  *bufio.Reader
	failed int
}

// startChild starts this binary again in role, its output joined to this process's.
// The child writes ready lines on descriptor 3 and reads commands on its stdin.
func startChild(role string, args ...string) *child {
	readyRead, readyWrite, err := os.Pipe()
	if err != nil {
		fmt.Printf("pipe: %s\n", describe(err))
		os.Exit(1)
	}
	cmd := exec.Command("/proc/self/exe", append([]string{"-role", role}, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{readyWrite}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		fmt.Printf("stdin pipe: %s\n", describe(err))
		os.Exit(1)
	}
	if err := cmd.Start(); err != nil {
		fmt.Printf("start %s: %s\n", role, describe(err))
		os.Exit(1)
	}
	readyWrite.Close()
	return &child{role: role, cmd: cmd, stdin: stdin, ready: bufio.NewReader(readyRead)}
}

// waitFor reads the child's next ready line, which must be word.
func (c *child) waitFor(word string) {
	line, err := c.ready.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != word {
		fmt.Printf("%s: expected %q, got %q (%s)\n", c.role, word, line, describe(err))
		os.Exit(1)
	}
}

// send writes one command line to the child.
func (c *child) send(line string) {
	fmt.Fprintln(c.stdin, line)
}

// finish closes the child's stdin and waits for it, counting a non-zero exit as a failed child.
func (c *child) finish() {
	c.stdin.Close()
	if err := c.cmd.Wait(); err != nil {
		c.failed++
	}
}

func signalReady(line string) {
	fmt.Fprintln(os.NewFile(3, "ready"), line)
}

func readCommand() string {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line)
}

func waitForEOF() {
	io.Copy(io.Discard, os.Stdin)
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

func connectUnix(path string) error {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Connect(fd, &unix.SockaddrUnix{Name: path})
}

// expect prints one check whose result is an error, against the errno the design expects, 0 for success.
func expect(role, what string, err error, want unix.Errno) {
	holds := (want == 0 && err == nil) || (want != 0 && errors.Is(err, want))
	wantText := "ok"
	if want != 0 {
		wantText = unix.ErrnoName(want)
	}
	verdict := "holds"
	if !holds {
		verdict = "DIFFERS"
		differences++
	}
	fmt.Printf("%s: %s: %s (expected %s) %s\n", role, what, describe(err), wantText, verdict)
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
