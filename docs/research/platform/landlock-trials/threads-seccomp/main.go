//go:build ignore

// threads-seccomp tries Landlock's TSYNC and the closed area's seccomp filter in a multi-threaded Go process.
// Each variant runs in its own child, which locks idle goroutines to their own threads before it restricts itself.
// The area's order sets no_new_privs on the calling thread, then applies Landlock with TSYNC.
// It then installs the filter with SECCOMP_FILTER_FLAG_TSYNC.
// Other variants install the filter before Landlock, or take either step with no no_new_privs at all.
// Every thread then reports its NoNewPrivs and seccomp state and tries a write the ruleset denies.
// The child also calls clone3 and an x32 system call, which the filter refuses with ENOSYS.
// It starts a thread after the restriction, and a Go child and a shell, which must inherit both restrictions.
// run.sh builds it twice, with cgo off and on, since lym is built with cgo.
// Under cgo, syscall.AllThreadsSyscall refuses.
// It runs on x86-64 only.
// Run it through run.sh beside this directory.
// run.sh runs it in an empty temporary directory outside every hub and tmux server.
// It writes only under its working directory.
package main

import (
	"errors"
	"flag"
	"fmt"
	// net is linked so that a cgo build carries runtime/cgo, whose threads pthread_create starts, as in lym.
	_ "net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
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

// x32SyscallBit marks a system call of the x32 ABI, which shares the x86-64 audit architecture.
const x32SyscallBit = 0x40000000

// idleThreads is how many goroutines each variant locks to their own threads before it restricts itself.
const idleThreads = 6

// variant is one order of the restriction steps a child runs.
type variant struct {
	name string
	// noNewPrivs sets no_new_privs on the calling thread first.
	noNewPrivs bool
	// steps are "landlock" and "seccomp", in the order the child takes them.
	steps []string
	// want is the errno the first failing step answers, or 0 when every step succeeds.
	want unix.Errno
}

var variants = []variant{
	{name: "the area's order: no_new_privs, Landlock, then seccomp", noNewPrivs: true, steps: []string{"landlock", "seccomp"}},
	{name: "no_new_privs, seccomp, then Landlock", noNewPrivs: true, steps: []string{"seccomp", "landlock"}},
	{name: "Landlock with no no_new_privs", steps: []string{"landlock"}, want: unix.EPERM},
	{name: "seccomp with no no_new_privs", steps: []string{"seccomp"}, want: unix.EACCES},
}

// differences counts the checks whose result differs from the one the closed area's design expects.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	index := flag.Int("variant", 0, "for the variant role: the index of the variant to run")
	flag.Parse()
	if runtime.GOARCH != "amd64" {
		fmt.Println("the trial runs on x86-64 only")
		os.Exit(2)
	}
	work, err := os.Getwd()
	if err != nil {
		fmt.Printf("getwd: %s\n", describe(err))
		os.Exit(1)
	}
	denied := filepath.Join(work, "denied")
	granted := filepath.Join(work, "granted")
	switch *role {
	case "launcher":
		runLauncher(granted, denied)
	case "variant":
		runVariant(variants[*index], granted, denied)
	case "inherit":
		runInherit(denied)
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// runLauncher reports the build and runs each variant in its own child.
func runLauncher(granted, denied string) {
	if !reportKernel() {
		return
	}
	fmt.Printf("build: CGO_ENABLED=%s; syscall.AllThreadsSyscall answers %s\n", buildSetting("CGO_ENABLED"), describe(allThreadsProbe()))
	for _, dir := range []string{granted, denied} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fmt.Printf("mkdir: %s\n", describe(err))
			os.Exit(1)
		}
	}
	failed := 0
	for i, v := range variants {
		fmt.Printf("variant %d: %s\n", i, v.name)
		child := exec.Command("/proc/self/exe", "-role", "variant", "-variant", fmt.Sprint(i))
		child.Stdout, child.Stderr = os.Stdout, os.Stderr
		if err := child.Run(); err != nil {
			failed++
		}
	}
	if failed == 0 {
		fmt.Println("result: every check holds")
		return
	}
	fmt.Println("result: some check differs; see the lines marked DIFFERS")
	differences++
}

// threadReport is what one thread saw after the restriction.
type threadReport struct {
	tid      int
	status   string
	writeErr error
}

// runVariant locks idle threads, takes the variant's steps on one locked thread, and checks every thread and child.
func runVariant(v variant, granted, denied string) {
	start := make(chan struct{})
	reports := make(chan threadReport, idleThreads)
	for range idleThreads {
		started := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			close(started)
			<-start
			reports <- reportThread(denied)
		}()
		<-started
	}

	runtime.LockOSThread()
	if v.noNewPrivs {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			fmt.Printf("  set no_new_privs: %s\n", describe(err))
			os.Exit(1)
		}
	}
	var stepErr error
	for _, step := range v.steps {
		switch step {
		case "landlock":
			stepErr = applyLandlock(granted)
		case "seccomp":
			stepErr = installFilter()
		}
		fmt.Printf("  %s: %s\n", step, describe(stepErr))
		if stepErr != nil {
			break
		}
		fmt.Printf("  after %s, NoNewPrivs per thread: %s\n", step, strings.Join(threadField("NoNewPrivs"), " "))
	}
	expect(v.name, stepErr, v.want)
	runtime.UnlockOSThread()
	close(start)
	if v.want != 0 {
		for range idleThreads {
			<-reports
		}
		return
	}

	for range idleThreads {
		report := <-reports
		check(fmt.Sprintf("thread %d status", report.tid), report.status, "NoNewPrivs 1, Seccomp 2, Seccomp_filters 1")
		expectErr(fmt.Sprintf("thread %d write in the denied directory", report.tid), report.writeErr, unix.EACCES)
	}
	late := make(chan threadReport)
	go func() {
		runtime.LockOSThread()
		late <- reportThread(denied)
	}()
	report := <-late
	check(fmt.Sprintf("thread %d started after the restriction, status", report.tid), report.status, "NoNewPrivs 1, Seccomp 2, Seccomp_filters 1")
	expectErr("a thread started after the restriction writes in the denied directory", report.writeErr, unix.EACCES)

	_, _, errno := unix.Syscall(unix.SYS_CLONE3, 0, 0, 0)
	expectErr("clone3", errnoOrNil(errno), unix.ENOSYS)
	_, _, errno = unix.Syscall(x32SyscallBit|unix.SYS_GETPID, 0, 0, 0)
	expectErr("an x32 getpid", errnoOrNil(errno), unix.ENOSYS)
	expectErr("os/exec starts /bin/true", exec.Command("/bin/true").Run(), 0)
	shell, err := exec.Command("/bin/sh", "-c", `grep -E '^(NoNewPrivs|Seccomp|Seccomp_filters):' /proc/self/status | tr -s '\t\n' '  '`).Output()
	expectErr("a shell starts", err, 0)
	check("the shell's status", strings.TrimSpace(string(shell)), "NoNewPrivs: 1 Seccomp: 2 Seccomp_filters: 1")
	child := exec.Command("/proc/self/exe", "-role", "inherit")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Run(); err != nil {
		differences++
	}
}

// runInherit checks that a child started under the restriction carries both restrictions.
func runInherit(denied string) {
	report := reportThread(denied)
	check("child status", report.status, "NoNewPrivs 1, Seccomp 2, Seccomp_filters 1")
	expectErr("child write in the denied directory", report.writeErr, unix.EACCES)
	_, _, errno := unix.Syscall(unix.SYS_CLONE3, 0, 0, 0)
	expectErr("child clone3", errnoOrNil(errno), unix.ENOSYS)
}

// reportThread reads the calling thread's status and tries a write in denied from it.
func reportThread(denied string) threadReport {
	tid := unix.Gettid()
	status := fmt.Sprintf("NoNewPrivs %s, Seccomp %s, Seccomp_filters %s",
		statusField("/proc/thread-self/status", "NoNewPrivs"),
		statusField("/proc/thread-self/status", "Seccomp"),
		statusField("/proc/thread-self/status", "Seccomp_filters"))
	path := filepath.Join(denied, fmt.Sprintf("write-%d", tid))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err == nil {
		f.Close()
		os.Remove(path)
	}
	return threadReport{tid: tid, status: status, writeErr: err}
}

// applyLandlock applies to every thread a ruleset reading and executing everything and writing granted alone.
// It sets no no_new_privs of its own.
func applyLandlock(granted string) error {
	attr := unix.LandlockRulesetAttr{Access_fs: handledABI9, Scoped: unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL}
	rulesetFD, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return fmt.Errorf("create ruleset: %w", errno)
	}
	defer unix.Close(int(rulesetFD))
	for _, r := range []rule{{"/", accessExecute | accessReadFile | accessReadDir}, {granted, handledABI9 &^ accessResolveUnix}} {
		if err := addRule(int(rulesetFD), r); err != nil {
			return err
		}
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, rulesetFD, restrictSelfTsync, 0); errno != 0 {
		return fmt.Errorf("restrict self: %w", errno)
	}
	return nil
}

// areaFilter is the closed area's static filter.
// It refuses with ENOSYS every system call of a foreign ABI, and clone3, and allows the rest.
func areaFilter() []unix.SockFilter {
	const (
		load    = unix.BPF_LD | unix.BPF_W | unix.BPF_ABS
		equals  = unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K
		bitsSet = unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K
		ret     = unix.BPF_RET | unix.BPF_K
	)
	refuse := uint32(unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS))
	// Instructions 0 to 2 refuse a foreign architecture, 3 to 5 the x32 ABI, 6 and 7 clone3, and 8 allows the rest.
	return []unix.SockFilter{
		{Code: load, K: 4},
		{Code: equals, K: unix.AUDIT_ARCH_X86_64, Jt: 1},
		{Code: ret, K: refuse},
		{Code: load, K: 0},
		{Code: bitsSet, K: x32SyscallBit, Jf: 1},
		{Code: ret, K: refuse},
		{Code: equals, K: unix.SYS_CLONE3, Jf: 1},
		{Code: ret, K: refuse},
		{Code: ret, K: unix.SECCOMP_RET_ALLOW},
	}
}

// installFilter installs areaFilter on every thread with SECCOMP_FILTER_FLAG_TSYNC.
func installFilter() error {
	program := areaFilter()
	fprog := unix.SockFprog{Len: uint16(len(program)), Filter: &program[0]}
	thread, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&fprog)))
	runtime.KeepAlive(program)
	if errno != 0 {
		return fmt.Errorf("install the filter: %w", errno)
	}
	if thread != 0 {
		return fmt.Errorf("install the filter: thread %d could not take it", thread)
	}
	return nil
}

// allThreadsProbe calls getpid through syscall.AllThreadsSyscall, which refuses with ENOTSUP in a cgo build.
func allThreadsProbe() error {
	if _, _, errno := syscall.AllThreadsSyscall(unix.SYS_GETPID, 0, 0, 0); errno != 0 {
		return errno
	}
	return nil
}

func buildSetting(key string) string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, setting := range info.Settings {
		if setting.Key == key {
			return setting.Value
		}
	}
	return "unset"
}

// threadField answers field from the status of every thread of the process, as tid=value.
func threadField(field string) []string {
	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return []string{describe(err)}
	}
	var values []string
	for _, entry := range entries {
		values = append(values, fmt.Sprintf("%s=%s", entry.Name(), statusField(filepath.Join("/proc/self/task", entry.Name(), "status"), field)))
	}
	return values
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

// rule is one Landlock path rule: the path and the rights it grants beneath it.
type rule struct {
	path   string
	access uint64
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

func errnoOrNil(errno syscall.Errno) error {
	if errno == 0 {
		return nil
	}
	return errno
}

// expect prints the result of a variant's steps against the errno the design expects, 0 for success.
func expect(what string, err error, want unix.Errno) {
	expectErr(what, err, want)
}

// expectErr prints one check whose result is an error, against the errno the design expects, 0 for success.
func expectErr(what string, err error, want unix.Errno) {
	holds := (want == 0 && err == nil) || (want != 0 && errors.Is(err, want))
	wantText := "ok"
	if want != 0 {
		wantText = unix.ErrnoName(want)
	}
	printCheck(what, describe(err), wantText, holds)
}

// check prints one check whose result is a value, against the value the design expects.
func check(what, got, want string) {
	printCheck(what, got, want, got == want)
}

func printCheck(what, got, want string, holds bool) {
	verdict := "holds"
	if !holds {
		verdict = "DIFFERS"
		differences++
	}
	fmt.Printf("  %s: %s (expected %s) %s\n", what, got, want, verdict)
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
