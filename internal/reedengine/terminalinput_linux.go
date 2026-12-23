// terminalinput_linux.go reads from a pane's terminal device whether its program has ever read input.

package reedengine

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// terminalInputUntouched reports whether no program has read input from the terminal device at path since it was opened.
// Input read within seconds of the opening can still report true.
// A program that queries its terminal at startup reads the reply as input, so its terminal reports false.
func terminalInputUntouched(path string) (bool, error) {
	var stat unix.Stat_t
	if err := unix.Stat(path, &stat); err != nil {
		return false, fmt.Errorf("stat the terminal %q: %w", path, err)
	}
	// The kernel moves a terminal's access time only on a read, in steps of 8 seconds.
	// A new terminal has equal access and change times.
	return stat.Atim.Nano() <= stat.Ctim.Nano(), nil
}
