//go:build ignore

// toolchain tries the tools an agent runs in the closed area under the area's allow list.
// The tools are `go`, `git` and `claude --version`; the trial records every path the ruleset denied them.
// It builds the same small tree twice in its working directory: a Go module and a file for a git repository.
// It runs the same commands over each: unrestricted as the baseline, and in a domain with the area's grants.
// The domain reads and executes the system directories, which hold the Go toolchain.
// It also reads and executes Claude Code's launcher and releases.
// It reads /proc, /sys, /dev, /run, ~/.gitconfig and ~/.config/git.
// It writes only its own tree, which stands in for the hub and holds the area root and the area's Go caches.
// It holds the area's grants on /dev/null, /dev/pts and /dev/ptmx.
// Every command gets the area's environment.
// That is an allow list of the host's variables, plus the area's own temp, cache and config paths.
// With strace on PATH each command runs under `strace -f -Z`.
// The trial then prints the failed calls the restricted run makes and the baseline does not.
// Run it through run.sh beside this directory.
// run.sh runs it in an empty temporary directory outside every hub and tmux server.
// It writes only under its working directory and makes no network connection.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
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

// commandTimeout bounds each command the trial runs.
const commandTimeout = 5 * time.Minute

// systemDirs are the system directories the area reads and executes, as `lym area init` writes them.
var systemDirs = []string{"/usr", "/bin", "/lib", "/lib64", "/etc", "/opt"}

// systemReadDirs are the directories every area reads.
var systemReadDirs = []string{"/proc", "/sys", "/dev", "/run"}

// keptVariables are the host variables the area's environment keeps; LC_* is kept by prefix.
var keptVariables = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TERM", "COLORTERM", "LANG", "TZ"}

// failedCall matches a failed call in strace's output: the call's name, its first quoted argument and its errno.
var failedCall = regexp.MustCompile(`^(?:\d+\s+)?(\w+)\(.*?"([^"]*)".*= -1 (E[A-Z]+)`)

// differences counts the checks whose result differs from the one the closed area's design expects.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	hub := flag.String("hub", "", "for the domain role: the tree that stands in for the hub")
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
		runDomain(*hub, flag.Args())
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// command is one tool run of the trial, in a directory of its tree.
type command struct {
	name string
	dir  string
	args []string
}

func commands(claude string) []command {
	list := []command{
		{"go version", ".", []string{"go", "version"}},
		{"go env", ".", []string{"go", "env", "GOROOT", "GOCACHE", "GOMODCACHE", "GOTMPDIR", "GOENV"}},
		{"go build", "hello", []string{"go", "build", "-o", "hello", "."}},
		{"run the built binary", "hello", []string{"./hello"}},
		{"git init", "repo", []string{"git", "init", "-q", "."}},
		{"git add", "repo", []string{"git", "add", "."}},
		{"git commit", "repo", []string{"git", "-c", "user.name=trial", "-c", "user.email=trial@example.invalid", "commit", "-q", "-m", "trial"}},
		{"git status", "repo", []string{"git", "status", "--short", "--branch"}},
		{"git log", "repo", []string{"git", "log", "--oneline"}},
	}
	if claude != "" {
		list = append(list, command{"claude --version", ".", []string{claude, "--version"}})
	}
	return list
}

// runLauncher runs every command over a baseline tree and over a restricted one and compares them.
func runLauncher(work string) {
	if !reportKernel() {
		return
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Printf("executable: %s\n", describe(err))
		os.Exit(1)
	}
	strace, _ := exec.LookPath("strace")
	if strace == "" {
		fmt.Println("strace: not on PATH, so no denied path is recorded")
	}
	claude, _ := exec.LookPath("claude")
	if claude == "" {
		fmt.Println("claude: not on PATH, so its run is skipped")
	}
	for _, tool := range []string{"go", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			fmt.Printf("the trial cannot run: %s\n", describe(err))
			return
		}
	}

	baseline := filepath.Join(work, "baseline")
	restricted := filepath.Join(work, "restricted")
	for _, root := range []string{baseline, restricted} {
		if err := setupTree(root); err != nil {
			fmt.Printf("set up %s: %s\n", root, describe(err))
			os.Exit(1)
		}
	}
	for i, cmd := range commands(claude) {
		baseResult := runPhase(baseline, nil, strace, cmd, i)
		domain := []string{self, "-role", "domain", "-hub", restricted, "--"}
		restrictedResult := runPhase(restricted, domain, strace, cmd, i)
		fmt.Printf("%s: baseline %s\n", cmd.name, baseResult.summary)
		printCheck(cmd.name, "under the area's ruleset", restrictedResult.summary, baseResult.status, restrictedResult.status == baseResult.status)
		for _, call := range restrictedResult.denied {
			if !slices.Contains(baseResult.denied, call) {
				fmt.Printf("%s: denied under the ruleset only: %s\n", cmd.name, call)
			}
		}
	}
	if differences == 0 {
		fmt.Println("result: every command ran as in the baseline")
		return
	}
	fmt.Println("result: some command differs; see the lines marked DIFFERS")
}

// setupTree writes the trial's tree under root: a Go module, a file for the repository, and the area's directories.
func setupTree(root string) error {
	files := map[string]string{
		"hello/go.mod":  "module example.invalid/hello\n\ngo 1.22\n",
		"hello/main.go": "package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"hello from the area\") }\n",
		"repo/README":   "a repository the trial commits\n",
	}
	for rel, content := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			return err
		}
	}
	for _, dir := range []string{"area-root/tmp", ".lym/area/gocache", ".lym/area/gomodcache", ".lym/area/claude"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			return err
		}
	}
	return nil
}

// phaseResult is one command's run in one phase: its status, a summary line and the failed calls strace saw.
type phaseResult struct {
	status  string
	summary string
	denied  []string
}

// runPhase runs cmd in root, under prefix when it is the restricted phase, and under strace when strace is given.
func runPhase(root string, prefix []string, strace string, cmd command, index int) phaseResult {
	traceFile := filepath.Join(root, fmt.Sprintf("strace-%02d.txt", index))
	args := slices.Clone(prefix)
	if strace != "" {
		args = append(args, strace, "-f", "-qq", "-Z", "-s", "256", "-e", "trace=%file,%network,%process", "-o", traceFile, "--")
	}
	args = append(args, cmd.args...)
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	run := exec.CommandContext(ctx, args[0], args[1:]...)
	run.Dir = filepath.Join(root, cmd.dir)
	run.Env = areaEnvironment(root)
	out, err := run.CombinedOutput()
	status := "ok"
	if err != nil {
		status = "failed"
	}
	firstLine, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	summary := fmt.Sprintf("%s | %s", describe(err), firstLine)
	if err != nil {
		summary = fmt.Sprintf("%s | %s", describe(err), strings.ReplaceAll(strings.TrimSpace(string(out)), "\n", " | "))
	}
	return phaseResult{status: status, summary: summary, denied: deniedCalls(traceFile)}
}

// deniedCalls reads strace's output and answers each call that failed with EACCES or EPERM, once, as "call path errno".
func deniedCalls(traceFile string) []string {
	file, err := os.Open(traceFile)
	if err != nil {
		return nil
	}
	defer file.Close()
	var calls []string
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		match := failedCall.FindStringSubmatch(scanner.Text())
		if match == nil || (match[3] != "EACCES" && match[3] != "EPERM") {
			continue
		}
		call := fmt.Sprintf("%s %s %s", match[1], match[2], match[3])
		if !slices.Contains(calls, call) {
			calls = append(calls, call)
		}
	}
	return calls
}

// areaEnvironment answers the environment the area gives its processes.
// It holds the kept host variables and the temp, cache and config paths under root.
func areaEnvironment(root string) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if slices.Contains(keptVariables, name) || strings.HasPrefix(name, "LC_") {
			env = append(env, entry)
		}
	}
	tmp := filepath.Join(root, "area-root/tmp")
	return append(env,
		"TMPDIR="+tmp,
		"GOTMPDIR="+tmp,
		"TMUX_TMPDIR="+filepath.Join(root, "area-root"),
		"GOCACHE="+filepath.Join(root, ".lym/area/gocache"),
		"GOMODCACHE="+filepath.Join(root, ".lym/area/gomodcache"),
		"GOTOOLCHAIN=local",
		"GOFLAGS=-mod=mod",
		"CLAUDE_CONFIG_DIR="+filepath.Join(root, ".lym/area/claude"),
		"CLAUDE_CODE_TMPDIR="+filepath.Join(root, "area-root"),
	)
}

// runDomain restricts itself with the area's allow list over hub and execs args.
func runDomain(hub string, args []string) {
	if hub == "" || len(args) == 0 {
		fmt.Println("domain: -hub and a command are required")
		os.Exit(2)
	}
	var rules []rule
	for _, dir := range systemDirs {
		rules = appendIfPresent(rules, dir, accessExecute|accessReadFile|accessReadDir)
	}
	for _, dir := range systemReadDirs {
		rules = appendIfPresent(rules, dir, accessReadFile|accessReadDir)
	}
	home, _ := os.UserHomeDir()
	rules = appendIfPresent(rules, filepath.Join(home, ".gitconfig"), accessReadFile)
	rules = appendIfPresent(rules, filepath.Join(home, ".config/git"), accessReadFile|accessReadDir)
	if claude, err := exec.LookPath("claude"); err == nil {
		rules = appendIfPresent(rules, claude, accessExecute|accessReadFile)
		if release, err := filepath.EvalSymlinks(claude); err == nil {
			rules = appendIfPresent(rules, filepath.Dir(release), accessExecute|accessReadFile|accessReadDir)
		}
	}
	rules = append(rules,
		rule{hub, handledABI9 &^ accessResolveUnix},
		rule{"/dev/null", accessReadFile | accessWriteFile | accessIoctlDev},
		rule{"/dev/pts", accessReadFile | accessReadDir | accessWriteFile | accessIoctlDev},
		rule{"/dev/ptmx", accessWriteFile | accessIoctlDev},
	)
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

func appendIfPresent(rules []rule, path string, access uint64) []rule {
	if _, err := os.Stat(path); err != nil {
		return rules
	}
	return append(rules, rule{path, access})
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
