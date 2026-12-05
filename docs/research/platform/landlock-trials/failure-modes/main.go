//go:build ignore

// failure-modes tries how Landlock fails and what each failure looks like to the program that meets it.
// It covers a rule on a missing path or on a removed directory, and rules Landlock refuses.
// It covers a restriction with no no_new_privs and a ruleset that leaves out the working directory.
// It covers a descriptor opened before the restriction, the nesting limit and a handled right granted nowhere.
// It also tries a range of right and scope bits beyond ABI 9 and prints how the kernel answers each.
// Each case runs in its own child, since a restriction cannot be undone.
// Each prints the error text a Go caller or a shell tool sees, beside the errno.
// Run it through run.sh beside this directory.
// run.sh runs it in an empty temporary directory outside every hub and tmux server.
// It writes only under its working directory.
package main

import (
	"errors"
	"flag"
	"fmt"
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
	accessExecute    = uint64(1) << 0
	accessWriteFile  = uint64(1) << 1
	accessReadFile   = uint64(1) << 2
	accessReadDir    = uint64(1) << 3
	accessMakeSocket = uint64(1) << 9
	// accessResolveUnix is LANDLOCK_ACCESS_FS_RESOLVE_UNIX, which golang.org/x/sys does not define.
	accessResolveUnix = uint64(1) << 16
	// handledABI9 is every filesystem right of Landlock ABI 9, the set the closed area handles.
	handledABI9 = uint64(1)<<17 - 1
	// directoryOnlyRights are the rights Landlock refuses in a rule on a path that is not a directory.
	directoryOnlyRights = (uint64(1)<<14 - 1) &^ (accessExecute | accessWriteFile | accessReadFile)
	readExecute         = accessExecute | accessReadFile | accessReadDir
)

// restrictSelfTsync is LANDLOCK_RESTRICT_SELF_TSYNC, which restricts every thread of the process.
const restrictSelfTsync = 0x8

// minimumABI is the Landlock ABI the closed area needs.
const minimumABI = 9

// systemDirs are the system directories the area reads and executes, as `lym area init` writes them.
var systemDirs = []string{"/usr", "/bin", "/lib", "/lib64", "/etc", "/opt"}

// cases name every case in the order the launcher runs them.
// Each runs in the named directory under the working directory.
var cases = []struct {
	name string
	dir  string
}{
	{"rule-on-missing-path", "."},
	{"rule-on-removed-directory", "."},
	{"directory-right-on-file", "."},
	{"right-not-handled", "."},
	{"empty-rule", "."},
	{"rights-beyond-abi-9", "."},
	{"restrict-without-no-new-privs", "."},
	{"working-directory-left-out", "cwd"},
	{"descriptor-opened-before", "."},
	{"nesting-limit", "."},
	{"handled-right-granted-nowhere", "."},
}

// differences counts the checks whose result differs from the one the closed area's design expects.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	name := flag.String("case", "", "for the case role: the case to run")
	work := flag.String("work", "", "for the case role: the trial's working directory")
	flag.Parse()
	switch *role {
	case "launcher":
		runLauncher()
	case "case":
		runCase(*name, *work)
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// runLauncher prepares the working directory and runs every case in its own child.
func runLauncher() {
	if !reportKernel() {
		return
	}
	work, err := os.Getwd()
	if err != nil {
		fmt.Printf("getwd: %s\n", describe(err))
		os.Exit(1)
	}
	for _, dir := range []string{"cwd", "other", "denied"} {
		if err := os.MkdirAll(filepath.Join(work, dir), 0o700); err != nil {
			fmt.Printf("mkdir: %s\n", describe(err))
			os.Exit(1)
		}
	}
	for _, file := range []string{"cwd/present.txt", "denied/file.txt", "plain-file.txt"} {
		if err := os.WriteFile(filepath.Join(work, file), []byte("trial\n"), 0o600); err != nil {
			fmt.Printf("write: %s\n", describe(err))
			os.Exit(1)
		}
	}
	failed := 0
	for _, c := range cases {
		child := exec.Command("/proc/self/exe", "-role", "case", "-case", c.name, "-work", work)
		child.Dir = filepath.Join(work, c.dir)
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

func runCase(name, work string) {
	at := func(rel string) string { return filepath.Join(work, rel) }
	say := func(what string, err error, want unix.Errno) { expect(name, what, err, want) }
	switch name {
	case "rule-on-missing-path":
		_, err := newRuleset(handledABI9, 0, []rule{{at("missing"), readExecute}})
		say("build a ruleset with a rule on a missing path", err, unix.ENOENT)

	case "rule-on-removed-directory":
		gone := at("gone")
		os.Mkdir(gone, 0o700)
		fd, err := unix.Open(gone, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			say("open the directory", err, 0)
			return
		}
		os.Remove(gone)
		rulesetFD, err := createRuleset(handledABI9, 0)
		if err != nil {
			say("create a ruleset", err, 0)
			return
		}
		say("add a rule on a directory removed after it was opened", addRuleFD(rulesetFD, fd, handledABI9&^accessResolveUnix, gone), 0)
		say("restrict", restrictWith(rulesetFD, true), 0)
		say("create a file where the removed directory was", createFile(filepath.Join(gone, "x")), unix.ENOENT)

	case "directory-right-on-file":
		rulesetFD, _ := createRuleset(handledABI9, 0)
		fd, _ := unix.Open(at("plain-file.txt"), unix.O_PATH|unix.O_CLOEXEC, 0)
		say("add a rule granting READ_DIR on a regular file", addRuleFD(rulesetFD, fd, accessReadDir, "plain-file.txt"), unix.EINVAL)

	case "right-not-handled":
		rulesetFD, _ := createRuleset(accessReadFile, 0)
		fd, _ := unix.Open(at("other"), unix.O_PATH|unix.O_CLOEXEC, 0)
		say("add a rule granting WRITE_FILE to a ruleset that handles READ_FILE only", addRuleFD(rulesetFD, fd, accessWriteFile, "other"), unix.EINVAL)

	case "empty-rule":
		rulesetFD, _ := createRuleset(handledABI9, 0)
		fd, _ := unix.Open(at("other"), unix.O_PATH|unix.O_CLOEXEC, 0)
		say("add a rule granting no right", addRuleFD(rulesetFD, fd, 0, "other"), unix.ENOMSG)

	case "rights-beyond-abi-9":
		for bit := 17; bit < 24; bit++ {
			_, err := createRuleset(uint64(1)<<bit, 0)
			fmt.Printf("%s: create a ruleset handling filesystem bit %d: %s (information)\n", name, bit, describe(err))
		}
		for bit := 2; bit < 6; bit++ {
			_, err := createRuleset(accessReadFile, uint64(1)<<bit)
			fmt.Printf("%s: create a ruleset with scope bit %d: %s (information)\n", name, bit, describe(err))
		}
		_, err := createRuleset(uint64(1)<<63, 0)
		say("create a ruleset handling filesystem bit 63", err, unix.EINVAL)

	case "restrict-without-no-new-privs":
		rulesetFD, _ := createRuleset(handledABI9, 0)
		say("restrict with no no_new_privs", restrictWith(rulesetFD, false), unix.EPERM)

	case "working-directory-left-out":
		var rules []rule
		for _, dir := range systemDirs {
			if _, err := os.Stat(dir); err == nil {
				rules = append(rules, rule{dir, readExecute})
			}
		}
		rules = append(rules, rule{at("other"), handledABI9 &^ accessResolveUnix})
		say("restrict with a ruleset that leaves out the working directory", restrict(rules), 0)
		cwd, err := os.Getwd()
		say("getwd", err, 0)
		fmt.Printf("%s: getwd answers %s\n", name, cwd)
		_, err = os.ReadDir(".")
		say("list the working directory", err, unix.EACCES)
		_, err = os.ReadFile("present.txt")
		say("read a file in it by a relative path", err, unix.EACCES)
		say("create a file in it", createFile("new.txt"), unix.EACCES)
		say("change to the granted directory", os.Chdir(at("other")), 0)
		say("create a file there", createFile("new.txt"), 0)
		say("change back", os.Chdir(at("cwd")), 0)
		for _, command := range []string{"ls", "cat present.txt", "touch new.txt", "git status", "go env GOMOD"} {
			out, err := exec.Command("/bin/sh", "-c", command).CombinedOutput()
			fmt.Printf("%s: `%s` in the left-out directory: %s | %s (information)\n", name, command, describe(err),
				strings.ReplaceAll(strings.TrimSpace(string(out)), "\n", " | "))
		}

	case "descriptor-opened-before":
		file, err := os.OpenFile(at("denied/file.txt"), os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			say("open the file before the restriction", err, 0)
			return
		}
		say("restrict with a ruleset granting nothing under the file", restrict([]rule{{"/", readExecute}}), 0)
		say("open the file for write after the restriction", openForWrite(at("denied/file.txt")), unix.EACCES)
		_, err = file.WriteString("written through a descriptor opened before\n")
		say("write through the descriptor opened before", err, 0)
		say("truncate through the descriptor opened before", file.Truncate(0), 0)

	case "nesting-limit":
		layers := 0
		var err error
		for layers < 64 {
			if err = restrict([]rule{{"/", readExecute}}); err != nil {
				break
			}
			layers++
		}
		fmt.Printf("%s: %d nested domains succeeded; the next answered %s\n", name, layers, describe(err))
		say("restrict once more than the nesting limit allows", err, unix.E2BIG)

	case "handled-right-granted-nowhere":
		rulesetFD, _ := createRuleset(accessMakeSocket, 0)
		say("restrict with a ruleset handling MAKE_SOCK and granting it nowhere", restrictWith(rulesetFD, true), 0)
		listener, err := net.Listen("unix", at("other/new.sock"))
		if err == nil {
			listener.Close()
		}
		say("bind a socket in a directory with every other right", err, unix.EACCES)
		fmt.Printf("%s: net.Listen's error reads: %v\n", name, err)

	default:
		fmt.Printf("unknown case %q\n", name)
		os.Exit(2)
	}
}

// rule is one Landlock path rule: the path and the rights it grants beneath it.
type rule struct {
	path   string
	access uint64
}

// restrict applies a ruleset handling every ABI 9 right and granting rules to every thread, setting no_new_privs first.
func restrict(rules []rule) error {
	rulesetFD, err := newRuleset(handledABI9, 0, rules)
	if err != nil {
		return err
	}
	return restrictWith(rulesetFD, true)
}

// newRuleset creates a ruleset handling handled and scoped and adds each rule.
func newRuleset(handled, scoped uint64, rules []rule) (int, error) {
	rulesetFD, err := createRuleset(handled, scoped)
	if err != nil {
		return 0, err
	}
	for _, r := range rules {
		fd, err := unix.Open(r.path, unix.O_PATH|unix.O_CLOEXEC, 0)
		if err != nil {
			unix.Close(rulesetFD)
			return 0, fmt.Errorf("open %s: %w", r.path, err)
		}
		var st unix.Stat_t
		access := r.access
		if unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT != unix.S_IFDIR {
			access &^= directoryOnlyRights
		}
		err = addRuleFD(rulesetFD, fd, access, r.path)
		unix.Close(fd)
		if err != nil {
			unix.Close(rulesetFD)
			return 0, err
		}
	}
	return rulesetFD, nil
}

func createRuleset(handled, scoped uint64) (int, error) {
	attr := unix.LandlockRulesetAttr{Access_fs: handled, Scoped: scoped}
	fd, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attr)), unsafe.Sizeof(attr), 0)
	if errno != 0 {
		return 0, fmt.Errorf("create ruleset: %w", errno)
	}
	return int(fd), nil
}

func addRuleFD(rulesetFD, parentFD int, access uint64, path string) error {
	attr := unix.LandlockPathBeneathAttr{Allowed_access: access, Parent_fd: int32(parentFD)}
	if _, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(rulesetFD), unix.LANDLOCK_RULE_PATH_BENEATH,
		uintptr(unsafe.Pointer(&attr)), 0, 0, 0); errno != 0 {
		return fmt.Errorf("add rule %s: %w", path, errno)
	}
	return nil
}

// restrictWith applies rulesetFD to every thread, setting no_new_privs on the calling thread first when noNewPrivs holds.
func restrictWith(rulesetFD int, noNewPrivs bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer unix.Close(rulesetFD)
	if noNewPrivs {
		if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
			return fmt.Errorf("set no_new_privs: %w", err)
		}
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, uintptr(rulesetFD), restrictSelfTsync, 0); errno != 0 {
		return fmt.Errorf("restrict self: %w", errno)
	}
	return nil
}

func createFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

func openForWrite(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	return f.Close()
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

// expect prints one check whose result is an error, against the errno the design expects, 0 for success.
// It prints the error's whole text, as a caller sees it, beside its errno.
func expect(name, what string, err error, want unix.Errno) {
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
	got := describe(err)
	if err != nil {
		got = fmt.Sprintf("%s, the caller sees %q", got, err.Error())
	}
	fmt.Printf("%s: %s: %s (expected %s) %s\n", name, what, got, wantText, verdict)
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
