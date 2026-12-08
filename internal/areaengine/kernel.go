// kernel.go judges the kernel's terminal input setting, which an attach to an area's session needs off.

package areaengine

import "fmt"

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
