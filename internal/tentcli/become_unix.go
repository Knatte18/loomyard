//go:build !windows

// become_unix.go replaces the lym process with the start of a tent.

package tentcli

import (
	"syscall"

	"github.com/Knatte18/loomyard/internal/logger"
)

// become replaces this process with the command line words, whose program is an absolute path, under env.
// It returns only on a failure.
func become(words, env []string) error {
	// The exec skips the root's post-run, so the held warnings come first.
	logger.FlushWarnings()
	return syscall.Exec(words[0], words, env)
}
