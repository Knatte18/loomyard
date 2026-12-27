// farmkeys_linux_test.go covers the mode a terminal has while it hands over single keys.
// It uses a real pseudo-terminal.

package main

import (
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/Knatte18/loomyard/internal/testkit/ptykit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestATerminalReadBySingleKeysHandsOverCtrlSAndGetsItsModeBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	master, terminal := ptykit.Open(t)
	mode := func() unix.Termios {
		t.Helper()
		current, err := unix.IoctlGetTermios(int(terminal.Fd()), unix.TCGETS)
		if err != nil {
			t.Fatal(err)
		}
		return *current
	}
	before := mode()

	restore, ok := readKeysSingly(terminal)
	if !ok {
		t.Fatal("readKeysSingly() took a pseudo-terminal for no terminal")
	}
	// A terminal that stops its output at Ctrl-S keeps that key to itself, so only the key after it would arrive.
	const pressed = "\x13t"
	if _, err := master.WriteString(pressed); err != nil {
		t.Fatal(err)
	}
	var read strings.Builder
	key := make([]byte, 1)
	for !strings.HasSuffix(read.String(), "t") {
		if _, err := terminal.Read(key); err != nil {
			t.Fatal(err)
		}
		read.Write(key)
	}
	if read.String() != pressed {
		t.Errorf("the keys read = %q; want %q", read.String(), pressed)
	}

	restore()
	if after := mode(); after != before {
		t.Errorf("the terminal's mode after the restore = %+v; want %+v", after, before)
	}
}
