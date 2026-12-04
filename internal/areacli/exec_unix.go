//go:build !windows

// exec_unix.go replaces this process with another program.

package areacli

import "syscall"

// execProgram replaces this process with argv, run under env, and returns only when it cannot.
func execProgram(argv, env []string) error {
	return syscall.Exec(argv[0], argv, env)
}
