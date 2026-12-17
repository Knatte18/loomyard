// cpu_other.go reads no CPU time on a platform other than Linux and macOS.

//go:build !(linux || darwin)

package costkit

// cpuSeconds returns no CPU time, which this platform's kit does not read.
func cpuSeconds() (user, system float64) {
	return 0, 0
}
