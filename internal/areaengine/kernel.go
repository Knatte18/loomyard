// kernel.go judges the kernel's answers about what an area needs: its Landlock support and its terminal input setting.

package areaengine

import (
	"errors"
	"fmt"
	"syscall"
)

// minimumLandlockABI is the lowest Landlock ABI an area runs on.
const minimumLandlockABI = 9

// kernelWayForward is the way past a kernel that cannot run an area.
const kernelWayForward = "way forward: boot a kernel of Linux 7.1 or later"

// legacyTIOCSTIOff is the content of the `dev.tty.legacy_tiocsti` setting that stops a process typing into a terminal.
const legacyTIOCSTIOff = "0"

// CheckLegacyTIOCSTI judges value, the trimmed content of the kernel's `dev.tty.legacy_tiocsti` setting.
// It refuses anything but 0, since an attach client shares the attaching shell's controlling terminal.
// The refusal names the way forward: set the setting to 0 as root.
func CheckLegacyTIOCSTI(value string) error {
	if value == legacyTIOCSTIOff {
		return nil
	}
	return fmt.Errorf("area: dev.tty.legacy_tiocsti reads %q, so a process of the area could type into the attaching terminal; way forward: set `dev.tty.legacy_tiocsti` to `%s` as root",
		value, legacyTIOCSTIOff)
}

// CheckKernel judges the answer of LandlockABI: the ABI the kernel reports, or the error it returned.
// It refuses a kernel with Landlock disabled or absent, and one whose ABI is below 9.
// Each refusal names the way forward: boot a kernel of Linux 7.1 or later.
// No barrier exists for a lower ABI, so a machine that fails the check runs its hubs with no area.
func CheckKernel(abi int, err error) error {
	if errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOSYS) {
		return fmt.Errorf("area: Landlock is disabled or absent on this kernel: %w; %s", err, kernelWayForward)
	}
	if err != nil {
		return fmt.Errorf("area: ask the kernel for its Landlock ABI: %w", err)
	}
	if abi < minimumLandlockABI {
		return fmt.Errorf("area: this kernel reports Landlock ABI %d, and an area needs ABI %d; %s", abi, minimumLandlockABI, kernelWayForward)
	}
	return nil
}
