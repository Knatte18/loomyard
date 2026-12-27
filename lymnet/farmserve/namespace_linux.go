// namespace_linux.go holds a runner's side of its namespaces: the mount steps, loopback and the init that reaps.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

const (
	// selfExecutable names the running binary from any mount namespace, one that masks its directory included.
	selfExecutable = "/proc/self/exe"
	// procDir is where the fresh /proc of the runner's PID namespace is mounted.
	procDir = "/proc"
	// maskSize is the size of each tmpfs the mount steps lay over a masked path or an owned copy.
	// It takes the form the tmpfs mount option takes.
	maskSize = "256m"
	// loopbackName is the loopback interface of a network namespace.
	loopbackName = "lo"
)

// memoryFileSystems are the file system types that hold no disk's data.
// The mount steps leave their mounts writable, the RAM root and the masks among them.
var memoryFileSystems = map[string]bool{
	"tmpfs": true, "ramfs": true, "proc": true, "sysfs": true, "devtmpfs": true, "devpts": true, "mqueue": true,
	"cgroup": true, "cgroup2": true, "securityfs": true, "debugfs": true, "tracefs": true, "bpf": true,
	"configfs": true, "fusectl": true, "hugetlbfs": true, "binfmt_misc": true, "autofs": true, "nsfs": true,
}

// PrepareRunNamespace takes the mount steps of a runner started in new network, PID and mount namespaces.
// It also brings loopback up.
// Call it before any command.
// It mounts a fresh /proc and lays an empty tmpfs of 256 MB over each path of steps.Masks that exists.
// A path or mount this user cannot reach is left alone, since no process of the run, which has the same user, reaches it.
// It lays the view of steps.View over its root, with the view's directories bound writable.
// It covers each directory of steps.OwnedCopies that exists with a tmpfs of copies of its files, owned by this user.
// It then remounts / read-only, which changes that one mount, in this namespace's view alone.
// Every other mount of the namespace's mount table is remounted read-only the same way, keeping its other flags.
// That holds for a mount of a disk's data and for one steps.ReadOnly or steps.OwnedCopies names.
// A mount steps.Writable names stays writable.
// A mount the namespace no longer reaches is left alone:
// one at or below /proc or a masked path, and one a later mount covers at its mount point or a parent directory.
func PrepareRunNamespace(steps MountSteps) error {
	if err := syscall.Mount("proc", procDir, "proc", syscall.MS_NOSUID|syscall.MS_NODEV|syscall.MS_NOEXEC, ""); err != nil {
		return fmt.Errorf("farmserve: mount a fresh %s: %w", procDir, err)
	}
	// Opened before any mask, since a source may lie below one or below the view's own root.
	sources, err := openBindSources(steps.View)
	if err != nil {
		return err
	}
	defer closeBindSources(sources)
	for _, path := range steps.Masks {
		_, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.EACCES) {
			continue
		}
		if err == nil {
			err = syscall.Mount(tmpfsType, path, tmpfsType, syscall.MS_NOSUID|syscall.MS_NODEV, "size="+maskSize)
		}
		if err != nil {
			return fmt.Errorf("farmserve: mask %s: %w", path, err)
		}
	}
	if err := mountRunView(steps.View, sources); err != nil {
		return err
	}
	for _, dir := range steps.OwnedCopies {
		if err := coverWithOwnedCopy(dir); err != nil {
			return err
		}
	}
	table, err := os.ReadFile(mountTable)
	if err != nil {
		return fmt.Errorf("farmserve: read the mount table: %w", err)
	}
	entries := parseMountTable(string(table))
	// The last mount at / is the one the namespace sees there.
	var root *Mount
	for i := range entries {
		if entries[i].Target == "/" {
			root = &entries[i]
		}
	}
	if root == nil {
		return fmt.Errorf("farmserve: the mount table lists no mount at /")
	}
	remounts := append([]Mount{*root}, readOnlyRemounts(entries, steps)...)
	for _, entry := range remounts {
		err := syscall.Mount("", entry.Target, "", remountFlags(entry.Options), "")
		// A mount this user cannot reach, such as another user's FUSE mount, is out of the run's reach as well.
		if errors.Is(err, syscall.EACCES) {
			continue
		}
		if err != nil {
			return fmt.Errorf("farmserve: remount %s read-only: %w", entry.Target, err)
		}
	}
	return bringLoopbackUp()
}

// openBindSources opens the source of each bind of view, in their order, as a handle that names its mount and directory.
// The caller must close them.
func openBindSources(view RunView) ([]int, error) {
	var sources []int
	for _, bind := range view.Binds {
		source, err := unix.Open(bind.Source, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			closeBindSources(sources)
			return nil, fmt.Errorf("farmserve: open %s to bind it: %w", bind.Source, err)
		}
		sources = append(sources, source)
	}
	return sources, nil
}

// closeBindSources closes sources, the open handles of a view's bind sources.
func closeBindSources(sources []int) {
	for _, source := range sources {
		_ = unix.Close(source)
	}
}

// mountRunView covers view's root with an empty tmpfs and binds each of sources, the open sources of view's binds, in it.
// A view with no root mounts nothing.
func mountRunView(view RunView, sources []int) error {
	if view.Root == "" {
		return nil
	}
	options := "size=" + maskSize + ",mode=0755"
	if err := syscall.Mount(tmpfsType, view.Root, tmpfsType, syscall.MS_NOSUID|syscall.MS_NODEV, options); err != nil {
		return fmt.Errorf("farmserve: lay the run's view over %s: %w", view.Root, err)
	}
	for i, bind := range view.Binds {
		target := filepath.Join(view.Root, bind.Name)
		// A bind below an earlier one lands on a directory of that one's source.
		if err := os.Mkdir(target, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("farmserve: make %s in the run's view: %w", bind.Name, err)
		}
		if err := syscall.Mount(fmt.Sprintf("/proc/self/fd/%d", sources[i]), target, "", syscall.MS_BIND, ""); err != nil {
			return fmt.Errorf("farmserve: bind %s into the run's view: %w", bind.Source, err)
		}
	}
	return nil
}

// ownedFile is a regular file read for an owned copy: its name in its directory, its bytes and its permission bits.
type ownedFile struct {
	name string
	data []byte
	perm fs.FileMode
}

// coverWithOwnedCopy lays a tmpfs over dir that holds a copy of each regular file in dir, links followed.
// The copies belong to this process's user, and each keeps its file's bytes and permission bits; the tmpfs keeps dir's.
// An entry that is no regular file this process can read is left out, and a dir that does not exist is left alone.
func coverWithOwnedCopy(dir string) error {
	info, err := os.Stat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("farmserve: read %s to copy it: %w", dir, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("farmserve: list %s to copy it: %w", dir, err)
	}
	var files []ownedFile
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		fileInfo, statErr := os.Stat(path)
		if statErr != nil {
			netlog.Warn("farmserve: leave an entry out of an owned copy: it cannot be stated", "path", path, "error", statErr)
			continue
		}
		if !fileInfo.Mode().IsRegular() {
			netlog.Warn("farmserve: leave an entry out of an owned copy: it is no regular file",
				"path", path, "mode", fileInfo.Mode())
			continue
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			netlog.Warn("farmserve: leave a file out of an owned copy: it cannot be read", "path", path, "error", readErr)
			continue
		}
		files = append(files, ownedFile{name: entry.Name(), data: data, perm: fileInfo.Mode().Perm()})
	}
	options := fmt.Sprintf("size=%s,mode=%o", maskSize, info.Mode().Perm())
	if err := syscall.Mount(tmpfsType, dir, tmpfsType, syscall.MS_NOSUID|syscall.MS_NODEV, options); err != nil {
		return fmt.Errorf("farmserve: lay a tmpfs over %s to copy it: %w", dir, err)
	}
	for _, file := range files {
		path := filepath.Join(dir, file.name)
		if err := os.WriteFile(path, file.data, file.perm); err != nil {
			return fmt.Errorf("farmserve: copy %s: %w", path, err)
		}
		// The umask may have cleared bits of the mode the write created the file with.
		if err := os.Chmod(path, file.perm); err != nil {
			return fmt.Errorf("farmserve: set the mode of the copy %s: %w", path, err)
		}
	}
	return nil
}

// readOnlyRemounts returns the entries other than / that the mount steps remount read-only, in their order.
// It leaves out an entry already read-only, one the namespace no longer reaches and one bound in steps.View.
// It leaves out one steps.Writable names too.
// It also leaves out one of a memory file system that neither steps.ReadOnly nor steps.OwnedCopies names.
func readOnlyRemounts(entries []Mount, steps MountSteps) []Mount {
	var remounts []Mount
	for i, entry := range entries {
		masked := slices.ContainsFunc(steps.Masks, func(mask string) bool { return atOrBelow(entry.Target, mask) })
		covered := slices.ContainsFunc(entries[i+1:], func(later Mount) bool {
			return atOrBelow(entry.Target, later.Target)
		})
		named := slices.Contains(steps.ReadOnly, entry.Target) || slices.Contains(steps.OwnedCopies, entry.Target)
		bound := slices.ContainsFunc(steps.View.Binds, func(bind ViewBind) bool {
			return entry.Target == filepath.Join(steps.View.Root, bind.Name)
		})
		switch {
		case bound, slices.Contains(steps.Writable, entry.Target):
		case entry.Target == "/", slices.Contains(entry.Options, "ro"):
		case memoryFileSystems[entry.Type] && !named:
		case atOrBelow(entry.Target, procDir), masked, covered:
		default:
			remounts = append(remounts, entry)
		}
	}
	return remounts
}

// atOrBelow reports whether path is dir or lies below it.
func atOrBelow(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, strings.TrimSuffix(dir, "/")+"/")
}

// remountFlags returns the flags of a bind remount that makes a mount with options read-only.
// The flags keep the mount's other flags, which a mount copied into a user namespace may hold locked.
func remountFlags(options []string) uintptr {
	kept := map[string]uintptr{
		"nosuid": syscall.MS_NOSUID, "nodev": syscall.MS_NODEV, "noexec": syscall.MS_NOEXEC,
		"nodiratime": syscall.MS_NODIRATIME, "nosymfollow": unix.MS_NOSYMFOLLOW,
	}
	flags := uintptr(syscall.MS_REMOUNT | syscall.MS_BIND | syscall.MS_RDONLY)
	// The table names noatime and relatime; a mount with neither updates every access time.
	atime := uintptr(syscall.MS_STRICTATIME)
	for _, option := range options {
		flags |= kept[option]
		switch option {
		case "noatime":
			atime = syscall.MS_NOATIME
		case "relatime":
			atime = syscall.MS_RELATIME
		}
	}
	return flags | atime
}

// bringLoopbackUp sets the loopback interface of this network namespace up.
func bringLoopbackUp() error {
	socket, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("farmserve: open a socket to bring loopback up: %w", err)
	}
	defer unix.Close(socket)
	request, err := unix.NewIfreq(loopbackName)
	if err != nil {
		return fmt.Errorf("farmserve: name the loopback interface: %w", err)
	}
	if err := unix.IoctlIfreq(socket, unix.SIOCGIFFLAGS, request); err != nil {
		return fmt.Errorf("farmserve: read the loopback interface's flags: %w", err)
	}
	request.SetUint16(request.Uint16() | unix.IFF_UP)
	if err := unix.IoctlIfreq(socket, unix.SIOCSIFFLAGS, request); err != nil {
		return fmt.Errorf("farmserve: bring loopback up: %w", err)
	}
	return nil
}

// RunInit serves as a runner's first process, the init of the PID namespace it is started in.
// It binds the stand-ins opts asks for and takes the namespace steps.
// It then sets the core file size to 1 and installs the run's seccomp filter, which the run's every process inherits.
// It clears its ambient capabilities, so the run's processes start with none and cannot undo a mount step.
// With opts.Probe it returns 0 there, having run nothing.
// It leaves the session keyring the server was started with, whose keys any process that holds it may read.
// Otherwise it then starts the commands' process of the run in opts.RunDir.
// It reaps every process of the namespace that ends, and returns the commands' process's exit code once that one ends;
// its own exit then ends every process left in the namespace.
func RunInit(opts InitOptions) (int, error) {
	if opts.StandIns {
		// The writable paths go last, since a later bind of a directory above one would cover it.
		for _, path := range slices.Concat(opts.Steps.ReadOnly, opts.Steps.Writable) {
			// The kernel refuses a bind that would uncover what a mount below the path hides, so those mounts come along.
			if err := syscall.Mount(path, path, "", syscall.MS_BIND|syscall.MS_REC, ""); err != nil {
				return 0, fmt.Errorf("farmserve: bind %s onto itself: %w", path, err)
			}
		}
	}
	if err := PrepareRunNamespace(opts.Steps); err != nil {
		return 0, err
	}
	// The limit goes first, since the filter keeps any later call from changing it.
	if err := LimitCoreDumps(opts.StandIns); err != nil {
		return 0, err
	}
	if err := installRunFilter(); err != nil {
		return 0, err
	}
	if err := clearAmbientCapabilities(); err != nil {
		return 0, err
	}
	if opts.Probe {
		return 0, nil
	}
	if err := leaveSessionKeyring(); err != nil {
		return 0, err
	}
	cmd := spawn.Command(context.Background(), selfExecutable, farmwire.FarmCommand, CommandsMode, opts.RunDir, opts.ToolchainParent)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = opts.Input, opts.Output, os.Stderr
	// A pid repeats across PID namespaces, so an inherited run marker could name the commands process's own pid,
	// and the process cap of its run would then count and kill it.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, farmwire.GateProcessEnv+"=")
	})
	cmd.ExtraFiles = []*os.File{opts.Result}
	if err := spawn.Start(cmd, "commands of the run in "+opts.RunDir); err != nil {
		return 0, fmt.Errorf("farmserve: start the run's commands: %w", err)
	}
	return reapUntil(cmd.Process.Pid)
}

// reapUntil reaps every child of this process, the orphans its namespace hands it included, until the process pid ends.
// It returns that process's exit code.
// Nothing else may wait for the process pid, since that wait would lose statuses to this one.
func reapUntil(pid int) (int, error) {
	for {
		var status syscall.WaitStatus
		reaped, err := syscall.Wait4(-1, &status, 0, nil)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil {
			return 0, fmt.Errorf("farmserve: wait for the run's commands: %w", err)
		}
		if reaped != pid {
			continue
		}
		netlog.Info("farmserve: the run's commands ended", "pid", pid, "status", status)
		if !status.Exited() {
			return 0, fmt.Errorf("farmserve: the run's commands ended on %v", status.Signal())
		}
		return status.ExitStatus(), nil
	}
}
