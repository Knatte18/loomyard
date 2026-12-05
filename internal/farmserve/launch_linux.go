// launch_linux.go holds the attributes that start a runner in its namespaces.

package farmserve

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// runnerAttributes returns the attributes that start a runner in new network, PID and mount namespaces.
// The mount namespace comes through Unshareflags, so Go makes every mount in it private before the runner runs,
// and no mount the runner makes reaches the server.
// The runner runs as a uid other than 0, so it gets the capabilities its steps need as ambient ones.
// nested puts the namespaces in a user namespace of their own, mapped to the server's uid and gid.
func runnerAttributes(nested bool) *syscall.SysProcAttr {
	attributes := &syscall.SysProcAttr{
		Cloneflags:   syscall.CLONE_NEWNET | syscall.CLONE_NEWPID,
		Unshareflags: syscall.CLONE_NEWNS,
		// A uid other than 0 keeps no capability past its exec unless the capability is ambient.
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN},
	}
	if nested {
		attributes.Cloneflags |= syscall.CLONE_NEWUSER
		attributes.UidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getuid(), HostID: os.Getuid(), Size: 1}}
		attributes.GidMappings = []syscall.SysProcIDMap{{ContainerID: os.Getgid(), HostID: os.Getgid(), Size: 1}}
	}
	return attributes
}
