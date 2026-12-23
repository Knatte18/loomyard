//go:build linux

// terminal_linux_test.go checks the terminal test behind a verb's refusal with no terminal.
// It uses a real pseudo-terminal.

package peercli

import (
	"os"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/ptykit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTheTerminalCheckTellsATerminalFromAPipe(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	_, terminal := ptykit.Open(t)
	pipeRead, pipeWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = pipeRead.Close()
		_ = pipeWrite.Close()
	})
	tests := []struct {
		name   string
		in     *os.File
		errOut *os.File
		want   bool
	}{
		{"BothTerminals", terminal, terminal, true},
		{"APipeInStdin", pipeRead, terminal, false},
		{"APipeInStderr", terminal, pipeWrite, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := stdioIsTerminal(tt.in, tt.errOut); got != tt.want {
				t.Errorf("stdioIsTerminal() = %v; want %v", got, tt.want)
			}
		})
	}
}
