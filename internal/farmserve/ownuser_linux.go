// ownuser_linux.go starts an own-user server in namespaces of its own and makes its mounts there.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The programs of the uidmap package, which map the operator's subordinate ids into a user namespace.
const (
	uidMapProgram = "newuidmap"
	gidMapProgram = "newgidmap"
)

// ownUserDescriptor is the descriptor on which a process in the server's namespaces waits for its ids.
// Its end afterwards says the process that started it is gone.
const ownUserDescriptor = 3

// ownUserMountSize is the size of the tmpfs over the parent of own-user mode's mount points, which holds no file's data.
const ownUserMountSize = "1m"

// ownUserCapabilities are the capabilities the server holds over its own user namespace alone.
// It mounts, makes its runners' namespaces and gives each runner its identity.
// It also owns, reads, removes and ends what a peer's identity left, and reads which binaries its processes run.
var ownUserCapabilities = []uintptr{
	unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN, unix.CAP_SETUID, unix.CAP_SETGID, unix.CAP_CHOWN, unix.CAP_FOWNER,
	unix.CAP_DAC_OVERRIDE, unix.CAP_DAC_READ_SEARCH, unix.CAP_KILL, unix.CAP_SYS_PTRACE,
}

// EnterOwnUser runs the lym at binary with args, a serve or probe command line that holds OwnUserFlag, as own-user mode.
// The process runs in user and mount namespaces of its own.
// Its ids there are the operator's own and the operator's subordinate ranges of files, each mapped to itself.
// It returns the process's exit code once it ends, and asks it to end when ctx does.
// It returns an error wrapping ErrMachineProbe, naming what to check, on a machine that cannot start such a process.
// A process restarted as the installed lym waits on the children its earlier image left.
func EnterOwnUser(ctx context.Context, binary string, args []string, files IDFiles) (int, error) {
	reapReplacedImageChildren()
	account, err := user.Current()
	if err != nil {
		return 0, fmt.Errorf("farmserve: find the operator's user: %w", err)
	}
	if os.Geteuid() == 0 {
		return 0, fmt.Errorf("%w:\nown-user mode serves as the operator's own user, never as root; "+
			"way forward: run `lym machine start` as that user", ErrMachineProbe)
	}
	ids, err := files.Read(account.Username, os.Getuid())
	if err != nil {
		return 0, ownUserRefusal(err)
	}
	waiting, release, err := os.Pipe()
	if err != nil {
		return 0, fmt.Errorf("farmserve: start own-user mode: %w", err)
	}
	defer release.Close()
	cmd := exec.Command(binary, append(append([]string{farmwire.FarmCommand}, args...), OwnUserEnteredFlag)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.ExtraFiles = []*os.File{waiting}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:   syscall.CLONE_NEWUSER,
		Unshareflags: syscall.CLONE_NEWNS,
		AmbientCaps:  ownUserCapabilities,
	}
	logger.Info("farmserve: starting the own-user server in its namespaces", "binary", binary)
	err = cmd.Start()
	waiting.Close()
	if err != nil {
		return 0, ownUserRefusal(fmt.Errorf("a user namespace was refused: %w", err))
	}
	if err := mapOwnUserIDs(cmd.Process.Pid, ids); err != nil {
		// The process reads the end of its descriptor in place of its ids, and ends.
		release.Close()
		_ = cmd.Wait()
		return 0, ownUserRefusal(err)
	}
	if _, err := release.Write([]byte{0}); err != nil {
		logger.Debug("farmserve: the own-user server ended before it took its ids", "err", err)
	}
	stop := context.AfterFunc(ctx, func() { release.Close() })
	defer stop()
	err = cmd.Wait()
	logger.Info("farmserve: the own-user server ended", "pid", cmd.Process.Pid, "err", err)
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		return 0, fmt.Errorf("farmserve: wait for the own-user server: %w", err)
	}
	if code := cmd.ProcessState.ExitCode(); code >= 0 {
		return code, nil
	}
	return 0, fmt.Errorf("farmserve: the own-user server ended on a signal: %w", err)
}

// mapOwnUserIDs maps this process's own ids and ids, each to itself, in the user namespace of the process pid.
func mapOwnUserIDs(pid int, ids SubordinateIDs) error {
	for _, mapping := range []struct {
		program string
		own     int
		ranges  []IDRange
	}{{uidMapProgram, os.Getuid(), ids.UIDs}, {gidMapProgram, os.Getgid(), ids.GIDs}} {
		program, err := exec.LookPath(mapping.program)
		if err != nil {
			return fmt.Errorf("find %s: %w", mapping.program, err)
		}
		args := []string{strconv.Itoa(pid)}
		for _, ids := range append([]IDRange{{First: mapping.own, Count: 1}}, mapping.ranges...) {
			first := strconv.Itoa(ids.First)
			args = append(args, first, first, strconv.Itoa(ids.Count))
		}
		logger.Info("farmserve: spawn the mapping of the own-user server's ids", "program", program, "args", args)
		out, err := exec.Command(program, args...).CombinedOutput()
		logger.Info("farmserve: the mapping of the own-user server's ids ended", "program", program, "err", err)
		if err != nil {
			return fmt.Errorf("%s: %w: %s", mapping.program, err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// AwaitOwnUserIDs returns once the ids of this process, which EnterOwnUser started, are mapped.
// The returned channel is closed once the process that started this one is gone or asks it to end.
// It must run before anything reads this process's ids.
// It returns an error when the ids are never mapped.
func AwaitOwnUserIDs() (<-chan struct{}, error) {
	syscall.CloseOnExec(ownUserDescriptor)
	starter := os.NewFile(ownUserDescriptor, "own-user starter")
	if _, err := io.ReadFull(starter, make([]byte, 1)); err != nil {
		return nil, fmt.Errorf("farmserve: the own-user server's ids were not mapped: %w", err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_, _ = io.Copy(io.Discard, starter)
	}()
	return ended, nil
}

// MountOwnUser makes the mounts of own-user mode in this process's mount namespace, which EnterOwnUser made.
// A tmpfs covers the parent of the mount points, which needs no right to write there.
// Bound below it are the install directory and the toolchain parent, which it creates under stateDir, and this lym.
// A runner's identity cannot pass the operator's home, so it reaches each of them only there.
// The RAM root, of ramSize, is mounted there too.
// It returns an error wrapping ErrMachineProbe, naming what to check, for a mount the machine refuses.
func MountOwnUser(stateDir, ramSize string) error {
	binary, err := os.Stat("/proc/self/exe")
	if err != nil {
		return fmt.Errorf("farmserve: read this lym: %w", err)
	}
	if everyone := os.FileMode(0o005); binary.Mode()&everyone != everyone {
		path, _ := os.Executable()
		return fmt.Errorf("%w:\na peer's run runs %s as a subordinate id, which may not read and execute it at mode %s; "+
			"way forward: run `chmod 755 %s`, then `lym machine start`", ErrMachineProbe, path, binary.Mode().Perm(), path)
	}
	parent := lymdirs.OwnFarmMountParent
	options := "size=" + ownUserMountSize + ",mode=0755"
	if err := syscall.Mount(tmpfsType, parent, tmpfsType, syscall.MS_NOSUID|syscall.MS_NODEV, options); err != nil {
		return ownUserRefusal(fmt.Errorf("mount a tmpfs over %s: %w", parent, err))
	}
	for _, bind := range []struct{ source, target string }{
		{filepath.Join(stateDir, lymdirs.OwnFarmInstallDirName), lymdirs.OwnFarmInstallMount},
		{filepath.Join(stateDir, lymdirs.OwnFarmToolchainDirName), lymdirs.OwnFarmToolchainMount},
	} {
		// The umask may have narrowed the mode, and a runner's identity passes the directory to what it holds.
		err := errors.Join(os.MkdirAll(bind.source, 0o755), os.Chmod(bind.source, 0o755), os.Mkdir(bind.target, 0o755))
		if err != nil {
			return fmt.Errorf("farmserve: make own-user mode's directories: %w", err)
		}
		if err := syscall.Mount(bind.source, bind.target, "", syscall.MS_BIND, ""); err != nil {
			return ownUserRefusal(fmt.Errorf("bind %s at %s: %w", bind.source, bind.target, err))
		}
	}
	if err := os.WriteFile(lymdirs.OwnFarmBinaryMount, nil, 0o755); err != nil {
		return fmt.Errorf("farmserve: make own-user mode's directories: %w", err)
	}
	if err := syscall.Mount("/proc/self/exe", lymdirs.OwnFarmBinaryMount, "", syscall.MS_BIND, ""); err != nil {
		return ownUserRefusal(fmt.Errorf("bind this lym at %s: %w", lymdirs.OwnFarmBinaryMount, err))
	}
	if err := os.Mkdir(lymdirs.FarmRAMRootDir, 0o755); err != nil {
		return fmt.Errorf("farmserve: make the RAM root: %w", err)
	}
	// Mounted whatever the mount table says, which still lists a host's tmpfs there under the one over the parent.
	options = "size=" + ramSize + ",mode=0755"
	if err := syscall.Mount(tmpfsType, lymdirs.FarmRAMRootDir, tmpfsType, syscall.MS_NOSUID|syscall.MS_NODEV, options); err != nil {
		return ownUserRefusal(fmt.Errorf("mount the RAM root: %w", err))
	}
	return nil
}
