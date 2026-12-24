// cpu_unix.go reads the CPU time of the test binary and of every child it waited for, on Linux and macOS.

//go:build linux || darwin

package costkit

import "syscall"

// cpuSeconds returns the user and system CPU time of this process and of every child it waited for.
// A child's own waited children count too,
// and a process left running counts nothing.
func cpuSeconds() (user, system float64) {
	var self, children syscall.Rusage
	// getrusage fails only for an unknown who or a bad address, neither of which these calls can pass.
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &self)
	_ = syscall.Getrusage(syscall.RUSAGE_CHILDREN, &children)
	return seconds(self.Utime) + seconds(children.Utime), seconds(self.Stime) + seconds(children.Stime)
}

// seconds returns t in seconds.
func seconds(t syscall.Timeval) float64 {
	return float64(t.Sec) + float64(t.Usec)/1e6
}
