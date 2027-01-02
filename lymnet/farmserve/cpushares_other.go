// cpushares_other.go moves no run between CPUs, since a farm serves on Linux alone.

//go:build !linux

package farmserve

// cpuPart is no CPUs.
type cpuPart struct{}

// keepToCPUPart leaves the run where it is, and withholds no CPU from it.
func keepToCPUPart(int, cpuPart) (part cpuPart, withheld float64, err error) {
	return cpuPart{}, 0, nil
}

// narrowThreads leaves the run where it is.
func narrowThreads(int, cpuPart) error { return nil }

// giveCPUsBack leaves the run where it is.
func giveCPUsBack(int, *cpuPart) error { return nil }
