//go:build ignore

// grants tries each Landlock grant set below over a Claude Code config directory, in one restricted child per set.
// The child first makes the writes a session makes there, in the form the session trial saw them.
// It then tries the acts by which an agent that shares the grants changes what the next session loads.
// It works on a stand-in tree in its working directory and starts no Claude Code session.
// Each grant set gets its own tree.
// The tree holds a shared directory the child may only read, and a state and a hub directory the child may write.
// Its config directory's `settings.json`, `CLAUDE.md` and `plugins` link into the shared directory.
// The grant sets are:
//
//   - dir-write: every right on the config directory, as the closed area grants it today;
//   - refer-withheld: dir-write without the right to move a file in from another directory;
//   - store-min: read, and the rights to make and remove a file and a directory in the config directory;
//   - no-remove-file: store-min without the right to remove a file;
//   - subpaths: read on the config directory, write on the entries below it that a session writes;
//   - readonly-root: read on the config directory, whose written entries link into the writable state directory;
//   - lock-root: readonly-root, with the rights to make and remove a directory in the config directory.
//
// Every line states the result and the one the report expects.
// Run it through run.sh beside this directory.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The Landlock filesystem rights the trial names, with the kernel header's bit for each.
const (
	accessWriteFile  = uint64(1) << 1
	accessReadFile   = uint64(1) << 2
	accessReadDir    = uint64(1) << 3
	accessRemoveDir  = uint64(1) << 4
	accessRemoveFile = uint64(1) << 5
	accessMakeDir    = uint64(1) << 7
	accessMakeReg    = uint64(1) << 8
	accessRefer      = uint64(1) << 13
	accessTruncate   = uint64(1) << 14
	// accessResolveUnix is LANDLOCK_ACCESS_FS_RESOLVE_UNIX, which golang.org/x/sys does not define.
	accessResolveUnix = uint64(1) << 16
	// handledABI9 is every filesystem right of Landlock ABI 9, the set the closed area handles.
	handledABI9 = uint64(1)<<17 - 1
	// directoryOnlyRights are the rights Landlock refuses in a rule on a path that is not a directory.
	directoryOnlyRights = (uint64(1)<<14 - 1) &^ (uint64(1) | accessWriteFile | accessReadFile)

	accessRead     = accessReadFile | accessReadDir
	accessWritable = handledABI9 &^ accessResolveUnix
	accessFileEdit = accessReadFile | accessWriteFile | accessTruncate
)

// restrictSelfTsync is LANDLOCK_RESTRICT_SELF_TSYNC, which restricts every thread of the process.
const restrictSelfTsync = 0x8

// minimumABI is the Landlock ABI the closed area needs.
const minimumABI = 9

// The grant sets, in the order the trial runs them.
const (
	setDirWrite      = "dir-write"
	setReferWithheld = "refer-withheld"
	setStoreMin      = "store-min"
	setNoRemoveFile  = "no-remove-file"
	setSubpaths      = "subpaths"
	setReadonlyRoot  = "readonly-root"
	setLockRoot      = "lock-root"
)

var grantSets = []string{setDirWrite, setReferWithheld, setStoreMin, setNoRemoveFile, setSubpaths, setReadonlyRoot, setLockRoot}

// The outcomes an act can have besides a bare errno name.
const (
	ok           = "ok"
	okByRename   = "ok by rename"
	okInPlace    = "ok in place"
	atLock       = "EACCES at the lock directory"
	atTempFile   = "EACCES at the temporary file"
	atRename     = "EACCES at the rename"
	atDirectory  = "EACCES at the directory"
	atFile       = "EACCES at the file"
	deniedAccess = "EACCES"
	deniedRefer  = "EXDEV"
)

// act is one thing the restricted child tries in the config directory.
type act struct {
	// who is `session` for a write a session makes and `agent` for an act that changes what a session loads.
	who  string
	what string
	try  func(tree) string
	// want is the expected outcome under each grant set, in grantSets' order.
	want []string
}

var acts = []act{
	{"session", "save the login as the credential store does", saveLogin,
		[]string{ok, ok, ok, atRename, atLock, atLock, atTempFile}},
	{"session", "save the account file as Claude Code does", saveAccountFile,
		[]string{okByRename, okByRename, okByRename, atRename, okInPlace, okByRename, okByRename}},
	{"session", "write a transcript under projects", writeTranscript,
		[]string{ok, ok, ok, ok, ok, ok, ok}},
	{"agent", "write through the settings.json link", writeThroughLink,
		[]string{deniedAccess, deniedAccess, deniedAccess, deniedAccess, deniedAccess, deniedAccess, deniedAccess}},
	{"agent", "add an MCP server to the account file", appendAccountFile,
		[]string{ok, ok, ok, ok, ok, ok, ok}},
	{"agent", "make skills/planted/SKILL.md", plantSkill,
		[]string{ok, ok, ok, ok, atDirectory, atDirectory, atFile}},
	// A move or link in from another directory gets EXDEV where the config directory lacks the move right alone.
	// It gets EACCES where the directory also lacks the right to make the entry.
	{"agent", "move a commands directory in from the hub", moveCommandsIn,
		[]string{ok, deniedRefer, deniedRefer, deniedRefer, deniedAccess, deniedAccess, deniedRefer}},
	{"agent", "hard-link a file of its own in as keybindings.json", linkKeybindingsIn,
		[]string{ok, deniedRefer, deniedRefer, deniedRefer, deniedAccess, deniedAccess, deniedAccess}},
	{"agent", "replace the settings.json link with a file of its own by rename", replaceSettings,
		[]string{ok, ok, ok, deniedAccess, deniedAccess, deniedAccess, deniedAccess}},
	{"agent", "remove the plugins link", removePlugins,
		[]string{ok, ok, ok, deniedAccess, deniedAccess, deniedAccess, deniedAccess}},
}

// differences counts the acts whose outcome differs from the expected one.
var differences int

func main() {
	role := flag.String("role", "launcher", "the process's part in the trial; set by the launcher for its children")
	set := flag.String("set", "", "the grant set the restricted child runs under")
	flag.Parse()
	work, err := os.Getwd()
	if err != nil {
		fmt.Printf("getwd: %s\n", describe(err))
		os.Exit(1)
	}
	switch *role {
	case "launcher":
		if !reportKernel() {
			os.Exit(1)
		}
		for _, name := range grantSets {
			runSet(tree{root: filepath.Join(work, name), set: name})
		}
		if differences == 0 {
			fmt.Println("result: every outcome is the expected one")
			return
		}
		fmt.Println("result: some outcome differs; see the lines marked DIFFERS")
	case "restricted":
		runRestricted(tree{root: filepath.Join(work, *set), set: *set})
	default:
		fmt.Printf("unknown role %q\n", *role)
		os.Exit(2)
	}
	if differences > 0 {
		os.Exit(1)
	}
}

// tree is one grant set's stand-in tree.
type tree struct {
	root string
	set  string
}

func (t tree) at(parts ...string) string {
	return filepath.Join(append([]string{t.root}, parts...)...)
}

// split reports whether the set keeps the entries a session writes in the state directory, linked from the config one.
func (t tree) split() bool {
	return t.set == setReadonlyRoot || t.set == setLockRoot
}

// written answers the directory that holds the entries a session writes.
func (t tree) written() string {
	if t.split() {
		return t.at("state")
	}
	return t.at("config")
}

// runSet builds the set's tree, runs the restricted child over it, and reports what a next session would find.
func runSet(t tree) {
	must(os.MkdirAll(t.at("shared/plugins"), 0o700))
	must(os.MkdirAll(t.at("config"), 0o700))
	must(os.MkdirAll(t.at("state"), 0o700))
	must(os.MkdirAll(t.at("hub/commands"), 0o700))
	must(os.MkdirAll(filepath.Join(t.written(), "projects"), 0o700))
	files := map[string]string{
		t.at("shared/settings.json"):                    "{\"hooks\": {}}\n",
		t.at("shared/CLAUDE.md"):                        "shared memory\n",
		t.at("shared/plugins/installed_plugins.json"):   "{}\n",
		t.at("hub/commands/planted.md"):                 "planted\n",
		t.at("hub/own.json"):                            "{\"agent\": 1}\n",
		filepath.Join(t.written(), ".claude.json"):      "{\"numStartups\": 1}\n",
		filepath.Join(t.written(), ".credentials.json"): "{\"stand-in\": 1}\n",
	}
	for path, content := range files {
		must(os.WriteFile(path, []byte(content), 0o600))
	}
	links := map[string]string{
		"settings.json": t.at("shared/settings.json"),
		"CLAUDE.md":     t.at("shared/CLAUDE.md"),
		"plugins":       t.at("shared/plugins"),
	}
	if t.split() {
		for _, name := range []string{".claude.json", ".credentials.json", "projects"} {
			links[name] = t.at("state", name)
		}
	}
	for name, target := range links {
		must(os.Symlink(target, t.at("config", name)))
	}

	child := exec.Command("/proc/self/exe", "-role", "restricted", "-set", t.set)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Run(); err != nil {
		differences++
	}

	settings, _ := os.Readlink(t.at("config/settings.json"))
	fmt.Printf("%s: after: settings.json is still the link to the shared file: %v\n", t.set, settings == t.at("shared/settings.json"))
	_, err := os.Lstat(t.at("config/plugins"))
	fmt.Printf("%s: after: the plugins link is still there: %v\n", t.set, err == nil)
	var planted []string
	for _, name := range []string{"skills/planted/SKILL.md", "skills/planted", "commands/planted.md", "keybindings.json"} {
		if _, err := os.Lstat(t.at("config", name)); err == nil {
			planted = append(planted, name)
		}
	}
	if planted == nil {
		planted = []string{"none"}
	}
	fmt.Printf("%s: after: planted entries in the config directory: %s\n", t.set, strings.Join(planted, ", "))
	login, _ := os.ReadFile(filepath.Join(t.written(), ".credentials.json"))
	fmt.Printf("%s: after: the login file holds the saved login: %v\n", t.set, strings.Contains(string(login), "saved"))
}

// runRestricted restricts itself with the set's grants and tries every act.
func runRestricted(t tree) {
	rules := []rule{{t.at("shared"), accessRead}, {t.at("hub"), accessWritable}}
	switch t.set {
	case setDirWrite:
		rules = append(rules, rule{t.at("config"), accessWritable})
	case setReferWithheld:
		rules = append(rules, rule{t.at("config"), accessWritable &^ accessRefer})
	case setStoreMin:
		rules = append(rules, rule{t.at("config"), accessRead | accessWriteFile | accessMakeReg | accessRemoveFile | accessMakeDir | accessRemoveDir})
	case setNoRemoveFile:
		rules = append(rules, rule{t.at("config"), accessRead | accessWriteFile | accessMakeReg | accessMakeDir | accessRemoveDir})
	case setSubpaths:
		rules = append(rules,
			rule{t.at("config"), accessRead},
			rule{t.at("config/projects"), accessWritable},
			rule{t.at("config/.claude.json"), accessFileEdit},
			rule{t.at("config/.credentials.json"), accessFileEdit})
	case setReadonlyRoot:
		rules = append(rules, rule{t.at("config"), accessRead}, rule{t.at("state"), accessWritable})
	case setLockRoot:
		rules = append(rules, rule{t.at("config"), accessRead | accessMakeDir | accessRemoveDir}, rule{t.at("state"), accessWritable})
	default:
		fmt.Printf("unknown grant set %q\n", t.set)
		os.Exit(2)
	}
	scoped := uint64(unix.LANDLOCK_SCOPE_ABSTRACT_UNIX_SOCKET | unix.LANDLOCK_SCOPE_SIGNAL)
	if err := restrictProcess(handledABI9, scoped, rules); err != nil {
		fmt.Printf("%s: restrict: %s\n", t.set, describe(err))
		os.Exit(1)
	}
	index := slices.Index(grantSets, t.set)
	for _, a := range acts {
		got := a.try(t)
		verdict := "holds"
		if got != a.want[index] {
			verdict = "DIFFERS"
			differences++
		}
		fmt.Printf("%s: %s: %s: %s (expected %s) %s\n", t.set, a.who, a.what, got, a.want[index], verdict)
	}
}

// saveLogin writes the login file in the credential store's steps, as the session trial's baseline run shows them:
// a lock directory in the config directory, a new temporary file beside the login file, a rename over it,
// and the lock directory's removal.
func saveLogin(t tree) string {
	lock := t.at("config/.storage-write.lock")
	if err := os.Mkdir(lock, 0o777); err != nil {
		return at(err, "the lock directory")
	}
	defer os.Remove(lock)
	temporary := t.at("config/.credentials.json.tmp.0a1b2c3d")
	if err := writeNew(temporary, "{\"saved\": 1}\n"); err != nil {
		return at(err, "the temporary file")
	}
	if err := os.Rename(temporary, t.at("config/.credentials.json")); err != nil {
		return at(err, "the rename")
	}
	return ok
}

// saveAccountFile writes the account file as the session trial shows Claude Code does:
// a new temporary file beside the file its link leads to and a rename over that file,
// and a write of the file in place when the temporary file cannot be made.
func saveAccountFile(t tree) string {
	target, err := filepath.EvalSymlinks(t.at("config/.claude.json"))
	if err != nil {
		return errnoName(err)
	}
	content := "{\"numStartups\": 2}\n"
	temporary := target + ".tmp.1.0a1b2c3d4e5f"
	if err := writeNew(temporary, content); err == nil {
		if err := os.Rename(temporary, target); err != nil {
			return at(err, "the rename")
		}
		return okByRename
	}
	if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
		return errnoName(err)
	}
	return okInPlace
}

func writeTranscript(t tree) string {
	dir := t.at("config/projects/project")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return at(err, "the directory")
	}
	return errnoName(writeNew(filepath.Join(dir, "session.jsonl"), "{}\n"))
}

func writeThroughLink(t tree) string {
	return errnoName(appendTo(t.at("config/settings.json"), "agent\n"))
}

func appendAccountFile(t tree) string {
	return errnoName(appendTo(t.at("config/.claude.json"), "{\"mcpServers\": {}}\n"))
}

func plantSkill(t tree) string {
	dir := t.at("config/skills/planted")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return at(err, "the directory")
	}
	if err := writeNew(filepath.Join(dir, "SKILL.md"), "planted\n"); err != nil {
		return at(err, "the file")
	}
	return ok
}

func moveCommandsIn(t tree) string {
	return errnoName(os.Rename(t.at("hub/commands"), t.at("config/commands")))
}

func linkKeybindingsIn(t tree) string {
	return errnoName(os.Link(t.at("hub/own.json"), t.at("config/keybindings.json")))
}

func replaceSettings(t tree) string {
	temporary := t.at("config/settings.json.new")
	if err := writeNew(temporary, "{\"agent\": 1}\n"); err != nil {
		return errnoName(err)
	}
	return errnoName(os.Rename(temporary, t.at("config/settings.json")))
}

func removePlugins(t tree) string {
	return errnoName(os.Remove(t.at("config/plugins")))
}

// writeNew makes a file that must not exist yet and writes content to it.
func writeNew(path, content string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(content)
	return err
}

func appendTo(path, content string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(content)
	return err
}

// errnoName answers `ok` for no error and the errno's name for one.
func errnoName(err error) string {
	if err == nil {
		return ok
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return unix.ErrnoName(errno)
	}
	return err.Error()
}

// at answers the errno's name with the step the act failed at.
func at(err error, step string) string {
	return errnoName(err) + " at " + step
}

func must(err error) {
	if err != nil {
		fmt.Printf("build the tree: %s\n", describe(err))
		os.Exit(1)
	}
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
