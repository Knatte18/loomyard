// farmkeys_linux.go has a terminal hand over each key as it is pressed.

package main

import (
	"os"

	"golang.org/x/sys/unix"
)

// readKeysSingly has terminal hand over each key at once and show none, and reports whether it is a terminal.
// Ctrl-C still interrupts the process, while Ctrl-S is a key like any other and stops no output.
// The returned function gives the terminal back the mode it had.
func readKeysSingly(terminal *os.File) (func(), bool) {
	descriptor := int(terminal.Fd())
	before, err := unix.IoctlGetTermios(descriptor, unix.TCGETS)
	if err != nil {
		return nil, false
	}
	single := *before
	single.Lflag &^= unix.ICANON | unix.ECHO
	single.Iflag &^= unix.IXON
	single.Cc[unix.VMIN], single.Cc[unix.VTIME] = 1, 0
	if err := unix.IoctlSetTermios(descriptor, unix.TCSETS, &single); err != nil {
		return nil, false
	}
	return func() { _ = unix.IoctlSetTermios(descriptor, unix.TCSETS, before) }, true
}
