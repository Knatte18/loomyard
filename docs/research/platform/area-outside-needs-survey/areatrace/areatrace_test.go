// areatrace_test.go checks BuildTables end to end: a small raw directory in, every table's full text out.

package areatrace_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/docs/research/platform/area-outside-needs-survey/areatrace"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The trace lines below are hand-built from the shapes strace documents for -f -ff -ttt -y.
// The vfork line carries the padding strace 6.19 put before the result of a short call in the study's walks.
//
// Thread 5000 is the traced command: it execs, forks 5001 and a thread 5003.
// Thread 5001 execs, restricts itself with Landlock once and forks 5002.
// Thread 5002 execs, then restricts itself a second time.
var traceFiles = map[string][]string{
	"run.5000": {
		`1765099999.900000 execve("/usr/bin/sh", ["sh", "-c", "git status"], 0x7ffd1c0 /* 23 vars */) = 0`,
		`1765100000.100000 execve("/usr/bin/git", ["git", "status"], 0x7ffd1c0 /* 23 vars */) = 0`,
		`1765100000.100050 chdir("/hub/prime") = 0`,
		`1765100000.100100 openat(AT_FDCWD</hub/prime>, ".git/config", O_RDONLY|O_CLOEXEC) = 3</hub/prime/.git/config>`,
		`1765100000.100200 openat(AT_FDCWD</hub/prime>, "/home/u/.bashrc", O_RDONLY) = -1 EACCES (Permission denied)`,
		`1765100000.100250 openat(AT_FDCWD</hub/prime>, "/home/u/caf\303\251\"x", O_RDONLY|O_DIRECTORY) = -1 EACCES (Permission denied)`,
		`1765100000.100500 clone(child_stack=NULL, flags=CLONE_CHILD_CLEARTID|CLONE_CHILD_SETTID|SIGCHLD, child_tidptr=0x7f) = 5001`,
		`1765100000.100600 clone(child_stack=0x7f, flags=CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD|CLONE_SYSVSEM|CLONE_SETTLS|CLONE_PARENT_SETTID|CLONE_CHILD_CLEARTID, parent_tid=[5003], tls=0x7f, child_tidptr=0x7f) = 5003`,
		`1765100000.100700 clone3({flags=CLONE_VM|CLONE_VFORK|CLONE_CLEAR_SIGHAND, exit_signal=SIGCHLD, stack=0x7f, stack_size=0x9000}, 88) = -1 ENOSYS (Function not implemented)`,
		`1765100000.100800 clone(child_stack=NULL, flags=CLONE_VM|CLONE_VFORK|SIGCHLD <unfinished ...>`,
		`1765100000.100900 --- SIGCHLD {si_signo=SIGCHLD, si_code=CLD_EXITED, si_pid=5001} ---`,
		`1765100000.101000 garbage without parentheses`,
		`1765100001.500000 connect(3<socket:[991]>, {sa_family=AF_UNIX, sun_path="/run/user/1000/bus"}, 110) = -1 EACCES (Permission denied)`,
		`1765100001.600000 kill(4100, SIGTERM) = -1 EPERM (Operation not permitted)`,
		`1765100001.700000 exit_group(0) = ?`,
		`1765100001.700100 +++ exited with 0 +++`,
	},
	"run.5001": {
		`1765100000.250000 execve("/usr/bin/ssh", ["ssh", "host"], 0x7ffd1c0 /* 23 vars */) = 0`,
		`1765100000.300000 landlock_restrict_self(5, 0x8 /* LANDLOCK_RESTRICT_SELF_??? */) = 0`,
		`1765100000.310000 openat(AT_FDCWD</hub/prime>, ".git/config", O_RDONLY|O_CLOEXEC) = 3</hub/prime/.git/config>`,
		`1765100000.320000 openat(5</usr/lib>, "x86_64-linux-gnu/libc.so.6", O_RDONLY|O_CLOEXEC) = 3</usr/lib/x86_64-linux-gnu/libc.so.6>`,
		`1765100000.330000 openat(AT_FDCWD</hub/prime>, "/home/u/.bashrc", O_RDWR|O_CREAT, 0600) = -1 EACCES (Permission denied)`,
		`1765100000.335000 renameat2(AT_FDCWD</tmp>, "a.tmp", AT_FDCWD</tmp>, "a", RENAME_NOREPLACE) = -1 EPERM (Operation not permitted)`,
		`1765100000.340000 vfork()                         = 5002`,
		`1765100000.350000 connect(4<socket:[993]>, {sa_family=AF_INET, sin_port=htons(443), sin_addr=inet_addr("160.79.104.10")}, 16) = -1 EINPROGRESS (Operation now in progress)`,
	},
	"run.5002": {
		`1765100000.400000 execve("/usr/bin/cat", ["cat"], 0x7ffd1c0 /* 23 vars */) = 0`,
		`1765100000.410000 landlock_restrict_self(6, 0x0) = 0`,
		`1765100000.420000 connect(4<socket:[994]>, {sa_family=AF_INET6, sin6_port=htons(443), sin6_flowinfo=htonl(0), inet_pton(AF_INET6, "2607:6bc0::10", &sin6_addr), sin6_scope_id=0}, 28) = 0`,
		`1765100000.425000 connect(3<socket:[992]>, {sa_family=AF_UNIX, sun_path=@"abstract-name"}, 20) = -1 EPERM (Operation not permitted)`,
		`1765100000.427000 bind(3<socket:[995]>, {sa_family=AF_UNIX, sun_path="/run/user/1000/s"}, 110) = -1 EACCES (Permission denied)`,
		`1765100000.430000 ioctl(0</dev/pts/3>, TCGETS, {c_iflag=ICRNL, ...}) = 0`,
		`1765100000.440000 ioctl(3</dev/tty>, TIOCGWINSZ, 0x7ffd) = -1 EACCES (Permission denied)`,
		`1765100000.450000 newfstatat(AT_FDCWD</hub/prime>, "/home/u/.config/git/config", 0x7ffd, 0) = -1 ENOENT (No such file or directory)`,
		`1765100000.460000 openat(AT_FDCWD</hub/prime>, "/proc/4242/status", O_RDONLY) = -1 EACCES (Permission denied)`,
		`1765100000.470000 openat(AT_FDCWD</hub/prime>, "/sys/devices/system/cpu/online", O_RDONLY) = 3</sys/devices/system/cpu/online>`,
		`1765100000.480000 mkdir("/hub/x", 0700) = 0`,
	},
	"run.5003": {
		`1765100000.200000 openat(AT_FDCWD</hub/prime>, "/etc/passwd", O_RDONLY) = -1 EACCES (Permission denied)`,
	},
}

const stepsFile = "prepare\t1765100000.0\t1765100000.9\tok\t\n" +
	"probe\t1765100001.0\t1765100002.0\tok\tsecond step\n"

const pathsFile = "HUB\t/hub\n" +
	"AREAROOT\t/areas\n" +
	"HOME\t/home/u\n"

const wantDenials = `step	domain	process	syscall	right	resource	errno	count
prepare	area	ssh	openat	make_reg	$HOME/.bashrc	EACCES	1
prepare	area	ssh	renameat2	refer_or_remove	/tmp/a.tmp	EPERM	1
prepare	outside	git	openat	read_dir	$HOME/café"x	EACCES	1
prepare	outside	git	openat	read_file	$HOME/.bashrc	EACCES	1
prepare	outside	git	openat	read_file	/etc/passwd	EACCES	1
prepare	session	cat	bind	make_sock	unix:/run/user/<n>/s	EACCES	1
prepare	session	cat	connect	scope_abstract_unix_socket	unix:@abstract-name	EPERM	1
prepare	session	cat	ioctl	ioctl_dev	/dev/tty TIOCGWINSZ	EACCES	1
prepare	session	cat	openat	read_file	/proc/<n>/status	EACCES	1
probe	outside	git	connect	resolve_unix	unix:/run/user/<n>/bus	EACCES	1
probe	outside	git	kill	scope_signal	signal SIGTERM to 4100	EPERM	1
`

const wantOutsideNeeds = `step	domain	process	kind	result	path	count
prepare	area	ssh	exec	ok	/usr/bin/cat	1
prepare	area	ssh	read	ok	/usr/lib	1
prepare	area	ssh	write	EACCES	$HOME/.bashrc	1
prepare	area	ssh	write	EPERM	/tmp/a.tmp	1
prepare	session	cat	lookup	ENOENT	$HOME/.config/git/config	1
prepare	session	cat	read	EACCES	/proc/<n>/status	1
prepare	session	cat	read	ok	/sys/devices/system/cpu	1
`

const wantSockets = `step	domain	process	syscall	address	result	count
prepare	area	ssh	connect	inet:160.79.104.10:443	EINPROGRESS	1
prepare	session	cat	bind	unix:/run/user/<n>/s	EACCES	1
prepare	session	cat	connect	inet6:[2607:6bc0::10]:443	ok	1
prepare	session	cat	connect	unix:@abstract-name	EPERM	1
probe	outside	git	connect	unix:/run/user/<n>/bus	EACCES	1
`

const wantExecs = `step	domain	parent	process	path	count
before-first-step	outside	?	sh	/usr/bin/sh	1
prepare	area	ssh	cat	/usr/bin/cat	1
prepare	outside	git	ssh	/usr/bin/ssh	1
prepare	outside	sh	git	/usr/bin/git	1
`

const wantIoctls = `step	domain	process	device	request	result	count
prepare	session	cat	/dev/pts/<n>	TCGETS	ok	1
prepare	session	cat	/dev/tty	TIOCGWINSZ	EACCES	1
`

const wantSummary = `fact	value
files read	4
lines read	36
lines skipped as unfinished	1
lines skipped as unparsable	1
successful landlock_restrict_self calls	2
thread groups in domain area	1
thread groups in domain outside	1
thread groups in domain session	1
thread groups seen	3
`

// writeRawDirectory writes the fixture as a raw directory under root.
func writeRawDirectory(t *testing.T, root string) {
	t.Helper()
	traceDir := filepath.Join(root, "trace")
	if err := os.MkdirAll(traceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(root, "steps.tsv"): stepsFile,
		filepath.Join(root, "paths.tsv"): pathsFile,
	}
	for name, lines := range traceFiles {
		files[filepath.Join(traceDir, name)] = strings.Join(lines, "\n") + "\n"
	}
	for name, content := range files {
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildTables(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := t.TempDir()
	rawDir := filepath.Join(root, "raw")
	outDir := filepath.Join(root, "out")
	writeRawDirectory(t, rawDir)

	if err := areatrace.BuildTables(rawDir, outDir); err != nil {
		t.Fatalf("BuildTables(%q, %q) failed: %v", rawDir, outDir, err)
	}

	tests := []struct {
		file string
		want string
	}{
		{"denials.tsv", wantDenials},
		{"outside-needs.tsv", wantOutsideNeeds},
		{"sockets.tsv", wantSockets},
		{"execs.tsv", wantExecs},
		{"ioctls.tsv", wantIoctls},
		{"summary.tsv", wantSummary},
	}
	for _, tt := range tests {
		got, err := os.ReadFile(filepath.Join(outDir, tt.file))
		if err != nil {
			t.Errorf("reading %s: %v", tt.file, err)
			continue
		}
		if string(got) != tt.want {
			t.Errorf("%s mismatch:\n got:\n%s\nwant:\n%s", tt.file, got, tt.want)
		}
	}
}
