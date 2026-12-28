// allowed_linux.go reads which CPUs this process may use.

package cpuload

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// allowedCPUs returns the numbers of the CPUs this process may use now, sorted.
func allowedCPUs() ([]int, error) {
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err != nil {
		return nil, fmt.Errorf("read the CPU affinity: %w", err)
	}
	var cpus []int
	for cpu := 0; len(cpus) < set.Count(); cpu++ {
		if set.IsSet(cpu) {
			cpus = append(cpus, cpu)
		}
	}
	return cpus, nil
}
