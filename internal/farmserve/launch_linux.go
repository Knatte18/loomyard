// launch_linux.go holds the attributes that start a runner in its namespaces, and makes the run user it drops to.

package farmserve

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/logger"
)

// The run user's account, which has no home and no login shell.
const (
	runUserName  = "lymfarm-run"
	runUserHome  = "/nonexistent"
	runUserShell = "/usr/sbin/nologin"
)

// runnerAttributes returns the attributes that start a runner in new network, PID and mount namespaces.
// The mount namespace comes through Unshareflags, so Go makes every mount in it private before the runner runs,
// and no mount the runner makes reaches the server.
// nonRoot hands the runner, which then runs as a user other than root, the capabilities its steps need.
// nested puts the namespaces in a user namespace of their own, mapped to the server's uid and gid.
func runnerAttributes(nonRoot, nested bool) *syscall.SysProcAttr {
	attributes := &syscall.SysProcAttr{
		Cloneflags:   syscall.CLONE_NEWNET | syscall.CLONE_NEWPID,
		Unshareflags: syscall.CLONE_NEWNS,
	}
	if nonRoot {
		// A uid other than 0 keeps no capability past its exec unless the capability is ambient.
		attributes.AmbientCaps = []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN}
	}
	if nested {
		attributes.Cloneflags |= syscall.CLONE_NEWUSER
		attributes.UidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}}
		attributes.GidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}}
	}
	return attributes
}

// ensureRunUser returns the run user's identity, and creates the user first on a machine that has none.
func ensureRunUser() (RunUser, error) {
	account, err := user.Lookup(runUserName)
	if errors.As(err, new(user.UnknownUserError)) {
		if err := createRunUser(); err != nil {
			return RunUser{}, err
		}
		account, err = user.Lookup(runUserName)
	}
	if err != nil {
		return RunUser{}, fmt.Errorf("farmserve: look up the run user %s: %w", runUserName, err)
	}
	uid, uidErr := strconv.ParseUint(account.Uid, 10, 32)
	gid, gidErr := strconv.ParseUint(account.Gid, 10, 32)
	if err := errors.Join(uidErr, gidErr); err != nil {
		return RunUser{}, fmt.Errorf("farmserve: read the run user %s's ids: %w", runUserName, err)
	}
	return RunUser{UID: uint32(uid), GID: uint32(gid)}, nil
}

// createRunUser creates the run user as a system account with a group of its own.
func createRunUser() error {
	cmd := exec.Command("useradd", "--system", "--user-group", "--no-create-home",
		"--home-dir", runUserHome, "--shell", runUserShell, runUserName)
	logger.Info("farmserve: creating the run user", "argv", cmd.Args)
	output, err := cmd.CombinedOutput()
	logger.Info("farmserve: useradd ended", "err", err)
	if err != nil {
		return fmt.Errorf("farmserve: create the run user %s: %w: %s", runUserName, err, output)
	}
	return nil
}
