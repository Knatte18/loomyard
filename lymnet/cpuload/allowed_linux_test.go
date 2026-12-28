// allowed_linux_test.go covers which CPUs the load is read over, on a thread held to one of them.

package cpuload

import (
	"runtime"
	"slices"
	"testing"

	"github.com/Knatte18/lymnet/testkit/tiercheck"
	"golang.org/x/sys/unix"
)

func TestAllowedCPUsFollowTheAffinity(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	// The thread is never unlocked, so it ends with this goroutine and its affinity reaches no other test.
	runtime.LockOSThread()
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err != nil {
		t.Fatalf("SchedGetaffinity: %v", err)
	}
	highest := 0
	for cpu, seen := 0, 0; seen < set.Count(); cpu++ {
		if set.IsSet(cpu) {
			highest = cpu
			seen++
		}
	}
	var one unix.CPUSet
	one.Set(highest)
	if err := unix.SchedSetaffinity(0, &one); err != nil {
		t.Fatalf("SchedSetaffinity to CPU %d: %v", highest, err)
	}

	got, err := allowedCPUs()
	if err != nil {
		t.Fatalf("allowedCPUs: %v", err)
	}
	if want := []int{highest}; !slices.Equal(got, want) {
		t.Errorf("allowedCPUs() = %v; want %v", got, want)
	}
}
