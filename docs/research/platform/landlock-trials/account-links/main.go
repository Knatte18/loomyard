//go:build ignore

// account-links tries the grants a Claude Code account directory needs in the closed area.
// It works on a copy of the directory's layout in its working directory, never on the operator's own.
// The copy holds an account directory whose `plugins` and `settings.json` link into a stand-in for `~/.claude`.
// A restricted child is granted write on the account directory and read on the two link targets alone.
// It reads and writes through the links, writes and renames a stand-in `.credentials.json`, and replaces the links.
// The launcher then checks that no link target changed.
// Given -account, the launcher also reports the inode and times of that directory's `.credentials.json`.
// It never reads the file, and two runs show whether Claude Code replaced it between them.
// With -watch it also watches that directory for the duration and prints every event naming the file.
// Run it through run.sh beside this directory.
// run.sh runs it in an empty temporary directory outside every hub and tmux server.
// It writes only under its working directory.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

// credentialsName is the file Claude Code keeps an account's login in.
const credentialsName = ".credentials.json"

// systemDirs are the system directories the area reads and executes, as `lym area init` writes them.
var systemDirs = []string{"/usr", "/bin", "/lib", "/lib64", "/etc", "/opt"}

// The copy's layout, relative to the working directory.
const (
	homeClaude       = "home-claude"
	targetPlugins    = "home-claude/plugins"
	targetSettings   = "home-claude/settings.json"
	targetUngranted  = "home-claude/other.json"
	account          = "account"
	linkPlugins      = "account/plugins"
	linkSettings     = "account/settings.json"
	linkUngranted    = "account/other.json"
	accountCreds     = "account/" + credentialsName
	pluginInMarket   = "home-claude/plugins/known_marketplaces.json"
	settingsContent  = "{\"hooks\": {}}\n"
	pluginContent    = "{}\n"
	ungrantedContent = "{\"secret\": false}\n"
)

// differences counts the checks whose result differs from the one the closed area's design expects.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	accountDir := flag.String("account", "", "a real Claude Code account directory whose credentials file the launcher stats and never reads")
	watch := flag.Duration("watch", 0, "how long the launcher watches -account for events on the credentials file")
	flag.Parse()
	work, err := os.Getwd()
	if err != nil {
		fmt.Printf("getwd: %s\n", describe(err))
		os.Exit(1)
	}
	switch *role {
	case "launcher":
		runLauncher(work, *accountDir, *watch)
	case "restricted":
		runRestricted(work)
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// runLauncher builds the copy, runs the restricted child over it, checks the link targets, and reports on -account.
func runLauncher(work, accountDir string, watch time.Duration) {
	if !reportKernel() {
		return
	}
	at := func(rel string) string { return filepath.Join(work, rel) }
	for _, dir := range []string{targetPlugins, account} {
		if err := os.MkdirAll(at(dir), 0o700); err != nil {
			fmt.Printf("mkdir: %s\n", describe(err))
			os.Exit(1)
		}
	}
	files := map[string]string{
		targetSettings:  settingsContent,
		pluginInMarket:  pluginContent,
		targetUngranted: ungrantedContent,
		accountCreds:    "{\"stand-in\": 1}\n",
	}
	for rel, content := range files {
		if err := os.WriteFile(at(rel), []byte(content), 0o600); err != nil {
			fmt.Printf("write %s: %s\n", rel, describe(err))
			os.Exit(1)
		}
	}
	links := map[string]string{linkPlugins: targetPlugins, linkSettings: targetSettings, linkUngranted: targetUngranted}
	for link, target := range links {
		if err := os.Symlink(at(target), at(link)); err != nil {
			fmt.Printf("symlink %s: %s\n", link, describe(err))
			os.Exit(1)
		}
	}

	child := exec.Command("/proc/self/exe", "-role", "restricted")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Run(); err != nil {
		differences++
	}
	check("launcher", "the settings target after the child ran", readText(at(targetSettings)), settingsContent)
	check("launcher", "the plugins target holds only its own file", strings.Join(listDir(at(targetPlugins)), ","), filepath.Base(pluginInMarket))
	check("launcher", "the ungranted target after the child ran", readText(at(targetUngranted)), ungrantedContent)

	if accountDir != "" {
		reportCredentials(accountDir)
		if watch > 0 {
			watchCredentials(accountDir, watch)
		}
	}
	if differences == 0 {
		fmt.Println("result: every check holds")
		return
	}
	fmt.Println("result: some check differs; see the lines marked DIFFERS")
}

// runRestricted restricts itself to the account directory's grants and acts through and on the links.
func runRestricted(work string) {
	at := func(rel string) string { return filepath.Join(work, rel) }
	var rules []rule
	for _, dir := range systemDirs {
		if _, err := os.Stat(dir); err == nil {
			rules = append(rules, rule{dir, accessExecute | accessReadFile | accessReadDir})
		}
	}
	rules = append(rules,
		rule{at(account), handledABI9 &^ accessResolveUnix},
		rule{at(targetPlugins), accessReadFile | accessReadDir},
		rule{at(targetSettings), accessReadFile},
	)
	scoped := uint64(unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL)
	if err := restrictProcess(handledABI9, scoped, rules); err != nil {
		fmt.Printf("restricted: restrict: %s\n", describe(err))
		os.Exit(1)
	}

	_, err := os.ReadFile(at(linkSettings))
	expect("read settings.json through its link", err, 0)
	expect("open settings.json through its link for write", openForWrite(at(linkSettings)), unix.EACCES)
	_, err = os.ReadFile(filepath.Join(at(linkPlugins), filepath.Base(pluginInMarket)))
	expect("read a file under plugins through its link", err, 0)
	expect("create a file under plugins through its link", createFile(filepath.Join(at(linkPlugins), "planted.json")), unix.EACCES)
	_, err = os.ReadFile(at(linkUngranted))
	expect("read through a link in the account directory to an ungranted file", err, unix.EACCES)
	expect("write the settings target directly", openForWrite(at(targetSettings)), unix.EACCES)

	expect("rewrite the credentials file in place", os.WriteFile(at(accountCreds), []byte("{\"in-place\": 1}\n"), 0o600), 0)
	expect("replace the credentials file by rename", replaceByRename(at(accountCreds), "{\"renamed\": 1}\n"), 0)

	planted := at("account/planted-link")
	expect("make a new link in the account directory to the settings target", os.Symlink(at(targetSettings), planted), 0)
	expect("open that new link for write", openForWrite(planted), unix.EACCES)
	expect("replace the settings.json link with a file of its own by rename", replaceByRename(at(linkSettings), "{\"agent\": 1}\n"), 0)
	expect("remove the plugins link", os.Remove(at(linkPlugins)), 0)
}

// reportCredentials prints the inode, size and times of dir's credentials file, and never opens it.
func reportCredentials(dir string) {
	path := filepath.Join(dir, credentialsName)
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		fmt.Printf("account: %s: %s\n", path, describe(err))
		return
	}
	fmt.Printf("account: %s: inode %d, size %d, mode %o, mtime %s, ctime %s\n", path, st.Ino, st.Size, st.Mode&0o7777,
		time.Unix(st.Mtim.Unix()).UTC().Format(time.RFC3339Nano), time.Unix(st.Ctim.Unix()).UTC().Format(time.RFC3339Nano))
	fmt.Println("account: compare the inode with the next run's; a new inode with a newer mtime means the file was replaced by rename")
}

// watchCredentials watches dir for duration and prints every event whose name holds the credentials file's name.
func watchCredentials(dir string, duration time.Duration) {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		fmt.Printf("account: inotify: %s\n", describe(err))
		return
	}
	defer unix.Close(fd)
	mask := uint32(unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_MOVED_FROM | unix.IN_MODIFY | unix.IN_CLOSE_WRITE | unix.IN_DELETE | unix.IN_ATTRIB)
	if _, err := unix.InotifyAddWatch(fd, dir, mask); err != nil {
		fmt.Printf("account: watch %s: %s\n", dir, describe(err))
		return
	}
	fmt.Printf("account: watching %s for %s\n", dir, duration)
	names := map[uint32]string{
		unix.IN_CREATE: "create", unix.IN_MOVED_TO: "moved-to", unix.IN_MOVED_FROM: "moved-from", unix.IN_MODIFY: "modify",
		unix.IN_CLOSE_WRITE: "close-write", unix.IN_DELETE: "delete", unix.IN_ATTRIB: "attrib",
	}
	buf := make([]byte, 64*1024)
	deadline := time.Now().Add(duration)
	for time.Now().Before(deadline) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		if n, err := unix.Poll(fds, 1000); err != nil || n == 0 {
			continue
		}
		n, err := unix.Read(fd, buf)
		if err != nil {
			continue
		}
		for offset := 0; offset+unix.SizeofInotifyEvent <= n; {
			event := (*unix.InotifyEvent)(unsafe.Pointer(&buf[offset]))
			nameBytes := buf[offset+unix.SizeofInotifyEvent : offset+unix.SizeofInotifyEvent+int(event.Len)]
			name := string(bytes.TrimRight(nameBytes, "\x00"))
			offset += unix.SizeofInotifyEvent + int(event.Len)
			if !strings.Contains(name, "credentials") {
				continue
			}
			var kinds []string
			for bit, kind := range names {
				if event.Mask&bit != 0 {
					kinds = append(kinds, kind)
				}
			}
			fmt.Printf("account: %s %s %s\n", time.Now().UTC().Format(time.RFC3339Nano), name, strings.Join(kinds, "+"))
		}
	}
}

func openForWrite(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	return f.Close()
}

func createFile(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// replaceByRename writes content to a temporary file beside path and renames it over path.
func replaceByRename(path, content string) error {
	temporary := fmt.Sprintf("%s.tmp-%d", path, os.Getpid())
	if err := os.WriteFile(temporary, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func readText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return describe(err)
	}
	return string(data)
}

func listDir(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return []string{describe(err)}
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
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

// expect prints one check of the restricted child against the errno the design expects, 0 for success.
func expect(what string, err error, want unix.Errno) {
	holds := (want == 0 && err == nil) || (want != 0 && errors.Is(err, want))
	wantText := "ok"
	if want != 0 {
		wantText = unix.ErrnoName(want)
	}
	printCheck("restricted", what, describe(err), wantText, holds)
}

// check prints one check whose result is a value, against the value the design expects.
func check(role, what, got, want string) {
	printCheck(role, what, strings.TrimSpace(got), strings.TrimSpace(want), got == want)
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
