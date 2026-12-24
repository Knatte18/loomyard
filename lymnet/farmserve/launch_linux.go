// launch_linux.go holds the attributes that start a runner in its namespaces.

package farmserve

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// runnerAttributes returns the attributes that start a runner in new network, PID and mount namespaces.
// Every mount in the mount namespace is private before the runner runs,
// so no mount the runner makes reaches the server.
// The runner, which runs as a uid other than 0, gets the capabilities its steps need.
// nested puts the namespaces in a user namespace of their own, mapped to the uid and gid the runner runs as alone.
// Those are as's, with no supplementary group, or the server's own when as is the server's identity.
func runnerAttributes(nested bool, as runIdentity) *syscall.SysProcAttr {
	attributes := &syscall.SysProcAttr{
		// Go makes every mount private for a mount namespace asked for in Unshareflags.
		Cloneflags:   syscall.CLONE_NEWNET | syscall.CLONE_NEWPID,
		Unshareflags: syscall.CLONE_NEWNS,
		// A uid other than 0 keeps no capability past its exec unless the capability is ambient.
		AmbientCaps: []uintptr{unix.CAP_SYS_ADMIN, unix.CAP_NET_ADMIN},
	}
	uid, gid := os.Getuid(), os.Getgid()
	if as.separate() {
		uid, gid = as.uid, as.gid
		attributes.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
		// Dropping the operator's supplementary groups takes a call the namespace refuses without this.
		attributes.GidMappingsEnableSetgroups = true
	}
	if nested {
		attributes.Cloneflags |= syscall.CLONE_NEWUSER
		attributes.UidMappings = []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}}
		attributes.GidMappings = []syscall.SysProcIDMap{{ContainerID: gid, HostID: gid, Size: 1}}
	}
	return attributes
}
