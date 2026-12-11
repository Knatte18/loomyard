// limit_linux.go sets the process's file size limit on Linux.

package fsizekit

import "syscall"

// setFileSizeLimit sets the process's soft file size limit to limitBytes and keeps its hard limit.
// A write that grows a file past limitBytes then fails, leaving limitBytes bytes in that file.
func setFileSizeLimit(limitBytes uint64) error {
	var current syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &current); err != nil {
		return err
	}
	return syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: limitBytes, Max: current.Max})
}
