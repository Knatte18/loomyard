// wsl.go tells a WSL distribution from another machine and reads the address the Windows host's port proxy reaches.

package peerservice

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
)

const (
	// wslDistroEnv names the WSL distribution a process runs in; WSL sets it in its own sessions only.
	wslDistroEnv = "WSL_DISTRO_NAME"
	// wslKernelMark is the text, in lower case, that a WSL kernel's release holds.
	wslKernelMark = "microsoft"
)

// KernelReleaseFile holds the running Linux kernel's release, which names the vendor of a WSL kernel.
const KernelReleaseFile = "/proc/sys/kernel/osrelease"

// WSLInteropFile exists on every WSL machine whose Windows interop is enabled.
const WSLInteropFile = "/proc/sys/fs/binfmt_misc/WSLInterop"

// InWSL reports whether this process runs in a WSL distribution.
// A session of the distribution sets WSL_DISTRO_NAME, and one with interop on has the WSLInterop file.
// A systemd unit sets neither on a distribution with interop off, which the kernel's release naming Microsoft tells.
func InWSL() bool {
	if os.Getenv(wslDistroEnv) != "" {
		return true
	}
	if _, err := os.Stat(WSLInteropFile); err == nil {
		return true
	}
	release, err := os.ReadFile(KernelReleaseFile)
	return err == nil && WSLKernelRelease(string(release))
}

// WSLKernelRelease reports whether release, a Linux kernel's release, names a WSL kernel.
func WSLKernelRelease(release string) bool {
	return strings.Contains(strings.ToLower(release), wslKernelMark)
}

// distroAddress returns the first IPv4 address of a non-loopback interface that is up.
// It is the address the Windows host's port proxy points at.
func distroAddress() (netip.Addr, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return netip.Addr{}, fmt.Errorf("list the network interfaces: %w", err)
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, err := iface.Addrs()
		if err != nil {
			return netip.Addr{}, fmt.Errorf("list the addresses of interface %s: %w", iface.Name, err)
		}
		for _, address := range addresses {
			prefix, err := netip.ParsePrefix(address.String())
			if err != nil {
				continue
			}
			if candidate := prefix.Addr(); candidate.Is4() && !candidate.IsLoopback() {
				return candidate, nil
			}
		}
	}
	return netip.Addr{}, errors.New("no non-loopback interface that is up holds an IPv4 address")
}
