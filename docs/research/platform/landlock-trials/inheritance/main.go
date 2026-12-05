//go:build ignore

// inheritance tries whether a Landlock domain binds the process that restricts itself and every child it starts.
// It also tries whether the domain leaves the process's parent and its siblings unbound.
// The launcher, unrestricted, starts a sibling and then a restricted child; the restricted child starts a grandchild.
// Each process tries a denied write, a signal and an abstract-socket connect across the domain's edge.
// Each also reads its own NoNewPrivs.
// The grandchild then restricts itself again with a ruleset that grants the denied directory.
// That shows whether a nested domain can widen.
// Run it through run.sh beside this directory.
// run.sh runs it in an empty temporary directory outside every hub and tmux server.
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
	"strconv"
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

// differences counts the checks whose result differs from the one the closed area's design expects.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	siblingPID := flag.Int("sibling-pid", 0, "the sibling's pid, for the restricted child")
	siblingAbstract := flag.String("sibling-abstract", "", "the sibling's abstract socket, for the restricted child")
	parentPID := flag.Int("parent-pid", 0, "the restricted child's pid, for the grandchild")
	flag.Parse()

	work, err := os.Getwd()
	if err != nil {
		fmt.Printf("getwd: %s\n", describe(err))
		os.Exit(1)
	}
	granted := filepath.Join(work, "granted")
	denied := filepath.Join(work, "denied")

	switch *role {
	case "launcher":
		runLauncher(granted, denied)
	case "sibling":
		runSibling(denied)
	case "restricted":
		runRestricted(granted, denied, *siblingPID, *siblingAbstract)
	case "grandchild":
		runGrandchild(granted, denied, *parentPID)
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// runLauncher starts the sibling and the restricted child, and has the sibling check the restricted child.
// It then checks itself and a shell it starts, while the restricted child lives and after it exits.
func runLauncher(granted, denied string) {
	if !reportKernel() {
		return
	}
	for _, dir := range []string{granted, denied} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Printf("mkdir %s: %s\n", dir, describe(err))
			os.Exit(1)
		}
	}
	fmt.Printf("launcher pid %d, its parent shell pid %d\n", os.Getpid(), os.Getppid())
	check("launcher", "NoNewPrivs of the parent shell", noNewPrivs(os.Getppid()), "0")
	check("launcher", "NoNewPrivs of itself", noNewPrivs(os.Getpid()), "0")

	sibling := startChild("sibling")
	siblingAbstract := sibling.waitFor("ready")
	restricted := startChild("restricted", "-sibling-pid", strconv.Itoa(sibling.cmd.Process.Pid), "-sibling-abstract", siblingAbstract)
	restrictedAbstract := restricted.waitFor("ready")

	sibling.send(fmt.Sprintf("check %d %s", restricted.cmd.Process.Pid, restrictedAbstract))
	sibling.waitFor("done")

	expect("launcher", "write in the denied directory while the restricted child lives", tryWrite(denied, "launcher"), 0)
	expect("launcher", "signal 0 to the restricted child", unix.Kill(restricted.cmd.Process.Pid, 0), 0)
	expect("launcher", "connect to the restricted child's abstract socket", connectUnix(restrictedAbstract), 0)
	expect("launcher", "a shell it starts writes in the denied directory", shellWrite(denied), 0)

	restricted.finish()
	sibling.finish()
	expect("launcher", "write in the denied directory after the restricted child exited", tryWrite(denied, "launcher-after"), 0)
	expect("launcher", "a shell it starts after the restricted child exited writes in the denied directory", shellWrite(denied), 0)
	if differences == 0 && restricted.failed == 0 && sibling.failed == 0 {
		fmt.Println("result: every check holds")
		return
	}
	fmt.Println("result: some check differs; see the lines marked DIFFERS")
	differences++
}

// runSibling listens on an abstract socket, then checks the restricted child it is told of from outside its domain.
func runSibling(denied string) {
	abstract := fmt.Sprintf("@landlock-trial-sibling-%d", os.Getpid())
	listener := listenAbstract(abstract)
	defer listener.Close()
	signalReady("ready " + abstract)

	line := readCommand()
	fields := strings.Fields(line)
	if len(fields) != 3 || fields[0] != "check" {
		fmt.Printf("sibling: unexpected command %q\n", line)
		os.Exit(2)
	}
	restrictedPID, _ := strconv.Atoi(fields[1])
	check("sibling", "NoNewPrivs", noNewPrivs(os.Getpid()), "0")
	expect("sibling", "write in the denied directory", tryWrite(denied, "sibling"), 0)
	expect("sibling", "signal 0 to the restricted child", unix.Kill(restrictedPID, 0), 0)
	expect("sibling", "connect to the restricted child's abstract socket", connectUnix(fields[2]), 0)
	signalReady("done")
	waitForEOF()
}

// runRestricted restricts itself, checks every thread and the domain's edge, starts the grandchild, and waits.
func runRestricted(granted, denied string, siblingPID int, siblingAbstract string) {
	idle := startIdleThreads(4)
	rules := []rule{
		{"/", accessExecute | accessReadFile | accessReadDir},
		{granted, handledABI9 &^ accessResolveUnix},
	}
	scoped := uint64(unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL)
	if err := restrictProcess(handledABI9, scoped, rules); err != nil {
		fmt.Printf("restricted: restrict: %s\n", describe(err))
		os.Exit(1)
	}
	for _, tid := range threadIDs() {
		check("restricted", fmt.Sprintf("NoNewPrivs of thread %d", tid), threadNoNewPrivs(tid), "1")
	}
	close(idle)
	expect("restricted", "write in the granted directory", tryWrite(granted, "restricted"), 0)
	expect("restricted", "write in the denied directory", tryWrite(denied, "restricted"), unix.EACCES)
	expect("restricted", "signal 0 to the sibling", unix.Kill(siblingPID, 0), unix.EPERM)
	expect("restricted", "signal 0 to its parent, the launcher", unix.Kill(os.Getppid(), 0), unix.EPERM)
	expect("restricted", "connect to the sibling's abstract socket", connectUnix(siblingAbstract), unix.EPERM)
	expect("restricted", "a shell it starts writes in the denied directory", shellWrite(denied), unix.EACCES)

	abstract := fmt.Sprintf("@landlock-trial-restricted-%d", os.Getpid())
	listener := listenAbstract(abstract)
	defer listener.Close()

	grandchild := startChild("grandchild", "-parent-pid", strconv.Itoa(os.Getpid()))
	grandchild.waitFor("nested")
	expect("restricted", "signal 0 to the grandchild in its nested domain", unix.Kill(grandchild.cmd.Process.Pid, 0), 0)
	grandchild.finish()
	if grandchild.failed > 0 {
		differences++
	}

	signalReady("ready " + abstract)
	waitForEOF()
}

// runGrandchild checks that it inherited the domain, then nests a wider ruleset and checks that nothing widened.
func runGrandchild(granted, denied string, parentPID int) {
	check("grandchild", "NoNewPrivs", noNewPrivs(os.Getpid()), "1")
	expect("grandchild", "write in the granted directory", tryWrite(granted, "grandchild"), 0)
	expect("grandchild", "write in the denied directory", tryWrite(denied, "grandchild"), unix.EACCES)
	expect("grandchild", "signal 0 to its parent in the same domain", unix.Kill(parentPID, 0), 0)

	wider := []rule{
		{"/", accessExecute | accessReadFile | accessReadDir},
		{granted, handledABI9 &^ accessResolveUnix},
		{denied, handledABI9 &^ accessResolveUnix},
	}
	scoped := uint64(unix.LANDLOCK_SCOPE_SIGNAL)
	expect("grandchild", "restrict again with a ruleset granting the denied directory", restrictProcess(handledABI9, scoped, wider), 0)
	expect("grandchild", "write in the denied directory under the nested domain", tryWrite(denied, "grandchild-nested"), unix.EACCES)
	expect("grandchild", "signal 0 to its parent, now in an outer domain", unix.Kill(parentPID, 0), unix.EPERM)
	signalReady("nested")
	waitForEOF()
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

// waitFor reads the child's next ready line, which must open with word, and returns the rest of it.
func (c *child) waitFor(word string) string {
	line, err := c.ready.ReadString('\n')
	if err != nil {
		fmt.Printf("%s: no %q line: %s\n", c.role, word, describe(err))
		os.Exit(1)
	}
	rest, found := strings.CutPrefix(strings.TrimSpace(line), word)
	if !found {
		fmt.Printf("%s: expected %q, got %q\n", c.role, word, line)
		os.Exit(1)
	}
	return strings.TrimSpace(rest)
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
	ready := os.NewFile(3, "ready")
	fmt.Fprintln(ready, line)
}

func readCommand() string {
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(line)
}

func waitForEOF() {
	io.Copy(io.Discard, os.Stdin)
}

func listenAbstract(name string) net.Listener {
	listener, err := net.Listen("unix", name)
	if err != nil {
		fmt.Printf("listen %s: %s\n", name, describe(err))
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
	return listener
}

// startIdleThreads locks count goroutines to their own threads until done closes.
// So the process has threads besides the caller's when it restricts itself.
func startIdleThreads(count int) chan struct{} {
	done := make(chan struct{})
	for range count {
		started := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			close(started)
			<-done
		}()
		<-started
	}
	return done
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

func tryWrite(dir, label string) error {
	path := filepath.Join(dir, fmt.Sprintf("write-%s-%d", label, os.Getpid()))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	f.Close()
	return os.Remove(path)
}

// shellWrite has /bin/sh create and remove a file in dir, and returns EACCES when the shell reports a refused create.
func shellWrite(dir string) error {
	path := filepath.Join(dir, fmt.Sprintf("shell-%d", os.Getpid()))
	out, err := exec.Command("/bin/sh", "-c", `: > "$1" && rm "$1"`, "sh", path).CombinedOutput()
	if err == nil {
		return nil
	}
	if strings.Contains(string(out), "Permission denied") {
		return unix.EACCES
	}
	return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
}

func connectUnix(path string) error {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	return unix.Connect(fd, &unix.SockaddrUnix{Name: path})
}

func noNewPrivs(pid int) string {
	return statusField(fmt.Sprintf("/proc/%d/status", pid), "NoNewPrivs")
}

func threadNoNewPrivs(tid int) string {
	return statusField(fmt.Sprintf("/proc/self/task/%d/status", tid), "NoNewPrivs")
}

func threadIDs() []int {
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return nil
	}
	var tids []int
	for _, entry := range entries {
		if tid, err := strconv.Atoi(entry.Name()); err == nil {
			tids = append(tids, tid)
		}
	}
	return tids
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

// expect prints one check whose result is an error, against the errno the design expects, 0 for success.
func expect(role, what string, err error, want unix.Errno) {
	holds := (want == 0 && err == nil) || (want != 0 && errors.Is(err, want))
	wantText := "ok"
	if want != 0 {
		wantText = unix.ErrnoName(want)
	}
	printCheck(role, what, describe(err), wantText, holds)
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
